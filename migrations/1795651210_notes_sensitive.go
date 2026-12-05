package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// sensitive marks a note that must not leave the server (OpenRouter media
// models, embeddings, link-text aggregation, Jev, or MCP). Values:
// "" (normal), "user", "auto", "ai", "off".
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("notes")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "sensitive", Max: 16})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("notes")
		if err != nil {
			return err
		}
		c.Fields.RemoveByName("sensitive")
		return app.Save(c)
	})
}
