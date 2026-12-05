package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// chit_jobs is the durable queue for asynchronous enrichment work (links,
// media, indexing, labels). Like chit_changes it is a plain SQLite table so
// enqueueing can UPSERT atomically inside PocketBase transactions and share
// the single database pool without writer contention.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery(`
			CREATE TABLE chit_jobs (
				id         INTEGER PRIMARY KEY AUTOINCREMENT,
				kind       TEXT NOT NULL,
				target_id  TEXT NOT NULL,
				priority   INTEGER NOT NULL DEFAULT 10,
				run_at     TEXT NOT NULL,
				leased_at  TEXT NOT NULL DEFAULT '',
				attempts   INTEGER NOT NULL DEFAULT 0,
				last_error TEXT NOT NULL DEFAULT '',
				dead       INTEGER NOT NULL DEFAULT 0,
				UNIQUE(kind, target_id)
			);
			CREATE INDEX idx_chit_jobs_due ON chit_jobs (dead, leased_at, priority, run_at);
		`).Execute()
		return err
	}, func(app core.App) error {
		_, err := app.DB().NewQuery(`DROP TABLE IF EXISTS chit_jobs`).Execute()
		return err
	})
}
