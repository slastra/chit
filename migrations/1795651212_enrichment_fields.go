package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// Server-only enrichment columns on notes and attachments. None of these are
// synced to clients; internal/search reads link_text, ocr, caption and
// transcript directly from the records into notes_fts and notes_vec.
func init() {
	m.Register(func(app core.App) error {
		notes, err := app.FindCollectionByNameOrId("notes")
		if err != nil {
			return err
		}
		notes.Fields.Add(
			&core.TextField{Name: "link_text"},
			&core.TextField{Name: "enriched_hash", Max: 128},
			&core.DateField{Name: "enriched_at"},
			&core.NumberField{Name: "enriched_v", OnlyInt: true},
		)
		if err := app.Save(notes); err != nil {
			return err
		}

		att, err := app.FindCollectionByNameOrId("attachments")
		if err != nil {
			return err
		}
		att.Fields.Add(
			&core.TextField{Name: "content_hash", Max: 128},
			&core.TextField{Name: "ocr"},
			&core.TextField{Name: "caption"},
			&core.TextField{Name: "transcript"},
			&core.DateField{Name: "enriched_at"},
			&core.NumberField{Name: "enriched_v", OnlyInt: true},
		)
		return app.Save(att)
	}, func(app core.App) error {
		if notes, err := app.FindCollectionByNameOrId("notes"); err == nil {
			for _, f := range []string{"link_text", "enriched_hash", "enriched_at", "enriched_v"} {
				notes.Fields.RemoveByName(f)
			}
			if err := app.Save(notes); err != nil {
				return err
			}
		}
		if att, err := app.FindCollectionByNameOrId("attachments"); err == nil {
			for _, f := range []string{"content_hash", "ocr", "caption", "transcript", "enriched_at", "enriched_v"} {
				att.Fields.RemoveByName(f)
			}
			return app.Save(att)
		}
		return nil
	})
}
