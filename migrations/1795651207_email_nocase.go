package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
	"github.com/pocketbase/pocketbase/tools/dbutils"
)

// users.email matches without regard to case, so "Shaun@…" (as a phone
// keyboard types it) signs in and gets a reset email like "shaun@…" does.
// PocketBase looks addresses up case-insensitively only when the email's
// unique index is COLLATE NOCASE. Skipped, not failed, if two accounts
// already differ only by case.
func init() {
	m.Register(func(app core.App) error {
		return emailCollate(app, "NOCASE")
	}, func(app core.App) error {
		return emailCollate(app, "")
	})
}

func emailCollate(app core.App, collate string) error {
	c, err := app.FindCollectionByNameOrId("users")
	if err != nil {
		return err
	}
	if collate != "" {
		var dups int
		err := app.DB().NewQuery("SELECT COUNT(*) FROM (SELECT 1 FROM users WHERE email != '' GROUP BY lower(email) HAVING COUNT(*) > 1)").Row(&dups)
		if err != nil {
			return err
		}
		if dups > 0 {
			app.Logger().Warn("users.email left case-sensitive: some addresses differ only by case", "groups", dups)
			return nil
		}
	}
	for i, raw := range c.Indexes {
		idx := dbutils.ParseIndex(raw)
		if !idx.Unique || len(idx.Columns) != 1 || idx.Columns[0].Name != core.FieldNameEmail {
			continue
		}
		idx.Columns[0].Collate = collate
		c.Indexes[i] = idx.Build()
		return app.Save(c)
	}
	return nil
}
