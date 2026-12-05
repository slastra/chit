package notes

import (
	"sort"
	"strings"

	"github.com/slastra/chit/internal/protocol"
)

// LocalMissing is what a search of a device's own copy cannot look in:
// everything the server reads out of links and files, and meaning.
var LocalMissing = []string{
	protocol.SourceLink, protocol.SourceOCR, protocol.SourceCaption,
	protocol.SourceTranscript, protocol.SourceSemantic,
}

// Search searches a snapshot the way the app searches its own copy: every
// word must be somewhere on the note (its title, text, items or label
// names), as typed, anywhere in a word. It is the answer when the server
// can't be reached, and says so: mode local, degraded.
//
// Notes whose title matched come first, then the rest, each group in the
// snapshot's order. Trashed notes are flagged, as the server flags them.
func Search(s *protocol.Snapshot, query string) *protocol.SearchResponse {
	resp := &protocol.SearchResponse{
		Results: []protocol.SearchResult{}, Mode: protocol.SearchLocal,
		Degraded: true, DegradedReason: "offline", Missing: LocalMissing,
	}
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return resp
	}
	labelName := map[string]string{}
	for _, l := range s.Labels {
		labelName[l.ID] = l.Name
	}
	for _, n := range s.Notes {
		if n.Deleted {
			continue
		}
		var items, labels []string
		for _, it := range sortedByOrder(ItemsOf(s, n.ID)) {
			items = append(items, it.Text)
		}
		for _, id := range StateOf(s, n.ID).Labels {
			if name := labelName[id]; name != "" {
				labels = append(labels, name)
			}
		}
		fields := []struct {
			source string
			lines  []string
		}{
			{protocol.SourceTitle, []string{n.Title}},
			{protocol.SourceBody, strings.Split(n.Body, "\n")},
			{protocol.SourceItems, items},
			{protocol.SourceLabel, labels},
		}
		var all []string
		for _, f := range fields {
			all = append(all, f.lines...)
		}
		whole := strings.ToLower(strings.Join(all, "\n"))
		every := true
		for _, w := range words {
			if !strings.Contains(whole, w) {
				every = false
				break
			}
		}
		if !every {
			continue
		}
		r := protocol.SearchResult{Note: n.ID, Trashed: n.Trashed != "", Matches: []protocol.SearchMatch{}}
		for _, f := range fields {
			if line, ok := firstWith(f.lines, words); ok {
				r.Matches = append(r.Matches, protocol.SearchMatch{Source: f.source, Snippet: clip(line, 80)})
				if f.source == protocol.SourceTitle {
					r.Score = 1
				}
			}
		}
		resp.Results = append(resp.Results, r)
	}
	sort.SliceStable(resp.Results, func(i, j int) bool { return resp.Results[i].Score > resp.Results[j].Score })
	return resp
}

// firstWith is the first line holding any of the words.
func firstWith(lines, words []string) (string, bool) {
	for _, line := range lines {
		low := strings.ToLower(line)
		for _, w := range words {
			if strings.Contains(low, w) {
				return line, true
			}
		}
	}
	return "", false
}

func clip(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

func sortedByOrder(items []protocol.Item) []protocol.Item {
	out := append([]protocol.Item(nil), items...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Order < out[j].Order })
	return out
}
