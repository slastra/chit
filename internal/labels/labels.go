// Package labels suggests a label for a note: it asks Jev, a decision
// model, how well the note fits each label a person already has, and a
// writing model for a new name when none fits. The design is in
// docs/design.md, under Suggested labels.
//
// Nothing here reads the database or decides when to ask. The server
// gathers the note and the labels, checks the note may leave, and stores
// what comes back.
package labels

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// Bands for Jev's answers, each the probability that a note belongs under
// a label. They start as a first reading of a small trial (2026-12-05,
// made-up notes: the right label came back at 0.81 to 0.96 and wrong ones
// at 0.10 or less) and are meant to be set from what people accept and
// dismiss, which every suggestion records.
const (
	// Suggest is the least a label must score to be the one offered.
	Suggest = 0.6
	// Alternative is the least a label must score to be listed among the
	// others on offer.
	Alternative = 0.25
)

// Limits on what is sent: enough to judge by, small enough that the
// labels' examples aren't lost in the note.
const (
	maxNoteChars = 1500
	maxFound     = 500
	maxItems     = 30
	maxExamples  = 5
	// MaxLabels is how many labels one request scores. Jev takes far more;
	// past a few dozen a person's labels are not a short list to offer from.
	MaxLabels = 60
)

// Note is what stands for the note in a request.
type Note struct {
	Title string   `json:"title"`
	Text  string   `json:"text"`
	Items []string `json:"items,omitempty"`
	// Found is what the server read out of the note's links and files.
	Found string `json:"found_in_links_and_files,omitempty"`
}

// Label is one of a person's labels, with the titles of notes already
// under it (nearest the note first), which give a bare name its meaning.
type Label struct {
	ID       string
	Name     string
	Examples []string
}

// Score is how well the note fits one label.
type Score struct {
	Label       string  `json:"label"` // the label's id
	Probability float64 `json:"probability"`
}

// Question is one typed question to the decision model, as the Decisions
// API takes it.
type Question struct {
	Type         string            `json:"type"`
	Instructions string            `json:"instructions"`
	Criteria     map[string]string `json:"criteria"`
}

// Decider answers yes-or-no questions about a state with a probability
// each. Jev is one; tests use a stand-in.
type Decider interface {
	Decide(ctx context.Context, state any, questions map[string]Question) (map[string]float64, error)
}

// Namer proposes a name for a new label for a note that fits none of the
// existing ones, or "" when it has none to offer.
type Namer interface {
	Name(ctx context.Context, note Note, existing []string) (string, error)
}

// Enough reports whether a note has enough words to judge by. A picture
// with no words, or a two-word jotting, is not asked about.
func Enough(n Note) bool {
	words := len(strings.Fields(n.Title)) + len(strings.Fields(n.Text))
	for _, it := range n.Items {
		words += len(strings.Fields(it))
	}
	return words >= 3
}

// Trim cuts a note to what is sent.
func Trim(n Note) Note {
	n.Title = clip(n.Title, 200)
	n.Text = clip(n.Text, maxNoteChars)
	n.Found = clip(n.Found, maxFound)
	if len(n.Items) > maxItems {
		n.Items = n.Items[:maxItems]
	}
	items := make([]string, 0, len(n.Items))
	for _, it := range n.Items {
		if it = clip(it, 120); it != "" {
			items = append(items, it)
		}
	}
	n.Items = items
	return n
}

func clip(s string, max int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

// Request builds the state and the questions for scoring a note against
// labels: one question per label, all read against one state. Facts are in
// the state and the instructions only point at them, which is how Jev is
// most accurate. The questions are keyed "l0", "l1", … in the labels'
// order.
func Request(n Note, labels []Label) (state map[string]any, questions map[string]Question) {
	byKey := map[string]any{}
	questions = map[string]Question{}
	for i, l := range labels {
		key := "l" + strconv.Itoa(i)
		examples := l.Examples
		if len(examples) > maxExamples {
			examples = examples[:maxExamples]
		}
		byKey[key] = map[string]any{"name": l.Name, "examples": append([]string{}, examples...)}
		questions[key] = Question{
			Type: "noul",
			Instructions: "Does `note` belong under the label `labels." + key + ".name`? Judge by the label's name and by `labels." +
				key + ".examples`, the titles of notes already filed under it.",
			Criteria: map[string]string{
				"true":  "The note is about the same kind of thing as this label.",
				"false": "The note is about something else, or it is not clear.",
			},
		}
	}
	return map[string]any{"note": Trim(n), "labels": byKey}, questions
}

// Scores asks d how well n fits each of labels, best first. Labels past
// MaxLabels are not asked about.
func Scores(ctx context.Context, d Decider, n Note, labels []Label) ([]Score, error) {
	if len(labels) > MaxLabels {
		labels = labels[:MaxLabels]
	}
	if len(labels) == 0 {
		return nil, nil
	}
	state, questions := Request(n, labels)
	answers, err := d.Decide(ctx, state, questions)
	if err != nil {
		return nil, err
	}
	out := make([]Score, 0, len(labels))
	for i, l := range labels {
		if p, ok := answers["l"+strconv.Itoa(i)]; ok {
			out = append(out, Score{Label: l.ID, Probability: p})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Probability > out[j].Probability })
	return out, nil
}

// Pick reads the scores by band: the label to offer (nil when none reaches
// Suggest) and the others worth listing, best first.
func Pick(scores []Score) (best *Score, others []Score) {
	others = []Score{}
	for i, s := range scores {
		switch {
		case i == 0 && s.Probability >= Suggest:
			c := s
			best = &c
		case s.Probability >= Alternative:
			others = append(others, s)
		}
	}
	return best, others
}

// Fold finds the existing label a proposed name is really a spelling of:
// the same but for case, spacing, punctuation or a plural ("recipe" beside
// "Recipes"). It returns that label's id, or "" when the name is new.
func Fold(name string, existing []Label) string {
	want := fold(name)
	if want == "" {
		return ""
	}
	for _, l := range existing {
		if fold(l.Name) == want {
			return l.ID
		}
	}
	return ""
}

func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	switch {
	case strings.HasSuffix(out, "ies") && len(out) > 4:
		out = out[:len(out)-3] + "y"
	case strings.HasSuffix(out, "es") && len(out) > 4 && strings.ContainsAny(out[len(out)-3:len(out)-2], "sxzh"):
		out = out[:len(out)-2]
	case strings.HasSuffix(out, "s") && !strings.HasSuffix(out, "ss") && len(out) > 3:
		out = out[:len(out)-1]
	}
	return out
}

// CleanName makes a model's proposed label name fit to show: one line, no
// quotes or trailing period, at most three words and 30 characters. ""
// when nothing usable is left.
func CleanName(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "\r\n"); i >= 0 {
		s = s[:i]
	}
	s = strings.Trim(strings.TrimSpace(s), "\"'`*.:")
	words := strings.Fields(s)
	if len(words) == 0 || len(words) > 3 {
		return ""
	}
	s = strings.Join(words, " ")
	if len([]rune(s)) > 30 || strings.EqualFold(s, "none") {
		return ""
	}
	return s
}
