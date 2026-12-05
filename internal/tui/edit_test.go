package tui

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/slastra/chit/internal/hlc"
	"github.com/slastra/chit/internal/order"
	"github.com/slastra/chit/internal/protocol"
)

// edits is what the ops did, as "id.field=value" with the base when there
// is one, in order.
func edits(o *ops) []string {
	var out []string
	for _, op := range o.out {
		var v any
		json.Unmarshal(op.Value, &v)
		s := fmt.Sprintf("%s.%s=%v", op.ID, op.Field, v)
		if op.Base != "" {
			s += " base=" + op.Base
		}
		out = append(out, s)
	}
	return out
}

func list(items ...string) []protocol.Item {
	var out []protocol.Item
	key := ""
	for i, text := range items {
		key = order.After(key)
		it := protocol.Item{ID: fmt.Sprintf("i%d", i), Note: "n", Order: key, Clocks: protocol.Clocks{"text": fmt.Sprintf("c%d", i)}}
		it.Text, it.Checked = strings.CutPrefix(text, "x ")
		out = append(out, it)
	}
	return out
}

func TestRenderAndParseRoundTrip(t *testing.T) {
	n := protocol.Note{ID: "n", Kind: "list", Title: "Groceries"}
	items := list("milk", "x eggs", "dog food")
	items[2].Indent = 1
	text := render(n, items)
	want := "Groceries\n\n- [ ] milk\n- [x] eggs\n  - [ ] dog food\n"
	if text != want {
		t.Fatalf("render = %q", text)
	}
	d := parse(text, true)
	if d.title != "Groceries" || !reflect.DeepEqual(d.items, []draftItem{{"milk", false, 0}, {"eggs", true, 0}, {"dog food", false, 1}}) {
		t.Fatalf("parse = %+v", d)
	}
	// a text note
	tn := protocol.Note{ID: "t", Kind: "text", Title: "Vet", Body: "Happy Paws\n\n$185"}
	if d := parse(render(tn, nil), false); d.title != "Vet" || d.body != "Happy Paws\n\n$185" {
		t.Fatalf("text round trip = %+v", d)
	}
	// lines that aren't task lines are still items; blank ones are not
	d = parse("Trip\n\nswimsuits\n- boots\n\n* [X] cooler\n", true)
	if !reflect.DeepEqual(d.items, []draftItem{{"swimsuits", false, 0}, {"boots", false, 0}, {"cooler", true, 0}}) {
		t.Fatalf("loose lines = %+v", d.items)
	}
	// no blank line after the title: the body starts on the next line
	if d := parse("Title\nbody here", false); d.title != "Title" || d.body != "body here" {
		t.Fatalf("no blank line = %+v", d)
	}
}

func TestDiffSendsOnlyWhatChanged(t *testing.T) {
	n := protocol.Note{ID: "n", Kind: "list", Title: "Groceries", Clocks: protocol.Clocks{"title": "ct"}}
	items := list("milk", "eggs", "bread", "coffee")
	ids := 0
	newID := func() string { ids++; return fmt.Sprintf("new%d", ids) }

	// nothing changed: nothing sent
	o := &ops{clock: hlc.New("t")}
	diff(o, n, items, parse(render(n, items), true), false, newID)
	if len(o.out) != 0 {
		t.Fatalf("an unchanged note sent %v", edits(o))
	}

	// milk checked, eggs reworded, bread deleted, tea added after coffee,
	// jam added between oat milk and the rest, title changed
	o = &ops{clock: hlc.New("t")}
	d := parse("Shopping\n\n- [x] milk\n- [ ] jam\n- [ ] free-range eggs\n- [ ] coffee\n- [ ] tea\n", true)
	diff(o, n, items, d, false, newID)
	got := edits(o)
	want := []string{
		"n.title=Shopping base=ct",
		"i2.deleted=true",
		"i0.checked=true",
		"i1.text=free-range eggs base=c1",
		// new items: the note, the text, then a key between neighbors
		"new1.note=n", "new1.text=jam",
		"new2.note=n", "new2.text=tea",
	}
	for _, w := range want {
		found := false
		for _, g := range got {
			if g == w {
				found = true
			}
		}
		if !found {
			t.Errorf("missing %q in %v", w, got)
		}
	}
	// keys put the new items where their lines are
	key := map[string]string{}
	for _, op := range o.out {
		if op.Field == "order" {
			var k string
			json.Unmarshal(op.Value, &k)
			key[op.ID] = k
		}
	}
	if !(items[0].Order < key["new1"] && key["new1"] < items[1].Order) {
		t.Errorf("jam's key %q is not between milk %q and eggs %q", key["new1"], items[0].Order, items[1].Order)
	}
	if !(key["new2"] > items[3].Order) {
		t.Errorf("tea's key %q is not after coffee %q", key["new2"], items[3].Order)
	}
	for _, op := range o.out {
		if !hlc.Valid(op.HLC) {
			t.Errorf("op %s.%s has a bad clock %q", op.ID, op.Field, op.HLC)
		}
	}
}

func TestDiffTextAndNewNotes(t *testing.T) {
	n := protocol.Note{ID: "t", Kind: "text", Title: "Vet", Body: "Happy Paws\n", Clocks: protocol.Clocks{"body": "cb"}}
	o := &ops{clock: hlc.New("t")}
	diff(o, n, nil, draft{title: "Vet", body: "Happy Paws, $185"}, false, nil)
	if got := edits(o); !reflect.DeepEqual(got, []string{"t.body=Happy Paws, $185 base=cb"}) {
		t.Fatalf("text edit = %v", got)
	}
	// a trailing newline the editor adds is not an edit
	o = &ops{clock: hlc.New("t")}
	diff(o, n, nil, parse("Vet\n\nHappy Paws\n\n", false), false, nil)
	if len(o.out) != 0 {
		t.Fatalf("a trailing newline sent %v", edits(o))
	}

	// a new list
	ids := 0
	o = &ops{clock: hlc.New("t")}
	diff(o, protocol.Note{ID: "nn", Kind: "list"}, nil, parse("Trip\n\n- [ ] boots\n", true), true, func() string { ids++; return fmt.Sprintf("x%d", ids) })
	got := edits(o)
	if got[0] != "nn.kind=list" || got[1] != "nn.title=Trip" || !strings.HasPrefix(got[len(got)-1], "x1.order=") {
		t.Fatalf("new list = %v", got)
	}
	if !parse("\n\n", true).empty() || parse("x\n", false).empty() {
		t.Fatal("empty() is wrong")
	}
}

func TestDiffRewritesAndRemovals(t *testing.T) {
	n := protocol.Note{ID: "n", Kind: "list"}
	items := list("a", "b", "c")
	// a typo fixed, and one line between unchanged ones rewritten whole:
	// both are edits of the same item, not a delete and an add
	items = list("mlik", "a", "bread", "c")
	o := &ops{clock: hlc.New("t")}
	diff(o, n, items, parse("\n\n- [ ] milk\n- [ ] a\n- [ ] sourdough\n- [ ] c\n", true), false, func() string { return "new" })
	if got := edits(o); !reflect.DeepEqual(got, []string{"i0.text=milk base=c0", "i2.text=sourdough base=c2"}) {
		t.Fatalf("edits = %v", got)
	}
	// several unrelated lines replaced at once: deleted and added, not
	// paired by position
	items = list("a", "b", "c")
	o = &ops{clock: hlc.New("t")}
	diff(o, n, items, parse("\n\n- [ ] xyz\n- [ ] uvw\n", true), false, func() string { return "new" })
	var deleted, added int
	for _, e := range edits(o) {
		if strings.HasSuffix(e, "deleted=true") {
			deleted++
		}
		if strings.HasPrefix(e, "new.text=") {
			added++
		}
	}
	if deleted != 3 || added != 2 {
		t.Fatalf("unrelated replacement: %d deleted, %d added: %v", deleted, added, edits(o))
	}
	items = list("a", "b", "c")
	// all removed
	o = &ops{clock: hlc.New("t")}
	diff(o, n, items, parse("\n\n", true), false, nil)
	if got := edits(o); !reflect.DeepEqual(got, []string{"i0.deleted=true", "i1.deleted=true", "i2.deleted=true"}) {
		t.Fatalf("removal = %v", got)
	}
}
