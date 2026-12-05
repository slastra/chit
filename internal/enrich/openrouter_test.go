package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestBudgetLedgerTiersAndSearchReserve(t *testing.T) {
	app := newTestApp(t)
	now := time.Date(2026, 12, 5, 14, 0, 0, 0, time.UTC)
	l := NewLedger(app.DB(), BudgetConfig{
		DailyUSD:         0.50,
		MonthlyUSD:       5.00,
		SearchReserveUSD: 0.05,
	})
	l.now = func() time.Time { return now }

	// Initially everything is allowed.
	if err := l.Allow(UsageImage, PriorityBackfill); err != nil {
		t.Fatalf("backfill should be allowed at $0: %v", err)
	}

	// Spend $0.41 (82% of daily cap): backfill pauses, live edits still allowed.
	if err := l.Record(UsageRecord{Kind: UsageVideo, Model: DefaultExtractModel, CostUSD: 0.41}); err != nil {
		t.Fatal(err)
	}
	if err := l.Allow(UsageImage, PriorityBackfill); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("backfill at 82%% = %v, want ErrBudgetExceeded", err)
	}
	if err := l.Allow(UsageImage, PriorityLive); err != nil {
		t.Fatalf("live edit at 82%% should pass: %v", err)
	}

	// Spend another $0.10 ($0.51 >= $0.50 daily cap): live edits pause, but
	// live search queries still pass under SearchReserveUSD.
	if err := l.Record(UsageRecord{Kind: UsageImage, Model: DefaultExtractModel, CostUSD: 0.10}); err != nil {
		t.Fatal(err)
	}
	if err := l.Allow(UsageImage, PriorityLive); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("live edit at 102%% = %v, want ErrBudgetExceeded", err)
	}
	if err := l.Allow(UsageSearchEmbed, PriorityLive); err != nil {
		t.Fatalf("search query should pass under SearchReserveUSD: %v", err)
	}

	// Exhaust the search reserve too -> now search queries block.
	if err := l.Record(UsageRecord{Kind: UsageSearchEmbed, Model: DefaultEmbedModel, CostUSD: 0.05}); err != nil {
		t.Fatal(err)
	}
	if err := l.Allow(UsageSearchEmbed, PriorityLive); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("search query after reserve exhausted = %v, want ErrBudgetExceeded", err)
	}

	// Next UTC day resets daily spend (monthly is still $0.56 < $5.00).
	now = now.Add(24 * time.Hour)
	if err := l.Allow(UsageImage, PriorityBackfill); err != nil {
		t.Fatalf("next day backfill should pass: %v", err)
	}
}

func TestOpenRouterEmbedAndExtractWithZDR(t *testing.T) {
	app := newTestApp(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("auth header = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		prov, _ := body["provider"].(map[string]any)
		if prov["data_collection"] != "deny" {
			t.Errorf("provider.data_collection = %v, want deny", prov["data_collection"])
		}

		switch r.URL.Path {
		case "/embeddings":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]any{
					{"index": 1, "embedding": []float32{0.3, 0.4}},
					{"index": 0, "embedding": []float32{0.1, 0.2}},
				},
				"usage": map[string]any{"prompt_tokens": 120, "cost": 0.0000024},
			})
		case "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]any{
							"content": `{"ocr":"Happy Paws Clinic $185","caption":"Veterinary receipt","transcript":"","contains_sensitive_data":false}`,
						},
					},
				},
				"usage": map[string]any{"prompt_tokens": 300, "completion_tokens": 40, "cost": 0.00005},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ledger := NewLedger(app.DB(), BudgetConfig{DailyUSD: 0.50, MonthlyUSD: 5.00, SearchReserveUSD: 0.05})
	or := NewOpenRouter(OpenRouterConfig{
		APIKey:  "test-key",
		BaseURL: srv.URL,
		Client:  srv.Client(),
	}, ledger)

	ctx := WithUsageContext(context.Background(), UsageSearchEmbed, PriorityLive, "n1", "")
	vecs, err := or.Embed(ctx, []string{"first", "second"})
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 2 || vecs[0][0] != 0.1 || vecs[1][0] != 0.3 {
		t.Fatalf("vecs = %v (should be index-sorted)", vecs)
	}

	ext, err := or.ExtractImage(context.Background(), []byte("fake-jpeg"), "n1", "a1")
	if err != nil {
		t.Fatal(err)
	}
	if ext.OCR != "Happy Paws Clinic $185" || ext.Caption != "Veterinary receipt" || ext.ContainsSensitiveData {
		t.Fatalf("ext = %+v", ext)
	}

	daily, _, searchToday, err := ledger.Totals(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if daily < 0.00005 || searchToday <= 0 {
		t.Fatalf("ledger totals = (daily=%f, search=%f)", daily, searchToday)
	}

	// Verify budget cap blocks before making any HTTP call.
	_ = ledger.Record(UsageRecord{Kind: UsageImage, Model: DefaultExtractModel, CostUSD: 1.00})
	before := hits.Load()
	if _, err := or.ExtractImage(context.Background(), []byte("fake-jpeg"), "n1", "a2"); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}
	if hits.Load() != before {
		t.Fatalf("budget guard allowed an HTTP call when over cap")
	}
}
