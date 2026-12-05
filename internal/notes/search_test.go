package notes

import (
	"reflect"
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

func TestSearchLocal(t *testing.T) {
	s := &protocol.Snapshot{
		Notes: []protocol.Note{
			{ID: "a", Title: "Saturday", Body: "pick up the cake\nand candles"},
			{ID: "b", Title: "Cake", Body: "flour, sugar"},
			{ID: "c", Kind: "list", Title: "Groceries"},
			{ID: "d", Title: "Old cake plan", Trashed: "2026-12-01T00:00:00Z"},
			{ID: "e", Title: "Gone cake", Deleted: true},
		},
		Items: []protocol.Item{
			{ID: "i2", Note: "c", Text: "eggs", Order: "b"},
			{ID: "i1", Note: "c", Text: "oat milk", Order: "a"},
		},
		Labels: []protocol.Label{{ID: "l1", Name: "Kitchen"}},
		State:  []protocol.State{{Note: "c", Labels: []string{"l1"}}},
	}
	ids := func(q string) []string {
		out := []string{}
		for _, r := range Search(s, q).Results {
			out = append(out, r.Note)
		}
		return out
	}
	// title matches first; the trashed one is found, the deleted one is not
	if got := ids("cake"); !reflect.DeepEqual(got, []string{"b", "d", "a"}) {
		t.Errorf("cake = %v", got)
	}
	// part of a word, any case, words in any field
	if got := ids("ILK grocer"); !reflect.DeepEqual(got, []string{"c"}) {
		t.Errorf("ILK grocer = %v", got)
	}
	// a label's name finds its notes
	if got := ids("kitchen"); !reflect.DeepEqual(got, []string{"c"}) {
		t.Errorf("kitchen = %v", got)
	}
	if got := ids("cake eggs"); len(got) != 0 {
		t.Errorf("words from two notes = %v", got)
	}

	resp := Search(s, "candles")
	if resp.Mode != protocol.SearchLocal || !resp.Degraded || resp.DegradedReason != "offline" || len(resp.Missing) != 5 {
		t.Errorf("a local answer must say it is one: %+v", resp)
	}
	if m := resp.Results[0].Matches; len(m) != 1 || m[0].Source != protocol.SourceBody || m[0].Snippet != "and candles" {
		t.Errorf("matches = %+v", m)
	}
	if r := Search(s, "  ").Results; r == nil || len(r) != 0 {
		t.Errorf("an empty query = %v", r)
	}
	for _, r := range Search(s, "cake").Results {
		if r.Trashed != (r.Note == "d") {
			t.Errorf("trashed flag wrong on %s", r.Note)
		}
	}
}
