package server

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/slastra/chit/internal/labels"
	"github.com/slastra/chit/internal/protocol"
)

// jevStandIn answers like Jev would for a household: a label fits a note
// when the note mentions one of the label's words. It keeps what it was
// sent, so tests can check nothing went out that shouldn't.
type jevStandIn struct {
	calls  int
	states []string
	err    error
}

var labelWords = map[string][]string{
	"Recipes": {"lasagna", "ricotta", "chili", "bake"},
	"Home":    {"gutters", "furnace", "paint"},
	"Car":     {"tires", "oil"},
}

func (j *jevStandIn) Decide(_ context.Context, state any, questions map[string]labels.Question) (map[string]float64, error) {
	j.calls++
	raw, _ := json.Marshal(state)
	j.states = append(j.states, string(raw))
	if j.err != nil {
		return nil, j.err
	}
	var st struct {
		Note   labels.Note
		Labels map[string]struct{ Name string }
	}
	json.Unmarshal(raw, &st)
	text := strings.ToLower(st.Note.Title + " " + st.Note.Text + " " + strings.Join(st.Note.Items, " "))
	out := map[string]float64{}
	for key := range questions {
		out[key] = 0.03
		for _, w := range labelWords[st.Labels[key].Name] {
			if strings.Contains(text, w) {
				out[key] = 0.9
			}
		}
	}
	return out, nil
}

type namerStandIn struct {
	name     string
	existing []string
	calls    int
}

func (n *namerStandIn) Name(_ context.Context, _ labels.Note, existing []string) (string, error) {
	n.calls++
	n.existing = existing
	return n.name, nil
}

func (d *device) newLabel(name string) string {
	id := newID()
	d.mustApply(op(protocol.Labels, id, "name", name, d.clock.Now()))
	return id
}

func (d *device) label(note string, ids ...string) {
	d.mustApply(op(protocol.NoteState, note, "labels", ids, d.clock.Now()))
}

func (d *device) suggest(note string) {
	d.env.t.Helper()
	if err := d.env.broker().suggestLabels(context.Background(), d.env.app, note); err != nil {
		d.env.t.Fatal(err)
	}
}

func (d *device) pending() []protocol.Suggestion {
	d.env.t.Helper()
	resp, err := d.env.broker().pendingSuggestions(d.env.app, d.user.Id)
	if err != nil {
		d.env.t.Fatal(err)
	}
	return resp.Suggestions
}

func TestSuggestsALabelForANewNote(t *testing.T) {
	e := newEnv(t)
	jev := &jevStandIn{}
	e.broker().SetLabeler(jev, nil)
	shaun := e.device(e.user("shaun"), "desk")
	recipes, home := shaun.newLabel("Recipes"), shaun.newLabel("Home")
	chili := shaun.newNote("Grandma's chili", "beans and cumin, simmer two hours")
	shaun.label(chili, recipes)

	// a stream of shaun's hears of it; one of someone else's does not
	mine := e.broker().events.subscribe(shaun.user.Id)
	theirs := e.broker().events.subscribe(e.user("eve").Id)

	note := shaun.newNote("Lasagna", "ricotta, mozzarella, no-boil noodles")
	shaun.suggest(note)

	got := shaun.pending()
	if len(got) != 1 || got[0].Note != note || got[0].Label != recipes || got[0].Name != "" ||
		got[0].Probability != 0.9 || got[0].Status != protocol.SuggestionPending || got[0].ID == "" {
		t.Fatalf("pending = %+v, want Recipes for the lasagna", got)
	}
	select {
	case ev := <-mine:
		var s protocol.Suggestion
		if ev.name != "suggestion" || json.Unmarshal(ev.data, &s) != nil || s.ID != got[0].ID || s.Label != recipes {
			t.Fatalf("stream event = %s %s", ev.name, ev.data)
		}
	default:
		t.Fatal("the suggestion did not reach its person's stream")
	}
	select {
	case ev := <-theirs:
		t.Fatalf("someone else's stream got %s", ev.data)
	default:
	}

	// what Jev was sent: the note, and each label with the titles under it
	if jev.calls != 1 || !strings.Contains(jev.states[0], `"examples":["Grandma's chili"],"name":"Recipes"`) ||
		!strings.Contains(jev.states[0], `"examples":[],"name":"Home"`) || !strings.Contains(jev.states[0], "ricotta") {
		t.Fatalf("state = %s", jev.states[0])
	}
	// asked once: the note closing again asks nothing
	shaun.suggest(note)
	if jev.calls != 1 {
		t.Fatalf("a note was asked about twice")
	}
	_ = home
}

func TestSuggestionsAreNotAskedFor(t *testing.T) {
	e := newEnv(t)
	jev := &jevStandIn{}
	e.broker().SetLabeler(jev, nil)
	shaun := e.device(e.user("shaun"), "desk")
	recipes := shaun.newLabel("Recipes")

	// a note that already has a label
	labeled := shaun.newNote("Lasagna", "ricotta and noodles")
	shaun.label(labeled, recipes)
	shaun.suggest(labeled)
	// too few words to judge by
	shaun.suggest(shaun.newNote("Lasagna", ""))
	// in the trash
	trashed := shaun.newNote("Lasagna", "ricotta and noodles")
	shaun.mustApply(op(protocol.Notes, trashed, "trashed", "2026-12-05T10:00:00Z", shaun.clock.Now()))
	shaun.suggest(trashed)
	// not new
	old := shaun.newNote("Lasagna", "ricotta and noodles")
	if _, err := e.app.DB().NewQuery("UPDATE notes SET created = '2026-11-01 10:00:00.000Z' WHERE id = {:id}").
		Bind(map[string]any{"id": old}).Execute(); err != nil {
		t.Fatal(err)
	}
	shaun.suggest(old)
	// sensitive: never sent
	secret := shaun.newNote("Lasagna password", "ricotta: K9!mPx2qL")
	shaun.mustApply(op(protocol.Notes, secret, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	shaun.suggest(secret)
	if jev.calls != 0 {
		t.Fatalf("Jev was asked %d times, want none: %v", jev.calls, jev.states)
	}

	// suggestions turned off by the person
	if err := setSuggestions(e.app, shaun.user.Id, false); err != nil {
		t.Fatal(err)
	}
	fresh := shaun.newNote("Lasagna", "ricotta and noodles")
	shaun.suggest(fresh)
	if jev.calls != 0 {
		t.Fatalf("Jev was asked about a note of someone with suggestions off")
	}
	resp, _ := e.broker().pendingSuggestions(e.app, shaun.user.Id)
	if resp.Enabled || !resp.Available || len(resp.Suggestions) != 0 {
		t.Fatalf("off: %+v", resp)
	}
	// and back on
	if err := setSuggestions(e.app, shaun.user.Id, true); err != nil {
		t.Fatal(err)
	}
	shaun.suggest(fresh)
	if got := shaun.pending(); jev.calls != 1 || len(got) != 1 || got[0].Note != fresh {
		t.Fatalf("back on: calls = %d, pending = %+v", jev.calls, got)
	}
}

// A sensitive note's title is not an example for another note's label.
func TestSensitiveNotesLendNoExamples(t *testing.T) {
	e := newEnv(t)
	jev := &jevStandIn{}
	e.broker().SetLabeler(jev, nil)
	shaun := e.device(e.user("shaun"), "desk")
	home := shaun.newLabel("Home")
	secret := shaun.newNote("Alarm code 4829", "for the back door")
	shaun.label(secret, home)
	shaun.mustApply(op(protocol.Notes, secret, "sensitive", protocol.SensitiveUser, shaun.clock.Now()))
	plain := shaun.newNote("Furnace filter", "16x25x1")
	shaun.label(plain, home)

	shaun.suggest(shaun.newNote("Gutters", "call about cleaning the gutters"))
	if jev.calls != 1 || strings.Contains(jev.states[0], "4829") || strings.Contains(jev.states[0], "Alarm") {
		t.Fatalf("a sensitive note's title was sent: %v", jev.states)
	}
	if !strings.Contains(jev.states[0], "Furnace filter") {
		t.Fatalf("the plain example is missing: %s", jev.states[0])
	}
}

func TestSuggestsANewLabelWhenNoneFits(t *testing.T) {
	e := newEnv(t)
	jev, namer := &jevStandIn{}, &namerStandIn{name: "Travel"}
	e.broker().SetLabeler(jev, namer)
	shaun := e.device(e.user("shaun"), "desk")
	recipes := shaun.newLabel("Recipes")

	trip := shaun.newNote("Hot Springs", "hotel booked for the 14th")
	shaun.suggest(trip)
	got := shaun.pending()
	if len(got) != 1 || got[0].Name != "Travel" || got[0].Label != "" {
		t.Fatalf("pending = %+v, want a new label, Travel", got)
	}
	if !reflect.DeepEqual(namer.existing, []string{"Recipes"}) {
		t.Fatalf("the namer was not told the existing labels: %v", namer.existing)
	}

	// the namer hands back a label that exists, respelled: that label
	namer.name = "recipe"
	other := shaun.newNote("Sunday dinner", "something with the leftover roast")
	shaun.suggest(other)
	for _, s := range shaun.pending() {
		if s.Note == other && (s.Label != recipes || s.Name != "") {
			t.Fatalf("a respelled label was offered as new: %+v", s)
		}
	}

	// no name either: nothing is offered, and the note is not asked about again
	namer.name = ""
	third := shaun.newNote("Thoughts", "nothing in particular today")
	shaun.suggest(third)
	calls := jev.calls
	shaun.suggest(third)
	if jev.calls != calls {
		t.Fatalf("a note with nothing to suggest was asked about again")
	}
	for _, s := range shaun.pending() {
		if s.Note == third {
			t.Fatalf("an empty suggestion was offered: %+v", s)
		}
	}
}

// Labels are each person's own: on a shared note each is asked about their
// own labels, and gets their own suggestion.
func TestSuggestionsArePerPerson(t *testing.T) {
	e := newEnv(t)
	jev := &jevStandIn{}
	e.broker().SetLabeler(jev, nil)
	shaun := e.device(e.user("shaun"), "desk")
	angelica := e.device(e.user("angelica"), "phone")
	hisHome := shaun.newLabel("Home")
	herHome, herCar := angelica.newLabel("Home"), angelica.newLabel("Car")

	note := shaun.newNote("Gutters", "call about cleaning the gutters")
	if _, err := share(e.app, shaun.user, shaun.id, note, angelica.user.Id, "viewer"); err != nil {
		t.Fatal(err)
	}
	shaun.suggest(note)
	if got := shaun.pending(); len(got) != 1 || got[0].Label != hisHome {
		t.Fatalf("shaun's = %+v", got)
	}
	if got := angelica.pending(); len(got) != 1 || got[0].Label != herHome {
		t.Fatalf("angelica's = %+v", got)
	}
	_ = herCar

	// she files it herself: her suggestion has nothing left to offer
	angelica.label(note, herCar)
	if got := angelica.pending(); len(got) != 0 {
		t.Fatalf("a labeled note is still suggested for: %+v", got)
	}
	// he loses nothing by that
	if got := shaun.pending(); len(got) != 1 {
		t.Fatalf("shaun's went too: %+v", got)
	}
}

func TestAnsweringASuggestion(t *testing.T) {
	e := newEnv(t)
	e.broker().SetLabeler(&jevStandIn{}, nil)
	shaun := e.device(e.user("shaun"), "desk")
	eve := e.device(e.user("eve"), "laptop")
	recipes := shaun.newLabel("Recipes")
	note := shaun.newNote("Lasagna", "ricotta and noodles")
	shaun.suggest(note)
	id := shaun.pending()[0].ID

	// not someone else's to answer, and only with a real answer
	if err := answerSuggestion(e.app, eve.user.Id, id, protocol.SuggestionAnswer{Status: protocol.SuggestionDismissed}); !errors.Is(err, errNotFound) {
		t.Fatalf("eve answering shaun's = %v", err)
	}
	if err := answerSuggestion(e.app, shaun.user.Id, id, protocol.SuggestionAnswer{Status: "maybe"}); !errors.Is(err, errBadRequest) {
		t.Fatalf("a bad status = %v", err)
	}
	if err := answerSuggestion(e.app, shaun.user.Id, id, protocol.SuggestionAnswer{Status: protocol.SuggestionAccepted, Label: recipes}); err != nil {
		t.Fatal(err)
	}
	rec, _ := e.app.FindRecordById(labelSuggestions, id)
	if rec.GetString("status") != protocol.SuggestionAccepted || rec.GetString("chosen") != recipes {
		t.Fatalf("stored: status %q, chosen %q", rec.GetString("status"), rec.GetString("chosen"))
	}
	if got := shaun.pending(); len(got) != 0 {
		t.Fatalf("an answered suggestion is still pending: %+v", got)
	}
	// the row stays: it is the record the bands are tuned from
	var scores []labels.Score
	if err := rec.UnmarshalJSONField("others", &scores); err != nil || len(scores) != 1 || scores[0].Probability != 0.9 {
		t.Fatalf("scores kept = %+v, %v", scores, err)
	}
}

// A model that is down costs the note nothing but its suggestion.
func TestSuggestionFailureDoesNotFailTheIndexJob(t *testing.T) {
	e := newEnv(t)
	e.broker().SetLabeler(&jevStandIn{err: errors.New("jev is down")}, nil)
	shaun := e.device(e.user("shaun"), "desk")
	shaun.newLabel("Recipes")
	note := shaun.newNote("Lasagna", "ricotta and noodles")
	if err := e.broker().embedNote(context.Background(), e.app, note); err != nil {
		t.Fatalf("embedNote = %v, want the failure swallowed", err)
	}
	if got := shaun.pending(); len(got) != 0 {
		t.Fatalf("pending = %+v", got)
	}
}

// The three ways suggestions are off: no key, the server's switch, and a
// person's own. Each means no model is asked.
func TestSuggestionsCanBeTurnedOffForTheServer(t *testing.T) {
	for v, want := range map[string]bool{"off": true, "OFF": true, " false ": true, "0": true, "no": true, "": false, "on": false, "1": false} {
		if got := labelsOff(v); got != want {
			t.Errorf("labelsOff(%q) = %v, want %v", v, got, want)
		}
	}

	// with a key, the switch decides
	t.Setenv("OPENROUTER_API_KEY", "test-key")
	e := newEnv(t)
	b := e.broker()
	b.enrich = startEnrichWorker(e.app, b)
	shaun := e.device(e.user("shaun"), "desk")

	// one suggested while they were on, then the server is restarted with
	// them off: it is not offered any more
	b.SetLabeler(&jevStandIn{}, nil)
	shaun.newLabel("Home")
	shaun.suggest(shaun.newNote("Gutters", "call about cleaning the gutters"))
	if got := shaun.pending(); len(got) != 1 {
		t.Fatalf("pending while on = %+v", got)
	}
	b.SetLabeler(nil, nil)

	t.Setenv("CHIT_SUGGEST_LABELS", "off")
	b.startLabeler()
	if b.decider != nil {
		t.Fatal("CHIT_SUGGEST_LABELS=off left suggestions on")
	}
	if got := shaun.pending(); len(got) != 0 {
		t.Fatalf("a suggestion from before is still offered with suggestions off: %+v", got)
	}
	resp, err := b.pendingSuggestions(e.app, shaun.user.Id)
	if err != nil || resp.Available {
		t.Fatalf("a server with suggestions off should say they are not available: %+v, %v", resp, err)
	}
	// and nothing is asked, whatever a note says
	shaun.newLabel("Recipes")
	shaun.suggest(shaun.newNote("Lasagna", "ricotta and noodles"))
	if got := shaun.pending(); len(got) != 0 {
		t.Fatalf("pending = %+v", got)
	}

	t.Setenv("CHIT_SUGGEST_LABELS", "")
	b.startLabeler()
	if b.decider == nil {
		t.Fatal("with a key and no switch, suggestions should be on")
	}
}

func TestFeaturesSayWhatIsOn(t *testing.T) {
	e := newEnv(t)
	b := e.broker()
	if f := b.features(); f.SearchByMeaning || f.ReadsMedia || f.LabelSuggestions {
		t.Fatalf("a plain server claims %+v", f)
	}
	m := &concepts{}
	b.SetEmbedders(m, m)
	b.SetLabeler(&jevStandIn{}, nil)
	if f := b.features(); !f.SearchByMeaning || f.ReadsMedia || !f.LabelSuggestions {
		t.Fatalf("features = %+v", f)
	}
}
