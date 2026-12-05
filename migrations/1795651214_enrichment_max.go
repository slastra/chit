package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// PocketBase TextFields default to Max=5000 when unset, which is too small
// for multi-minute audio transcripts or dense OCR. Match notes.body (200,000).
func init() {
	const maxLen = 200_000
	setMax := func(app core.App, collection string, fields []string, limit int) error {
		c, err := app.FindCollectionByNameOrId(collection)
		if err != nil {
			return err
		}
		for _, name := range fields {
			if tf, ok := c.Fields.GetByName(name).(*core.TextField); ok {
				tf.Max = limit
			}
		}
		return app.Save(c)
	}
	m.Register(func(app core.App) error {
		if err := setMax(app, "notes", []string{"link_text"}, maxLen); err != nil {
			return err
		}
		return setMax(app, "attachments", []string{"ocr", "caption", "transcript"}, maxLen)
	}, func(app core.App) error {
		if err := setMax(app, "notes", []string{"link_text"}, 0); err != nil {
			return err
		}
		return setMax(app, "attachments", []string{"ocr", "caption", "transcript"}, 0)
	})
}
