package server

import (
	"encoding/json"
	"fmt"

	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

// markSensitive flags a note as sensitive from the server ("auto" or "ai"),
// stamping the field with serverClock and appending a silent KindSet change
// (no author, no device) so every replica receives the lock without triggering
// an edit toast. It never overwrites an existing human "user" lock.
func markSensitive(app core.App, b *Broker, noteID, mode string) (bool, error) {
	if mode != protocol.SensitiveAuto && mode != protocol.SensitiveAI {
		return false, fmt.Errorf("invalid server sensitive mode %q", mode)
	}
	var changed bool
	err := app.RunInTransaction(func(tx core.App) error {
		rec, err := tx.FindRecordById(protocol.Notes, noteID)
		if err != nil {
			return err
		}
		cur := rec.GetString("sensitive")
		if cur == protocol.SensitiveUser || cur == mode {
			return nil
		}
		clocks := clocksOf(rec)
		serverClock.Observe(clocks["sensitive"])
		stamp := serverClock.Now()
		clocks["sensitive"] = stamp
		rec.Set("sensitive", mode)
		rec.Set("clocks", clocks)
		if err := tx.Save(rec); err != nil {
			return err
		}
		v, _ := json.Marshal(mode)
		if _, err := appendChange(tx, entry{
			scope: "note", note: noteID, kind: protocol.KindSet,
			collection: protocol.Notes, record: noteID, field: "sensitive",
			value: v, hlc: stamp,
		}); err != nil {
			return err
		}
		if err := search.Reindex(tx, noteID); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if changed && b != nil {
		b.Notify()
	}
	return changed, nil
}
