package migrations

import (
	"github.com/pocketbase/pocketbase/core"
	m "github.com/pocketbase/pocketbase/migrations"
)

// ai_usage records every outbound OpenRouter call (extraction, embeddings,
// label decisions) so the server enforces daily and monthly USD caps and
// keeps a separate small reserve for live search queries.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery(`
			CREATE TABLE ai_usage (
				id                INTEGER PRIMARY KEY AUTOINCREMENT,
				ts                TEXT NOT NULL,
				kind              TEXT NOT NULL,
				model             TEXT NOT NULL,
				note_id           TEXT NOT NULL DEFAULT '',
				attachment_id     TEXT NOT NULL DEFAULT '',
				prompt_tokens     INTEGER NOT NULL DEFAULT 0,
				completion_tokens INTEGER NOT NULL DEFAULT 0,
				cost_usd          REAL NOT NULL DEFAULT 0
			);
			CREATE INDEX idx_ai_usage_ts ON ai_usage (ts);
			CREATE INDEX idx_ai_usage_kind_ts ON ai_usage (kind, ts);
		`).Execute()
		return err
	}, func(app core.App) error {
		_, err := app.DB().NewQuery(`DROP TABLE IF EXISTS ai_usage`).Execute()
		return err
	})
}
