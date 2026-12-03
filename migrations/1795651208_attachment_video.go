package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// What the server learns from a video when it lands: its picture's size
// (as it plays, rotation applied), its length in seconds, and a poster frame
// to show before it plays. The poster is protected like the file, with the
// same thumbnails as a picture.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("attachments")
		if err != nil {
			return err
		}
		c.Fields.Add(
			&core.FileField{
				Name: "poster", MaxSelect: 1, MaxSize: 10 << 20, Protected: true,
				MimeTypes: []string{"image/jpeg"},
				Thumbs:    []string{"320x320", "1080x0"},
			},
			&core.NumberField{Name: "width", OnlyInt: true},
			&core.NumberField{Name: "height", OnlyInt: true},
			&core.NumberField{Name: "duration"},
		)
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("attachments")
		if err != nil {
			return err
		}
		for _, f := range []string{"poster", "width", "height", "duration"} {
			c.Fields.RemoveByName(f)
		}
		return app.Save(c)
	})
}
