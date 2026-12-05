package server

import (
	"reflect"
	"testing"
	"time"

	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

func (d *device) search(q string) *protocol.SearchResponse {
	d.env.t.Helper()
	resp, err := searchFor(d.env.app, d.user.Id, q)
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
