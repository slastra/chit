package enrich

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// Job is one row from chit_jobs.
type Job struct {
	ID        int64  `db:"id"`
	Kind      string `db:"kind"`
	TargetID  string `db:"target_id"`
	Priority  int    `db:"priority"`
	RunAt     string `db:"run_at"`
	LeasedAt  string `db:"leased_at"`
	Attempts  int    `db:"attempts"`
	LastError string `db:"last_error"`
	Dead      bool   `db:"dead"`
}

const (
	maxAttempts   = 3
	staleLeaseAge = 5 * time.Minute
	pollInterval  = 5 * time.Second
	// Fixed-width UTC layout so SQLite text comparisons (run_at <= now,
	// MIN(run_at, soon)) always sort chronologically. RFC3339Nano drops
	// trailing fractional zeros, which makes ".5Z" sort before "Z".
	timeFormatNano = "2006-01-02T15:04:05.000000000Z"
)

var retryBackoffs = []time.Duration{
	30 * time.Second,
	5 * time.Minute,
	30 * time.Minute,
}

func fmtTime(t time.Time) string { return t.UTC().Format(timeFormatNano) }

// Enqueue inserts or debounces a job in chit_jobs. Repeated calls for the same
// (kind, targetID) collapse into one row, updating run_at, keeping the tighter
// (lower) priority, and clearing dead so a new edit re-enables a dead job.
func Enqueue(db dbx.Builder, kind, targetID string, priority int, runAt time.Time) error {
	_, err := db.NewQuery(`
		INSERT INTO chit_jobs (kind, target_id, priority, run_at)
		VALUES ({:kind}, {:target}, {:prio}, {:run_at})
		ON CONFLICT(kind, target_id) DO UPDATE SET
			run_at   = excluded.run_at,
			priority = MIN(priority, excluded.priority),
			dead     = 0
	`).Bind(dbx.Params{
		"kind": kind, "target": targetID, "prio": priority, "run_at": fmtTime(runAt),
	}).Execute()
	return err
}

// EnqueueBackfill inserts a low-priority backfill job if no job for
// (kind, targetID) is waiting. A job that died (failed maxAttempts times)
// gets another go once its last try is a day old: long enough that
// something always failing costs a few calls a day, short enough that a
// fix (a new model, a provider back up) reaches what failed before it.
func EnqueueBackfill(db dbx.Builder, kind, targetID string, runAt time.Time) error {
	_, err := db.NewQuery(`
		INSERT INTO chit_jobs (kind, target_id, priority, run_at)
		VALUES ({:kind}, {:target}, {:prio}, {:run_at})
		ON CONFLICT(kind, target_id) DO UPDATE SET
			dead = 0, attempts = 0, last_error = '', run_at = excluded.run_at, priority = excluded.priority
		WHERE chit_jobs.dead = 1 AND chit_jobs.run_at < {:retry_after}
	`).Bind(dbx.Params{
		"kind": kind, "target": targetID, "prio": PriorityBackfill, "run_at": fmtTime(runAt),
		"retry_after": fmtTime(runAt.Add(-deadRetryAfter)),
	}).Execute()
	return err
}

// deadRetryAfter is how long a dead job rests before a backfill revives it.
const deadRetryAfter = 24 * time.Hour

// PullForward moves unleased pending jobs for targetID earlier (never later),
// e.g. when the last observer closes a note editor.
func PullForward(db dbx.Builder, targetID string, soon time.Time) error {
	_, err := db.NewQuery(`
		UPDATE chit_jobs
		SET run_at = MIN(run_at, {:soon})
		WHERE target_id = {:target} AND dead = 0 AND leased_at = ''
	`).Bind(dbx.Params{"target": targetID, "soon": fmtTime(soon)}).Execute()
	return err
}

// ClaimNext atomically leases the highest-priority due job. Returns (nil, nil)
// when no job is due.
func ClaimNext(db dbx.Builder, now time.Time) (*Job, error) {
	ts := fmtTime(now)
	var j Job
	err := db.NewQuery(`
		UPDATE chit_jobs
		SET leased_at = {:now}
		WHERE id = (
			SELECT id FROM chit_jobs
			WHERE dead = 0 AND leased_at = '' AND run_at <= {:now}
			ORDER BY priority ASC, run_at ASC, id ASC
			LIMIT 1
		)
		RETURNING id, kind, target_id, priority, run_at, leased_at, attempts, last_error, dead
	`).Bind(dbx.Params{"now": ts}).One(&j)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}

// Finish completes a leased job. If an edit arrived while the job was leased
// and moved run_at, Finish releases the lease instead of deleting the row so
// the newer edit is still processed.
func Finish(db dbx.Builder, id int64, claimedRunAt string) error {
	res, err := db.NewQuery(`
		DELETE FROM chit_jobs WHERE id = {:id} AND run_at = {:run_at}
	`).Bind(dbx.Params{"id": id, "run_at": claimedRunAt}).Execute()
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err = db.NewQuery(`
		UPDATE chit_jobs SET leased_at = '', attempts = 0, last_error = ''
		WHERE id = {:id}
	`).Bind(dbx.Params{"id": id}).Execute()
	return err
}

// Fail records a failed attempt, applying exponential backoff or marking the
// job dead once maxAttempts is reached. If a concurrent edit moved run_at
// while the job was leased, Fail overwrites run_at with the backoff; the job
// still runs after backoff and sees the latest note state.
func Fail(db dbx.Builder, id int64, errMsg string, now time.Time) error {
	var attempts int
	if err := db.NewQuery(`SELECT attempts FROM chit_jobs WHERE id = {:id}`).
		Bind(dbx.Params{"id": id}).Row(&attempts); err != nil {
		return err
	}
	attempts++
	if attempts >= maxAttempts {
		_, err := db.NewQuery(`
			UPDATE chit_jobs
			SET leased_at = '', attempts = {:attempts}, last_error = {:err}, dead = 1
			WHERE id = {:id}
		`).Bind(dbx.Params{"id": id, "attempts": attempts, "err": errMsg}).Execute()
		return err
	}
	backoff := retryBackoffs[min(attempts-1, len(retryBackoffs)-1)]
	_, err := db.NewQuery(`
		UPDATE chit_jobs
		SET leased_at = '', attempts = {:attempts}, last_error = {:err}, run_at = {:run_at}
		WHERE id = {:id}
	`).Bind(dbx.Params{
		"id": id, "attempts": attempts, "err": errMsg, "run_at": fmtTime(now.Add(backoff)),
	}).Execute()
	return err
}

// ReleaseAllLeases clears every active lease. Call once on server startup when
// no worker goroutines are running so leases held right before a restart or
// deploy are never stranded.
func ReleaseAllLeases(db dbx.Builder) (int64, error) {
	res, err := db.NewQuery(`UPDATE chit_jobs SET leased_at = '' WHERE leased_at != ''`).Execute()
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// ReleaseStaleLeases clears leases older than cutoff.
func ReleaseStaleLeases(db dbx.Builder, cutoff time.Time) (int64, error) {
	res, err := db.NewQuery(`
		UPDATE chit_jobs SET leased_at = ''
		WHERE leased_at != '' AND leased_at < {:cutoff}
	`).Bind(dbx.Params{"cutoff": fmtTime(cutoff)}).Execute()
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Handler runs one leased job.
type Handler func(ctx context.Context, j *Job) error

// Worker polls and runs due jobs from chit_jobs with bounded concurrency.
type Worker struct {
	app         core.App
	handlers    map[string]Handler
	concurrency int
	now         func() time.Time
	wake        chan struct{}
	logger      *slog.Logger
}

// NewWorker creates a Worker for app with the given per-kind handlers.
func NewWorker(app core.App, concurrency int, handlers map[string]Handler) *Worker {
	if concurrency < 1 {
		concurrency = 2
	}
	return &Worker{
		app:         app,
		handlers:    handlers,
		concurrency: concurrency,
		now:         time.Now,
		wake:        make(chan struct{}, 1),
		logger:      app.Logger(),
	}
}

// Notify wakes an idle worker immediately instead of waiting for the next tick.
func (w *Worker) Notify() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}

// Run releases any leftover leases from a previous process and processes jobs
// until ctx is canceled.
func (w *Worker) Run(ctx context.Context) {
	if _, err := ReleaseAllLeases(w.app.DB()); err != nil && w.logger != nil {
		w.logger.Warn("enrich: release leases on startup", "error", err)
	}
	var wg sync.WaitGroup
	for i := 0; i < w.concurrency; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.loop(ctx)
		}()
	}
	wg.Wait()
}

func (w *Worker) loop(ctx context.Context) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	for {
		for w.step(ctx) {
			if ctx.Err() != nil {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-ticker.C:
		}
	}
}

func (w *Worker) step(ctx context.Context) bool {
	j, err := ClaimNext(w.app.DB(), w.now())
	if err != nil {
		if w.logger != nil && ctx.Err() == nil {
			w.logger.Warn("enrich: claim job", "error", err)
		}
		return false
	}
	if j == nil {
		return false
	}
	h, ok := w.handlers[j.Kind]
	if !ok {
		_ = Fail(w.app.DB(), j.ID, "unknown job kind: "+j.Kind, w.now())
		return true
	}
	if err := h(ctx, j); err != nil {
		if w.logger != nil {
			w.logger.Warn("enrich: job failed", "kind", j.Kind, "target", j.TargetID, "error", err)
		}
		_ = Fail(w.app.DB(), j.ID, err.Error(), w.now())
		return true
	}
	if err := Finish(w.app.DB(), j.ID, j.RunAt); err != nil && w.logger != nil {
		w.logger.Warn("enrich: finish job", "id", j.ID, "error", err)
	}
	return true
}
