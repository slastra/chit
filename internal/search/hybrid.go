package search

import (
	"container/list"
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
)

const (
	// nearest is how many notes the search by meaning brings back at most.
	nearest = 40
	// MaxDistance is how far (cosine distance: 0 the same, 1 unrelated) a
	// note may be from the query and still count as related. The nearest
	// notes are always nearest to something; without a limit every search
	// would end in a tail of notes that have nothing to do with it.
	//
	// It belongs to the model (qwen/qwen3-embedding-8b, queries with
	// queryInstruction) and was set from a trial on 2026-12-05: 20 made-up
	// household notes, 28 short queries. Notes that answered a query sat
	// between 0.35 and 0.68 away (half within 0.57); notes that didn't,
	// almost all past 0.63. At 0.62 about 21 of the 26 right notes come
	// back, and 4 wrong ones in 534, each close to right (the party note
	// for "presents", the packing list for "shopping list"); at 0.63 a
	// search for "the" starts to find something. At 0.68 all the right
	// notes come back, with 17 wrong. That share is of every note someone
	// has, so it grows with the notes, and wrong "related" notes cost more
	// than missing ones here: keywords still find the rest. Measure again
	// before changing the model or this.
	MaxDistance = 0.62
	// queryWait is how long a search waits for its query's vector. The app
	// is already showing this device's own matches; past this the keyword
	// answer goes out alone, marked degraded. Qwen3's fastest provider
	// answers in about half a second, but one search in fifteen took 1.5
	// to 1.8 (2026-12-05); OpenAI never passed 0.6, and this was 1.5s then.
	// The app and the TUI wait 8s for the answer.
	queryWait = 2 * time.Second
	// rrfK is the constant in reciprocal rank fusion: a note's score is the
	// sum over the two rankings of 1/(rrfK + its place). 60 is the usual
	// value; it keeps one ranking's first place from drowning the other.
	rrfK = 60
)

// Searcher answers searches: by keyword always, and by meaning too when it
// has an embedder. The zero value searches by keyword.
type Searcher struct {
	// Embedder turns a query into a vector. Nil: keyword search only.
	Embedder enrich.Embedder

	mu    sync.Mutex
	cache map[string]*list.Element // query -> its vector, most recent first
	order *list.List
}

type cached struct {
	query string
	vec   []float32
}

// queryCacheSize is how many queries' vectors are remembered: enough that
// retyping, backspacing and the other people in a household rarely pay
// for the same words twice.
const queryCacheSize = 256

// Search answers query for the notes in visible (a subquery selecting note
// ids, bound by params). The answer says how it was made: hybrid when both
// rankings ran, lexical when only keywords did, and degraded when meaning
// should have run and couldn't.
func (s *Searcher) Search(ctx context.Context, app core.App, visible string, params dbx.Params, query string) (*protocol.SearchResponse, error) {
	lexical, err := Lexical(app, visible, params, query)
	if err != nil {
		return nil, err
	}
	resp := &protocol.SearchResponse{Results: lexical, Mode: protocol.SearchLexical, Missing: []string{protocol.SourceSemantic}}
	if s == nil || s.Embedder == nil || strings.TrimSpace(query) == "" {
		// keywords are all this server searches by: its full answer
		return resp, nil
	}

	vec, err := s.queryVector(ctx, query)
	if err != nil {
		resp.Degraded = true
		switch {
		case errors.Is(err, enrich.ErrBudget):
			resp.DegradedReason = "budget_cap"
		case errors.Is(err, context.DeadlineExceeded):
			resp.DegradedReason = "embedding_timeout"
		default:
			resp.DegradedReason = "embedding_unavailable"
		}
		return resp, nil
	}
	related, err := semantic(app, visible, params, vec)
	if err != nil {
		return nil, err
	}
	resp.Results = fuse(lexical, related)
	resp.Mode, resp.Missing = protocol.SearchHybrid, []string{}
	return resp, nil
}

// queryVector embeds query, or recalls it.
func (s *Searcher) queryVector(ctx context.Context, query string) ([]float32, error) {
	key := strings.Join(strings.Fields(strings.ToLower(query)), " ")
	s.mu.Lock()
	if el, ok := s.cache[key]; ok {
		s.order.MoveToFront(el)
		v := el.Value.(*cached).vec
		s.mu.Unlock()
		return v, nil
	}
	s.mu.Unlock()

	ctx, cancel := context.WithTimeout(ctx, queryWait)
	defer cancel()
	vecs, err := s.Embedder.Embed(ctx, []string{key})
	if err != nil {
		if ctx.Err() != nil && !errors.Is(err, enrich.ErrBudget) {
			return nil, context.DeadlineExceeded
		}
		return nil, err
	}
	if len(vecs) != 1 || len(vecs[0]) != Dims {
		return nil, errors.New("the embedder answered a vector of the wrong width")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cache == nil {
		s.cache, s.order = map[string]*list.Element{}, list.New()
	}
	if _, ok := s.cache[key]; !ok {
		s.cache[key] = s.order.PushFront(&cached{key, vecs[0]})
		if s.order.Len() > queryCacheSize {
			last := s.order.Back()
			s.order.Remove(last)
			delete(s.cache, last.Value.(*cached).query)
		}
	}
	return vecs[0], nil
}

// semantic is the notes in visible nearest to vec, nearest first, no
// further than MaxDistance.
//
// The visible set goes inside the nearest-neighbor query. vec0 ranks the
// whole table and returns its k nearest; filtering those afterwards would
// leave someone who holds a small share of the notes with nothing.
//
// And it is narrowed to the notes that have a vector (vec_hash is set in
// the same transaction as the vector, and cleared with it). sqlite-vec
// 0.1.9 answers no rows at all when the IN list names a key the table
// doesn't hold, and some visible note always lacks a vector: a sensitive
// one, an empty one, one not embedded yet.
func semantic(app core.App, visible string, params dbx.Params, vec []float32) ([]protocol.SearchResult, error) {
	p := dbx.Params{"q": blob(vec), "k": nearest, "max": MaxDistance}
	for k, v := range params {
		p[k] = v
	}
	var rows []struct {
		Note     string  `db:"note_id"`
		Distance float64 `db:"distance"`
		Trashed  string  `db:"trashed"`
	}
	err := app.DB().NewQuery(`
		SELECT v.note_id, v.distance, n.trashed
		FROM (
			SELECT note_id, distance FROM notes_vec
			WHERE embedding MATCH {:q} AND k = {:k} AND note_id IN (
				SELECT note FROM chit_search_docs WHERE ` + currentVec + ` AND note IN (` + visible + `)
			)
		) v
		JOIN notes n ON n.id = v.note_id
		WHERE n.deleted = false AND v.distance <= {:max}
		ORDER BY v.distance`).Bind(p).All(&rows)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.SearchResult, len(rows))
	for i, r := range rows {
		out[i] = protocol.SearchResult{
			Note: r.Note, Trashed: r.Trashed != "",
			Matches: []protocol.SearchMatch{{Source: protocol.SourceSemantic}},
		}
	}
	return out, nil
}

// fuse joins the two rankings by reciprocal rank fusion: a note scores
// 1/(60 + its place) in each ranking it is in, and the sums decide the
// order. A note both found comes first; where it matched lists the keyword
// sources, then "semantic".
func fuse(lexical, related []protocol.SearchResult) []protocol.SearchResult {
	byNote := map[string]*protocol.SearchResult{}
	var order []string
	add := func(list []protocol.SearchResult) {
		for i, r := range list {
			got, ok := byNote[r.Note]
			if !ok {
				c := r
				c.Score = 0
				c.Matches = append([]protocol.SearchMatch{}, r.Matches...)
				byNote[r.Note], got = &c, &c
				order = append(order, r.Note)
			} else {
				got.Matches = append(got.Matches, r.Matches...)
			}
			got.Score += 1 / float64(rrfK+i+1)
		}
	}
	add(lexical)
	add(related)
	out := make([]protocol.SearchResult, 0, len(order))
	for _, id := range order {
		out = append(out, *byNote[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Score > out[j].Score })
	if len(out) > MaxResults {
		out = out[:MaxResults]
	}
	return out
}
