package notes

import (
	"sort"
	"strings"

	"github.com/slastra/chit/internal/protocol"
)

// Labels is the snapshot's labels that still exist, by name.
func Labels(s *protocol.Snapshot) []protocol.Label {
	var out []protocol.Label
	for _, l := range s.Labels {
		if !l.Deleted {
			out = append(out, l)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// FindLabel resolves a label by name, as notes are found: exact, then a
// prefix, then a substring.
func FindLabel(s *protocol.Snapshot, query string) (protocol.Label, error) {
	return Match("label", query, Labels(s),
		func(l protocol.Label) string { return l.ID },
		func(l protocol.Label) string { return l.Name })
}

// LabelNamed is the label with exactly this name, whatever its case.
func LabelNamed(s *protocol.Snapshot, name string) (protocol.Label, bool) {
	for _, l := range Labels(s) {
		if strings.EqualFold(strings.TrimSpace(l.Name), strings.TrimSpace(name)) {
			return l, true
		}
	}
	return protocol.Label{}, false
}

// LabelsOf is the labels a note is filed under, by name. A label that has
// been deleted since is left out.
func LabelsOf(s *protocol.Snapshot, noteID string) []protocol.Label {
	on := map[string]bool{}
	for _, id := range StateOf(s, noteID).Labels {
		on[id] = true
	}
	var out []protocol.Label
	for _, l := range Labels(s) {
		if on[l.ID] {
			out = append(out, l)
		}
	}
	return out
}

// WithLabel is ids with id added, and WithoutLabel with it taken out: the
// whole list, since a note's labels are written as one value. Each reports
// whether anything changed.
func WithLabel(ids []string, id string) ([]string, bool) {
	for _, have := range ids {
		if have == id {
			return ids, false
		}
	}
	return append(append([]string{}, ids...), id), true
}

func WithoutLabel(ids []string, id string) ([]string, bool) {
	out := []string{}
	for _, have := range ids {
		if have != id {
			out = append(out, have)
		}
	}
	return out, len(out) != len(ids)
}

// NotesUnder counts the notes under each label, by label id, leaving out
// notes in the trash.
func NotesUnder(s *protocol.Snapshot) map[string]int {
	trashed := map[string]bool{}
	live := map[string]bool{}
	for _, n := range s.Notes {
		live[n.ID] = true
		trashed[n.ID] = n.Trashed != ""
	}
	count := map[string]int{}
	for _, st := range s.State {
		if !live[st.Note] || trashed[st.Note] {
			continue
		}
		for _, id := range st.Labels {
			count[id]++
		}
	}
	return count
}
