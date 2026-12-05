package enrich

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

const (
	DefaultOpenRouterURL = "https://openrouter.ai/api/v1"
	// DefaultExtractModel reads pictures, video and audio. Not
	// gemini-2.5-flash-lite: on some pictures with signs in them it
	// repeats the text it reads until it runs out of tokens (two minutes
	// and 65,000 tokens, every time, on the same photo). 3.1 doesn't.
	DefaultExtractModel = "google/gemini-3.1-flash-lite"
	// DefaultEmbedModel turns notes and searches into vectors. Chosen on
	// 2026-12-05 over openai/text-embedding-3-small: half the price, and on
	// our trial (21 household searches with a right answer) it put the
	// right note first 20 times to OpenAI's 17, given queryInstruction.
	DefaultEmbedModel = "qwen/qwen3-embedding-8b"
)

// OpenRouterConfig configures the OpenRouter HTTP client.
type OpenRouterConfig struct {
	APIKey       string
	BaseURL      string
	ExtractModel string
	EmbedModel   string
	HTTPReferer  string
	AppTitle     string
	Client       *http.Client
}

// ConfigFromEnv builds an OpenRouterConfig from environment variables. An empty
// APIKey disables all outbound AI calls cleanly.
func ConfigFromEnv() OpenRouterConfig {
	key := strings.TrimSpace(os.Getenv("CHIT_OPENROUTER_KEY"))
	if key == "" {
		key = strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY"))
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("CHIT_OPENROUTER_URL")), "/")
	if base == "" {
		base = DefaultOpenRouterURL
	}
	extract := strings.TrimSpace(os.Getenv("CHIT_EXTRACT_MODEL"))
	if extract == "" {
		extract = DefaultExtractModel
	}
	embed := strings.TrimSpace(os.Getenv("CHIT_EMBED_MODEL"))
	if embed == "" {
		embed = DefaultEmbedModel
	}
	return OpenRouterConfig{
		APIKey:       key,
		BaseURL:      base,
		ExtractModel: extract,
		EmbedModel:   embed,
		AppTitle:     "chit",
	}
}

type usageMetaKey struct{}

type usageMeta struct {
	kind         string
	priority     int
	noteID       string
	attachmentID string
}

// WithUsageContext tags a context with budget-ledger metadata (e.g.
// UsageSearchEmbed for live search queries, or note/attachment IDs for
// background indexing).
func WithUsageContext(ctx context.Context, kind string, priority int, noteID, attachmentID string) context.Context {
	return context.WithValue(ctx, usageMetaKey{}, usageMeta{
		kind: kind, priority: priority, noteID: noteID, attachmentID: attachmentID,
	})
}

func usageMetaOf(ctx context.Context, defaultKind string) usageMeta {
	if m, ok := ctx.Value(usageMetaKey{}).(usageMeta); ok && m.kind != "" {
		return m
	}
	return usageMeta{kind: defaultKind, priority: PriorityLive}
}

// OpenRouter calls OpenRouter's /embeddings and /chat/completions endpoints
// with zero-data-retention provider routing ("data_collection": "deny") and
// records all token spend in Ledger.
type OpenRouter struct {
	cfg    OpenRouterConfig
	ledger *Ledger
	http   *http.Client
}

func NewOpenRouter(cfg OpenRouterConfig, ledger *Ledger) *OpenRouter {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultOpenRouterURL
	}
	if cfg.ExtractModel == "" {
		cfg.ExtractModel = DefaultExtractModel
	}
	if cfg.EmbedModel == "" {
		cfg.EmbedModel = DefaultEmbedModel
	}
	hc := cfg.Client
	if hc == nil {
		// a backstop only: each call sets its own deadline (extractWait)
		hc = &http.Client{Timeout: 5 * time.Minute}
	}
	return &OpenRouter{cfg: cfg, ledger: ledger, http: hc}
}

// Model is the model that reads pictures, video and audio.
func (o *OpenRouter) Model() string { return o.cfg.ExtractModel }

// Enabled reports whether an OpenRouter API key is configured.
func (o *OpenRouter) Enabled() bool {
	return o != nil && o.cfg.APIKey != ""
}

// EmbedderFor returns an Embedder that tags every call with usage kind and
// priority (e.g. UsageSearchEmbed for live search queries vs UsageIndexEmbed
// for background note vectors) so the budget ledger enforces separate limits.
func (o *OpenRouter) EmbedderFor(kind string, priority int) Embedder {
	return &scopedEmbedder{or: o, kind: kind, priority: priority}
}

type scopedEmbedder struct {
	or       *OpenRouter
	kind     string
	priority int
}

func (s *scopedEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if _, ok := ctx.Value(usageMetaKey{}).(usageMeta); !ok {
		ctx = WithUsageContext(ctx, s.kind, s.priority, "", "")
	}
	// what people type into search is a query; everything else is a note
	if prefix := queryInstruction(s.or.cfg.EmbedModel); prefix != "" && s.kind == UsageSearchEmbed {
		queries := make([]string, len(texts))
		for i, t := range texts {
			queries[i] = prefix + t
		}
		texts = queries
	}
	return s.or.Embed(ctx, texts)
}

// providerPrefs enforces zero data retention on every OpenRouter request.
var providerPrefs = map[string]any{
	"data_collection": "deny",
}

// embedPrefs adds, for embeddings, that a provider must honor every
// parameter: one that ignored "dimensions" would answer a vector of the
// model's full width (4,096 for Qwen3).
var embedPrefs = map[string]any{
	"data_collection":    "deny",
	"require_parameters": true,
}

// searchEmbedPrefs routes a search to whichever provider is answering
// fastest.
var searchEmbedPrefs = map[string]any{
	"data_collection":    "deny",
	"require_parameters": true,
	"sort":               "latency",
}

// EmbedDims is the width every vector is asked for, and the width of the
// notes_vec table.
const EmbedDims = 1536

// queryInstruction is what a search is prefixed with before it is
// embedded, for a model trained to take one (notes are embedded as they
// are). It moved Qwen3 from 13 to 20 right-first in 21 on our trial.
func queryInstruction(model string) string {
	if strings.HasPrefix(model, "qwen/qwen3-embedding") {
		return "Instruct: Given a search typed into a household notes app, find the notes it is looking for\nQuery: "
	}
	return ""
}

// Embed implements Embedder using OpenRouter's /embeddings endpoint.
func (o *OpenRouter) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if !o.Enabled() {
		return nil, errors.New("openrouter not configured")
	}
	if len(texts) == 0 {
		return [][]float32{}, nil
	}
	meta := usageMetaOf(ctx, UsageIndexEmbed)
	if err := o.ledger.Allow(meta.kind, meta.priority); err != nil {
		return nil, err
	}

	reqBody := map[string]any{
		"model":      o.cfg.EmbedModel,
		"input":      texts,
		"dimensions": EmbedDims,
		"provider":   embedPrefs,
	}
	if meta.kind == UsageSearchEmbed {
		// someone is waiting: search gives up on meaning after 2s (queryWait),
		// and a slow Qwen3 provider can take that long
		reqBody["provider"] = searchEmbedPrefs
	}
	var resp struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int      `json:"prompt_tokens"`
			TotalTokens  int      `json:"total_tokens"`
			Cost         *float64 `json:"cost"`
		} `json:"usage"`
	}
	if err := o.postJSON(ctx, "/embeddings", reqBody, &resp); err != nil {
		return nil, err
	}

	sort.Slice(resp.Data, func(i, j int) bool { return resp.Data[i].Index < resp.Data[j].Index })
	if len(resp.Data) != len(texts) {
		return nil, fmt.Errorf("openrouter embeddings: got %d vectors for %d inputs", len(resp.Data), len(texts))
	}
	out := make([][]float32, len(resp.Data))
	for i, d := range resp.Data {
		out[i] = d.Embedding
	}

	inTok := resp.Usage.PromptTokens
	if inTok == 0 {
		inTok = resp.Usage.TotalTokens
	}
	cost := fallbackCost(o.cfg.EmbedModel, inTok, 0)
	if resp.Usage.Cost != nil {
		cost = *resp.Usage.Cost
	}
	_ = o.ledger.Record(UsageRecord{
		Kind:         meta.kind,
		Model:        o.cfg.EmbedModel,
		NoteID:       meta.noteID,
		AttachmentID: meta.attachmentID,
		PromptTokens: inTok,
		CostUSD:      cost,
	})
	return out, nil
}

// MediaExtraction is the structured JSON returned by the multimodal VLM for
// an image, drawing, video, or audio clip.
type MediaExtraction struct {
	ContainsSensitiveData bool   `json:"contains_sensitive_data"`
	OCR                   string `json:"ocr"`
	Caption               string `json:"caption"`
	Transcript            string `json:"transcript"`
	// Truncated says the answer was cut off (it ran past maxAnswer) and this
	// is what came through of it.
	Truncated bool `json:"-"`
}

// The prompt and the schema list the fields in the same order, and the
// schema is sent in that order exactly (a Go map would be sorted by key).
// A model writes a strict schema's fields in its order, and the order
// changes what it writes: one order made gemini-2.5-flash-lite loop on a
// photo that another order didn't. The safety flag comes first, so an
// answer that is cut off still carries it, and the text read off the
// picture last: that is where a model loops (3.1 too, on a screen
// recording and a PNG in production), and a loop there cuts off nothing
// else.
const extractionPrompt = `Extract searchable metadata from this attachment for a personal notes app.
Return strict JSON with these fields:
- "contains_sensitive_data": true ONLY if the media clearly shows passwords, PINs, 2FA/recovery codes, API/private keys, payment cards, bank account/routing numbers, SSNs, or government IDs/passports; otherwise false.
- "caption": concise description of the scene, objects, people/animals, colors, and theme (1-3 sentences).
- "transcript": verbatim spoken words from any audio track (empty string if no speech).
- "ocr": all readable printed or handwritten text visible in the image/video, each piece once (empty string if none).`

var extractionSchema = json.RawMessage(`{"type":"json_schema","json_schema":{"name":"media_extraction","strict":true,` +
	`"schema":{"type":"object","properties":{"contains_sensitive_data":{"type":"boolean"},"caption":{"type":"string"},` +
	`"transcript":{"type":"string"},"ocr":{"type":"string"}},` +
	`"required":["contains_sensitive_data","caption","transcript","ocr"],"additionalProperties":false}}}`)

// maxAnswer caps an extraction's length in tokens, so a model that loops
// stops in seconds for a fraction of a cent instead of minutes: room for a
// picture's text, or for the transcript of the ten minutes of video or
// audio that are sent at most.
func maxAnswer(kind string) int {
	if kind == UsageImage {
		return 2048
	}
	return 8192
}

// extractWait is how long one extraction may take.
func extractWait(kind string) time.Duration {
	if kind == UsageImage {
		return time.Minute
	}
	return 4 * time.Minute
}

// ExtractImage extracts OCR, visual caption, and Layer 3 sensitive flag from a
// JPEG image or rendered drawing.
func (o *OpenRouter) ExtractImage(ctx context.Context, jpegBytes []byte, noteID, attachmentID string) (MediaExtraction, error) {
	dataURL := "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(jpegBytes)
	parts := []map[string]any{
		{"type": "text", "text": extractionPrompt},
		{"type": "image_url", "image_url": map[string]any{"url": dataURL}},
	}
	return o.extract(ctx, UsageImage, parts, noteID, attachmentID)
}

// ExtractVideo extracts visual caption, OCR, spoken transcript, and Layer 3
// sensitive flag from a downsampled MP4 clip.
func (o *OpenRouter) ExtractVideo(ctx context.Context, mp4Bytes []byte, noteID, attachmentID string) (MediaExtraction, error) {
	dataURL := "data:video/mp4;base64," + base64.StdEncoding.EncodeToString(mp4Bytes)
	parts := []map[string]any{
		{"type": "text", "text": extractionPrompt},
		{"type": "video_url", "video_url": map[string]any{"url": dataURL}},
	}
	return o.extract(ctx, UsageVideo, parts, noteID, attachmentID)
}

// ExtractAudio transcribes an audio clip and checks for spoken sensitive data.
func (o *OpenRouter) ExtractAudio(ctx context.Context, audioBytes []byte, format, noteID, attachmentID string) (MediaExtraction, error) {
	if format == "" {
		format = "mp3"
	}
	parts := []map[string]any{
		{"type": "text", "text": extractionPrompt},
		{
			"type": "input_audio",
			"input_audio": map[string]any{
				"data":   base64.StdEncoding.EncodeToString(audioBytes),
				"format": format,
			},
		},
	}
	return o.extract(ctx, UsageAudio, parts, noteID, attachmentID)
}

func (o *OpenRouter) extract(ctx context.Context, usageKind string, contentParts []map[string]any, noteID, attachmentID string) (MediaExtraction, error) {
	if !o.Enabled() {
		return MediaExtraction{}, errors.New("openrouter not configured")
	}
	meta := usageMetaOf(ctx, usageKind)
	if err := o.ledger.Allow(usageKind, meta.priority); err != nil {
		return MediaExtraction{}, err
	}

	reqBody := map[string]any{
		"model": o.cfg.ExtractModel,
		"messages": []map[string]any{
			{"role": "user", "content": contentParts},
		},
		"response_format": extractionSchema,
		"temperature":     0,
		"max_tokens":      maxAnswer(usageKind),
		"provider":        providerPrefs,
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int      `json:"prompt_tokens"`
			CompletionTokens int      `json:"completion_tokens"`
			Cost             *float64 `json:"cost"`
		} `json:"usage"`
	}
	ctx, cancel := context.WithTimeout(ctx, extractWait(usageKind))
	defer cancel()
	if err := o.postJSON(ctx, "/chat/completions", reqBody, &resp); err != nil {
		return MediaExtraction{}, err
	}
	if len(resp.Choices) == 0 {
		return MediaExtraction{}, errors.New("openrouter: empty choices")
	}
	raw := strings.TrimSpace(resp.Choices[0].Message.Content)
	// Strip accidental markdown fences if an upstream provider wraps JSON.
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var out MediaExtraction
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		// cut off at maxAnswer (or otherwise broken): keep what came
		// through, if the safety flag did, rather than fail and be asked
		// again (and paid for again) on every retry and backfill
		var ok bool
		if out, ok = salvage(raw); !ok {
			return MediaExtraction{}, fmt.Errorf("openrouter: decode extraction JSON (finish %q): %w", resp.Choices[0].FinishReason, err)
		}
	}
	out.OCR = uniqueLines(collapseRuns(out.OCR))
	if out.Truncated {
		out.Transcript = uniqueLines(collapseRuns(out.Transcript))
	}
	out.OCR = strings.TrimSpace(out.OCR)
	out.Caption = strings.TrimSpace(out.Caption)
	out.Transcript = strings.TrimSpace(out.Transcript)

	cost := fallbackCost(o.cfg.ExtractModel, resp.Usage.PromptTokens, resp.Usage.CompletionTokens)
	if resp.Usage.Cost != nil {
		cost = *resp.Usage.Cost
	}
	_ = o.ledger.Record(UsageRecord{
		Kind:             usageKind,
		Model:            o.cfg.ExtractModel,
		NoteID:           noteID,
		AttachmentID:     attachmentID,
		PromptTokens:     resp.Usage.PromptTokens,
		CompletionTokens: resp.Usage.CompletionTokens,
		CostUSD:          cost,
	})
	return out, nil
}

func (o *OpenRouter) postJSON(ctx context.Context, path string, payload any, dst any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.cfg.BaseURL+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+o.cfg.APIKey)
	req.Header.Set("Content-Type", "application/json")
	if o.cfg.HTTPReferer != "" {
		req.Header.Set("HTTP-Referer", o.cfg.HTTPReferer)
	}
	if o.cfg.AppTitle != "" {
		req.Header.Set("X-Title", o.cfg.AppTitle)
	}

	res, err := o.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	body, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		return err
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("openrouter %s: HTTP %d: %s", path, res.StatusCode, strings.TrimSpace(string(body)))
	}
	return json.Unmarshal(body, dst)
}

var (
	sensitiveField = regexp.MustCompile(`"contains_sensitive_data"\s*:\s*(true|false)`)
	stringField    = map[string]*regexp.Regexp{}
)

func init() {
	for _, f := range []string{"ocr", "caption", "transcript"} {
		stringField[f] = regexp.MustCompile(`"` + f + `"\s*:\s*"`)
	}
}

// salvage reads what it can of an extraction that was cut off: the safety
// flag, which comes first, and as much of each text field as arrived. Without
// the flag there's nothing safe to keep.
func salvage(raw string) (MediaExtraction, bool) {
	m := sensitiveField.FindStringSubmatch(raw)
	if m == nil {
		return MediaExtraction{}, false
	}
	out := MediaExtraction{ContainsSensitiveData: m[1] == "true", Truncated: true}
	for f, re := range stringField {
		loc := re.FindStringIndex(raw)
		if loc == nil {
			continue
		}
		v := partialString(raw[loc[1]:])
		switch f {
		case "ocr":
			out.OCR = v
		case "caption":
			out.Caption = v
		case "transcript":
			out.Transcript = v
		}
	}
	return out, true
}

// partialString decodes a JSON string's body up to its closing quote, or to
// wherever it was cut off.
func partialString(s string) string {
	end := len(s)
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == '"' {
			end = i
			break
		}
	}
	body, cut := s[:end], end == len(s)
	// cut off in the middle of an escape (a lone backslash, part of a
	// \uXXXX): drop as little of the tail as makes the rest decode
	var v string
	for k := 0; k <= min(6, len(body)); k++ {
		if json.Unmarshal([]byte(`"`+body[:len(body)-k]+`"`), &v) == nil {
			return v
		}
		if !cut {
			break
		}
	}
	return ""
}

// uniqueLines keeps each line of a picture's text once, in the order first
// seen: a sign read twice, or a model that started to repeat itself.
func uniqueLines(s string) string {
	seen := map[string]bool{}
	var out []string
	for _, line := range strings.Split(s, "\n") {
		key := strings.ToLower(strings.TrimSpace(line))
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, strings.TrimSpace(line))
	}
	return strings.Join(out, "\n")
}

// collapseRuns shortens a run of the same few characters said over and
// over ("100%, 100%, 100%, …", "8888…") to one of them: what a model
// writes when it loops within a line, which uniqueLines can't see. A run
// counts when a unit of up to maxRunUnit characters repeats at least four
// times and the run is at least minRun long, so "...." or "no no no"
// stay as they are.
func collapseRuns(s string) string {
	const maxRunUnit, minReps, minRun = 40, 4, 20
	r := []rune(s)
	var b strings.Builder
	for i := 0; i < len(r); {
		collapsed := false
		for l := 1; l <= maxRunUnit && i+l*minReps <= len(r); l++ {
			reps := 1
			for i+(reps+1)*l <= len(r) && slices.Equal(r[i:i+l], r[i+reps*l:i+(reps+1)*l]) {
				reps++
			}
			if reps >= minReps && reps*l >= minRun {
				b.WriteString(strings.TrimRight(string(r[i:i+l]), ", ;|"))
				i += reps * l
				collapsed = true
				break
			}
		}
		if !collapsed {
			b.WriteRune(r[i])
			i++
		}
	}
	return b.String()
}
