package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
)

func tinyPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	img.Set(0, 0, color.RGBA{R: 120, G: 200, B: 90, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestLinkEnrichmentMakesOGMetadataSearchable(t *testing.T) {
	e := newEnv(t)
	old := previews
	previews = newPreviewer(true)
	t.Cleanup(func() { previews = old })

	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html><head>
			<meta property="og:title" content="Sourdough Focaccia Recipe">
			<meta property="og:description" content="Overnight olive oil rosemary flatbread">
			<meta property="og:site_name" content="Kitchen Journal">
		</head><body>ok</body></html>`))
	}))
	defer page.Close()

	shaun := e.device(e.user("shaun"), "desk")
	noteID := shaun.newNote("Dinner idea", "Try this tonight: "+page.URL+"/focaccia")

	rt := &enrichRuntime{app: e.app}
	if err := rt.handleLinks(context.Background(), &enrich.Job{Kind: enrich.KindLinks, TargetID: noteID}); err != nil {
		t.Fatal(err)
	}

	// Searching a word from og:description now finds the note under source "link".
	resp := shaun.search("rosemary")
	if len(resp.Results) != 1 || resp.Results[0].Note != noteID {
		t.Fatalf("search rosemary = %+v, want [%s]", resp.Results, noteID)
	}
	if len(resp.Results[0].Matches) == 0 || resp.Results[0].Matches[0].Source != protocol.SourceLink {
		t.Fatalf("expected link match source, got %+v", resp.Results[0].Matches)
	}

	// Locking the note as sensitive purges link_text while keeping its own title searchable.
	shaun.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	if got := shaun.found("rosemary"); len(got) != 0 {
		t.Fatalf("sensitive note still matched purged link_text: %v", got)
	}
	if got := shaun.found("dinner"); len(got) != 1 || got[0] != noteID {
		t.Fatalf("sensitive note should still match own title: %v", got)
	}
}

func TestMediaEnrichmentOCRLineageAndLayer3Purge(t *testing.T) {
	e := newEnv(t)
	var vlmCalls atomic.Int32
	var returnSensitive atomic.Bool

	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		vlmCalls.Add(1)
		payload := map[string]any{
			"ocr":                     "Happy Paws Clinic Total $185",
			"caption":                 "Paper veterinary receipt on wooden table",
			"transcript":              "",
			"contains_sensitive_data": returnSensitive.Load(),
		}
		if returnSensitive.Load() {
			payload["ocr"] = "Router Admin Password: X9!kLm2pQ"
			payload["caption"] = "Photo of router password sticker"
		}
		b, _ := json.Marshal(payload)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"prompt_tokens": 250, "completion_tokens": 30, "cost": 0.00004},
		})
	}))
	defer orSrv.Close()

	ledger := enrich.NewLedger(e.app.DB(), enrich.DefaultBudgetConfig())
	ai := enrich.NewOpenRouter(enrich.OpenRouterConfig{
		APIKey:  "test-key",
		BaseURL: orSrv.URL,
		Client:  orSrv.Client(),
	}, ledger)
	rt := &enrichRuntime{app: e.app, ai: ai, ledger: ledger}

	owner := e.user("shaun")
	shaun := e.device(owner, "desk")
	noteID := shaun.newNote("Vet visit", "Checkup for Barnaby")

	attID := newID()
	f, err := filesystem.NewFileFromBytes(tinyPNG(t), "receipt.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := attach(e.app, owner, shaun.id, noteID, attID, f); err != nil {
		t.Fatal(err)
	}

	// Verify upload enqueued a KindMedia job.
	var queued int
	if err := e.app.DB().NewQuery("SELECT count(*) FROM chit_jobs WHERE kind = 'media' AND target_id = {:id}").
		Bind(map[string]any{"id": attID}).Row(&queued); err != nil || queued != 1 {
		t.Fatalf("queued media jobs = %d, err=%v; want 1", queued, err)
	}

	// Run media worker: OCR and visual caption become searchable.
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
		t.Fatal(err)
	}
	if got := shaun.found("paws"); len(got) != 1 || got[0] != noteID {
		t.Fatalf("search OCR 'paws' = %v, want [%s]", got, noteID)
	}
	if got := shaun.found("wooden"); len(got) != 1 || got[0] != noteID {
		t.Fatalf("search caption 'wooden' = %v, want [%s]", got, noteID)
	}

	// Content-hash lineage: running again on the same unchanged file skips OpenRouter.
	before := vlmCalls.Load()
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
		t.Fatal(err)
	}
	if vlmCalls.Load() != before {
		t.Fatalf("expected content_hash skip, got extra VLM call")
	}

	// Layer 3 safety net: a second note with a photo flagged contains_sensitive_data
	// gets locked as sensitive="ai" and its OCR is never indexed.
	returnSensitive.Store(true)
	secNote := shaun.newNote("Router photo", "Living room box")
	secAtt := newID()
	f2, _ := filesystem.NewFileFromBytes(tinyPNG(t), "sticker.png")
	if _, _, err := attach(e.app, owner, shaun.id, secNote, secAtt, f2); err != nil {
		t.Fatal(err)
	}
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: secAtt}); err != nil {
		t.Fatal(err)
	}
	rec, err := e.app.FindRecordById(protocol.Notes, secNote)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.GetString("sensitive"); got != protocol.SensitiveAI {
		t.Fatalf("Layer 3 sensitive = %q, want %q", got, protocol.SensitiveAI)
	}
	if got := shaun.found("X9!kLm2pQ"); len(got) != 0 {
		t.Fatalf("Layer 3 leaked sensitive OCR into search: %v", got)
	}
	if got := shaun.found("router"); len(got) != 1 || got[0] != secNote {
		t.Fatalf("Layer 3 note should remain findable by own title: %v", got)
	}
}

func TestMediaEnrichmentFeedsHybridVectorSearch(t *testing.T) {
	e := newEnv(t)

	// Fake OpenRouter server answering both /chat/completions and /embeddings
	// with 1536-dim vectors aligned on dimension 0 for veterinary topics.
	vecOf := func(s string) []float32 {
		v := make([]float32, 1536)
		if bytes.Contains([]byte(s), []byte("Happy Paws")) || bytes.Contains([]byte(s), []byte("dog")) {
			v[0] = 1.0
		} else {
			v[1] = 1.0
		}
		return v
	}
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/chat/completions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []map[string]any{{
					"message": map[string]any{
						"content": `{"ocr":"Happy Paws Clinic $185","caption":"Vet invoice","transcript":"","contains_sensitive_data":false}`,
					},
				}},
				"usage": map[string]any{"prompt_tokens": 200, "completion_tokens": 25, "cost": 0.00003},
			})
		case "/embeddings":
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			data := make([]map[string]any, len(req.Input))
			for i, s := range req.Input {
				data[i] = map[string]any{"index": i, "embedding": vecOf(s)}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data":  data,
				"usage": map[string]any{"prompt_tokens": 20, "cost": 0.000001},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer orSrv.Close()

	b := NewBroker()
	ledger := enrich.NewLedger(e.app.DB(), enrich.DefaultBudgetConfig())
	ai := enrich.NewOpenRouter(enrich.OpenRouterConfig{
		APIKey:  "test-key",
		BaseURL: orSrv.URL,
		Client:  orSrv.Client(),
	}, ledger)
	b.SetEmbedders(
		ai.EmbedderFor(enrich.UsageIndexEmbed, enrich.PriorityLive),
		ai.EmbedderFor(enrich.UsageSearchEmbed, enrich.PriorityLive),
	)
	rt := &enrichRuntime{app: e.app, broker: b, ai: ai, ledger: ledger}

	owner := e.user("shaun")
	shaun := e.device(owner, "desk")
	noteID := shaun.newNote("Receipt", "Paid by card")
	attID := newID()
	f, _ := filesystem.NewFileFromBytes(tinyPNG(t), "invoice.png")
	if _, _, err := attach(e.app, owner, shaun.id, noteID, attID, f); err != nil {
		t.Fatal(err)
	}

	// 1. Media worker extracts OCR -> reindexes FTS5 -> enqueues KindIndex.
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
		t.Fatal(err)
	}
	// 2. Index worker scans & embeds enriched note into notes_vec.
	if err := rt.handleIndex(context.Background(), &enrich.Job{Kind: enrich.KindIndex, TargetID: noteID}); err != nil {
		t.Fatal(err)
	}

	// 3. Semantic query ("dog doctor") shares zero words with the note, yet
	// hybrid search finds it via the vector made from the photo's OCR text!
	resp, err := b.searchFor(context.Background(), e.app, owner.Id, "dog doctor")
	if err != nil {
		t.Fatal(err)
	}
	if resp.Mode != protocol.SearchHybrid || resp.Degraded {
		t.Fatalf("mode=%q degraded=%v, want hybrid/false", resp.Mode, resp.Degraded)
	}
	if len(resp.Results) != 1 || resp.Results[0].Note != noteID {
		t.Fatalf("hybrid semantic search = %+v, want [%s]", resp.Results, noteID)
	}

	// 4. Locking the note as sensitive drops its vector from notes_vec.
	shaun.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	var vecRows int
	if err := e.app.DB().NewQuery("SELECT count(*) FROM notes_vec WHERE note_id = {:id}").
		Bind(map[string]any{"id": noteID}).Row(&vecRows); err != nil || vecRows != 0 {
		t.Fatalf("sensitive note kept vector row: count=%d err=%v", vecRows, err)
	}
}

func TestSlice2ReviewFixesLongTextOffOverrideAndBackfillTermination(t *testing.T) {
	e := newEnv(t)
	longTranscript := string(bytes.Repeat([]byte("meeting notes about quarterly garden plans "), 160)) + " kumquat" // > 6,500 chars
	if len(longTranscript) <= 6000 {
		t.Fatalf("test transcript too short: %d", len(longTranscript))
	}

	var mode atomic.Int32 // 0 = long transcript + soft sensitive flag; 1 = Tier A secret in OCR
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		payload := map[string]any{
			"ocr":                     "Garden sketch",
			"caption":                 "Backyard bed diagram",
			"transcript":              longTranscript,
			"contains_sensitive_data": true,
		}
		if mode.Load() == 1 {
			payload["ocr"] = "sk_" + "live_51NxYzAbCdEfGhIjKlMnOpQrSt"
			payload["transcript"] = ""
		}
		b, _ := json.Marshal(payload)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": string(b)}}},
			"usage":   map[string]any{"prompt_tokens": 200, "completion_tokens": 100, "cost": 0.00004},
		})
	}))
	defer orSrv.Close()

	ledger := enrich.NewLedger(e.app.DB(), enrich.DefaultBudgetConfig())
	ai := enrich.NewOpenRouter(enrich.OpenRouterConfig{
		APIKey:  "test-key",
		BaseURL: orSrv.URL,
		Client:  orSrv.Client(),
	}, ledger)
	rt := &enrichRuntime{app: e.app, ai: ai, ledger: ledger}

	owner := e.user("shaun")
	shaun := e.device(owner, "desk")

	// 1. Plain note with no links gets enriched_v stamped so backfill finishes,
	// without bumping the note's "updated" (Edited) timestamp.
	plainID := shaun.newNote("Plain note", "No links here")
	const origUpdated = "2025-01-01 00:00:00.000Z"
	if _, err := e.app.DB().NewQuery("UPDATE notes SET updated = {:u} WHERE id = {:id}").
		Bind(map[string]any{"u": origUpdated, "id": plainID}).Execute(); err != nil {
		t.Fatal(err)
	}
	if err := rt.handleIndex(context.Background(), &enrich.Job{Kind: enrich.KindIndex, TargetID: plainID}); err != nil {
		t.Fatal(err)
	}
	plainRec, _ := e.app.FindRecordById(protocol.Notes, plainID)
	if got := plainRec.GetString("updated"); got != origUpdated {
		t.Fatalf("handleIndex bumped note updated: got %q, want %q", got, origUpdated)
	}
	if err := e.app.RunInTransaction(func(tx core.App) error { return purgeDerivedEnrichment(tx, plainID) }); err != nil {
		t.Fatal(err)
	}
	plainRec, _ = e.app.FindRecordById(protocol.Notes, plainID)
	if got := plainRec.GetString("updated"); got != origUpdated {
		t.Fatalf("purgeDerivedEnrichment bumped note updated: got %q, want %q", got, origUpdated)
	}
	// Re-stamp enriched_v so backfill termination check runs on plainID.
	if err := rt.handleIndex(context.Background(), &enrich.Job{Kind: enrich.KindIndex, TargetID: plainID}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.app.DB().NewQuery("DELETE FROM chit_jobs").Execute(); err != nil {
		t.Fatal(err)
	}
	rt.backfill()
	var requeued int
	if err := e.app.DB().NewQuery("SELECT count(*) FROM chit_jobs WHERE kind = 'index' AND target_id = {:id}").
		Bind(map[string]any{"id": plainID}).Row(&requeued); err != nil || requeued != 0 {
		t.Fatalf("plain note was re-queued by backfill: count=%d err=%v", requeued, err)
	}

	// 2. Owner overrides a VLM-flagged photo with sensitive="off": the
	// >6,500-char transcript saves cleanly and stays unlocked.
	noteID := shaun.newNote("Garden photo", "Notes from talk")
	attID := newID()
	f, _ := filesystem.NewFileFromBytes(tinyPNG(t), "garden.png")
	if _, _, err := attach(e.app, owner, shaun.id, noteID, attID, f); err != nil {
		t.Fatal(err)
	}
	// First run locks as "ai".
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
		t.Fatal(err)
	}
	rec, _ := e.app.FindRecordById(protocol.Notes, noteID)
	if rec.GetString("sensitive") != protocol.SensitiveAI {
		t.Fatalf("expected sensitive=ai, got %q", rec.GetString("sensitive"))
	}
	// Owner taps "Let AI read this" (sensitive="off").
	shaun.clock.Observe(clocksOf(rec)["sensitive"])
	shaun.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveOff, shaun.clock.Now()))
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
		t.Fatal(err)
	}
	rec, _ = e.app.FindRecordById(protocol.Notes, noteID)
	if rec.GetString("sensitive") != protocol.SensitiveOff {
		t.Fatalf("override did not stick: sensitive=%q, want off", rec.GetString("sensitive"))
	}
	if got := shaun.found("kumquat"); len(got) != 1 || got[0] != noteID {
		t.Fatalf("long (>6500 char) transcript not saved/searchable: got %v", got)
	}

	// 3. Even under sensitive="off", an actual Tier A secret in OCR still locks.
	mode.Store(1)
	att2 := newID()
	f2, _ := filesystem.NewFileFromBytes(tinyPNG(t), "secret.png")
	if _, _, err := attach(e.app, owner, shaun.id, noteID, att2, f2); err != nil {
		t.Fatal(err)
	}
	if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: att2}); err != nil {
		t.Fatal(err)
	}
	rec, _ = e.app.FindRecordById(protocol.Notes, noteID)
	if rec.GetString("sensitive") != protocol.SensitiveAI {
		t.Fatalf("Tier A secret under off should re-lock as ai, got %q", rec.GetString("sensitive"))
	}
}

// A "video" with no picture (an .m4a, which is stored as video/mp4) is read
// as audio, and an empty file is stamped as read without asking anyone:
// production had both fail, the first refused for having 0 frames.
func TestMediaWithoutAPictureOrAnyBytes(t *testing.T) {
	if !hasFFmpeg() {
		t.Skip("needs ffmpeg")
	}
	e := newEnv(t)
	var bodies []string
	orSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(b))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"contains_sensitive_data":false,"ocr":"","caption":"a tone","transcript":"remember the milk"}`}}},
		})
	}))
	defer orSrv.Close()
	ledger := enrich.NewLedger(e.app.DB(), enrich.DefaultBudgetConfig())
	ai := enrich.NewOpenRouter(enrich.OpenRouterConfig{APIKey: "k", BaseURL: orSrv.URL, Client: orSrv.Client()}, ledger)
	rt := &enrichRuntime{app: e.app, ai: ai, ledger: ledger}
	owner := e.user("shaun")
	shaun := e.device(owner, "desk")
	noteID := shaun.newNote("Voice memo", "")

	m4a := filepath.Join(t.TempDir(), "memo.m4a")
	if out, err := exec.Command(ffmpegPath(), "-v", "error", "-f", "lavfi", "-i", "sine=duration=1", "-c:a", "aac", m4a).CombinedOutput(); err != nil {
		t.Fatalf("ffmpeg: %v %s", err, out)
	}
	audio, _ := os.ReadFile(m4a)
	for name, data := range map[string][]byte{"memo.mp4": audio, "empty.mp4": {0}} {
		attID := newID()
		f, err := filesystem.NewFileFromBytes(data, name)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := attach(e.app, owner, shaun.id, noteID, attID, f); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		// whatever type the upload got, the job must cope with a video's
		e.app.DB().NewQuery("UPDATE attachments SET type = 'video/mp4' WHERE id = {:id}").Bind(map[string]any{"id": attID}).Execute()
		if name == "empty.mp4" {
			// PocketBase won't take an empty file; empty the stored one
			rec, err := e.app.FindRecordById(protocol.Attachments, attID)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Truncate(filepath.Join(e.app.DataDir(), "storage", rec.BaseFilesPath(), rec.GetString("file")), 0); err != nil {
				t.Fatal(err)
			}
		}
		before := len(bodies)
		if err := rt.handleMedia(context.Background(), &enrich.Job{Kind: enrich.KindMedia, TargetID: attID}); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var v int
		e.app.DB().NewQuery("SELECT enriched_v FROM attachments WHERE id = {:id}").Bind(map[string]any{"id": attID}).Row(&v)
		if v < enrichVersion {
			t.Fatalf("%s: not stamped as read (enriched_v %d)", name, v)
		}
		switch name {
		case "memo.mp4":
			if len(bodies) != before+1 || !strings.Contains(bodies[before], `"input_audio"`) || strings.Contains(bodies[before], `"video_url"`) {
				t.Fatalf("the memo should go as audio: %.300s", strings.Join(bodies[before:], ""))
			}
		case "empty.mp4":
			if len(bodies) != before {
				t.Fatal("an empty file was sent to the model")
			}
		}
	}
	if got := shaun.found("milk"); len(got) != 1 {
		t.Fatalf("the memo's transcript isn't searchable: %v", got)
	}
}
