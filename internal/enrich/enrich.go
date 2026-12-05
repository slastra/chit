// Package enrich guards sensitive notes, scans for credentials locally before
// anything leaves the server, and runs the durable chit_jobs enrichment queue.
package enrich

import (
	"context"

	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/protocol"
)

// Job kinds stored in chit_jobs.
const (
	KindLinks  = "links"
	KindMedia  = "media"
	KindIndex  = "index"
	KindLabels = "labels"
)

// Job priorities (lower runs first).
const (
	PriorityLive     = 0
	PriorityBackfill = 10
)

// Embedder converts plain text into dense float32 vectors (implemented by the
// OpenRouter client in Slice 2; mocked in tests).
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// MayLeave reports whether a note's content and attachments are allowed to
// leave the server (OpenRouter media models, embeddings, link fetches, Jev,
// MCP). A nil record or any active sensitive lock ("user", "auto", "ai")
// returns false.
func MayLeave(note *core.Record) bool {
	if note == nil {
		return false
	}
	return MayLeaveValue(note.GetString("sensitive"))
}

// MayLeaveValue is the string-level equivalent of MayLeave.
func MayLeaveValue(sensitive string) bool {
	return !protocol.IsSensitive(sensitive)
}
