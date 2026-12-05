package server

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

func (d *device) search(q string) *protocol.SearchResponse {
	d.env.t.Helper()
	resp, err := d.env.broker().searchFor(context.Background(), d.env.app, d.user.Id, q)
	if err != nil {
		d.env.t.Fatal(err)
	}
	return resp
}

// found is the ids a search returned, in order.
func (d *device) found(q string) []string {
	d.env.t.Helper()
	ids := []string{}
	for _, r := range d.search(q).Results {
		ids = append(ids, r.Note)
	}
	return ids
}

func (d *device) newNote(title, body string) string {
	id := newID()
	d.mustApply(
		op(protocol.Notes, id, "kind", "text", d.clock.Now()),
		op(protocol.Notes, id, "title", title, d.clock.Now()),
		op(protocol.Notes, id, "body", body, d.clock.Now()),
	)
	return id
}

func sources(r protocol.SearchResult) []string {
	s := []string{}
	for _, m := range r.Matches {
		s = append(s, m.Source)
	}
	return s
}

func TestSearchFindsTitleBodyAndItems(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	vet := shaun.newNote("Vet", "Happy Paws Clinic, $185 for the dog's checkup")
	groceries, items := shaun.newList("Groceries", "milk", "eggs", "dog food")
	shaun.newNote("Wifi", "the code is on the router")

	// a word in a body; endings fold, and a word may still be being typed
	for _, q := range []string{"clinic", "clinics", "CLIN", "happy paws"} {
		if got := shaun.found(q); !reflect.DeepEqual(got, []string{vet}) {
			t.Errorf("search %q = %v, want the vet note", q, got)
		}
	}
	// every word must be on the note, in any column
	if got := shaun.found("groceries milk"); !reflect.DeepEqual(got, []string{groceries}) {
		t.Errorf("title word plus item word = %v", got)
	}
	if got := shaun.found("milk router"); len(got) != 0 {
		t.Errorf("words from two notes matched %v", got)
	}
	// both notes mention a dog
	if got := shaun.found("dog"); len(got) != 2 {
		t.Errorf("dog = %v, want two notes", got)
	}

	r := shaun.search("eggs").Results
	if len(r) != 1 || !reflect.DeepEqual(sources(r[0]), []string{protocol.SourceItems}) || r[0].Matches[0].Snippet == "" {
		t.Fatalf("eggs = %+v, want one match in items with a snippet", r)
	}
	r = shaun.search("vet").Results
	if len(r) != 1 || !reflect.DeepEqual(sources(r[0]), []string{protocol.SourceTitle}) {
		t.Fatalf("vet = %+v, want a title match", r)
	}

	// the index follows edits: an item reworded, then deleted
	shaun.mustApply(op(protocol.Items, items[0], "text", "oat milk", shaun.clock.Now()))
	if got := shaun.found("oat"); !reflect.DeepEqual(got, []string{groceries}) {
		t.Errorf("after rewording, oat = %v", got)
	}
	shaun.mustApply(op(protocol.Items, items[1], "deleted", true, shaun.clock.Now()))
	if got := shaun.found("eggs"); len(got) != 0 {
		t.Errorf("a deleted item is still found: %v", got)
	}
}

func TestSearchAnswerSaysHowItSearched(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	shaun.newNote("Vet", "clinic")
	resp := shaun.search("clinic")
	if resp.Mode != protocol.SearchLexical || resp.Degraded || !reflect.DeepEqual(resp.Missing, []string{protocol.SourceSemantic}) {
		t.Fatalf("answer = %+v", resp)
	}
	// nothing to search for is an empty answer, not an error
	for _, q := range []string{"", "   ", `"`, "-", `" OR 1`, "a AND", "NEAR(", "title:x*", "*"} {
		if resp := shaun.search(q); resp.Results == nil {
			t.Errorf("search %q: results is null", q)
		}
	}
}

func TestSearchSeesOnlyWhatTheCallerCan(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	angelica := e.device(e.user("angelica"), "phone")
	eve := e.device(e.user("eve"), "laptop")

	private := shaun.newNote("Taxes", "the accountant wants receipts")
	shared := shaun.newNote("Trip", "receipts for the hotel")
	if _, err := share(e.app, shaun.user, shaun.id, shared, angelica.user.Id, "viewer"); err != nil {
		t.Fatal(err)
	}

	if got := shaun.found("receipts"); len(got) != 2 {
		t.Errorf("owner found %v, want both", got)
	}
	// a viewer finds what an editor would
	if got := angelica.found("receipts"); !reflect.DeepEqual(got, []string{shared}) {
		t.Errorf("member found %v, want only the shared note", got)
	}
	if got := eve.found("receipts"); len(got) != 0 {
		t.Errorf("a stranger found %v", got)
	}

	// losing the note ends finding it, at once
	if _, err := unshare(e.app, shaun.user, shaun.id, shared, angelica.user.Id); err != nil {
		t.Fatal(err)
	}
	if got := angelica.found("receipts"); len(got) != 0 {
		t.Errorf("after unsharing, found %v", got)
	}
	_ = private
}

func TestSearchFlagsTrashAndDropsDeleted(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note := shaun.newNote("Old plan", "paint the fence")

	shaun.mustApply(op(protocol.Notes, note, "trashed", time.Now().UTC().Format(time.RFC3339), shaun.clock.Now()))
	r := shaun.search("fence").Results
	if len(r) != 1 || !r[0].Trashed {
		t.Fatalf("a trashed note should come back flagged: %+v", r)
	}
	shaun.mustApply(op(protocol.Notes, note, "trashed", "", shaun.clock.Now()))
	if r := shaun.search("fence").Results; len(r) != 1 || r[0].Trashed {
		t.Fatalf("restored: %+v", r)
	}

	shaun.mustApply(op(protocol.Notes, note, "deleted", true, shaun.clock.Now()))
	if got := shaun.found("fence"); len(got) != 0 {
		t.Fatalf("a deleted note is still found: %v", got)
	}
	var rows int
	if err := e.app.DB().NewQuery("SELECT count(*) FROM chit_search_docs").Row(&rows); err != nil || rows != 0 {
		t.Fatalf("a deleted note kept its index row: %d, %v", rows, err)
	}
}

func TestSearchRanksTitleAboveBody(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	inBody := shaun.newNote("Saturday", "pick up the cake and some candles for the party")
	inTitle := shaun.newNote("Cake", "flour, sugar")
	if got := shaun.found("cake"); !reflect.DeepEqual(got, []string{inTitle, inBody}) {
		t.Fatalf("cake = %v, want the title match first", got)
	}
}

// The index is derived: emptied, it fills again from the notes, and an
// ordinary start touches nothing.
func TestSearchBackfill(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	a := shaun.newNote("Vet", "clinic")
	shaun.newList("Groceries", "milk")

	if n, err := search.Backfill(e.app); err != nil || n != 0 {
		t.Fatalf("a current index backfilled %d notes, %v", n, err)
	}
	for _, q := range []string{"DELETE FROM notes_fts", "DELETE FROM chit_search_docs"} {
		if _, err := e.app.DB().NewQuery(q).Execute(); err != nil {
			t.Fatal(err)
		}
	}
	if got := shaun.found("clinic"); len(got) != 0 {
		t.Fatalf("the emptied index found %v", got)
	}
	if n, err := search.Backfill(e.app); err != nil || n != 2 {
		t.Fatalf("backfill = %d, %v, want 2", n, err)
	}
	if got := shaun.found("clinic"); !reflect.DeepEqual(got, []string{a}) {
		t.Fatalf("after backfill, clinic = %v", got)
	}
}

// An edit that changes no words (a color) writes nothing to the index.
func TestSearchSkipsEditsWithoutWords(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note := shaun.newNote("Vet", "clinic")
	rowid := func() (id int64) {
		if err := e.app.DB().NewQuery("SELECT rowid FROM notes_fts").Row(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	before := rowid()
	shaun.mustApply(op(protocol.Notes, note, "color", "red", shaun.clock.Now()))
	shaun.mustApply(op(protocol.Notes, note, "body", "clinic at noon", shaun.clock.Now()))
	if after := rowid(); after != before {
		t.Fatalf("the note's index row moved from %d to %d", before, after)
	}
	if got := shaun.found("noon"); len(got) != 1 {
		t.Fatalf("noon = %v", got)
	}
}

// A note with a secret in it is queued for the scan by the edit itself,
// locked by the scan, and still found by its own words: the keyword index
// never leaves the server.
func TestSensitiveNoteIsQueuedLockedAndStillFound(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note := shaun.newNote("Wifi", "password: K9!mPx2qL")

	var jobs int
	err := e.app.DB().NewQuery("SELECT count(*) FROM chit_jobs WHERE kind = 'index' AND target_id = {:n}").
		Bind(map[string]any{"n": note}).Row(&jobs)
	if err != nil || jobs != 1 {
		t.Fatalf("an edit should queue one scan for its note: %d, %v", jobs, err)
	}
	if err := scanAndGuardNote(e.app, nil, note); err != nil {
		t.Fatal(err)
	}
	rec, err := e.app.FindRecordById(protocol.Notes, note)
	if err != nil || rec.GetString("sensitive") != protocol.SensitiveAuto {
		t.Fatalf("sensitive = %q, %v, want auto", rec.GetString("sensitive"), err)
	}
	if got := shaun.found("wifi"); len(got) != 1 || got[0] != note {
		t.Fatalf("a sensitive note should still be found by its words: %v", got)
	}
}

// concepts is a stand-in for an embedding model: each group of words is one
// direction, so texts that share a concept are near each other and texts
// that share none are unrelated. It counts its calls and can be told to
// fail.
type concepts struct {
	calls int
	texts []string
	err   error
	wait  time.Duration
}

var conceptWords = [][]string{
	{"vet", "veterinarian", "clinic", "dog", "puppy", "animal", "paws"},
	{"groceries", "milk", "eggs", "food", "supermarket", "shopping"},
	{"wifi", "router", "password", "network", "internet"},
	{"car", "oil", "tires", "mechanic", "garage"},
}

func (c *concepts) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	c.calls++
	c.texts = append(c.texts, texts...)
	if c.wait > 0 {
		select {
		case <-time.After(c.wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if c.err != nil {
		return nil, c.err
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, search.Dims)
		low := strings.ToLower(t)
		for d, words := range conceptWords {
			for _, w := range words {
				if strings.Contains(low, w) {
					v[d] = 1
				}
			}
		}
		v[100] = 0.05 // never the zero vector
		out[i] = v
	}
	return out, nil
}

// embedAll does what the index job does for every note: embeds it.
func (e *env) embedAll() {
	e.t.Helper()
	ids, err := search.NeedVectors(e.app)
	if err != nil {
		e.t.Fatal(err)
	}
	for _, id := range ids {
		if err := e.broker().embedNote(context.Background(), e.app, id); err != nil {
			e.t.Fatal(err)
		}
	}
}

func (e *env) vectors() (n int) {
	e.t.Helper()
	if err := e.app.DB().NewQuery("SELECT count(*) FROM notes_vec").Row(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestSearchByMeaning(t *testing.T) {
	e := newEnv(t)
	model := &concepts{}
	e.broker().SetEmbedders(model, model)
	shaun := e.device(e.user("shaun"), "desk")
	vet := shaun.newNote("Happy Paws", "$185 for the checkup")
	groceries, _ := shaun.newList("Saturday", "milk", "eggs")
	car := shaun.newNote("Oil change", "every 5,000 miles")
	e.embedAll()
	if e.vectors() != 3 {
		t.Fatalf("vectors = %d, want one per note", e.vectors())
	}

	// no word in common with the note, only the meaning
	resp := shaun.search("veterinarian")
	if resp.Mode != protocol.SearchHybrid || resp.Degraded || len(resp.Missing) != 0 {
		t.Fatalf("answer = %+v, want a full hybrid one", resp)
	}
	if len(resp.Results) != 1 || resp.Results[0].Note != vet ||
		!reflect.DeepEqual(sources(resp.Results[0]), []string{protocol.SourceSemantic}) {
		t.Fatalf("veterinarian = %+v, want the vet note, by meaning only", resp.Results)
	}
	// unrelated notes stay out: nearest is not the same as near
	if got := shaun.found("supermarket"); !reflect.DeepEqual(got, []string{groceries}) {
		t.Fatalf("supermarket = %v", got)
	}
	// a note both rankings found comes first, and says both ways
	shaun.newNote("Mechanic", "call about the tires")
	e.embedAll()
	r := shaun.search("oil").Results
	if len(r) != 2 || r[0].Note != car ||
		!reflect.DeepEqual(sources(r[0]), []string{protocol.SourceTitle, protocol.SourceSemantic}) {
		t.Fatalf("oil = %+v, want the oil note first (by word and by meaning), then the mechanic", r)
	}

	// the same words again cost no second call
	before := model.calls
	shaun.search("Oil")
	shaun.search("  oil ")
	if model.calls != before {
		t.Fatalf("a repeated query was embedded again: %d calls, was %d", model.calls, before)
	}
}

// Not every note has a vector: a sensitive one never does, and a new one
// doesn't yet. The ones that do must still be found. (sqlite-vec answers
// nothing when asked to pick among keys it doesn't hold.)
func TestSearchByMeaningWhenSomeNotesHaveNoVector(t *testing.T) {
	e := newEnv(t)
	model := &concepts{}
	e.broker().SetEmbedders(model, model)
	shaun := e.device(e.user("shaun"), "desk")
	vet := shaun.newNote("Happy Paws", "$185 for the checkup")
	locked := shaun.newNote("Router", "password: K9!mPx2qL")
	shaun.mustApply(op(protocol.Notes, locked, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	e.embedAll()
	shaun.newNote("Just written", "not embedded yet")
	if e.vectors() != 1 {
		t.Fatalf("vectors = %d, want only the vet note's", e.vectors())
	}
	if got := shaun.found("veterinarian"); !reflect.DeepEqual(got, []string{vet}) {
		t.Fatalf("veterinarian = %v, want the vet note", got)
	}
}

func TestSearchByMeaningSeesOnlyWhatTheCallerCan(t *testing.T) {
	e := newEnv(t)
	func() { m := &concepts{}; e.broker().SetEmbedders(m, m) }()
	shaun := e.device(e.user("shaun"), "desk")
	eve := e.device(e.user("eve"), "laptop")
	// eve holds one note among many of shaun's that are just as near
	for i := 0; i < 60; i++ {
		shaun.newNote("Dog", "puppy things")
	}
	hers := eve.newNote("Clinic", "animal checkup")
	e.embedAll()
	if got := eve.found("veterinarian"); !reflect.DeepEqual(got, []string{hers}) {
		t.Fatalf("eve found %d notes (%v), want only her own", len(got), got)
	}
}

func TestSearchDegradesToKeywords(t *testing.T) {
	e := newEnv(t)
	model := &concepts{}
	e.broker().SetEmbedders(model, model)
	shaun := e.device(e.user("shaun"), "desk")
	vet := shaun.newNote("Vet", "clinic")
	e.embedAll()

	model.err = errors.New("no credit")
	resp := shaun.search("clinic")
	if resp.Mode != protocol.SearchLexical || !resp.Degraded || resp.DegradedReason != "embedding_unavailable" ||
		!reflect.DeepEqual(resp.Missing, []string{protocol.SourceSemantic}) {
		t.Fatalf("answer = %+v, want keywords only, degraded", resp)
	}
	if len(resp.Results) != 1 || resp.Results[0].Note != vet {
		t.Fatalf("the keyword answer should still come: %+v", resp.Results)
	}
	// out of budget is its own reason
	model.err = fmt.Errorf("embedding refused: %w", enrich.ErrBudget)
	if resp := shaun.search("clinic"); !resp.Degraded || resp.DegradedReason != "budget_cap" {
		t.Fatalf("over budget: %+v", resp)
	}
	// a failure is not remembered: the next search asks again
	model.err = nil
	if resp := shaun.search("clinic"); resp.Mode != protocol.SearchHybrid {
		t.Fatalf("after the model came back: %+v", resp)
	}
}

// What leaves the server: a clean note's words, once; never a sensitive
// note's. Locking a note drops the vector it already had.
func TestSensitiveNotesAreNeverEmbedded(t *testing.T) {
	e := newEnv(t)
	model := &concepts{}
	e.broker().SetEmbedders(model, model)
	shaun := e.device(e.user("shaun"), "desk")
	clean := shaun.newNote("Vet", "clinic for the dog")
	locked := shaun.newNote("Wifi", "password: K9!mPx2qL")
	shaun.mustApply(op(protocol.Notes, locked, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	e.embedAll()
	// asked directly, as a stale job would
	if err := e.broker().embedNote(context.Background(), e.app, locked); err != nil {
		t.Fatal(err)
	}
	for _, sent := range model.texts {
		if strings.Contains(sent, "K9!mPx2qL") || strings.Contains(sent, "Wifi") {
			t.Fatalf("a sensitive note's text was sent to the embedder: %q", sent)
		}
	}
	if e.vectors() != 1 {
		t.Fatalf("vectors = %d, want only the clean note's", e.vectors())
	}
	// unchanged words are not sent twice
	calls := model.calls
	if err := e.broker().embedNote(context.Background(), e.app, clean); err != nil || model.calls != calls {
		t.Fatalf("a current vector was made again: %d calls, was %d, %v", model.calls, calls, err)
	}

	// locking the clean note takes its vector away, in the same transaction
	shaun.mustApply(op(protocol.Notes, clean, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	if e.vectors() != 0 {
		t.Fatalf("a locked note kept its vector")
	}
	// by meaning it is gone; by its own words it is still found
	if got := shaun.found("veterinarian"); len(got) != 0 {
		t.Fatalf("a locked note was found by meaning: %v", got)
	}
	if got := shaun.found("clinic"); !reflect.DeepEqual(got, []string{clean}) {
		t.Fatalf("a locked note should still be found by its words: %v", got)
	}
	// unlocked by its owner, it is listed for embedding again
	shaun.mustApply(op(protocol.Notes, clean, "sensitive", "", shaun.clock.Now()))
	if ids, err := search.NeedVectors(e.app); err != nil || !reflect.DeepEqual(ids, []string{clean}) {
		t.Fatalf("after unlocking, notes to embed = %v, %v", ids, err)
	}
}

// A note edited or deleted keeps no stale vector.
func TestVectorsFollowTheNote(t *testing.T) {
	e := newEnv(t)
	func() { m := &concepts{}; e.broker().SetEmbedders(m, m) }()
	shaun := e.device(e.user("shaun"), "desk")
	note := shaun.newNote("Errands", "milk and eggs")
	e.embedAll()
	if got := shaun.found("supermarket"); len(got) != 1 {
		t.Fatalf("supermarket = %v", got)
	}
	// the edit queued the note's job; this is what the job does
	shaun.mustApply(op(protocol.Notes, note, "body", "new tires", shaun.clock.Now()))
	if err := e.broker().embedNote(context.Background(), e.app, note); err != nil {
		t.Fatal(err)
	}
	if got := shaun.found("supermarket"); len(got) != 0 {
		t.Fatalf("the old words' vector is still found: %v", got)
	}
	if got := shaun.found("mechanic"); len(got) != 1 {
		t.Fatalf("mechanic = %v", got)
	}
	shaun.mustApply(op(protocol.Notes, note, "deleted", true, shaun.clock.Now()))
	if e.vectors() != 0 {
		t.Fatalf("a deleted note kept its vector")
	}
}
