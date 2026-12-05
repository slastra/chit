package tui

import (
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/protocol"
)

// library is a snapshot indexed for drawing: everything by note.
type library struct {
	snap    *protocol.Snapshot
	notes   map[string]protocol.Note
	items   map[string][]protocol.Item // live items, in order
	state   map[string]protocol.State
	labels  []protocol.Label // live, by name
	byLabel map[string]protocol.Label
	files   map[string][]protocol.Attachment
	members map[string][]protocol.Member
}

func newLibrary(s *protocol.Snapshot) *library {
	l := &library{
		snap: s, notes: map[string]protocol.Note{}, items: map[string][]protocol.Item{},
		state: map[string]protocol.State{}, byLabel: map[string]protocol.Label{},
		files: map[string][]protocol.Attachment{}, members: map[string][]protocol.Member{},
	}
	for _, n := range s.Notes {
		if !n.Deleted {
			l.notes[n.ID] = n
		}
	}
	for _, it := range s.Items {
		if !it.Deleted {
			l.items[it.Note] = append(l.items[it.Note], it)
		}
	}
	for id := range l.items {
		sort.SliceStable(l.items[id], func(i, j int) bool { return l.items[id][i].Order < l.items[id][j].Order })
	}
	for _, st := range s.State {
		l.state[st.Note] = st
	}
	l.labels = notes.Labels(s)
	for _, lb := range l.labels {
		l.byLabel[lb.ID] = lb
	}
	for _, a := range s.Attachments {
		if !a.Deleted {
			l.files[a.Note] = append(l.files[a.Note], a)
		}
	}
	for _, m := range s.Members {
		l.members[m.Note] = append(l.members[m.Note], m)
	}
	return l
}

// labelsOf is the note's labels that still exist, by name.
func (l *library) labelsOf(id string) []protocol.Label {
	var out []protocol.Label
	for _, lid := range l.state[id].Labels {
		if lb, ok := l.byLabel[lid]; ok {
			out = append(out, lb)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// shelf is one way of looking at the notes. Labels are shelves too.
type shelf struct {
	kind  shelfKind
	label string // the label's id, for a label shelf
}

type shelfKind int

const (
	shelfNotes shelfKind = iota
	shelfReminders
	shelfArchive
	shelfTrash
	shelfLabel
)

func (s shelf) name(l *library) string {
	switch s.kind {
	case shelfReminders:
		return "Reminders"
	case shelfArchive:
		return "Archive"
	case shelfTrash:
		return "Trash"
	case shelfLabel:
		return "#" + l.byLabel[s.label].Name
	}
	return "Notes"
}

// shelves are every shelf, in the order tab steps through them.
func (l *library) shelves() []shelf {
	out := []shelf{{kind: shelfNotes}, {kind: shelfReminders}, {kind: shelfArchive}, {kind: shelfTrash}}
	for _, lb := range l.labels {
		out = append(out, shelf{kind: shelfLabel, label: lb.ID})
	}
	return out
}

// section is a run of notes under a heading ("" for none).
type section struct {
	title string
	notes []string
}

// reminderAt is when the note's reminder is, if it has one still to show.
func (l *library) reminderAt(id string) (time.Time, bool) {
	st := l.state[id]
	if st.Reminder == "" || st.ReminderDone {
		return time.Time{}, false
	}
	return parseStamp(st.Reminder)
}

func parseStamp(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.000Z", "2006-01-02 15:04:05Z"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// on reports whether note n belongs on the shelf. A search from Notes
// reaches the archive too, as in the app.
func (l *library) on(sh shelf, n protocol.Note, searching bool) bool {
	st := l.state[n.ID]
	trashed := n.Trashed != ""
	switch sh.kind {
	case shelfTrash:
		return trashed
	case shelfArchive:
		return !trashed && st.Archived
	case shelfReminders:
		_, ok := l.reminderAt(n.ID)
		return !trashed && ok
	case shelfLabel:
		return !trashed && slices.Contains(st.Labels, sh.label)
	}
	return !trashed && (!st.Archived || searching)
}

// browse is a shelf's notes in their sections, when nothing is searched.
func (l *library) browse(sh shelf, now time.Time) []section {
	var shown []protocol.Note
	for _, n := range l.notes {
		if l.on(sh, n, false) {
			shown = append(shown, n)
		}
	}
	byID := func(a, b protocol.Note) bool { return a.ID < b.ID }
	switch sh.kind {
	case shelfReminders:
		var up, past []string
		sort.Slice(shown, func(i, j int) bool {
			a, _ := l.reminderAt(shown[i].ID)
			b, _ := l.reminderAt(shown[j].ID)
			return a.Before(b) || (a.Equal(b) && byID(shown[i], shown[j]))
		})
		for _, n := range shown {
			if t, _ := l.reminderAt(n.ID); t.After(now) {
				up = append(up, n.ID)
			} else {
				past = append([]string{n.ID}, past...) // latest first
			}
		}
		return nonEmpty(section{"Upcoming", up}, section{"Earlier", past})
	case shelfArchive, shelfTrash:
		sort.Slice(shown, func(i, j int) bool {
			if shown[i].Created != shown[j].Created {
				return shown[i].Created > shown[j].Created
			}
			return byID(shown[i], shown[j])
		})
		return nonEmpty(section{"", ids(shown)})
	}
	sort.SliceStable(shown, func(i, j int) bool {
		return notes.BoardBefore(shown[i], shown[j], l.state[shown[i].ID], l.state[shown[j].ID])
	})
	var pinned, others []string
	for _, n := range shown {
		if l.state[n.ID].Pinned {
			pinned = append(pinned, n.ID)
		} else {
			others = append(others, n.ID)
		}
	}
	if len(pinned) == 0 {
		return nonEmpty(section{"", others})
	}
	return nonEmpty(section{"Pinned", pinned}, section{"Others", others})
}

func ids(ns []protocol.Note) []string {
	out := make([]string, len(ns))
	for i, n := range ns {
		out[i] = n.ID
	}
	return out
}

func nonEmpty(ss ...section) []section {
	var out []section
	for _, s := range ss {
		if len(s.notes) > 0 {
			out = append(out, s)
		}
	}
	return out
}

// found is a search's answer as the list shows it: the notes in order, and
// why each matched.
type found struct {
	notes   []string
	matches map[string][]protocol.SearchMatch
	mode    string // hybrid, lexical or local
	note    string // what the answer did not cover, to tell the person
}

// results lays a search over the shelf. The server's answer comes first, in
// its order (it ranks by meaning too); notes this device found that the
// server didn't follow, so nothing typed goes missing while it answers.
func (l *library) results(sh shelf, local, server *protocol.SearchResponse) found {
	f := found{matches: map[string][]protocol.SearchMatch{}, mode: protocol.SearchLocal}
	seen := map[string]bool{}
	add := func(rs []protocol.SearchResult) {
		for _, r := range rs {
			n, ok := l.notes[r.Note]
			if !ok || seen[r.Note] || !l.on(sh, n, true) {
				continue
			}
			seen[r.Note] = true
			f.notes = append(f.notes, r.Note)
			f.matches[r.Note] = r.Matches
		}
	}
	if server != nil {
		add(server.Results)
		f.mode = server.Mode
		if server.Degraded {
			f.note = "keyword search only right now"
		}
	} else {
		f.note = "this device only"
	}
	if local != nil {
		add(local.Results)
	}
	return f
}

// snippet is the second line of a note's row: why a search found it, or
// what it says.
func (l *library) snippet(id string, matches []protocol.SearchMatch) string {
	for _, m := range matches {
		if m.Source == protocol.SourceTitle {
			continue
		}
		if m.Source == protocol.SourceSemantic {
			if len(matches) == 1 {
				return "related"
			}
			continue
		}
		if s := oneLine(plainText(m.Snippet)); s != "" {
			return sourceLabel(m.Source) + s
		}
	}
	n := l.notes[id]
	if n.Kind == "list" {
		var open []string
		for _, it := range l.items[id] {
			if !it.Checked && strings.TrimSpace(it.Text) != "" {
				open = append(open, strings.TrimSpace(it.Text))
			}
		}
		return strings.Join(open, " · ")
	}
	if protocol.IsSensitive(n.Sensitive) {
		return "sensitive"
	}
	body := strings.TrimSpace(n.Body)
	// the title line shows the body's first line already, when there's no
	// title or the body opens by repeating it (a heading, say)
	first, rest, _ := strings.Cut(body, "\n")
	if n.Title == "" || strings.EqualFold(oneLine(plainText(first)), oneLine(n.Title)) {
		body = rest
	}
	return oneLine(plainText(body))
}

var (
	// a line's lead, at its start or after the " · " the server's
	// snippets join lines with
	mdLead   = regexp.MustCompile(`(?m)(^|· )\s*(?:#{1,6}\s+|[-*+•]\s+(?:\[[ xX]\]\s+)?|\d+[.)]\s+)`)
	mdInline = regexp.MustCompile("\\*\\*|__|`")
)

// plainText is Markdown as a snippet shows it: without the marks.
func plainText(s string) string {
	return mdInline.ReplaceAllString(mdLead.ReplaceAllString(s, "$1"), "")
}

func sourceLabel(src string) string {
	switch src {
	case protocol.SourceOCR:
		return "in a picture: "
	case protocol.SourceCaption:
		return "picture: "
	case protocol.SourceTranscript:
		return "said: "
	case protocol.SourceLink:
		return "link: "
	case protocol.SourceLabel:
		return "label: "
	}
	return ""
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
