package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/labels"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

const labelSuggestions = "label_suggestions"

// newNoteFor is how long after it was made a note counts as new. Labels are
// suggested for new notes only: someone who has just written a note is
// there to answer, and an old unlabeled note was left that way.
const newNoteFor = 24 * time.Hour

// suggestionAsked marks a row for a note the server asked about and found
// nothing to suggest for. It is never shown; it keeps the note from being
// asked about again and records the scores.
const suggestionAsked = "none"

// SetLabeler turns on label suggestions: d scores a note against a
// person's labels, n (which may be nil) names a new label when none fits.
// Call it before the server starts.
func (b *Broker) SetLabeler(d labels.Decider, n labels.Namer) { b.decider, b.namer = d, n }

// startLabeler turns on label suggestions when the server has an
// OpenRouter key, spending through the same ledger and caps as the rest.
// CHIT_SUGGEST_LABELS=off keeps them off for everyone on the server while
// search by meaning stays on; each person also has their own switch.
func (b *Broker) startLabeler() {
	cfg := enrich.ConfigFromEnv()
	if cfg.APIKey == "" || b.enrich == nil || labelsOff(os.Getenv("CHIT_SUGGEST_LABELS")) {
		return
	}
	ledger := b.enrich.ledger
	c := &labels.Client{
		Key:       cfg.APIKey,
		JevModel:  strings.TrimSpace(os.Getenv("CHIT_JEV_MODEL")),
		NameModel: strings.TrimSpace(os.Getenv("CHIT_LABEL_NAME_MODEL")),
		Allow:     func(kind string) error { return ledger.Allow(kind, enrich.PriorityLive) },
		Spent: func(u labels.Usage) {
			_ = ledger.Record(enrich.UsageRecord{
				Kind: u.Kind, Model: u.Model, PromptTokens: u.InputTokens, CompletionTokens: u.OutputTokens, CostUSD: u.CostUSD,
			})
		},
	}
	b.SetLabeler(c, c)
}

// labelsOff reads CHIT_SUGGEST_LABELS: "off", "false", "0" or "no" turn
// suggestions off. Anything else, or nothing, leaves them on.
func labelsOff(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "off", "false", "0", "no":
		return true
	}
	return false
}

// suggestLabels asks, for each person who can see a new note and hasn't
// labeled it, which of their labels it belongs under, and stores what it
// would suggest. It does nothing when suggestions are off, and nothing for
// a note that is old, trashed, sensitive or too short to judge. One person
// is asked about one note once.
//
// A sensitive note is never sent, and nothing from a sensitive note is
// among the examples that give another note's labels their meaning.
func (b *Broker) suggestLabels(ctx context.Context, app core.App, noteID string) error {
	if b.decider == nil {
		return nil
	}
	note, err := app.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") || note.GetString("trashed") != "" || !enrich.MayLeave(note) {
		return nil
	}
	if time.Since(note.GetDateTime("created").Time()) > newNoteFor {
		return nil
	}
	n, err := labelNote(app, note)
	if err != nil {
		return err
	}
	if !labels.Enough(n) {
		return nil
	}
	people := []string{note.GetString("owner")}
	members, err := app.FindRecordsByFilter(protocol.Members, "note = {:n}", "", 0, 0, dbx.Params{"n": noteID})
	if err != nil {
		return err
	}
	for _, m := range members {
		people = append(people, m.GetString("user"))
	}
	var first error
	for _, user := range people {
		if err := b.suggestFor(ctx, app, noteID, n, user); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// labelNote is the note as the models see it.
func labelNote(app core.App, note *core.Record) (labels.Note, error) {
	n := labels.Note{Title: note.GetString("title"), Text: note.GetString("body")}
	items, err := app.FindRecordsByFilter(protocol.Items, "note = {:n} && deleted = false", "order", 0, 0, dbx.Params{"n": note.Id})
	if err != nil {
		return n, err
	}
	for _, it := range items {
		if t := it.GetString("text"); t != "" {
			n.Items = append(n.Items, t)
		}
	}
	found := []string{note.GetString("link_text")}
	files, err := app.FindRecordsByFilter(protocol.Attachments, "note = {:n} && deleted = false", "created", 0, 0, dbx.Params{"n": note.Id})
	if err != nil {
		return n, err
	}
	for _, f := range files {
		found = append(found, f.GetString("caption"), f.GetString("ocr"))
	}
	n.Found = strings.TrimSpace(strings.Join(found, "\n"))
	return n, nil
}

func (b *Broker) suggestFor(ctx context.Context, app core.App, noteID string, n labels.Note, userID string) error {
	user, err := app.FindRecordById("users", userID)
	if err != nil || user.GetBool("suggest_off") {
		return nil
	}
	who := dbx.Params{"n": noteID, "u": userID}
	if st, err := app.FindFirstRecordByFilter(protocol.NoteState, "note = {:n} && user = {:u}", who); err == nil && len(st.GetStringSlice("labels")) > 0 {
		return nil
	}
	if _, err := app.FindFirstRecordByFilter(labelSuggestions, "note = {:n} && user = {:u}", who); err == nil {
		return nil // asked already
	}
	own, err := app.FindRecordsByFilter(protocol.Labels, "user = {:u} && deleted = false", "name", 0, 0, dbx.Params{"u": userID})
	if err != nil {
		return err
	}
	if len(own) == 0 && b.namer == nil {
		return nil
	}
	theirs, err := labelExamples(app, userID, noteID, own)
	if err != nil {
		return err
	}

	scores, err := labels.Scores(ctx, b.decider, n, theirs)
	if err != nil {
		return err
	}
	best, others := labels.Pick(scores)
	sug := protocol.Suggestion{Note: noteID, Status: protocol.SuggestionPending, Others: []protocol.SuggestionScore{}}
	for _, o := range others {
		sug.Others = append(sug.Others, protocol.SuggestionScore{Label: o.Label, Probability: o.Probability})
	}
	switch {
	case best != nil:
		sug.Label, sug.Probability = best.Label, best.Probability
	case b.namer != nil:
		names := make([]string, len(theirs))
		for i, l := range theirs {
			names[i] = l.Name
		}
		name, err := b.namer.Name(ctx, n, names)
		if err != nil {
			// the scores are still worth keeping; a name can't be had now
			app.Logger().Warn("naming a new label", "note", noteID, "error", err)
		}
		// the model was told the labels and may still hand one back,
		// respelled: that is the label, not a new one
		if id := labels.Fold(name, theirs); id != "" {
			sug.Label = id
			for _, s := range scores {
				if s.Label == id {
					sug.Probability = s.Probability
				}
			}
		} else {
			sug.Name = name
		}
	}
	if sug.Label == "" && sug.Name == "" {
		sug.Status = suggestionAsked
	}

	col, err := app.FindCollectionByNameOrId(labelSuggestions)
	if err != nil {
		return err
	}
	rec := core.NewRecord(col)
	rec.Set("user", userID)
	rec.Set("note", noteID)
	rec.Set("label", sug.Label)
	rec.Set("name", sug.Name)
	rec.Set("probability", sug.Probability)
	rec.Set("others", scores) // every score, for tuning the bands
	rec.Set("status", sug.Status)
	rec.Set("model", labels.DefaultJevModel)
	if err := app.Save(rec); err != nil {
		return err
	}
	if sug.Status == protocol.SuggestionPending {
		sug.ID, sug.Created = rec.Id, dateOf(rec, "created")
		b.events.publish(userID, "suggestion", sug)
	}
	return nil
}

// labelExamples gives each of a person's labels the titles of their notes
// already under it, nearest noteID first: what makes a bare name like
// "Home" mean something. Notes that are deleted, trashed or sensitive lend
// no title.
func labelExamples(app core.App, userID, noteID string, own []*core.Record) ([]labels.Label, error) {
	states, err := app.FindRecordsByFilter(protocol.NoteState, "user = {:u} && labels:length > 0", "", 0, 0, dbx.Params{"u": userID})
	if err != nil {
		return nil, err
	}
	under := map[string][]string{} // label -> notes
	var ids []string
	for _, st := range states {
		id := st.GetString("note")
		if id == noteID {
			continue
		}
		ids = append(ids, id)
		for _, l := range st.GetStringSlice("labels") {
			under[l] = append(under[l], id)
		}
	}
	notes, err := app.FindRecordsByIds(protocol.Notes, ids)
	if err != nil {
		return nil, err
	}
	titles := map[string]string{}
	var usable []string
	for _, n := range notes {
		if n.GetBool("deleted") || n.GetString("trashed") != "" || !enrich.MayLeave(n) {
			continue
		}
		if t := exampleTitle(n); t != "" {
			titles[n.Id] = t
			usable = append(usable, n.Id)
		}
	}
	place := map[string]int{}
	nearest, err := search.NearestAmong(app, noteID, usable)
	if err != nil {
		return nil, err
	}
	for i, id := range nearest {
		place[id] = i + 1
	}
	out := make([]labels.Label, 0, len(own))
	for _, l := range own {
		mine := under[l.Id]
		// nearest first; notes with no vector after those, as they came
		sort.SliceStable(mine, func(i, j int) bool {
			pi, pj := place[mine[i]], place[mine[j]]
			return pi != 0 && (pj == 0 || pi < pj)
		})
		var examples []string
		for _, id := range mine {
			if t, ok := titles[id]; ok && len(examples) < 5 {
				examples = append(examples, t)
			}
		}
		out = append(out, labels.Label{ID: l.Id, Name: l.GetString("name"), Examples: examples})
	}
	return out, nil
}

func exampleTitle(n *core.Record) string {
	t := strings.TrimSpace(n.GetString("title"))
	if t == "" {
		t, _, _ = strings.Cut(strings.TrimSpace(n.GetString("body")), "\n")
	}
	if r := []rune(t); len(r) > 60 {
		t = string(r[:60])
	}
	return t
}

func suggestionOf(r *core.Record) protocol.Suggestion {
	s := protocol.Suggestion{
		ID: r.Id, Note: r.GetString("note"), Label: r.GetString("label"), Name: r.GetString("name"),
		Probability: r.GetFloat("probability"), Status: r.GetString("status"), Created: dateOf(r, "created"),
		Others: []protocol.SuggestionScore{},
	}
	var scores []labels.Score
	_ = r.UnmarshalJSONField("others", &scores)
	for _, sc := range scores {
		if sc.Label != s.Label && sc.Probability >= labels.Alternative {
			s.Others = append(s.Others, protocol.SuggestionScore{Label: sc.Label, Probability: sc.Probability})
		}
	}
	return s
}

// handleSuggestions answers GET /api/chit/suggestions.
func handleSuggestions(e *core.RequestEvent, b *Broker) error {
	resp, err := b.pendingSuggestions(e.App, e.Auth.Id)
	if err != nil {
		return err
	}
	return e.JSON(http.StatusOK, resp)
}

// pendingSuggestions is userID's suggestions still waiting for an answer,
// newest first. One for a note they have since labeled, trashed or lost is
// left out, and all are when suggestions are off, theirs or the server's.
func (b *Broker) pendingSuggestions(app core.App, userID string) (*protocol.SuggestionsResponse, error) {
	user, err := app.FindRecordById("users", userID)
	if err != nil {
		return nil, err
	}
	resp := &protocol.SuggestionsResponse{
		Available:   b.decider != nil,
		Enabled:     !user.GetBool("suggest_off"),
		Suggestions: []protocol.Suggestion{},
	}
	// off for the server or for this person: nothing is offered, including
	// what was suggested before it was turned off
	if !resp.Available || !resp.Enabled {
		return resp, nil
	}
	recs, err := app.FindRecordsByFilter(labelSuggestions, "user = {:u} && status = 'pending'", "-created", 50, 0, dbx.Params{"u": userID})
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		acc, note, err := noteAccess(app, userID, r.GetString("note"))
		if err != nil {
			return nil, err
		}
		if acc == noAccess || note == nil || note.GetBool("deleted") || note.GetString("trashed") != "" {
			continue
		}
		st, err := app.FindFirstRecordByFilter(protocol.NoteState, "note = {:n} && user = {:u}", dbx.Params{"n": note.Id, "u": userID})
		if err == nil && len(st.GetStringSlice("labels")) > 0 {
			continue
		}
		resp.Suggestions = append(resp.Suggestions, suggestionOf(r))
	}
	return resp, nil
}

// handleAnswerSuggestion takes POST /api/chit/suggestions/{id}.
func handleAnswerSuggestion(e *core.RequestEvent) error {
	var body protocol.SuggestionAnswer
	if err := e.BindBody(&body); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	switch err := answerSuggestion(e.App, e.Auth.Id, e.Request.PathValue("id"), body); {
	case errors.Is(err, errBadRequest):
		return apis.NewBadRequestError(`status must be "accepted" or "dismissed", and label a label's id`, nil)
	case errors.Is(err, errNotFound):
		return apis.NewNotFoundError("", nil)
	case err != nil:
		return err
	}
	return e.NoContent(http.StatusNoContent)
}

// answerSuggestion records what userID did with a suggestion. The label
// itself is applied by the client, through ops like any other edit; this
// is the record the bands are tuned from. Answering twice is harmless.
func answerSuggestion(app core.App, userID, id string, body protocol.SuggestionAnswer) error {
	if body.Status != protocol.SuggestionAccepted && body.Status != protocol.SuggestionDismissed {
		return errBadRequest
	}
	if body.Label != "" && !recordID.MatchString(body.Label) {
		return errBadRequest
	}
	rec, err := app.FindRecordById(labelSuggestions, id)
	if err != nil || rec.GetString("user") != userID {
		return errNotFound
	}
	rec.Set("status", body.Status)
	rec.Set("chosen", "")
	if body.Status == protocol.SuggestionAccepted {
		rec.Set("chosen", body.Label)
	}
	return app.Save(rec)
}

// handleSuggestionSettings takes POST /api/chit/suggestions/settings.
func handleSuggestionSettings(e *core.RequestEvent) error {
	var body protocol.SuggestionSettings
	if err := e.BindBody(&body); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	if err := setSuggestions(e.App, e.Auth.Id, body.Enabled); err != nil {
		return err
	}
	return e.NoContent(http.StatusNoContent)
}

// setSuggestions turns userID's suggestions on or off. Off, no model is
// asked about their labels again.
func setSuggestions(app core.App, userID string, enabled bool) error {
	user, err := app.FindRecordById("users", userID)
	if err != nil {
		return err
	}
	user.Set("suggest_off", !enabled)
	return app.Save(user)
}

// userEvents carries events meant for one person to their open streams.
// Like presence they are not in the log: a device that is away misses
// them, and asks for what is waiting when it is back (GET /suggestions).
type userEvents struct {
	mu   sync.Mutex
	subs map[chan userEvent]string // stream -> its user
}

type userEvent struct {
	name string
	data []byte
}

func newUserEvents() *userEvents { return &userEvents{subs: map[chan userEvent]string{}} }

func (u *userEvents) subscribe(user string) chan userEvent {
	ch := make(chan userEvent, 8)
	u.mu.Lock()
	u.subs[ch] = user
	u.mu.Unlock()
	return ch
}

func (u *userEvents) unsubscribe(ch chan userEvent) {
	u.mu.Lock()
	delete(u.subs, ch)
	u.mu.Unlock()
}

// publish never blocks: a stream too far behind to take an event loses it.
func (u *userEvents) publish(user, name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	for ch, who := range u.subs {
		if who != user {
			continue
		}
		select {
		case ch <- userEvent{name, data}:
		default:
		}
	}
}
