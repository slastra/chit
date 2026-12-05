package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

// The schema goes out in its own order, safety flag first, with a cap on
// the answer: one order made gemini-2.5-flash-lite loop on a photo until
// it ran out of tokens.
func TestExtractRequestKeepsItsOrderAndCap(t *testing.T) {
	var raw []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ = io.ReadAll(r.Body)
		w.Write([]byte(`{"choices":[{"message":{"content":"{\"contains_sensitive_data\":false,\"ocr\":\"\",\"caption\":\"a tram\",\"transcript\":\"\"}"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	or := NewOpenRouter(OpenRouterConfig{APIKey: "k", BaseURL: srv.URL, Client: srv.Client()}, nil)
	if _, err := or.ExtractImage(context.Background(), []byte("jpeg"), "", ""); err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	at := func(s string) int { return strings.Index(body, s) }
	if !(at(`"contains_sensitive_data":{`) < at(`"caption":{`) && at(`"caption":{`) < at(`"transcript":{`) && at(`"transcript":{`) < at(`"ocr":{`)) {
		t.Fatalf("schema fields out of order: %s", body[at(`"properties"`):at(`"required"`)])
	}
	var req struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
	}
	json.Unmarshal(raw, &req)
	if req.MaxTokens != 2048 || req.Model != DefaultExtractModel {
		t.Fatalf("request = %+v", req)
	}
	if _, err := or.ExtractVideo(context.Background(), []byte("mp4"), "", ""); err != nil {
		t.Fatal(err)
	}
	json.Unmarshal(raw, &req)
	if req.MaxTokens != 8192 {
		t.Fatalf("a video's cap = %d, want room for a transcript", req.MaxTokens)
	}
}

// An answer cut off mid-loop is kept, without the repeats, so the job
// doesn't fail and get asked (and paid for) again and again.
func TestExtractSalvagesARunaway(t *testing.T) {
	content := `{"contains_sensitive_data": false, "ocr": "HILLS TRAMCAR TOUR\nTICKETS INSIDE\nYELLOW BUS\nLISBON TRAM TOUR` +
		strings.Repeat(`\nYELLOW BUS\nLISBON TRAM TOUR`, 400) + `\nYELLOW B`
	reply := map[string]any{"choices": []map[string]any{{"message": map[string]any{"content": content}, "finish_reason": "length"}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(reply)
	}))
	defer srv.Close()
	or := NewOpenRouter(OpenRouterConfig{APIKey: "k", BaseURL: srv.URL, Client: srv.Client()}, nil)
	ext, err := or.ExtractImage(context.Background(), []byte("jpeg"), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !ext.Truncated || ext.ContainsSensitiveData || ext.Caption != "" {
		t.Fatalf("ext = %+v", ext)
	}
	if want := "HILLS TRAMCAR TOUR\nTICKETS INSIDE\nYELLOW BUS\nLISBON TRAM TOUR\nYELLOW B"; ext.OCR != want {
		t.Fatalf("ocr = %q, want %q", ext.OCR, want)
	}

	// cut off before the safety flag: nothing is safe to keep
	reply["choices"] = []map[string]any{{"message": map[string]any{"content": `{"contains_sensi`}, "finish_reason": "length"}}
	if _, err := or.ExtractImage(context.Background(), []byte("jpeg"), "", ""); err == nil || !strings.Contains(err.Error(), "length") {
		t.Fatalf("err = %v, want a decode error naming the finish", err)
	}
}

func TestPartialString(t *testing.T) {
	for in, want := range map[string]string{
		`complete\nline", "next": 1`: "complete\nline",
		`ends in an escape\""}`:      `ends in an escape"`,
		`cut mid-escape \`:           "cut mid-escape ",
		`cut mid-unicode \u00`:       "cut mid-unicode ",
		`cut plainly`:                "cut plainly",
	} {
		if got := partialString(in); got != want {
			t.Errorf("partialString(%q) = %q, want %q", in, got, want)
		}
	}
	if got := uniqueLines("A\nB\na\n\nB\nC"); got != "A\nB\nC" {
		t.Errorf("uniqueLines = %q", got)
	}
}

// A search is embedded with the model's instruction and a note without
// one; both ask for EmbedDims from a provider that honors it.
func TestEmbedQueriesGetTheInstruction(t *testing.T) {
	var got []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		got = append(got, body)
		json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{{"index": 0, "embedding": []float32{1}}}})
	}))
	defer srv.Close()
	or := NewOpenRouter(OpenRouterConfig{APIKey: "k", BaseURL: srv.URL, Client: srv.Client()}, nil)
	or.EmbedderFor(UsageSearchEmbed, PriorityLive).Embed(context.Background(), []string{"vet bill"})
	or.EmbedderFor(UsageIndexEmbed, PriorityBackfill).Embed(context.Background(), []string{"vet bill"})
	if len(got) != 2 {
		t.Fatalf("%d requests", len(got))
	}
	query, note := got[0]["input"].([]any)[0].(string), got[1]["input"].([]any)[0].(string)
	if !strings.HasPrefix(query, "Instruct: ") || !strings.HasSuffix(query, "\nQuery: vet bill") || note != "vet bill" {
		t.Fatalf("query = %q, note = %q", query, note)
	}
	if prov := got[0]["provider"].(map[string]any); prov["sort"] != "latency" {
		t.Fatalf("a search should go to the fastest provider: %v", prov)
	}
	if prov := got[1]["provider"].(map[string]any); prov["sort"] != nil {
		t.Fatalf("a note needn't: %v", prov)
	}
	for _, b := range got {
		prov, _ := b["provider"].(map[string]any)
		if b["model"] != DefaultEmbedModel || b["dimensions"] != float64(EmbedDims) || prov["require_parameters"] != true || prov["data_collection"] != "deny" {
			t.Fatalf("request = %v", b)
		}
	}
}

func TestCollapseRuns(t *testing.T) {
	for in, want := range map[string]string{
		"dotfiles, 12:19, " + strings.Repeat("100%, ", 300) + "100%": "dotfiles, 12:19, 100%",
		strings.Repeat("8", 500):                    "8",
		"SALE " + strings.Repeat("ab", 30) + " end": "SALE ab end",
		"wait.... no no no no":                      "wait.... no no no no",
		"Total $185.00, paid 2026-12-05":            "Total $185.00, paid 2026-12-05",
		"ééééééééééééééééééééééé":                   "é",
	} {
		if got := collapseRuns(in); got != want {
			t.Errorf("collapseRuns(%.40q) = %q, want %q", in, got, want)
		}
	}
}
