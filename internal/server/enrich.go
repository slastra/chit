package server

import (
	"context"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
)

const (
	// enrichPullForwardDelay is how soon a dirty note runs after its last
	// observer closes the editor.
	enrichPullForwardDelay = 15 * time.Second
	// enrichInactivityDelay is the fallback debounce for notes left open (e.g.
	// in a desktop side pane).
	enrichInactivityDelay = 2 * time.Minute
)

// enqueueNoteEnrich debounces an enrichment/scan job for noteID inside tx.
// Deleted or sensitive notes drop any pending jobs instead of queuing work.
func enqueueNoteEnrich(tx core.App, noteID string, now time.Time) error {
	note, err := tx.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") || !enrich.MayLeave(note) {
		_, derr := tx.DB().NewQuery("DELETE FROM chit_jobs WHERE target_id = {:id} AND leased_at = ''").
			Bind(dbx.Params{"id": noteID}).Execute()
		return derr
	}
	return enrich.Enqueue(tx.DB(), enrich.KindIndex, noteID, enrich.PriorityLive, now.Add(enrichInactivityDelay))
}

// startEnrichWorker wires the chit_jobs worker loop and presence close trigger.
// In Slice 1 (no OpenRouter key yet) the KindIndex handler runs the local
// Layer 1 secret scanner and quarantines matching notes as sensitive="auto".
func startEnrichWorker(app core.App, b *Broker) *enrich.Worker {
	ctx, cancel := context.WithCancel(context.Background())
	app.OnTerminate().BindFunc(func(e *core.TerminateEvent) error {
		cancel()
		return e.Next()
	})

	w := enrich.NewWorker(app, 2, map[string]enrich.Handler{
		enrich.KindIndex: func(_ context.Context, j *enrich.Job) error {
			return scanAndGuardNote(app, b, j.TargetID)
		},
	})
	b.presence.onAllGone = func(noteID string) {
		if err := enrich.PullForward(app.DB(), noteID, time.Now().Add(enrichPullForwardDelay)); err != nil {
			app.Logger().Warn("enrich: pull forward", "note", noteID, "error", err)
			return
		}
		w.Notify()
	}
	go w.Run(ctx)
	return w
}

// scanAndGuardNote runs Layer 1 local secret detection on a note and its live
// checklist items. If a secret is detected, the note is locked as sensitive =
// "auto" before any outbound enrichment (Slice 2) can touch it.
func scanAndGuardNote(app core.App, b *Broker, noteID string) error {
	note, err := app.FindRecordById(protocol.Notes, noteID)
	if err != nil {
		return nil // note vanished before job ran
	}
	if note.GetBool("deleted") || !enrich.MayLeave(note) {
		return nil
	}
	var itemRecs []*core.Record
	if err := app.RecordQuery(protocol.Items).
		AndWhere(dbx.HashExp{"note": noteID, "deleted": false}).
		OrderBy("order ASC").
		All(&itemRecs); err != nil {
		return err
	}
	items := make([]string, len(itemRecs))
	for i, it := range itemRecs {
		items[i] = it.GetString("text")
	}
	res := enrich.ScanNote(note.GetString("title"), note.GetString("body"), items, note.GetString("sensitive"))
	if !res.Sensitive {
		return nil
	}
	_, err = markSensitive(app, b, noteID, protocol.SensitiveAuto)
	return err
}
