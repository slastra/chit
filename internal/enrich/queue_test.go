package enrich

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tests"

	_ "github.com/slastra/chit/migrations"
)

func newTestApp(t *testing.T) *tests.TestApp {
	t.Helper()
	app, err := tests.NewTestAppWithConfig(core.BaseAppConfig{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Cleanup)
	return app
}

func TestQueueDebouncePullForwardAndConcurrentEdit(t *testing.T) {
	app := newTestApp(t)
	db := app.DB()
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Debounce: two enqueues for the same (kind, target) collapse into one row.
	if err := Enqueue(db, KindIndex, "note00000000001", PriorityLive, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Enqueue(db, KindIndex, "note00000000001", PriorityBackfill, t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Not due yet at t0+1m.
	if j, err := ClaimNext(db, t0.Add(time.Minute)); err != nil || j != nil {
		t.Fatalf("expected nil before due, got (%+v, %v)", j, err)
	}

	// PullForward (editor close) moves run_at earlier to t0+15s.
	if err := PullForward(db, "note00000000001", t0.Add(15*time.Second)); err != nil {
		t.Fatal(err)
	}
	j, err := ClaimNext(db, t0.Add(20*time.Second))
	if err != nil || j == nil {
		t.Fatalf("ClaimNext after PullForward = (%+v, %v)", j, err)
	}
	if j.Priority != PriorityLive {
		t.Fatalf("priority = %d, want %d (MIN kept)", j.Priority, PriorityLive)
	}

	// Concurrent edit arrives while j is leased, bumping run_at.
	if err := Enqueue(db, KindIndex, "note00000000001", PriorityLive, t0.Add(40*time.Second)); err != nil {
		t.Fatal(err)
	}

	// Finish with the old claimed run_at must NOT delete the row; it must
	// release the lease so the newer edit runs.
	if err := Finish(db, j.ID, j.RunAt); err != nil {
		t.Fatal(err)
	}
	j2, err := ClaimNext(db, t0.Add(45*time.Second))
	if err != nil || j2 == nil {
		t.Fatalf("expected second run after concurrent edit, got (%+v, %v)", j2, err)
	}

	// Clean finish with matching run_at deletes the row.
	if err := Finish(db, j2.ID, j2.RunAt); err != nil {
		t.Fatal(err)
	}
	if j3, err := ClaimNext(db, t0.Add(time.Hour)); err != nil || j3 != nil {
		t.Fatalf("expected empty queue after Finish, got (%+v, %v)", j3, err)
	}
}

func TestQueuePriorityFailDeadAndStaleLeases(t *testing.T) {
	app := newTestApp(t)
	db := app.DB()
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

	// Priority: live (0) claims ahead of backfill (10) even if backfill is older.
	if err := EnqueueBackfill(db, KindIndex, "backfill0000001", t0.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := Enqueue(db, KindIndex, "live00000000001", PriorityLive, t0); err != nil {
		t.Fatal(err)
	}
	first, err := ClaimNext(db, t0)
	if err != nil || first == nil || first.TargetID != "live00000000001" {
		t.Fatalf("first claimed = %+v, err=%v; want live00000000001", first, err)
	}

	// Release stale lease after crash.
	released, err := ReleaseStaleLeases(db, t0.Add(staleLeaseAge+time.Second))
	if err != nil || released != 1 {
		t.Fatalf("ReleaseStaleLeases = (%d, %v), want (1, nil)", released, err)
	}

	// Fail 3 times -> backoff then dead.
	now := t0
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		j, err := ClaimNext(db, now)
		if err != nil || j == nil || j.TargetID != "live00000000001" {
			t.Fatalf("attempt %d claim = (%+v, %v)", attempt, j, err)
		}
		if err := Fail(db, j.ID, "boom", now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Hour)
	}

	// Dead job is no longer claimed; backfill job is next.
	next, err := ClaimNext(db, now)
	if err != nil || next == nil || next.TargetID != "backfill0000001" {
		t.Fatalf("after dead, next = (%+v, %v), want backfill0000001", next, err)
	}

	// A new live edit revives the dead job.
	if err := Enqueue(db, KindIndex, "live00000000001", PriorityLive, now); err != nil {
		t.Fatal(err)
	}
	revived, err := ClaimNext(db, now)
	if err != nil || revived == nil || revived.TargetID != "live00000000001" || revived.Dead {
		t.Fatalf("revived = (%+v, %v)", revived, err)
	}
}

func TestWorkerProcessesAndFailsJobs(t *testing.T) {
	app := newTestApp(t)
	now := time.Now()
	if err := Enqueue(app.DB(), KindIndex, "ok0000000000001", PriorityLive, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := Enqueue(app.DB(), KindLinks, "bad000000000001", PriorityLive, now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}

	var ran atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	w := NewWorker(app, 2, map[string]Handler{
		KindIndex: func(_ context.Context, _ *Job) error {
			if ran.Add(1) == 2 {
				cancel()
			}
			return nil
		},
		KindLinks: func(_ context.Context, _ *Job) error {
			if ran.Add(1) == 2 {
				cancel()
			}
			return errors.New("network down")
		},
	})
	w.Notify()
	w.Run(ctx)

	if ran.Load() != 2 {
		t.Fatalf("ran = %d, want 2", ran.Load())
	}
}

func TestTimeSortingAndReleaseAllLeases(t *testing.T) {
	t0 := time.Date(2026, 12, 5, 13, 0, 0, 0, time.UTC)
	tHalf := t0.Add(500 * time.Millisecond)
	if !(fmtTime(t0) < fmtTime(tHalf)) {
		t.Fatalf("expected %q < %q", fmtTime(t0), fmtTime(tHalf))
	}

	app := newTestApp(t)
	if err := Enqueue(app.DB(), KindIndex, "restart00000001", PriorityLive, t0); err != nil {
		t.Fatal(err)
	}
	if j, err := ClaimNext(app.DB(), t0); err != nil || j == nil {
		t.Fatalf("ClaimNext = (%+v, %v)", j, err)
	}
	// A restart 2 seconds later must release even a brand-new lease.
	n, err := ReleaseAllLeases(app.DB())
	if err != nil || n != 1 {
		t.Fatalf("ReleaseAllLeases = (%d, %v), want (1, nil)", n, err)
	}
}

// A dead job stays dead to the hourly backfill, then gets another go once
// its last try is a day old. A waiting job is never disturbed.
func TestBackfillRevivesADeadJobAfterADay(t *testing.T) {
	app := newTestApp(t)
	db := app.DB()
	t0 := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	if err := Enqueue(db, KindMedia, "photo0000000001", PriorityLive, t0); err != nil {
		t.Fatal(err)
	}
	now := t0
	for range maxAttempts {
		j, err := ClaimNext(db, now)
		if err != nil || j == nil {
			t.Fatalf("claim = %+v, %v", j, err)
		}
		Fail(db, j.ID, "timeout", now)
		now = now.Add(time.Hour)
	}
	state := func() (dead, attempts int) {
		db.NewQuery("SELECT dead, attempts FROM chit_jobs WHERE target_id = 'photo0000000001'").Row(&dead, &attempts)
		return
	}
	if dead, _ := state(); dead != 1 {
		t.Fatal("the job should be dead after three failures")
	}
	// the next hour's backfill leaves it alone
	EnqueueBackfill(db, KindMedia, "photo0000000001", now)
	if dead, _ := state(); dead != 1 {
		t.Fatal("a job dead for an hour was revived")
	}
	// a day later it gets another go, from scratch
	EnqueueBackfill(db, KindMedia, "photo0000000001", now.Add(25*time.Hour))
	if dead, attempts := state(); dead != 0 || attempts != 0 {
		t.Fatalf("a day later: dead=%d attempts=%d, want a fresh job", dead, attempts)
	}
	// a waiting live job isn't pushed back by a backfill
	Enqueue(db, KindIndex, "note00000000001", PriorityLive, t0)
	EnqueueBackfill(db, KindIndex, "note00000000001", t0.Add(48*time.Hour))
	var prio int
	var runAt string
	db.NewQuery("SELECT priority, run_at FROM chit_jobs WHERE target_id = 'note00000000001'").Row(&prio, &runAt)
	if prio != PriorityLive || runAt != fmtTime(t0) {
		t.Fatalf("a waiting job became priority %d at %s", prio, runAt)
	}
}
