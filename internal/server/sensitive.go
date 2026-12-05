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
// own words in the local keyword index.
func purgeDerivedEnrichment(tx core.App, noteID string) error {
	note, err := tx.FindRecordById(protocol.Notes, noteID)
	if err != nil {
		return nil
	}
	if note.GetString("link_text") != "" || note.GetString("enriched_hash") != "" || note.GetInt("enriched_v") != 0 {
		note.Set("link_text", "")
		note.Set("enriched_hash", "")
		note.Set("enriched_at", "")
		note.Set("enriched_v", 0)
		if err := tx.Save(note); err != nil {
			return err
		}
	}
	atts, err := tx.FindRecordsByFilter(protocol.Attachments, "note = {:n}", "", 0, 0, dbx.Params{"n": noteID})
	if err != nil {
		return err
	}
	for _, a := range atts {
		if a.GetString("ocr") == "" && a.GetString("caption") == "" && a.GetString("transcript") == "" && a.GetInt("enriched_v") == 0 {
			continue
		}
		a.Set("ocr", "")
		a.Set("caption", "")
		a.Set("transcript", "")
		a.Set("enriched_at", "")
		a.Set("enriched_v", 0)
		if err := tx.Save(a); err != nil {
			return err
		}
	}
	_, err = tx.DB().NewQuery("DELETE FROM chit_jobs WHERE target_id = {:id} AND leased_at = ''").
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
