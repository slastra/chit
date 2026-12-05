package enrich

import (
	"database/sql"
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/pocketbase/dbx"
)

// Usage kinds recorded in ai_usage.
const (
	UsageSearchEmbed = "search_embed"
	UsageIndexEmbed  = "index_embed"
	UsageImage       = "extract_image"
	UsageVideo       = "extract_video"
	UsageAudio       = "extract_audio"
)

// ErrBudget is returned when an outbound OpenRouter call would exceed the
// configured daily or monthly USD spend cap.
var ErrBudget = errors.New("ai budget cap reached")

// ErrBudgetExceeded is an alias for ErrBudget.
var ErrBudgetExceeded = ErrBudget

// BudgetConfig holds daily and monthly spend limits plus a dedicated small
// reserve for live search query embeddings so a bulk upload or backfill never
// degrades interactive search.
type BudgetConfig struct {
	DailyUSD         float64
	MonthlyUSD       float64
	SearchReserveUSD float64
}

// DefaultBudgetConfig reads budget caps from the environment with safe
// household defaults ($0.50/day, $5.00/month, $0.05/day live-search reserve).
func DefaultBudgetConfig() BudgetConfig {
	return BudgetConfig{
		DailyUSD:         envFloat("CHIT_AI_DAILY_USD", 0.50),
		MonthlyUSD:       envFloat("CHIT_AI_MONTHLY_USD", 5.00),
		SearchReserveUSD: envFloat("CHIT_AI_SEARCH_RESERVE_USD", 0.05),
	}
}

func envFloat(key string, fallback float64) float64 {
	raw := os.Getenv(key)
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || v < 0 {
		return fallback
	}
	return v
}

// UsageRecord is one entry appended to ai_usage.
type UsageRecord struct {
	Kind             string
	Model            string
	NoteID           string
	AttachmentID     string
	PromptTokens     int
	CompletionTokens int
	CostUSD          float64
}

// Ledger tracks OpenRouter spend in ai_usage and enforces BudgetConfig.
type Ledger struct {
	db  dbx.Builder
	cfg BudgetConfig
	now func() time.Time
}

func NewLedger(db dbx.Builder, cfg BudgetConfig) *Ledger {
	return &Ledger{db: db, cfg: cfg, now: time.Now}
}

// Allow checks whether an outbound call of kind and priority may proceed under
// the current daily/monthly spend caps.
//   - Live search embeddings (UsageSearchEmbed) draw from SearchReserveUSD
//     even if background enrichment hit the daily cap.
//   - Low-priority backfills (priority >= PriorityBackfill) pause at 80% of
//     either the daily or monthly cap.
//   - Live enrichment pauses at 100% of either cap.
func (l *Ledger) Allow(kind string, priority int) error {
	if l == nil || l.db == nil {
		return nil
	}
	daily, monthly, searchToday, err := l.Totals(l.now())
	if err != nil {
		return err
	}
	if kind == UsageSearchEmbed {
		if l.cfg.SearchReserveUSD > 0 && searchToday < l.cfg.SearchReserveUSD {
			return nil
		}
		if (l.cfg.DailyUSD > 0 && daily >= l.cfg.DailyUSD) || (l.cfg.MonthlyUSD > 0 && monthly >= l.cfg.MonthlyUSD) {
			return ErrBudgetExceeded
		}
		return nil
	}
	if priority >= PriorityBackfill {
		if (l.cfg.DailyUSD > 0 && daily >= 0.80*l.cfg.DailyUSD) || (l.cfg.MonthlyUSD > 0 && monthly >= 0.80*l.cfg.MonthlyUSD) {
			return ErrBudgetExceeded
		}
		return nil
	}
	if (l.cfg.DailyUSD > 0 && daily >= l.cfg.DailyUSD) || (l.cfg.MonthlyUSD > 0 && monthly >= l.cfg.MonthlyUSD) {
		return ErrBudgetExceeded
	}
	return nil
}

// Record inserts one usage entry into ai_usage.
func (l *Ledger) Record(rec UsageRecord) error {
	if l == nil || l.db == nil {
		return nil
	}
	_, err := l.db.NewQuery(`
		INSERT INTO ai_usage (ts, kind, model, note_id, attachment_id, prompt_tokens, completion_tokens, cost_usd)
		VALUES ({:ts}, {:kind}, {:model}, {:note}, {:att}, {:in}, {:out}, {:cost})
	`).Bind(dbx.Params{
		"ts":    fmtTime(l.now()),
		"kind":  rec.Kind,
		"model": rec.Model,
		"note":  rec.NoteID,
		"att":   rec.AttachmentID,
		"in":    rec.PromptTokens,
		"out":   rec.CompletionTokens,
		"cost":  rec.CostUSD,
	}).Execute()
	return err
}

// Totals returns UTC day spend, UTC month spend, and UTC day live-search spend.
func (l *Ledger) Totals(now time.Time) (daily, monthly, searchToday float64, err error) {
	u := now.UTC()
	dayStart := time.Date(u.Year(), u.Month(), u.Day(), 0, 0, 0, 0, time.UTC)
	monthStart := time.Date(u.Year(), u.Month(), 1, 0, 0, 0, 0, time.UTC)

	sum := func(q string, p dbx.Params) (float64, error) {
		var v sql.NullFloat64
		if err := l.db.NewQuery(q).Bind(p).Row(&v); err != nil {
			return 0, err
		}
		return v.Float64, nil
	}
	if daily, err = sum("SELECT COALESCE(SUM(cost_usd), 0) FROM ai_usage WHERE ts >= {:s}", dbx.Params{"s": fmtTime(dayStart)}); err != nil {
		return
	}
	if monthly, err = sum("SELECT COALESCE(SUM(cost_usd), 0) FROM ai_usage WHERE ts >= {:s}", dbx.Params{"s": fmtTime(monthStart)}); err != nil {
		return
	}
	searchToday, err = sum(
		"SELECT COALESCE(SUM(cost_usd), 0) FROM ai_usage WHERE kind = {:k} AND ts >= {:s}",
		dbx.Params{"k": UsageSearchEmbed, "s": fmtTime(dayStart)},
	)
	return
}

// fallbackCost estimates USD cost when an OpenRouter response omits usage.cost.
func fallbackCost(model string, promptTokens, completionTokens int) float64 {
	type rate struct{ inPerM, outPerM float64 }
	rates := map[string]rate{
		"openai/text-embedding-3-small": {0.02, 0},
		"qwen/qwen3-embedding-8b":       {0.01, 0},
		"google/gemini-2.5-flash-lite":  {0.10, 0.40},
		"google/gemini-3.1-flash-lite":  {0.25, 1.50},
		"google/gemini-3.5-flash-lite":  {0.30, 2.50},
		"google/gemini-3.5-flash":       {0.30, 2.50},
		"google/gemini-embedding-2":     {0.20, 0},
	}
	r, ok := rates[model]
	if !ok {
		r = rate{0.25, 1.50} // conservative default
	}
	return (float64(promptTokens)*r.inPerM + float64(completionTokens)*r.outPerM) / 1_000_000
}
