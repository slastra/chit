package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"

	// sqlite-vec, for the vec0 table below: loaded into every connection
	// opened after this import, PocketBase's included
	_ "modernc.org/sqlite/vec"
)

// notes_vec is the other half of search: one vector per note, for finding
// notes by meaning. vec_hash on chit_search_docs remembers what text a
// note's vector was made from, so only a note whose words changed is sent
// to be embedded again.
//
// Like the keyword index, this is derived and never synced. A note that may
// not leave the server (a sensitive one) has no vector.
//
// 1,536 is the width of the embedding model's vectors (search.Dims). A
// model of another width needs a new table.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery(`
			CREATE VIRTUAL TABLE notes_vec USING vec0(
				note_id TEXT PRIMARY KEY,
				embedding FLOAT[1536] distance_metric=cosine
			);
			ALTER TABLE chit_search_docs ADD COLUMN vec_hash TEXT NOT NULL DEFAULT '';
		`).Execute()
		return err
	}, func(app core.App) error {
		_, err := app.DB().NewQuery(`
			DROP TABLE IF EXISTS notes_vec;
			ALTER TABLE chit_search_docs DROP COLUMN vec_hash;
		`).Execute()
		return err
	})
}
