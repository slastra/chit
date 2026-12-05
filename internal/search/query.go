package search

import (
	"strings"
	"unicode"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/protocol"
)

// MaxResults caps one answer. Clients lay results over the shelf they are
// showing, so they get every match rather than a page.
const MaxResults = 200

// sources are the index's columns in order, by the name a match reports,
// each with its weight in the ranking: a word in a title counts for more
// than the same word heard in a video.
var sources = []struct {
	name   string
	weight string
}{
	{protocol.SourceTitle, "4.0"},
	{protocol.SourceBody, "2.0"},
	{protocol.SourceItems, "2.0"},
	{protocol.SourceLink, "1.5"},
	{protocol.SourceOCR, "1.5"},
	{protocol.SourceCaption, "1.2"},
	{protocol.SourceTranscript, "1.0"},
}

// marks bracket a matched word in a snippet as it comes out of SQLite. They
// tell which columns matched, then come out.
const markOpen, markClose = "\x01", "\x02"

// Lexical answers query from the keyword index: the notes in visible (a
// subquery selecting note ids, bound by params) that hold every word, best
// first. Deleted notes are never returned; trashed ones are, flagged.
//
// Every word must be somewhere on the note, in any column. The last letters
// of a word may be missing ("groc" finds groceries), and endings are folded
// ("clinics" finds clinic).
func Lexical(app core.App, visible string, params dbx.Params, query string) ([]protocol.SearchResult, error) {
	match := matchQuery(query)
	if match == "" {
		return []protocol.SearchResult{}, nil
	}
	var weights, snippets []string
	for i, s := range sources {
		weights = append(weights, s.weight)
		snippets = append(snippets, "snippet(notes_fts, "+string(rune('0'+i))+", char(1), char(2), '…', 12) AS s"+string(rune('0'+i)))
	}
	p := dbx.Params{"match": match, "limit": MaxResults}
	for k, v := range params {
		p[k] = v
	}
	rows, err := app.DB().NewQuery(`
		SELECT d.note, n.trashed, bm25(notes_fts, ` + strings.Join(weights, ", ") + `) AS rank, ` + strings.Join(snippets, ", ") + `
		FROM notes_fts
		JOIN chit_search_docs d ON d.id = notes_fts.rowid
		JOIN notes n ON n.id = d.note
		WHERE notes_fts MATCH {:match} AND n.deleted = false AND d.note IN (` + visible + `)
		ORDER BY rank LIMIT {:limit}`).Bind(p).Rows()
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []protocol.SearchResult{}
	for rows.Next() {
		var r protocol.SearchResult
		var trashed string
		var rank float64
		snips := make([]string, len(sources))
		dest := []any{&r.Note, &trashed, &rank}
		for i := range snips {
			dest = append(dest, &snips[i])
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		r.Trashed = trashed != ""
		r.Score = -rank // bm25 counts down; a score counts up
		r.Matches = []protocol.SearchMatch{}
		for i, s := range snips {
			if !strings.Contains(s, markOpen) {
				continue
			}
			s = strings.NewReplacer(markOpen, "", markClose, "", "\n", " · ").Replace(s)
			r.Matches = append(r.Matches, protocol.SearchMatch{Source: sources[i].name, Snippet: s})
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// matchQuery turns what someone typed into an FTS5 query: each word quoted,
// so nothing typed is read as syntax, and open-ended, so a word still being
// typed already finds things. Words with nothing to index in them (a lone
// dash) are dropped. "" means there is nothing to search for.
func matchQuery(q string) string {
	var terms []string
	for _, w := range strings.Fields(q) {
		if strings.IndexFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) < 0 {
			continue
		}
		terms = append(terms, `"`+strings.ReplaceAll(w, `"`, `""`)+`"*`)
		if len(terms) == 32 {
			break
		}
	}
	return strings.Join(terms, " ")
}
