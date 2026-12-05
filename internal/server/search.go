package server

import (
	"net/http"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

// handleSearch answers GET /api/chit/search?q=…: the caller's notes that
// match, best first. See docs/design.md, Search.
func handleSearch(e *core.RequestEvent) error {
	resp, err := searchFor(e.App, e.Auth.Id, e.Request.URL.Query().Get("q"))
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, resp)
}

// searchFor searches the notes userID can see. Who can see a note is asked
// when the query runs, with the feed's own rule (visibleNotes), and is
// never stored in the index: someone who lost a note stops finding it at
// once.
func searchFor(app core.App, userID, q string) (*protocol.SearchResponse, error) {
	results, err := search.Lexical(app, visibleNotes, dbx.Params{"me": userID}, q)
	if err != nil {
		return nil, err
	}
	// Keywords are all this server searches by so far, so a keyword answer
	// is its full answer, not a degraded one.
	return &protocol.SearchResponse{
		Results: results,
		Mode:    protocol.SearchLexical,
		Missing: []string{protocol.SourceSemantic},
	}, nil
}

// backfillSearch indexes what the index is missing: every note on the first
// start with search, none after.
func backfillSearch(app core.App) {
	n, err := search.Backfill(app)
	if err != nil {
		app.Logger().Warn("filling the search index", "error", err)
		return
	}
	if n > 0 {
		app.Logger().Info("search index filled", "notes", n)
	}
}
