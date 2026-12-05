package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// label_suggestions holds each label the server suggested for a note, to
// one person, and what they did with it. It is both the queue the app
// shows from and the record the suggestion bands are tuned from, so rows
// are kept after they are answered. One row per person per note: a note
// someone has been asked about is never asked about again.
//
// It is a collection, with no API rules, so only chit's routes and the
// admin UI reach it.
//
// suggest_off on users is each person's switch: on, the server asks no
// model about their notes' labels.
func init() {
	m.Register(func(app core.App) error {
		users, err := app.FindCollectionByNameOrId("users")
		if err != nil {
			return err
		}
		notes, err := app.FindCollectionByNameOrId("notes")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("label_suggestions")
		c.Fields.Add(
			&core.RelationField{Name: "user", CollectionId: users.Id, MaxSelect: 1, Required: true, CascadeDelete: true},
			&core.RelationField{Name: "note", CollectionId: notes.Id, MaxSelect: 1, Required: true, CascadeDelete: true},
			// the label offered: an existing one's id, or a new one's name
			&core.TextField{Name: "label", Max: 15},
			&core.TextField{Name: "name", Max: 100},
			&core.NumberField{Name: "probability"},
			// other existing labels worth offering: [{"label", "probability"}]
			&core.JSONField{Name: "others"},
			// pending, accepted or dismissed
			&core.TextField{Name: "status", Max: 20},
			// the label the person filed the note under, when they accepted
			&core.TextField{Name: "chosen", Max: 15},
			&core.TextField{Name: "model", Max: 100},
		)
		addTimestamps(c)
		c.AddIndex("idx_label_suggestions_user_note", true, "user, note", "")
		c.AddIndex("idx_label_suggestions_status", false, "user, status", "")
		if err := app.Save(c); err != nil {
			return err
		}
		users.Fields.Add(&core.BoolField{Name: "suggest_off"})
		return app.Save(users)
	}, func(app core.App) error {
		if users, err := app.FindCollectionByNameOrId("users"); err == nil {
			users.Fields.RemoveByName("suggest_off")
			if err := app.Save(users); err != nil {
				return err
			}
		}
		c, err := app.FindCollectionByNameOrId("label_suggestions")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
