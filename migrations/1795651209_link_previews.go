package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// link_previews caches what the server read from a linked page: its title,
// description, site and image (Open Graph and the like). Only the server
// reads and writes rows, so there are no API rules. The image is public web
// content and isn't protected: anyone with its path can fetch it, which
// spares clients a file token.
func init() {
	m.Register(func(app core.App) error {
		c := core.NewBaseCollection("link_previews")
		c.Fields.Add(
			&core.TextField{Name: "url", Max: 2048, Required: true},
			&core.SelectField{Name: "status", MaxSelect: 1, Values: []string{"ok", "failed"}, Required: true},
			&core.SelectField{Name: "kind", MaxSelect: 1, Values: []string{"page", "video"}},
			&core.TextField{Name: "title", Max: 500},
			&core.TextField{Name: "description", Max: 1000},
			&core.TextField{Name: "site", Max: 200},
			&core.FileField{
				Name: "image", MaxSelect: 1, MaxSize: 5 << 20,
				MimeTypes: []string{"image/jpeg", "image/png", "image/webp", "image/gif"},
				Thumbs:    []string{"160x160", "640x0"},
			},
			&core.NumberField{Name: "image_width", OnlyInt: true},
			&core.NumberField{Name: "image_height", OnlyInt: true},
			// when to read the page again: a week for a preview, less for a
			// page that gave none
			&core.DateField{Name: "expires"},
		)
		c.AddIndex("idx_link_previews_url", true, "url", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("link_previews")
		if err != nil {
			return err
		}
		return app.Delete(c)
	})
}
