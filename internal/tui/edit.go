package tui

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/slastra/chit/internal/hlc"
	"github.com/slastra/chit/internal/order"
	"github.com/slastra/chit/internal/protocol"
)

// A note opens in $EDITOR as plain text: the title on the first line, a
// blank line, then the body. A list's items are task lines, "- [ ] milk"
// and "- [x] eggs", two spaces in front for an indented one. On save the
// text is compared with the note as it was when the editor opened, and only
// what changed is sent. Free-text edits carry the clock of the text they
// started from, so if someone else changed it meanwhile the server joins
// the two edits instead of keeping only the later one.

type draft struct {
	title string
	body  string
	items []draftItem
}

type draftItem struct {
	text    string
	checked bool
	indent  int
}

// render is the editor text for a note and its items.
func render(n protocol.Note, items []protocol.Item) string {
	var b strings.Builder
	b.WriteString(n.Title)
	b.WriteString("\n\n")
	if n.Kind == "list" {
		for _, it := range items {
			if it.Indent > 0 {
				b.WriteString("  ")
			}
			if it.Checked {
				b.WriteString("- [x] ")
			} else {
				b.WriteString("- [ ] ")
			}
			b.WriteString(oneLine(it.Text))
			b.WriteString("\n")
		}
		return b.String()
	}
	b.WriteString(n.Body)
	if n.Body != "" && !strings.HasSuffix(n.Body, "\n") {
		b.WriteString("\n")
	}
	return b.String()
}

var taskLine = regexp.MustCompile(`^(\s*)[-*+]\s+\[([ xX])\]\s?(.*)$`)

// parse reads editor text back. A list's lines that aren't task lines are
// still items: "- milk" and "milk" both mean an open item.
func parse(text string, list bool) draft {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	title, rest, _ := strings.Cut(text, "\n")
	rest = strings.TrimPrefix(rest, "\n")
	d := draft{title: strings.TrimSpace(title)}
	if !list {
		d.body = strings.TrimRight(rest, "\n \t")
		return d
	}
	for _, line := range strings.Split(rest, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		it := draftItem{}
		if m := taskLine.FindStringSubmatch(line); m != nil {
			it.indent = indentOf(m[1])
			it.checked = m[2] != " "
			it.text = strings.TrimSpace(m[3])
		} else {
			lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			it.indent = indentOf(lead)
			it.text = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*+ "))
		}
		if it.text != "" {
			d.items = append(d.items, it)
		}
	}
	return d
}

func indentOf(lead string) int {
	if strings.Count(lead, " ")+4*strings.Count(lead, "\t") >= 2 {
		return 1
	}
	return 0
}

// empty reports whether a draft has nothing in it: a new note left blank
// is not made.
func (d draft) empty() bool { return d.title == "" && d.body == "" && len(d.items) == 0 }

// ops builds edits stamped by a clock.
type ops struct {
	clock *hlc.Clock
	out   []protocol.Op
}

func (o *ops) set(collection, id, field string, value any) {
	o.edit(collection, id, field, value, "")
}

// edit is a free-text write that started from the text whose clock is base.
func (o *ops) edit(collection, id, field string, value any, base string) {
	v, _ := json.Marshal(value)
	o.out = append(o.out, protocol.Op{Collection: collection, ID: id, Field: field, Value: v, HLC: o.clock.Now(), Base: base})
}

// diff is the edits that turn note n (with items, as they were when the
// editor opened) into d. For a new note, created is true and n carries the
// id and kind. newID makes ids for new items.
func diff(o *ops, n protocol.Note, items []protocol.Item, d draft, created bool, newID func() string) {
	if created {
		o.set(protocol.Notes, n.ID, "kind", n.Kind)
	}
	if d.title != n.Title {
		o.edit(protocol.Notes, n.ID, "title", d.title, n.Clocks["title"])
	}
	if n.Kind != "list" {
		if d.body != strings.TrimRight(n.Body, "\n \t") {
			o.edit(protocol.Notes, n.ID, "body", d.body, n.Clocks["body"])
		}
		return
	}

	// Match the lines to the items they were: unchanged text first (the
	// longest common run, in order), then, in each gap between matches, a
	// changed line pairs with the old item it plainly is ("eggs" became
	// "free-range eggs", "mlik" became "milk"), so a reworded item keeps
	// its id and its edit can merge. A gap of one old line and one new is
	// always an edit of that line. What is left over was deleted or added.
	oldText := make([]string, len(items))
	for i, it := range items {
		oldText[i] = oneLine(it.Text)
	}
	newText := make([]string, len(d.items))
	for i, it := range d.items {
		newText[i] = it.text
	}
	pairs := lcs(oldText, newText)
	pairs = append(pairs, [2]int{len(items), len(d.items)}) // a sentinel closes the last gap

	keys := make([]string, len(d.items)) // each line's order key once placed
	matched := make([]int, len(d.items)) // the old item each line is, or -1
	for i := range matched {
		matched[i] = -1
	}
	pi, pj := 0, 0
	for _, p := range pairs {
		used := map[int]bool{}
		if p[0]-pi == 1 && p[1]-pj == 1 {
			matched[pj], used[pi] = pi, true
		} else {
			// in order: each new line takes the likeliest old one after
			// the last taken
			last := pi - 1
			for j := pj; j < p[1]; j++ {
				for i := last + 1; i < p[0]; i++ {
					if similar(oldText[i], newText[j]) {
						matched[j], used[i], last = i, true, i
						break
					}
				}
			}
		}
		for i := pi; i < p[0]; i++ {
			if !used[i] {
				o.set(protocol.Items, items[i].ID, "deleted", true)
			}
		}
		if p[0] < len(items) {
			matched[p[1]] = p[0]
		}
		pi, pj = p[0]+1, p[1]+1
	}

	for j, it := range d.items {
		if i := matched[j]; i >= 0 {
			old := items[i]
			keys[j] = old.Order
			if it.text != oldText[i] {
				o.edit(protocol.Items, old.ID, "text", it.text, old.Clocks["text"])
			}
			if it.checked != old.Checked {
				o.set(protocol.Items, old.ID, "checked", it.checked)
			}
			if it.indent != old.Indent {
				o.set(protocol.Items, old.ID, "indent", it.indent)
			}
		}
	}
	// new lines take a key between their neighbors
	for j, it := range d.items {
		if matched[j] >= 0 {
			continue
		}
		prev := ""
		if j > 0 {
			prev = keys[j-1]
		}
		next := ""
		for k := j + 1; k < len(d.items); k++ {
			if keys[k] != "" {
				next = keys[k]
				break
			}
		}
		if next != "" && prev >= next {
			next = "" // out of order old keys (shouldn't happen); append instead
		}
		keys[j] = order.Between(prev, next)
		id := newID()
		o.set(protocol.Items, id, "note", n.ID)
		o.set(protocol.Items, id, "text", it.text)
		o.set(protocol.Items, id, "order", keys[j])
		if it.checked {
			o.set(protocol.Items, id, "checked", true)
		}
		if it.indent > 0 {
			o.set(protocol.Items, id, "indent", it.indent)
		}
	}
}

// similar reports whether two item texts are plainly the same item edited:
// one holds the other, or at least half their letters agree in order.
func similar(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	if a == "" || b == "" {
		return false
	}
	if strings.Contains(a, b) || strings.Contains(b, a) {
		return true
	}
	ra, rb := []rune(a), []rune(b)
	return 2*len(lcs(split(ra), split(rb))) >= len(ra)+len(rb)
}

func split(rs []rune) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = string(r)
	}
	return out
}

// lcs is the longest common subsequence of a and b, as index pairs in order.
func lcs(a, b []string) [][2]int {
	n, m := len(a), len(b)
	t := make([][]int, n+1)
	for i := range t {
		t[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if a[i] == b[j] {
				t[i][j] = t[i+1][j+1] + 1
			} else {
				t[i][j] = max(t[i+1][j], t[i][j+1])
			}
		}
	}
	var out [][2]int
	for i, j := 0, 0; i < n && j < m; {
		switch {
		case a[i] == b[j]:
			out = append(out, [2]int{i, j})
			i, j = i+1, j+1
		case t[i+1][j] >= t[i][j+1]:
			i++
		default:
			j++
		}
	}
	return out
}
