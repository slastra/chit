package server

import (
	"encoding/json"
	"fmt"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

// purgeDerivedEnrichment clears server-side derived link and media text on a
// note and its attachments so a newly locked sensitive note retains only its
// own words in the local keyword index. Raw SQL leaves PocketBase's autodate
// "updated" column untouched.
func purgeDerivedEnrichment(tx core.App, noteID string) error {
	if _, err := tx.DB().NewQuery(`
		UPDATE notes
		SET link_text = '', enriched_hash = '', enriched_at = '', enriched_v = 0
		WHERE id = {:id}
		  AND (link_text != '' OR enriched_hash != '' OR enriched_v != 0)
	`).Bind(dbx.Params{"id": noteID}).Execute(); err != nil {
		return err
	}
	if _, err := tx.DB().NewQuery(`
		UPDATE attachments
		SET ocr = '', caption = '', transcript = '', enriched_at = '', enriched_v = 0
		WHERE note = {:n}
		  AND (ocr != '' OR caption != '' OR transcript != '' OR enriched_v != 0)
	`).Bind(dbx.Params{"n": noteID}).Execute(); err != nil {
		return err
	}
	_, err := tx.DB().NewQuery("DELETE FROM chit_jobs WHERE target_id = {:id} AND leased_at = ''").
		Bind(dbx.Params{"id": noteID}).Execute()
	return err
}

// markSensitive flags a note as sensitive from the server ("auto" or "ai"),
// purges any derived enrichment text, stamps the field with serverClock,
// appends a silent KindSet change (no author, no device) and refreshes the
// search index. It never overwrites an existing human "user" lock.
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
			if err := purgeDerivedEnrichment(tx, noteID); err != nil {
				return err
			}
			return search.Reindex(tx, noteID)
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
		if err := purgeDerivedEnrichment(tx, noteID); err != nil {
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
