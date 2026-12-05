package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// The keyword index for search. Both are plain tables, not collections: only
// chit's routes read and write them, and neither is ever synced.
//
// notes_fts holds one row per note: its own words (title, body, items) and
// what the server read out of its links and files. chit_search_docs gives
// each note the integer row FTS5 wants, and remembers a hash of what was
// indexed so an edit that changes no words writes nothing.
//
// Everything here is derived. Dropping both tables loses nothing: the
// server fills them again when it starts.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery(`
			CREATE TABLE chit_search_docs (
				id   INTEGER PRIMARY KEY,
				note TEXT NOT NULL UNIQUE,
				hash TEXT NOT NULL DEFAULT ''
			);
			CREATE VIRTUAL TABLE notes_fts USING fts5(
				title, body, items, link_text, ocr, caption, transcript,
				tokenize = 'porter unicode61'
			);
		`).Execute()
		return err
	}, func(app core.App) error {
		_, err := app.DB().NewQuery(`
			DROP TABLE IF EXISTS notes_fts;
			DROP TABLE IF EXISTS chit_search_docs;
		`).Execute()
		return err
	})
}
