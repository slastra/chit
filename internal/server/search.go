package server

import (
	"context"
	"net/http"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

// handleSearch answers GET /api/chit/search?q=…: the caller's notes that
// match, best first. See docs/design.md, Search.
func handleSearch(e *core.RequestEvent, b *Broker) error {
	resp, err := b.searchFor(e.Request.Context(), e.App, e.Auth.Id, e.Request.URL.Query().Get("q"))
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, resp)
}

// searchFor searches the notes userID can see. Who can see a note is asked
// when the query runs, with the feed's own rule (visibleNotes), and is
// never stored in the index: someone who lost a note stops finding it at
// once.
func (b *Broker) searchFor(ctx context.Context, app core.App, userID, q string) (*protocol.SearchResponse, error) {
	return b.search.Search(ctx, app, visibleNotes, dbx.Params{"me": userID}, q)
}

// SetEmbedders turns on search by meaning. forQueries embeds what people
// type into search; forNotes embeds the notes themselves, from the index
// job. They are two so that each can be budgeted on its own (a backlog of
// notes must not use up what live searches need); the same embedder may be
// given for both. Without them, search is by keyword. Call it before the
// server starts.
func (b *Broker) SetEmbedders(forNotes, forQueries enrich.Embedder) {
	b.noteEmbedder = forNotes
	b.search.Embedder = forQueries
}

// embedNote is what the index job does for a note once it has passed the
// secret scan: it brings the note's vector up to date with its words, then
// asks for a label suggestion if the note is new. Each does nothing when
// its feature is off. It is the only path by which a note's text reaches
// the embedder or the label models.
//
// A suggestion that can't be had (a model down, the cap reached) is logged
// and let go: it must not send the note round the index job again.
func (b *Broker) embedNote(ctx context.Context, app core.App, noteID string) error {
	if b.noteEmbedder != nil {
		if err := search.EmbedNote(ctx, app, b.noteEmbedder, noteID); err != nil {
			return err
		}
	}
	if err := b.suggestLabels(ctx, app, noteID); err != nil {
		app.Logger().Warn("suggesting a label", "note", noteID, "error", err)
	}
	return nil
}

// handleFeatures answers GET /api/chit/features: what this server does
// beyond keyword search, so a client can say so and hide what isn't there.
func handleFeatures(e *core.RequestEvent, b *Broker) error {
	return e.JSON(http.StatusOK, b.features())
}

func (b *Broker) features() protocol.Features {
	return protocol.Features{
		SearchByMeaning:  b.search.Embedder != nil,
		ReadsMedia:       b.enrich != nil && b.enrich.ai.Enabled(),
		LabelSuggestions: b.decider != nil,
	}
}

// backfillSearch indexes what the index is missing: every note on the first
// start with search, none after. With search by meaning on, notes without a
// current vector are queued behind live edits, to be scanned and embedded a
// few at a time.
func backfillSearch(app core.App, b *Broker) {
	n, err := search.Backfill(app)
	if err != nil {
		app.Logger().Warn("filling the search index", "error", err)
		return
	}
	if n > 0 {
		app.Logger().Info("search index filled", "notes", n)
	}
	if b.noteEmbedder == nil {
		return
	}
	ids, err := search.NeedVectors(app)
	if err != nil {
		app.Logger().Warn("listing notes to embed", "error", err)
		return
	}
	now := time.Now()
	for _, id := range ids {
		if err := enrich.EnqueueBackfill(app.DB(), enrich.KindIndex, id, now); err != nil {
			app.Logger().Warn("queuing a note to embed", "note", id, "error", err)
			return
		}
	}
	if len(ids) > 0 {
		app.Logger().Info("notes queued for embedding", "notes", len(ids))
	}
}
