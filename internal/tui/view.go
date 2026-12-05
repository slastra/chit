package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/protocol"
)

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "chit"
	return v
}

func (m *model) render() string {
	if m.lib == nil {
		return "loading…"
	}
	h := m.bodyHeight()
	var body []string
	lw, nw := m.paneWidths()
	switch {
	case m.mode == modeHelp:
		body = m.helpLines(m.width, h)
	case m.narrow() && m.opened:
		body = m.noteLines(m.width, h)
	case m.narrow():
		body = m.listLines(m.width, h)
	default:
		list := m.listLines(lw, h)
		note := m.noteLines(nw, h)
		rule := m.th.rule.Render("│")
		body = make([]string, h)
		for i := range h {
			body[i] = list[i] + " " + rule + " " + note[i]
		}
	}
	if m.mode == modeLabels {
		body = m.overlayLabels(body)
	}
	return strings.Join(append(append([]string{m.header()}, body...), m.footer()), "\n")
}

// ---- header and footer ---------------------------------------------------

func (m *model) header() string {
	left := m.th.selected.Render(m.shelf.name(m.lib))
	count := 0
	for _, r := range m.rows {
		if r.note != "" {
			count++
		}
	}
	left += m.th.faint.Render(fmt.Sprintf("  %d", count))
	if m.mode == modeSearch {
		m.search.SetWidth(min(max(12, ansi.StringWidth(m.search.Value())+2), m.width/2))
		left += "   " + m.search.View()
	} else if m.query != "" {
		left += "   " + m.th.accent.Render("/ ") + m.query
	}
	if m.query != "" {
		left += "  " + m.th.faint.Render(m.searchNote())
	}
	return pad(m.fit(left+"  ", m.width-ansi.StringWidth(m.statusText())), m.width-ansi.StringWidth(m.statusText())) + m.statusText()
}

// searchNote says what the search covered.
func (m *model) searchNote() string {
	if m.served != m.query {
		return "searching…"
	}
	if m.server == nil {
		return "this device only"
	}
	switch {
	case m.server.Degraded:
		return "keywords only right now"
	case m.server.Mode == protocol.SearchHybrid:
		return "words and meaning"
	}
	return "words"
}

func (m *model) statusText() string {
	st := m.status
	switch {
	case st.Via == "":
		return ""
	case !st.Online && st.Pending > 0:
		return m.th.remind.Render(fmt.Sprintf("○ offline · %d waiting", st.Pending))
	case !st.Online:
		return m.th.faint.Render("○ offline")
	case st.Pending > 0:
		return m.th.faint.Render(fmt.Sprintf("● sending %d", st.Pending))
	}
	return m.th.faint.Render("● " + st.Via)
}

func (m *model) footer() string {
	if m.mode == modePrompt || m.mode == modeLabels {
		m.prompt.SetWidth(max(10, m.width-ansi.StringWidth(m.prompt.Prompt)-2))
		return m.prompt.View()
	}
	if m.flash != "" && time.Now().Before(m.flashUntil) {
		return m.fit(m.th.accent.Render(m.flash), m.width)
	}
	k := func(key, what string) string { return m.th.key.Render(key) + " " + m.th.faint.Render(what) }
	var parts []string
	if m.focus == focusNote {
		n, _ := m.note()
		if n.Kind == "list" {
			parts = append(parts, k("space", "check"), k("a", "add"), k("X", "remove"))
		}
		parts = append(parts, k("e", "edit"), k("esc", "back"))
	} else {
		parts = append(parts, k("/", "search"), k("enter", "open"), k("e", "edit"), k("n", "new"), k("tab", "shelf"))
	}
	if _, ok := m.suggestions[m.sel]; ok {
		parts = append(parts, k("y", "accept label"))
	}
	parts = append(parts, k("?", "keys"), k("q", "quit"))
	return m.fit(strings.Join(parts, "  "), m.width)
}

// ---- the list ------------------------------------------------------------

func (m *model) listLines(w, h int) []string {
	var out []string
	if len(m.rows) == 0 {
		msg := "Nothing here."
		if m.query != "" {
			msg = "No notes match."
		}
		out = append(out, "", "  "+m.th.faint.Render(msg))
	}
	f := found{}
	if m.query != "" {
		var server *protocol.SearchResponse
		if m.served == m.query {
			server = m.server
		}
		f = m.lib.results(m.shelf, m.local, server)
	}
	for i := m.listTop; i < len(m.rows) && len(out) < h; i++ {
		r := m.rows[i]
		if r.header != "" {
			if i > m.listTop {
				out = append(out, "")
			}
			out = append(out, "  "+m.th.faint.Bold(true).Render(r.header))
			continue
		}
		out = append(out, m.noteRow(r.note, w, f.matches[r.note])...)
	}
	for len(out) < h {
		out = append(out, "")
	}
	for i := range out {
		out[i] = pad(m.fit(out[i], w), w)
	}
	return out[:h]
}

func (m *model) noteRow(id string, w int, matches []protocol.SearchMatch) []string {
	n := m.lib.notes[id]
	sel := id == m.sel
	mark := "  "
	if sel {
		bar := m.th.accent
		if m.focus == focusNote {
			bar = m.th.faint
		}
		mark = bar.Render("▌") + " "
	}
	dot := "  "
	if c, ok := hue(n.Color); ok {
		dot = lipgloss.NewStyle().Foreground(c).Render("●") + " "
	}
	title := notes.Title(n)
	if n.Title == "" && strings.TrimSpace(n.Body) == "" && n.Kind != "list" {
		title = "Untitled"
	}
	ts := lipgloss.NewStyle()
	if sel && m.focus == focusList {
		ts = m.th.selected
	} else if m.lib.state[id].Pinned {
		ts = m.th.bold
	}
	meta := m.th.faint.Render(m.rowMeta(n))
	room := w - 4 - ansi.StringWidth(meta) - 1
	line1 := mark + dot + pad(m.fit(ts.Render(title), room), room) + " " + meta
	snip := m.lib.snippet(id, matches)
	if protocol.IsSensitive(n.Sensitive) && len(matches) == 0 {
		snip = "locked"
	}
	line2 := "    " + m.th.faint.Render(snip)
	return []string{line1, line2}
}

// rowMeta is the short facts at the end of a note's row.
func (m *model) rowMeta(n protocol.Note) string {
	var parts []string
	if n.Kind == "list" {
		done, all := 0, 0
		for _, it := range m.lib.items[n.ID] {
			all++
			if it.Checked {
				done++
			}
		}
		if all > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d", done, all))
		}
	}
	if k := len(m.lib.files[n.ID]); k > 0 {
		parts = append(parts, fmt.Sprintf("▣%d", k))
	}
	if t, ok := m.lib.reminderAt(n.ID); ok {
		parts = append(parts, "◷ "+shortWhen(t, time.Now()))
	}
	if len(m.lib.members[n.ID]) > 0 || n.Owner != m.cfg.Me {
		parts = append(parts, "shared")
	}
	if m.query != "" {
		if m.lib.state[n.ID].Archived {
			parts = append(parts, "archived")
		}
	}
	return strings.Join(parts, "  ")
}

// ---- the note ------------------------------------------------------------

func (m *model) noteLines(w, h int) []string {
	n, ok := m.note()
	if !ok {
		out := make([]string, h)
		if len(out) > 1 {
			out[1] = "  " + m.th.faint.Render("No note open. n makes one, N a list.")
		}
		for i := range out {
			out[i] = pad(out[i], w)
		}
		return out
	}
	lines, cursorLine := m.noteContent(n, w)
	// keep the item cursor in view; otherwise honor the scroll
	maxTop := max(0, len(lines)-h)
	if m.focus == focusNote && cursorLine >= 0 {
		if cursorLine < m.noteTop {
			m.noteTop = cursorLine
		}
		if cursorLine >= m.noteTop+h {
			m.noteTop = cursorLine - h + 1
		}
	}
	m.noteTop = max(0, min(m.noteTop, maxTop))
	out := lines[m.noteTop:]
	if len(out) > h {
		out = out[:h]
	}
	out = append([]string{}, out...)
	for len(out) < h {
		out = append(out, "")
	}
	for i := range out {
		out[i] = pad(out[i], w)
	}
	return out
}

// noteContent is every line of the open note, and which line the item
// cursor is on (-1 when there is none).
func (m *model) noteContent(n protocol.Note, w int) ([]string, int) {
	inner := max(10, w-2)
	var out []string
	add := func(s ...string) { out = append(out, s...) }
	wrap := func(s string, width int) []string { return strings.Split(ansi.Wrap(s, width, " -"), "\n") }

	title := n.Title
	if title == "" {
		title = notes.Title(n)
	}
	add(prefix(" ", wrap(m.th.title.Render(title), inner))...)

	var meta []string
	for _, l := range m.lib.labelsOf(n.ID) {
		meta = append(meta, m.th.label.Render("#"+l.Name))
	}
	if t, ok := m.lib.reminderAt(n.ID); ok {
		meta = append(meta, m.th.remind.Render("◷ "+t.Local().Format("Mon Jan 2 15:04")))
	}
	if p := m.sharedLine(n); p != "" {
		meta = append(meta, m.th.faint.Render(p))
	}
	switch {
	case protocol.IsSensitive(n.Sensitive):
		meta = append(meta, m.th.warn.Render("locked: kept away from AI"))
	case n.Trashed != "":
		meta = append(meta, m.th.faint.Render("in the trash"))
	case m.lib.state[n.ID].Archived:
		meta = append(meta, m.th.faint.Render("archived"))
	}
	if len(meta) > 0 {
		add(prefix(" ", wrap(strings.Join(meta, "  "), inner))...)
	}
	if sg, ok := m.suggestions[n.ID]; ok {
		if s := m.suggestionLine(sg); s != "" {
			add(" " + s)
		}
	}
	add("")

	cursorLine := -1
	if n.Kind == "list" {
		items := m.shown(n.ID)
		shownDone := false
		for i, it := range items {
			if it.Checked && !shownDone {
				shownDone = true
				done := len(items) - i
				add("", " "+m.th.faint.Render(fmt.Sprintf("%d checked", done)))
			}
			box := "☐ "
			text := m.links(it.Text)
			if it.Checked {
				box = "☑ "
				text = m.th.checked.Render(oneLine(it.Text))
			}
			indent := ""
			if it.Indent > 0 {
				indent = "   "
			}
			cur := "  "
			if m.focus == focusNote && i == m.itemCur {
				cur = m.th.accent.Render("›") + " "
				cursorLine = len(out)
			}
			body := wrap(box+text, inner-2-len(indent))
			for j, l := range body {
				if j == 0 {
					add(cur + indent + l)
				} else {
					add("  " + indent + "  " + l)
				}
			}
		}
		if len(items) == 0 {
			add(" " + m.th.faint.Render("Empty list. a adds an item."))
		}
	} else if body := strings.TrimRight(n.Body, "\n"); body != "" {
		for _, para := range strings.Split(body, "\n") {
			add(prefix(" ", wrap(m.links(para), inner))...)
		}
	}

	// pictures, then other files
	var others []protocol.Attachment
	for _, a := range m.lib.files[n.ID] {
		if !pictureOf(a) {
			others = append(others, a)
			continue
		}
		add("")
		add(m.pictureLines(a, inner)...)
	}
	if len(others) > 0 {
		add("")
		for _, a := range others {
			add(" " + m.th.faint.Render("▤ "+a.Name+" · "+size(a.Size)))
		}
	}
	add("", " "+m.th.faint.Render(m.editedLine(n)))
	return out, cursorLine
}

func (m *model) pictureLines(a protocol.Attachment, w int) []string {
	caption := a.Name
	if strings.HasPrefix(a.Type, "video/") {
		caption = "▶ " + a.Name
		if a.Duration > 0 {
			caption += " · " + clock(a.Duration)
		}
	}
	p := m.pics[a.ID]
	switch {
	case !m.cfg.Images:
		return []string{" " + m.th.faint.Render("▣ "+caption)}
	case p == nil || p.loading:
		return []string{" " + m.th.faint.Render("▣ "+caption+" · loading")}
	case p.failed != "":
		return []string{" " + m.th.faint.Render("▣ "+caption+" · "+p.failed)}
	case p.cols == 0:
		return []string{" " + m.th.faint.Render("▣ "+caption)}
	}
	out := prefix(" ", placeholders(p.id, p.cols, p.rows))
	if strings.HasPrefix(a.Type, "video/") || !strings.HasPrefix(a.Name, "Drawing, ") {
		out = append(out, " "+m.th.faint.Render(m.fit(caption, w)))
	}
	return out
}

func (m *model) suggestionLine(sg protocol.Suggestion) string {
	what := ""
	if l, ok := m.lib.byLabel[sg.Label]; ok {
		what = "Label as " + m.th.label.Render("#"+l.Name) + "?"
	} else if sg.Name != "" {
		what = "New label " + m.th.label.Render("#"+sg.Name) + "?"
	} else {
		return ""
	}
	return m.th.accent.Render("✦ ") + what + m.th.faint.Render("  y yes · Y no · L pick")
}

func (m *model) sharedLine(n protocol.Note) string {
	if n.Owner != m.cfg.Me {
		if name := m.people[n.Owner]; name != "" {
			return "from " + name
		}
		return "shared with you"
	}
	var with []string
	for _, mb := range m.lib.members[n.ID] {
		if name := m.people[mb.User]; name != "" {
			with = append(with, name)
		}
	}
	if len(with) == 0 {
		return ""
	}
	return "with " + strings.Join(with, ", ")
}

func (m *model) editedLine(n protocol.Note) string {
	t, ok := parseStamp(n.Updated)
	if !ok {
		return ""
	}
	return "edited " + ago(t, time.Now())
}

// links styles each link and makes it a terminal hyperlink: Kitty opens it
// on a click.
func (m *model) links(s string) string {
	return urlPattern.ReplaceAllStringFunc(s, func(u string) string {
		trail := ""
		for strings.ContainsAny(u[len(u)-1:], ".,;:!?") {
			trail = u[len(u)-1:] + trail
			u = u[:len(u)-1]
		}
		return ansi.SetHyperlink(u) + m.th.link.Render(u) + ansi.ResetHyperlink() + trail
	})
}

// ---- overlays ------------------------------------------------------------

func (m *model) overlayLabels(body []string) []string {
	n, _ := m.note()
	choices, canMake := m.labelChoices()
	on := map[string]bool{}
	for _, id := range m.lib.state[n.ID].Labels {
		on[id] = true
	}
	var lines []string
	lines = append(lines, m.th.title.Render("Labels for "+notes.Title(n)), "")
	for i, l := range choices {
		box := "☐ "
		if on[l.ID] {
			box = "☑ "
		}
		line := box + l.Name
		if i == m.labelCur {
			line = m.th.selected.Render("› " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	if canMake {
		line := "+ make #" + strings.TrimSpace(m.prompt.Value())
		if m.labelCur == len(choices) {
			line = m.th.selected.Render("› " + line)
		} else {
			line = "  " + line
		}
		lines = append(lines, line)
	}
	if len(choices) == 0 && !canMake {
		lines = append(lines, m.th.faint.Render("  No labels yet. Type a name to make one."))
	}
	lines = append(lines, "", m.th.faint.Render("enter toggles · esc closes"))
	return overlay(body, lines, m.width, m.th)
}

func (m *model) helpLines(w, h int) []string {
	k := func(key, what string) string { return pad(m.th.key.Render(key), 14) + what }
	lines := []string{
		m.th.title.Render("Keys"), "",
		k("j k ↓ ↑", "move"), k("enter l →", "open the note"), k("esc h ←", "back to the list"),
		k("/", "search: words, and meaning when the server can"),
		k("tab 1-4", "shelves: Notes, Reminders, Archive, Trash, then labels"),
		k("n  N", "new note, new list (in your editor)"), k("e", "edit in your editor"),
		k("space enter", "check an item"), k("a", "add items to a list"), k("X", "remove the item"),
		k("p", "pin"), k("A", "archive"), k("d", "trash, or restore from the Trash"),
		k("L", "labels"), k("r", "reminder"), k("s", "sensitive: keep away from AI"),
		k("y  Y", "accept or dismiss a suggested label"), k("o", "open the note's first link"),
		k("R", "reload"), k("q", "quit"), "", m.th.faint.Render("any key closes this"),
	}
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = pad(m.fit("  "+lines[i], w), w)
		} else {
			out[i] = pad("", w)
		}
	}
	return out
}

// overlay draws a box of lines centered over the body.
func overlay(body, lines []string, w int, th theme) []string {
	inner := 0
	for _, l := range lines {
		inner = max(inner, ansi.StringWidth(l))
	}
	inner = min(inner+2, w-4)
	box := strings.Split(lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(th.faint.GetForeground()).
		Padding(0, 1).Width(inner+4).Render(strings.Join(lines, "\n")), "\n")
	top := max(0, (len(body)-len(box))/2)
	left := max(0, (w-ansi.StringWidth(box[0]))/2)
	out := append([]string{}, body...)
	for i, l := range box {
		if top+i >= len(out) {
			break
		}
		row := out[top+i]
		out[top+i] = ansi.Truncate(row, left, "") + l + ansi.TruncateLeft(row, left+ansi.StringWidth(l), "")
	}
	return out
}

// ---- helpers -------------------------------------------------------------

// fit cuts a styled string to w columns.
func (m *model) fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	if ansi.StringWidth(s) <= w {
		return s
	}
	return ansi.Truncate(s, w, "…")
}

func pad(s string, w int) string {
	if d := w - ansi.StringWidth(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func prefix(p string, lines []string) []string {
	for i := range lines {
		lines[i] = p + lines[i]
	}
	return lines
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n>>10)
	}
	return fmt.Sprintf("%d B", n)
}

func clock(sec float64) string {
	s := int(sec + 0.5)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// shortWhen is a reminder's time as a row shows it: the time today, the
// weekday within a week, else the date.
func shortWhen(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	switch {
	case t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return t.Format("15:04")
	case t.After(now) && t.Sub(now) < 6*24*time.Hour:
		return t.Format("Mon 15:04")
	case t.Year() == now.Year():
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2 2006")
}

func ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 7*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
	return t.Local().Format("Jan 2, 2006")
}
