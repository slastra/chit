package tui

import (
	"fmt"
	"image/color"
	"regexp"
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
	status := m.statusText()
	room := m.width - ansi.StringWidth(status) - 1
	left := ""
	if mark := m.picLines("mark"); len(mark) == 1 {
		left = mark[0] + " "
	} else {
		left = m.th.accent.Bold(true).Render("chit") + " "
	}
	if m.mode == modeSearch || m.query != "" {
		left += m.th.activePill(m.shelf.name(m.lib)) + "  " + m.th.accent.Render(m.th.icons.search) + " "
		if m.mode == modeSearch {
			m.search.Prompt = ""
			m.search.SetWidth(min(max(12, ansi.StringWidth(m.search.Value())+2), m.width/2))
			left += m.search.View()
		} else {
			left += m.query
		}
		if m.query != "" {
			left += "  " + m.th.faint.Render(m.searchNote())
		}
	} else {
		left += m.tabs(room - ansi.StringWidth(left))
	}
	return pad(m.fit(left, room), room) + " " + status
}

// tabs are the shelves, the current one a pill. When they don't all fit,
// the strip slides to keep the current one in view.
func (m *model) tabs(room int) string {
	var parts []string
	cur := 0
	all := m.lib.shelves()
	for i, sh := range all {
		name := sh.name(m.lib)
		if sh.kind == shelfLabel {
			name = name[1:]
			if i > 0 && all[i-1].kind != shelfLabel {
				parts = append(parts, m.th.faint.Render("·"))
			}
		}
		if sh == m.shelf {
			cur = len(parts)
			parts = append(parts, m.th.activePill(name))
		} else {
			parts = append(parts, m.th.faint.Render(" "+name+" "))
		}
	}
	start := 0
	for {
		s := strings.Join(parts[start:], " ")
		if ansi.StringWidth(s) <= room || start >= cur {
			return s
		}
		start++
	}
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
	st, ic := m.status, m.th.icons
	switch {
	case st.Via == "":
		return ""
	case !st.Online && st.Pending > 0:
		return m.th.remind.Render(fmt.Sprintf("%s offline · %d waiting", ic.offline, st.Pending))
	case !st.Online:
		return m.th.remind.Render(ic.offline) + m.th.faint.Render(" offline")
	case st.Pending > 0:
		return m.th.accent.Render(ic.online) + m.th.faint.Render(fmt.Sprintf(" sending %d", st.Pending))
	}
	return m.th.ok.Render(ic.online) + m.th.faint.Render(" "+st.Via)
}

func (m *model) footer() string {
	if m.mode == modePrompt || m.mode == modeLabels {
		m.prompt.SetWidth(max(10, m.width-ansi.StringWidth(m.prompt.Prompt)-2))
		return m.prompt.View()
	}
	if m.flash != "" && time.Now().Before(m.flashUntil) {
		return m.fit(m.th.accent.Render("✦ ")+m.flash, m.width)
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
		parts = append(parts, k("y", "take the label"))
	}
	parts = append(parts, k("?", "keys"), k("q", "quit"))
	return m.fit(strings.Join(parts, "   "), m.width)
}

// ---- the list ------------------------------------------------------------

// thumbCols is how wide a row's thumbnail is: two rows tall, about square.
func (m *model) thumbCols() int {
	if m.cellW <= 0 {
		return 4
	}
	return max(2, (2*m.cellH+m.cellW/2)/m.cellW)
}

// thumbRoom is the space at the end of each row kept for a thumbnail, so
// the rows' facts line up whether or not a note has a picture.
func (m *model) thumbRoom() int {
	if !m.cfg.Images {
		return 0
	}
	return m.thumbCols() + 1
}

func (m *model) listLines(w, h int) []string {
	var out []string
	if len(m.rows) == 0 {
		msg := "Nothing here."
		if m.query != "" {
			msg = "No notes match."
		}
		out = append(out, "", "   "+m.th.faint.Render(msg))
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
			head := "   " + m.th.faint.Bold(true).Render(r.header) + " "
			out = append(out, head+m.th.rule.Render(strings.Repeat("─", max(0, w-ansi.StringWidth(head)-1))))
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

// noteRow is a note's two lines: a colored edge, its title and facts, then
// a snippet; a thumbnail of its first picture at the end. The selected row
// sits on a band of the accent.
func (m *model) noteRow(id string, w int, matches []protocol.SearchMatch) []string {
	n := m.lib.notes[id]
	sel := id == m.sel
	var band color.Color
	if sel {
		band = m.th.band
		if m.focus == focusNote {
			band = m.th.dimBand
		}
	}
	on := func(s lipgloss.Style) lipgloss.Style {
		if band != nil {
			return s.Background(band)
		}
		return s
	}
	plain := on(lipgloss.NewStyle())
	inner := w - m.thumbRoom()

	// the left edge: a bar when there's no band to show the selection,
	// then the note's color
	mark := plain.Render(" ")
	if sel && band == nil {
		mark = m.th.accent.Render("▌")
	}
	edge := plain.Render(" ")
	if c, ok := hue(n.Color); ok {
		edge = on(lipgloss.NewStyle().Foreground(c)).Render("▎")
	}

	title := notes.Title(n)
	if n.Title == "" && strings.TrimSpace(n.Body) == "" && n.Kind != "list" {
		title = "Untitled"
	}
	ts := lipgloss.NewStyle()
	switch {
	case sel && m.focus == focusList:
		ts = m.th.selected
	case sel, m.lib.state[id].Pinned:
		ts = m.th.bold
	}
	meta := m.rowMeta(n)
	room := inner - 3 - ansi.StringWidth(meta) - 2
	t := ansi.Truncate(title, max(0, room), "…")
	line1 := mark + edge + plain.Render(" ") + on(ts).Render(t) +
		plain.Render(strings.Repeat(" ", max(1, inner-3-ansi.StringWidth(t)-ansi.StringWidth(meta)-1))) +
		on(m.th.faint).Render(meta) + plain.Render(" ")

	snip := m.lib.snippet(id, matches)
	if protocol.IsSensitive(n.Sensitive) && len(matches) == 0 {
		snip = "locked"
	}
	snip = ansi.Truncate(snip, max(0, inner-4), "…")
	line2 := plain.Render("   ") + on(m.th.faint).Render(snip) + plain.Render(strings.Repeat(" ", max(0, inner-3-ansi.StringWidth(snip))))

	lines := []string{line1, line2}
	if room := m.thumbRoom(); room > 0 {
		thumb := []string{"", ""}
		if a, ok := m.firstPicture(id); ok {
			if t := m.picLines(a.ID + "/thumb"); len(t) > 0 {
				copy(thumb, t)
			}
		}
		for i := range lines {
			lines[i] = pad(lines[i], inner) + " " + pad(thumb[i], room-1)
		}
	}
	return lines
}

// rowMeta is the short facts at the end of a note's row.
func (m *model) rowMeta(n protocol.Note) string {
	ic := m.th.icons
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
			parts = append(parts, progress(done, all)+fmt.Sprintf(" %d/%d", done, all))
		}
	}
	var pics, other int
	for _, a := range m.lib.files[n.ID] {
		if pictureOf(a) {
			pics++
		} else {
			other++
		}
	}
	if pics > 1 || (pics == 1 && !m.cfg.Images) {
		parts = append(parts, fmt.Sprintf("%s %d", ic.picture, pics))
	}
	if other > 0 {
		parts = append(parts, fmt.Sprintf("%s %d", ic.file, other))
	}
	if t, ok := m.lib.reminderAt(n.ID); ok {
		parts = append(parts, ic.remind+" "+shortWhen(t, time.Now()))
	}
	if len(m.lib.members[n.ID]) > 0 || n.Owner != m.cfg.Me {
		parts = append(parts, ic.shared)
	}
	if protocol.IsSensitive(n.Sensitive) {
		parts = append(parts, ic.lock)
	}
	if m.query != "" && m.lib.state[n.ID].Archived {
		parts = append(parts, "archived")
	}
	return strings.Join(parts, "  ")
}

// progress is a list's done share as five segments.
func progress(done, all int) string {
	n := (done*5 + all/2) / all
	return strings.Repeat("▰", n) + strings.Repeat("▱", 5-n)
}

func (m *model) firstPicture(id string) (protocol.Attachment, bool) {
	for _, a := range m.lib.files[id] {
		if pictureOf(a) {
			return a, true
		}
	}
	return protocol.Attachment{}, false
}

// visibleNotes are the notes whose rows are on screen.
func (m *model) visibleNotes() []string {
	var out []string
	lines := 0
	for i := m.listTop; i < len(m.rows) && lines < m.bodyHeight(); i++ {
		lines += m.rowLines(i)
		if m.rows[i].note != "" {
			out = append(out, m.rows[i].note)
		}
	}
	return out
}

// ---- the note ------------------------------------------------------------

func (m *model) noteLines(w, h int) []string {
	n, ok := m.note()
	if !ok {
		return m.emptyPane(w, h)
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
	out := append([]string{}, lines[m.noteTop:min(len(lines), m.noteTop+h)]...)
	for len(out) < h {
		out = append(out, "")
	}
	for i := range out {
		out[i] = pad(m.fit(out[i], w), w)
	}
	return out
}

// emptyPane is the note pane with nothing open: the mark, and what to do.
func (m *model) emptyPane(w, h int) []string {
	var block []string
	if mark := m.picLines("mark-full"); len(mark) > 0 {
		block = append(block, mark...)
		block = append(block, "")
	}
	block = append(block, m.th.faint.Render("No note open."), m.th.faint.Render("n makes one, N a list."))
	out := make([]string, h)
	top := max(0, (h-len(block))/2)
	for i, l := range block {
		if top+i < h {
			out[top+i] = strings.Repeat(" ", max(0, (w-ansi.StringWidth(l))/2)) + l
		}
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
	ic := m.th.icons
	var out []string
	add := func(s ...string) { out = append(out, s...) }

	title := n.Title
	if title == "" {
		title = notes.Title(n)
	}
	add(prefix(" ", wrap(m.th.title.Render(title), inner))...)
	ruleStyle := m.th.rule
	if c, ok := hue(n.Color); ok {
		ruleStyle = lipgloss.NewStyle().Foreground(c)
	}
	add(" " + ruleStyle.Render(strings.Repeat("─", min(inner, max(12, ansi.StringWidth(title)+2)))))

	var pills []string
	for _, l := range m.lib.labelsOf(n.ID) {
		pills = append(pills, m.th.pill(ic.label+" "+l.Name, m.th.label))
	}
	if t, ok := m.lib.reminderAt(n.ID); ok {
		pills = append(pills, m.th.pill(ic.remind+" "+t.Local().Format("Mon Jan 2 15:04"), m.th.remind))
	}
	if p := m.sharedLine(n); p != "" {
		pills = append(pills, m.th.pill(ic.shared+" "+p, m.th.faint))
	}
	switch {
	case protocol.IsSensitive(n.Sensitive):
		pills = append(pills, m.th.pill(ic.lock+" kept away from AI", m.th.warn))
	case n.Trashed != "":
		pills = append(pills, m.th.pill("in the trash", m.th.faint))
	case m.lib.state[n.ID].Archived:
		pills = append(pills, m.th.pill("archived", m.th.faint))
	}
	if len(pills) > 0 {
		add(" " + strings.Join(pills, " "))
	}
	if sg, ok := m.suggestions[n.ID]; ok {
		if s := m.suggestionLine(sg); s != "" {
			add("", " "+s)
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
				head := fmt.Sprintf(" %d checked ", len(items)-i)
				add("", m.th.faint.Render(head)+m.th.rule.Render(strings.Repeat("─", max(0, inner-ansi.StringWidth(head)))))
			}
			cur := m.focus == focusNote && i == m.itemCur
			if cur {
				cursorLine = len(out)
			}
			add(m.itemLines(it, inner, cur)...)
		}
		if len(items) == 0 {
			add(" " + m.th.faint.Render("Empty list. a adds an item."))
		}
	} else if body := strings.TrimRight(n.Body, "\n"); body != "" {
		for _, line := range strings.Split(body, "\n") {
			add(m.bodyLines(line, inner)...)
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
			add(" " + m.th.faint.Render(ic.file+" "+a.Name+" · "+size(a.Size)))
		}
	}
	if e := m.editedLine(n); e != "" {
		add("", " "+m.th.faint.Render(e))
	}
	return out, cursorLine
}

// itemLines draws one checklist item, on the accent band when the cursor
// is on it.
func (m *model) itemLines(it protocol.Item, inner int, cur bool) []string {
	ic := m.th.icons
	var band color.Color
	if cur {
		band = m.th.band
	}
	on := func(s lipgloss.Style) lipgloss.Style {
		if band != nil {
			return s.Background(band)
		}
		return s
	}
	indent := ""
	if it.Indent > 0 {
		indent = "   "
	}
	box, boxStyle, textStyle := ic.open, m.th.faint, lipgloss.NewStyle()
	if it.Checked {
		box, boxStyle, textStyle = ic.done, m.th.ok.Faint(true), m.th.checked
	}
	if cur {
		boxStyle = m.th.accent
	}
	lead := 1 + len(indent) + 2
	var out []string
	for j, l := range wrap(oneLine(it.Text), inner-lead) {
		first := on(lipgloss.NewStyle()).Render(" " + indent)
		if j == 0 {
			first += on(boxStyle).Render(box) + on(lipgloss.NewStyle()).Render(" ")
		} else {
			first += on(lipgloss.NewStyle()).Render("  ")
		}
		text := m.links(l)
		if cur || it.Checked {
			text = on(textStyle).Render(l)
		}
		line := first + text
		if band != nil {
			line += on(lipgloss.NewStyle()).Render(strings.Repeat(" ", max(0, inner+1-ansi.StringWidth(line))))
		}
		out = append(out, line)
	}
	return out
}

func wrap(s string, width int) []string {
	return strings.Split(ansi.Wrap(s, max(1, width), " -"), "\n")
}

var (
	mdHeading = regexp.MustCompile(`^(#{1,3})\s+(.*)$`)
	mdTask    = regexp.MustCompile(`^(\s*)[-*+]\s+\[([ xX])\]\s+(.*)$`)
	mdBullet  = regexp.MustCompile(`^(\s*)[-*+•]\s+(.*)$`)
	mdBold    = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	mdCode    = regexp.MustCompile("`([^`]+)`")
)

// bodyLines draws one line of a text note, with the little Markdown people
// type anyway: headings, bullets, task lines, **bold** and `code`.
func (m *model) bodyLines(line string, inner int) []string {
	ic := m.th.icons
	inline := func(s string) string {
		s = m.links(s)
		s = mdBold.ReplaceAllStringFunc(s, func(x string) string { return m.th.bold.Render(mdBold.FindStringSubmatch(x)[1]) })
		return mdCode.ReplaceAllStringFunc(s, func(x string) string { return m.th.accent.Render(mdCode.FindStringSubmatch(x)[1]) })
	}
	hang := func(lead, text string) []string {
		lw := ansi.StringWidth(lead)
		ls := wrap(text, inner-lw)
		for i := range ls {
			if i == 0 {
				ls[i] = lead + ls[i]
			} else {
				ls[i] = strings.Repeat(" ", lw) + ls[i]
			}
		}
		return ls
	}
	switch {
	case mdHeading.MatchString(line):
		g := mdHeading.FindStringSubmatch(line)
		st := m.th.bold
		if len(g[1]) == 1 {
			st = m.th.selected
		}
		return hang(" ", st.Render(g[2]))
	case mdTask.MatchString(line):
		g := mdTask.FindStringSubmatch(line)
		if g[2] == " " {
			return hang(" "+g[1]+m.th.faint.Render(ic.open)+" ", inline(g[3]))
		}
		return hang(" "+g[1]+m.th.ok.Faint(true).Render(ic.done)+" ", m.th.checked.Render(g[3]))
	case mdBullet.MatchString(line):
		g := mdBullet.FindStringSubmatch(line)
		return hang(" "+g[1]+m.th.accent.Render("•")+" ", inline(g[2]))
	}
	return hang(" ", inline(line))
}

// picLines are the lines that draw picture key, placed: nil until it is.
func (m *model) picLines(key string) []string {
	p := m.pics[key]
	if !m.cfg.Images || p == nil || !p.sent || p.cols == 0 {
		return nil
	}
	return placeholders(p.id, p.cols, p.rows)
}

func (m *model) pictureLines(a protocol.Attachment, w int) []string {
	ic := m.th.icons
	caption := ic.picture + " " + a.Name
	if strings.HasPrefix(a.Type, "video/") {
		caption = ic.video + " " + a.Name
		if a.Duration > 0 {
			caption += " · " + clock(a.Duration)
		}
	}
	p := m.pics[a.ID+"/full"]
	switch {
	case !m.cfg.Images:
		return []string{" " + m.th.faint.Render(caption)}
	case p == nil || p.loading:
		return []string{" " + m.th.faint.Render(caption+" · loading")}
	case p.failed != "":
		return []string{" " + m.th.faint.Render(caption+" · "+p.failed)}
	}
	lines := m.picLines(a.ID + "/full")
	if lines == nil {
		return []string{" " + m.th.faint.Render(caption)}
	}
	out := prefix(" ", lines)
	if strings.HasPrefix(a.Type, "video/") || !strings.HasPrefix(a.Name, "Drawing, ") {
		out = append(out, " "+m.th.faint.Render(m.fit(caption, w)))
	}
	return out
}

func (m *model) suggestionLine(sg protocol.Suggestion) string {
	what := ""
	if l, ok := m.lib.byLabel[sg.Label]; ok {
		what = "Label as " + m.th.pill(m.th.icons.label+" "+l.Name, m.th.label) + " ?"
	} else if sg.Name != "" {
		what = "New label " + m.th.pill(m.th.icons.label+" "+sg.Name, m.th.label) + " ?"
	} else {
		return ""
	}
	return m.th.accent.Render("✦ ") + what + m.th.faint.Render("   y yes · Y no · L pick")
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
	ic := m.th.icons
	choices, canMake := m.labelChoices()
	on := map[string]bool{}
	for _, id := range m.lib.state[n.ID].Labels {
		on[id] = true
	}
	var lines []string
	lines = append(lines, m.th.title.Render("Labels")+m.th.faint.Render(" · "+notes.Title(n)), "")
	for i, l := range choices {
		box := m.th.faint.Render(ic.open)
		if on[l.ID] {
			box = m.th.ok.Render(ic.done)
		}
		name := l.Name
		if i == m.labelCur {
			name = m.th.selected.Render(name)
		}
		lines = append(lines, box+" "+name)
	}
	if canMake {
		line := "+ make " + strings.TrimSpace(m.prompt.Value())
		if m.labelCur == len(choices) {
			line = m.th.selected.Render(line)
		}
		lines = append(lines, line)
	}
	if len(choices) == 0 && !canMake {
		lines = append(lines, m.th.faint.Render("No labels yet. Type a name to make one."))
	}
	lines = append(lines, "", m.th.faint.Render("↑↓ move · enter toggles · esc closes"))
	return overlay(body, lines, m.width, m.th)
}

func (m *model) helpLines(w, h int) []string {
	k := func(key, what string) string { return pad(m.th.key.Render(key), 14) + m.th.faint.Render(what) }
	groups := [][]string{
		{m.th.title.Render("Moving"), k("j k ↓ ↑", "move"), k("enter l →", "open the note"), k("esc h ←", "back to the list"),
			k("tab 1-4", "shelves, then labels"), k("/", "search: words, and meaning"), k("R", "reload"), k("q", "quit")},
		{m.th.title.Render("Writing"), k("n  N", "new note, new list"), k("e", "edit in your editor"),
			k("space enter", "check an item"), k("a", "add items to a list"), k("X", "remove the item")},
		{m.th.title.Render("Filing"), k("p", "pin"), k("A", "archive"), k("d", "trash, or restore"), k("L", "labels"),
			k("r", "reminder"), k("s", "keep away from AI"), k("y  Y", "take or turn down a label"), k("o", "open the first link")},
	}
	var lines []string
	if mark := m.picLines("mark"); len(mark) == 1 {
		lines = append(lines, mark[0]+" "+m.th.title.Render("chit")+m.th.faint.Render(" · keys"), "")
	} else {
		lines = append(lines, m.th.title.Render("chit")+m.th.faint.Render(" · keys"), "")
	}
	// side by side when there's room, else one under another
	colW := 46
	if w >= 3*colW+6 {
		for r := 0; ; r++ {
			row, any := "", false
			for _, g := range groups {
				cell := ""
				if r < len(g) {
					cell, any = g[r], true
				}
				row += pad(cell, colW)
			}
			if !any {
				break
			}
			lines = append(lines, row)
		}
	} else {
		for _, g := range groups {
			lines = append(lines, g...)
			lines = append(lines, "")
		}
	}
	lines = append(lines, "", m.th.faint.Render("any key closes this"))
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
	border := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1).Width(inner + 4)
	if th.accentColor != nil {
		border = border.BorderForeground(th.accentColor)
	}
	box := strings.Split(border.Render(strings.Join(lines, "\n")), "\n")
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
