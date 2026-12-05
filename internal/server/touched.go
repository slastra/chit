package server

import (
	"sort"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/search"
)

// noteTouched is the one place that hears a note's shared content changed:
// its title or body, an item, a file added or removed. It runs inside the
// transaction that made the change, once per note however many ops the
// change took, so what it does is committed with the change or not at all.
//
// It is not called for what is each person's own (pins, labels, reminders).
func noteTouched(tx core.App, noteID string) error {
	if err := search.Reindex(tx, noteID); err != nil {
		return err
	}
	// the secret scan, and later what reads the note's links and files,
	// wait for the editing to settle
	return enqueueNoteEnrich(tx, noteID, time.Now())
}

// touched collects the notes one transaction changed, so each is handled
// once at its end.
type touched map[string]struct{}

func (t touched) add(noteID string) {
	if noteID != "" {
		t[noteID] = struct{}{}
	}
}

func (t touched) done(tx core.App) error {
	ids := make([]string, 0, len(t))
	for id := range t {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if err := noteTouched(tx, id); err != nil {
			return err
		}
	}
	return nil
}
