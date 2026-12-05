package notes

import (
	"reflect"
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

func TestLabels(t *testing.T) {
	s := &protocol.Snapshot{
		Notes: []protocol.Note{{ID: "a"}, {ID: "b", Trashed: "2026-12-01T00:00:00Z"}, {ID: "c"}},
		Labels: []protocol.Label{
			{ID: "r", Name: "Recipes"}, {ID: "h", Name: "home"}, {ID: "x", Name: "Old", Deleted: true}, {ID: "c", Name: "Car"},
		},
		State: []protocol.State{
			{Note: "a", Labels: []string{"r", "x"}}, {Note: "b", Labels: []string{"r"}}, {Note: "c", Labels: []string{"h", "r"}},
			{Note: "gone", Labels: []string{"h"}},
		},
	}
	names := func(ls []protocol.Label) (out []string) {
		for _, l := range ls {
			out = append(out, l.Name)
		}
		return out
	}
	// by name, whatever the case, without the deleted one
	if got := names(Labels(s)); !reflect.DeepEqual(got, []string{"Car", "home", "Recipes"}) {
		t.Errorf("Labels = %v", got)
	}
	if got := names(LabelsOf(s, "a")); !reflect.DeepEqual(got, []string{"Recipes"}) {
		t.Errorf("LabelsOf(a) = %v, want Recipes without the deleted label", got)
	}
	if l, err := FindLabel(s, "rec"); err != nil || l.ID != "r" {
		t.Errorf("FindLabel(rec) = %+v, %v", l, err)
	}
	if _, err := FindLabel(s, "old"); err == nil {
		t.Error("a deleted label was found")
	}
	if l, ok := LabelNamed(s, " HOME "); !ok || l.ID != "h" {
		t.Errorf("LabelNamed = %+v, %v", l, ok)
	}
	if _, ok := LabelNamed(s, "Hom"); ok {
		t.Error("LabelNamed matched part of a name")
	}
	// trashed notes and notes this device doesn't hold aren't counted
	if got := NotesUnder(s); got["r"] != 2 || got["h"] != 1 || got["c"] != 0 {
		t.Errorf("NotesUnder = %v", got)
	}

	ids := []string{"r"}
	if got, changed := WithLabel(ids, "h"); !changed || !reflect.DeepEqual(got, []string{"r", "h"}) || len(ids) != 1 {
		t.Errorf("WithLabel = %v, %v (ids now %v)", got, changed, ids)
	}
	if _, changed := WithLabel(ids, "r"); changed {
		t.Error("adding a label twice changed something")
	}
	if got, changed := WithoutLabel([]string{"r", "h"}, "r"); !changed || !reflect.DeepEqual(got, []string{"h"}) {
		t.Errorf("WithoutLabel = %v, %v", got, changed)
	}
	if got, changed := WithoutLabel(nil, "r"); changed || got == nil {
		t.Errorf("WithoutLabel(nil) = %v, %v: want an empty list, unchanged", got, changed)
	}
}
