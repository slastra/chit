package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// invites let any member bring someone new onto the server. Only a hash of
// the token is kept; the link itself goes to the inviter and by email. A
// note on the invite is shared with the new account when it is made. No
// API rules: only chit's own routes read or write them.
func init() {
	m.Register(func(app core.App) error {
		users, err := app.FindCollectionByNameOrId("users")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("invites")
		c.Fields.Add(
			&core.EmailField{Name: "email", Required: true},
			&core.TextField{Name: "token_hash", Required: true, Max: 64},
			&core.RelationField{Name: "inviter", CollectionId: users.Id, MaxSelect: 1, Required: true, CascadeDelete: true},
			&core.TextField{Name: "note", Max: 15},
			&core.TextField{Name: "role", Max: 10},
			&core.DateField{Name: "expires", Required: true},
			&core.DateField{Name: "accepted"},
			&core.RelationField{Name: "accepted_by", CollectionId: users.Id, MaxSelect: 1},
		)
		addTimestamps(c)
		c.AddIndex("idx_invites_token", true, "token_hash", "")
		c.AddIndex("idx_invites_email", false, "email", "")
		c.AddIndex("idx_invites_inviter", false, "inviter", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("invites")
		if err != nil {
			return err
		}
		return app.Delete(c)
	})
}
