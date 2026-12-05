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
	"sort"
	"strings"
	"time"
)

const (
	DefaultOpenRouterURL = "https://openrouter.ai/api/v1"
	DefaultExtractModel  = "google/gemini-2.5-flash-lite"
	DefaultEmbedModel    = "openai/text-embedding-3-small"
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
		hc = &http.Client{Timeout: 90 * time.Second}
	}
	return &OpenRouter{cfg: cfg, ledger: ledger, http: hc}
}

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
	return s.or.Embed(ctx, texts)
}

// providerPrefs enforces zero data retention on every OpenRouter request.
var providerPrefs = map[string]any{
	"data_collection": "deny",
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
		"model":    o.cfg.EmbedModel,
		"input":    texts,
		"provider": providerPrefs,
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
	OCR                   string `json:"ocr"`
	Caption               string `json:"caption"`
	Transcript            string `json:"transcript"`
	ContainsSensitiveData bool   `json:"contains_sensitive_data"`
}

const extractionPrompt = `Extract searchable metadata from this attachment for a personal notes app.
Return strict JSON with these fields:
- "ocr": all readable printed or handwritten text visible in the image/video (empty string if none).
- "caption": concise description of the scene, objects, people/animals, colors, and theme (1-3 sentences).
- "transcript": verbatim spoken words from any audio track (empty string if no speech).
- "contains_sensitive_data": true ONLY if the media clearly shows passwords, PINs, 2FA/recovery codes, API/private keys, payment cards, bank account/routing numbers, SSNs, or government IDs/passports; otherwise false.`

var extractionSchema = map[string]any{
	"type": "json_schema",
	"json_schema": map[string]any{
		"name":   "media_extraction",
		"strict": true,
		"schema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"ocr":                     map[string]any{"type": "string"},
				"caption":                 map[string]any{"type": "string"},
				"transcript":              map[string]any{"type": "string"},
				"contains_sensitive_data": map[string]any{"type": "boolean"},
			},
			"required":             []string{"ocr", "caption", "transcript", "contains_sensitive_data"},
			"additionalProperties": false,
		},
	},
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
		"provider":        providerPrefs,
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int      `json:"prompt_tokens"`
			CompletionTokens int      `json:"completion_tokens"`
			Cost             *float64 `json:"cost"`
		} `json:"usage"`
	}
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
		return MediaExtraction{}, fmt.Errorf("openrouter: decode extraction JSON: %w", err)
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
