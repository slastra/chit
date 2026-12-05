package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"

	"github.com/slastra/chit/internal/config"
	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/order"
	"github.com/slastra/chit/internal/protocol"
)

type focus int

const (
	focusList focus = iota
	focusNote
)

type mode int

const (
	modeBrowse mode = iota
	modeSearch
	modePrompt
	modeLabels
	modeHelp
)

// narrowAt is the width below which one pane shows at a time.
const narrowAt = 90

type model struct {
	cfg    Config
	src    Source
	th     theme
	lib    *library
	people map[string]string
	seq    int64

	width, height int
	cellW, cellH  int

	shelf  shelf
	search textinput.Model
	query  string
	local  *protocol.SearchResponse
	server *protocol.SearchResponse // for query, when it answered
	served string                   // the query server answers

	rows    []row
	sel     string
	listTop int

	focus   focus
	opened  bool // narrow: the note fills the screen
	itemCur int
	noteTop int

	mode       mode
	prompt     textinput.Model
	promptKind string // "item" or "remind"
	labelCur   int

	suggestions map[string]protocol.Suggestion
	pics        map[string]*picture
	nextPic     uint32

	status     Status
	flash      string
	flashUntil time.Time
	reloadGen  int
	searchGen  int
	pendingSel string // a new note to select once it arrives

	// drawn is set once the first frame is up. Kitty keeps a placement on
	// the screen it was made on, so nothing is sent before the program has
	// moved to the alternate screen.
	drawn bool
}

type row struct {
	header string
	note   string
}

func newModel(cfg Config, snap *protocol.Snapshot) *model {
	si := textinput.New()
	si.Prompt = "/ "
	si.Placeholder = "search"
	pi := textinput.New()
	m := &model{
		cfg: cfg, src: cfg.Source, th: newTheme(cfg.Accent, cfg.NerdIcons), people: map[string]string{},
		search: si, prompt: pi, suggestions: map[string]protocol.Suggestion{},
		pics: map[string]*picture{}, nextPic: uint32(time.Now().UnixNano()%9000) + 1000,
		width: 100, height: 30, cellW: 9, cellH: 18,
	}
	m.pics["mark"] = stillPicture(m.nextPic+1, markPNG)
	m.pics["mark-full"] = stillPicture(m.nextPic+2, markFullPNG)
	m.nextPic += 2
	m.setSnapshot(snap)
	return m
}

// ---- messages ------------------------------------------------------------

type (
	snapMsg struct {
		snap *protocol.Snapshot
		err  error
	}
	changedMsg struct{}
	drawnMsg   struct{}
	reloadMsg  struct{ gen int }
	peopleMsg  []protocol.Person
	statusMsg  Status
	statusTick struct{}
	searchTick struct{ gen int }
	serverMsg  struct {
		q    string
		resp *protocol.SearchResponse
		err  error
	}
	opsMsg struct {
		resp *protocol.OpsResponse
		err  error
		done string // what to say when it worked
	}
	suggestionsMsg struct {
		resp *protocol.SuggestionsResponse
		err  error
	}
	editedMsg struct {
		session editSession
		err     error
	}
)

type editSession struct {
	path    string
	note    protocol.Note
	items   []protocol.Item
	created bool
	label   string // a new note on a label's shelf takes that label
}

// ---- commands ------------------------------------------------------------

func (m *model) loadSnapshot() tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		s, err := src.Snapshot(ctx)
		return snapMsg{s, err}
	}
}

func (m *model) loadPeople() tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		ps, _ := src.People(ctx)
		return peopleMsg(ps)
	}
}

func (m *model) loadStatus() tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return statusMsg(src.Status(ctx))
	}
}

func (m *model) loadSuggestions() tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		r, err := src.Suggestions(ctx)
		return suggestionsMsg{r, err}
	}
}

func every(d time.Duration, msg tea.Msg) tea.Cmd {
	return tea.Tick(d, func(time.Time) tea.Msg { return msg })
}

// send applies edits, then reloads. done is said when they all applied.
func (m *model) send(o *ops, done string) tea.Cmd {
	if len(o.out) == 0 {
		return nil
	}
	src, batch := m.src, o.out
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		r, err := src.Ops(ctx, batch)
		return opsMsg{resp: r, err: err, done: done}
	}
}

func (m *model) newOps() *ops { return &ops{clock: m.cfg.Clock} }

func (m *model) say(s string) {
	m.flash, m.flashUntil = s, time.Now().Add(4*time.Second)
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(m.loadPeople(), m.loadStatus(), m.loadSuggestions(), every(3*time.Second, statusTick{}),
		tea.RequestBackgroundColor, every(60*time.Millisecond, drawnMsg{}))
}

// ---- state ---------------------------------------------------------------

func (m *model) setSnapshot(s *protocol.Snapshot) {
	if s == nil {
		return
	}
	for _, n := range s.Notes {
		for _, h := range n.Clocks {
			m.cfg.Clock.Observe(h)
		}
	}
	for _, it := range s.Items {
		for _, h := range it.Clocks {
			m.cfg.Clock.Observe(h)
		}
	}
	for _, st := range s.State {
		for _, h := range st.Clocks {
			m.cfg.Clock.Observe(h)
		}
	}
	m.lib = newLibrary(s)
	m.seq = s.Seq
	if m.shelf.kind == shelfLabel {
		if _, ok := m.lib.byLabel[m.shelf.label]; !ok {
			m.shelf = shelf{}
		}
	}
	if m.query != "" {
		m.local = notes.Search(s, m.query)
	}
	m.layoutRows()
}

// layoutRows works out the list: the shelf's sections, or a search's
// results. The selection stays on its note when it can.
func (m *model) layoutRows() {
	var rows []row
	if strings.TrimSpace(m.query) != "" {
		var server *protocol.SearchResponse
		if m.served == m.query {
			server = m.server
		}
		f := m.lib.results(m.shelf, m.local, server)
		for _, id := range f.notes {
			rows = append(rows, row{note: id})
		}
	} else {
		for _, sec := range m.lib.browse(m.shelf, time.Now()) {
			if sec.title != "" {
				rows = append(rows, row{header: sec.title})
			}
			for _, id := range sec.notes {
				rows = append(rows, row{note: id})
			}
		}
	}
	m.rows = rows
	if m.pendingSel != "" && m.lib.notes[m.pendingSel].ID != "" {
		m.sel, m.pendingSel = m.pendingSel, ""
	}
	if m.index(m.sel) < 0 {
		m.sel = ""
		for _, r := range rows {
			if r.note != "" {
				m.sel = r.note
				break
			}
		}
		m.itemCur, m.noteTop = 0, 0
	}
	m.clampItem()
	m.scrollList()
}

func (m *model) index(id string) int {
	if id == "" {
		return -1
	}
	for i, r := range m.rows {
		if r.note == id {
			return i
		}
	}
	return -1
}

// move steps the selection by d notes, skipping headers.
func (m *model) move(d int) {
	var noteRows []string
	for _, r := range m.rows {
		if r.note != "" {
			noteRows = append(noteRows, r.note)
		}
	}
	if len(noteRows) == 0 {
		return
	}
	i := slices.Index(noteRows, m.sel)
	i = max(0, min(len(noteRows)-1, i+d))
	if noteRows[i] != m.sel {
		m.sel, m.itemCur, m.noteTop = noteRows[i], 0, 0
	}
	m.scrollList()
}

// rowLines is how many lines each row takes: a heading one (plus a gap
// above all but the first), a note two.
func (m *model) rowLines(i int) int {
	if m.rows[i].header != "" {
		if i == 0 {
			return 1
		}
		return 2
	}
	return 2
}

// scrollList keeps the selected row in view.
func (m *model) scrollList() {
	h := m.bodyHeight()
	i := m.index(m.sel)
	if i < 0 {
		m.listTop = 0
		return
	}
	// a heading just above the selection comes into view with it
	top := i
	if top > 0 && m.rows[top-1].header != "" {
		top--
	}
	if top < m.listTop {
		m.listTop = top
	}
	for m.listTop < i {
		lines := 0
		for k := m.listTop; k <= i; k++ {
			lines += m.rowLines(k)
		}
		if lines <= h {
			break
		}
		m.listTop++
	}
}

func (m *model) bodyHeight() int { return max(1, m.height-2) }

func (m *model) narrow() bool { return m.width < narrowAt }

func (m *model) note() (protocol.Note, bool) {
	n, ok := m.lib.notes[m.sel]
	return n, ok && m.sel != ""
}

// shown is the note's items in the order the pane draws them: open ones,
// then checked ones.
func (m *model) shown(id string) []protocol.Item {
	var open, done []protocol.Item
	for _, it := range m.lib.items[id] {
		if it.Checked {
			done = append(done, it)
		} else {
			open = append(open, it)
		}
	}
	return append(open, done...)
}

func (m *model) clampItem() {
	n := len(m.shown(m.sel))
	m.itemCur = max(0, min(m.itemCur, n-1))
}

func (m *model) owns(n protocol.Note) bool { return n.Owner == m.cfg.Me }

func (m *model) canEdit(n protocol.Note) bool {
	if m.owns(n) {
		return true
	}
	for _, mb := range m.lib.members[n.ID] {
		if mb.User == m.cfg.Me {
			return mb.Role == "editor"
		}
	}
	return false
}

// ---- update --------------------------------------------------------------

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmds []tea.Cmd
	switch msg := msg.(type) {
	case drawnMsg:
		m.drawn = true
	case tea.BackgroundColorMsg:
		m.th.setBackground(msg.Color)
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.measureCells()
		m.scrollList()
	case snapMsg:
		if msg.err != nil {
			m.say("couldn't load notes: " + msg.err.Error())
		} else {
			m.setSnapshot(msg.snap)
		}
	case changedMsg:
		m.reloadGen++
		gen := m.reloadGen
		cmds = append(cmds, every(120*time.Millisecond, reloadMsg{gen}))
	case reloadMsg:
		if msg.gen == m.reloadGen {
			cmds = append(cmds, m.loadSnapshot())
		}
	case peopleMsg:
		m.people = notes.Names(msg)
	case statusTick:
		cmds = append(cmds, m.loadStatus(), every(3*time.Second, statusTick{}))
		if time.Now().Second() < 3 { // about once a minute
			cmds = append(cmds, m.loadSuggestions())
		}
	case statusMsg:
		m.status = Status(msg)
	case suggestionsMsg:
		if msg.err == nil && msg.resp != nil {
			m.suggestions = map[string]protocol.Suggestion{}
			if msg.resp.Available && msg.resp.Enabled {
				for _, s := range msg.resp.Suggestions {
					m.suggestions[s.Note] = s
				}
			}
		}
	case searchTick:
		if msg.gen == m.searchGen && strings.TrimSpace(m.query) != "" {
			cmds = append(cmds, m.askServer(m.query))
		}
	case serverMsg:
		if msg.q == m.query {
			m.served, m.server = msg.q, msg.resp
			if msg.err != nil {
				m.server = nil
			}
			m.layoutRows()
		}
	case opsMsg:
		switch {
		case msg.err != nil:
			m.say("couldn't save: " + msg.err.Error())
		default:
			var refused []string
			for _, r := range msg.resp.Results {
				if r.Error != "" {
					refused = append(refused, r.Error)
				}
			}
			if len(refused) > 0 {
				m.say(refused[0])
			} else if msg.done != "" {
				m.say(msg.done)
			}
		}
		cmds = append(cmds, m.loadSnapshot())
	case editedMsg:
		cmds = append(cmds, m.finishEdit(msg))
	case pictureMsg:
		p := m.pics[msg.key]
		if p != nil {
			p.loading = false
			if msg.err != nil {
				p.failed = msg.err.Error()
			} else {
				p.w, p.h, p.png = msg.w, msg.h, msg.png
			}
		}
	case tea.KeyPressMsg:
		cmds = append(cmds, m.key(msg))
	}
	cmds = append(cmds, m.syncPictures())
	return m, tea.Batch(cmds...)
}

func (m *model) measureCells() {
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil || ws.Xpixel == 0 || ws.Col == 0 || ws.Row == 0 {
		return
	}
	m.cellW, m.cellH = int(ws.Xpixel)/int(ws.Col), int(ws.Ypixel)/int(ws.Row)
}

func (m *model) askServer(q string) tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		r, err := src.Search(ctx, q)
		return serverMsg{q: q, resp: r, err: err}
	}
}

// setQuery searches this device's copy at once, and the server once
// typing pauses.
func (m *model) setQuery(q string) tea.Cmd {
	if q == m.query {
		return nil
	}
	m.query = q
	m.searchGen++
	if strings.TrimSpace(q) == "" {
		m.local, m.server, m.served = nil, nil, ""
		m.layoutRows()
		return nil
	}
	m.local = notes.Search(m.lib.snap, q)
	m.layoutRows()
	gen := m.searchGen
	return every(250*time.Millisecond, searchTick{gen})
}

// ---- pictures ------------------------------------------------------------

// paneWidths are the list's and the note's widths, side by side or alone.
func (m *model) paneWidths() (list, note int) {
	if m.narrow() {
		return m.width, m.width
	}
	list = max(30, min(48, m.width*2/5))
	return list, m.width - list - 3
}

// pictureBox is the most cells a picture may take in the note pane.
func (m *model) pictureBox() (cols, rows int) {
	_, nw := m.paneWidths()
	return max(1, nw-2), max(4, m.bodyHeight()*3/5)
}

// syncPictures makes sure what the screen shows is on its way to Kitty and
// placed at the size it is drawn: the mark, the open note's pictures, and a
// thumbnail for each note in view that has one.
func (m *model) syncPictures() tea.Cmd {
	if !m.cfg.Images || !m.drawn {
		return nil
	}
	var cmds []tea.Cmd
	want := func(key string, maxCols, maxRows int, load func() tea.Cmd) {
		p := m.pics[key]
		if p == nil {
			if load == nil {
				return
			}
			m.nextPic++
			m.pics[key] = &picture{id: m.nextPic, loading: true}
			cmds = append(cmds, load())
			return
		}
		cols, rows := fit(p.w, p.h, m.cellW, m.cellH, maxCols, maxRows)
		switch {
		case p.png != nil:
			// the picture and its placement in one write, in that order:
			// a placement that reaches Kitty first is refused
			p.cols, p.rows, p.sent = cols, rows, true
			cmds = append(cmds, tea.Raw(transmit(p.id, p.png)+place(p.id, cols, rows)))
			p.png = nil
		case p.sent && (cols != p.cols || rows != p.rows):
			p.cols, p.rows = cols, rows
			cmds = append(cmds, tea.Raw(place(p.id, cols, rows)))
		}
	}

	want("mark", 2, 1, nil)
	n, open := m.note()
	if !open {
		want("mark-full", 16, 8, nil)
	}
	if open {
		maxCols, maxRows := m.pictureBox()
		for _, a := range m.lib.files[n.ID] {
			if pictureOf(a) {
				a := a
				want(a.ID+"/full", maxCols, maxRows, func() tea.Cmd { return loadPicture(m.src, a, false, a.ID+"/full") })
			}
		}
	}
	if !(m.narrow() && m.opened) {
		for _, id := range m.visibleNotes() {
			if a, ok := m.firstPicture(id); ok {
				want(a.ID+"/thumb", m.thumbCols(), 2, func() tea.Cmd { return loadPicture(m.src, a, true, a.ID+"/thumb") })
			}
		}
	}
	return tea.Batch(cmds...)
}

func (m *model) forgetPictures() string {
	var b strings.Builder
	for _, p := range m.pics {
		if p.sent {
			b.WriteString(forget(p.id))
		}
	}
	return b.String()
}

// ---- keys ----------------------------------------------------------------

func (m *model) key(k tea.KeyPressMsg) tea.Cmd {
	s := k.String()
	if s == "ctrl+c" {
		return m.quit()
	}
	switch m.mode {
	case modeHelp:
		m.mode = modeBrowse
		return nil
	case modeSearch:
		return m.searchKey(k)
	case modePrompt:
		return m.promptKey(k)
	case modeLabels:
		return m.labelsKey(k)
	}

	n, hasNote := m.note()
	inNote := m.focus == focusNote
	switch s {
	case "q":
		return m.quit()
	case "?":
		m.mode = modeHelp
	case "/":
		m.mode = modeSearch
		m.search.SetValue(m.query)
		m.search.CursorEnd()
		return m.search.Focus()
	case "esc":
		switch {
		case inNote:
			m.focus, m.opened = focusList, false
		case m.query != "":
			return m.setQuery("")
		}
	case "tab", "shift+tab", "1", "2", "3", "4":
		m.stepShelf(s)
	case "j", "down":
		if inNote {
			m.stepInNote(1)
		} else {
			m.move(1)
		}
	case "k", "up":
		if inNote {
			m.stepInNote(-1)
		} else {
			m.move(-1)
		}
	case "g", "home":
		if inNote {
			m.itemCur, m.noteTop = 0, 0
		} else {
			m.move(-len(m.rows))
		}
	case "G", "end":
		if inNote {
			m.itemCur = len(m.shown(m.sel)) - 1
			m.noteTop = 1 << 20
		} else {
			m.move(len(m.rows))
		}
	case "ctrl+d", "pgdown":
		if inNote {
			m.noteTop += m.bodyHeight() / 2
		} else {
			m.move(m.bodyHeight() / 4)
		}
	case "ctrl+u", "pgup":
		if inNote {
			m.noteTop = max(0, m.noteTop-m.bodyHeight()/2)
		} else {
			m.move(-m.bodyHeight() / 4)
		}
	case "enter", "l", "right":
		if !hasNote {
			return nil
		}
		if inNote && s == "enter" && n.Kind == "list" {
			return m.toggleItem(n)
		}
		m.focus, m.opened = focusNote, true
	case "h", "left":
		m.focus, m.opened = focusList, false
	case "space":
		if hasNote && inNote && n.Kind == "list" {
			return m.toggleItem(n)
		}
	case "n", "N":
		kind := "text"
		if s == "N" {
			kind = "list"
		}
		return m.edit(protocol.Note{ID: config.NewID(), Kind: kind, Owner: m.cfg.Me}, true)
	case "R", "ctrl+r":
		return tea.Batch(m.loadSnapshot(), m.loadSuggestions())
	}
	if !hasNote {
		return nil
	}
	switch s {
	case "e":
		if !m.canEdit(n) {
			m.say("you can view this note, not edit it")
			return nil
		}
		return m.edit(n, false)
	case "a":
		if n.Kind != "list" {
			m.say("a adds to a list; e edits this note")
			return nil
		}
		if !m.canEdit(n) {
			m.say("you can view this list, not edit it")
			return nil
		}
		return m.ask("item", "Add to "+notes.Title(n)+": ", "")
	case "X":
		return m.deleteItem(n)
	case "p":
		pin := !m.lib.state[n.ID].Pinned
		o := m.newOps()
		o.set(protocol.NoteState, n.ID, "pinned", pin)
		o.set(protocol.NoteState, n.ID, "order", "")
		return m.send(o, map[bool]string{true: "pinned", false: "unpinned"}[pin])
	case "A":
		arch := !m.lib.state[n.ID].Archived
		o := m.newOps()
		o.set(protocol.NoteState, n.ID, "archived", arch)
		if arch {
			o.set(protocol.NoteState, n.ID, "pinned", false)
		}
		return m.send(o, map[bool]string{true: "archived", false: "back in Notes"}[arch])
	case "d":
		if !m.owns(n) {
			m.say("only the note's owner can put it in the trash")
			return nil
		}
		o := m.newOps()
		if n.Trashed == "" {
			o.set(protocol.Notes, n.ID, "trashed", time.Now().UTC().Format(time.RFC3339))
			return m.send(o, "in the trash (d again on the Trash shelf restores it)")
		}
		o.set(protocol.Notes, n.ID, "trashed", "")
		return m.send(o, "restored")
	case "s":
		o := m.newOps()
		switch {
		case !protocol.IsSensitive(n.Sensitive):
			o.set(protocol.Notes, n.ID, "sensitive", protocol.SensitiveUser)
			return m.send(o, "marked sensitive: kept away from AI")
		case !m.owns(n):
			m.say("only the owner can unlock a sensitive note")
			return nil
		case n.Sensitive == protocol.SensitiveUser:
			o.set(protocol.Notes, n.ID, "sensitive", "")
		default:
			o.set(protocol.Notes, n.ID, "sensitive", protocol.SensitiveOff)
		}
		return m.send(o, "unlocked")
	case "r":
		cur := ""
		if t, ok := m.lib.reminderAt(n.ID); ok {
			cur = t.Local().Format("2006-01-02 15:04")
		}
		return m.ask("remind", "Remind me (17:30, 2h, tomorrow 9:00; empty clears): ", cur)
	case "L":
		m.mode, m.labelCur = modeLabels, 0
		m.prompt.Prompt, m.prompt.Placeholder = "Label: ", "type to filter or make one"
		m.prompt.SetValue("")
		return m.prompt.Focus()
	case "y", "Y":
		sg, ok := m.suggestions[n.ID]
		if !ok {
			return nil
		}
		delete(m.suggestions, n.ID)
		if s == "Y" {
			return m.answer(sg, protocol.SuggestionDismissed, "")
		}
		return m.acceptSuggestion(n, sg)
	case "o":
		if u := firstLink(n, m.lib.items[n.ID]); u != "" {
			return openURL(u)
		}
		m.say("no link in this note")
	}
	return nil
}

func (m *model) quit() tea.Cmd {
	if seq := m.forgetPictures(); seq != "" {
		return tea.Sequence(tea.Raw(seq), tea.Quit)
	}
	return tea.Quit
}

func (m *model) stepShelf(key string) {
	all := m.lib.shelves()
	i := slices.Index(all, m.shelf)
	switch key {
	case "tab":
		i = (i + 1) % len(all)
	case "shift+tab":
		i = (i - 1 + len(all)) % len(all)
	default:
		i = int(key[0] - '1')
	}
	m.shelf = all[i]
	m.sel, m.focus, m.opened = "", focusList, false
	if m.query != "" {
		m.local = notes.Search(m.lib.snap, m.query)
	}
	m.layoutRows()
}

// stepInNote moves the item cursor in a list, or scrolls a text note.
func (m *model) stepInNote(d int) {
	n, _ := m.note()
	if n.Kind == "list" && len(m.lib.items[n.ID]) > 0 {
		m.itemCur += d
		m.clampItem()
		return
	}
	m.noteTop = max(0, m.noteTop+d)
}

func (m *model) toggleItem(n protocol.Note) tea.Cmd {
	items := m.shown(n.ID)
	if len(items) == 0 {
		return nil
	}
	if !m.canEdit(n) {
		m.say("you can view this list, not edit it")
		return nil
	}
	it := items[m.itemCur]
	o := m.newOps()
	o.set(protocol.Items, it.ID, "checked", !it.Checked)
	return m.send(o, "")
}

func (m *model) deleteItem(n protocol.Note) tea.Cmd {
	items := m.shown(n.ID)
	if m.focus != focusNote || n.Kind != "list" || len(items) == 0 {
		return nil
	}
	if !m.canEdit(n) {
		m.say("you can view this list, not edit it")
		return nil
	}
	it := items[m.itemCur]
	o := m.newOps()
	o.set(protocol.Items, it.ID, "deleted", true)
	return m.send(o, "removed “"+oneLine(it.Text)+"”")
}

// ---- prompts -------------------------------------------------------------

func (m *model) ask(kind, prompt, value string) tea.Cmd {
	m.mode, m.promptKind = modePrompt, kind
	m.prompt.Prompt, m.prompt.Placeholder = prompt, ""
	m.prompt.SetValue(value)
	m.prompt.CursorEnd()
	return m.prompt.Focus()
}

func (m *model) promptKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.mode = modeBrowse
		m.prompt.Blur()
		return nil
	case "enter":
		v := strings.TrimSpace(m.prompt.Value())
		n, ok := m.note()
		if !ok {
			m.mode = modeBrowse
			return nil
		}
		switch m.promptKind {
		case "item":
			if v == "" {
				m.mode = modeBrowse
				m.prompt.Blur()
				return nil
			}
			// the prompt stays open for the next item
			m.prompt.SetValue("")
			last := ""
			for _, it := range m.lib.items[n.ID] {
				last = max(last, it.Order)
			}
			id := config.NewID()
			o := m.newOps()
			o.set(protocol.Items, id, "note", n.ID)
			o.set(protocol.Items, id, "text", v)
			o.set(protocol.Items, id, "order", order.After(last))
			return m.send(o, "added “"+v+"” (enter for another, esc when done)")
		case "remind":
			m.mode = modeBrowse
			m.prompt.Blur()
			o := m.newOps()
			if v == "" {
				o.set(protocol.NoteState, n.ID, "reminder", "")
				return m.send(o, "reminder cleared")
			}
			at, err := m.cfg.ParseWhen(v, time.Now())
			if err != nil {
				m.say(err.Error())
				return nil
			}
			o.set(protocol.NoteState, n.ID, "reminder", at.UTC().Format(time.RFC3339))
			o.set(protocol.NoteState, n.ID, "reminder_done", false)
			return m.send(o, "reminder set for "+at.Format("Mon Jan 2 15:04"))
		}
	}
	var cmd tea.Cmd
	m.prompt, cmd = m.prompt.Update(k)
	return cmd
}

func (m *model) searchKey(k tea.KeyPressMsg) tea.Cmd {
	switch k.String() {
	case "esc":
		m.mode = modeBrowse
		m.search.Blur()
		return m.setQuery("")
	case "enter":
		m.mode = modeBrowse
		m.search.Blur()
		return nil
	case "down", "ctrl+n":
		m.move(1)
		return nil
	case "up", "ctrl+p":
		m.move(-1)
		return nil
	}
	var cmd tea.Cmd
	m.search, cmd = m.search.Update(k)
	return tea.Batch(cmd, m.setQuery(m.search.Value()))
}

// labelChoices are the labels the picker offers for the typed filter, and
// whether it also offers to make one by that name.
func (m *model) labelChoices() ([]protocol.Label, bool) {
	q := strings.ToLower(strings.TrimSpace(m.prompt.Value()))
	var out []protocol.Label
	exact := false
	for _, l := range m.lib.labels {
		name := strings.ToLower(l.Name)
		if q == "" || strings.Contains(name, q) {
			out = append(out, l)
		}
		if name == q {
			exact = true
		}
	}
	return out, q != "" && !exact
}

func (m *model) labelsKey(k tea.KeyPressMsg) tea.Cmd {
	n, ok := m.note()
	choices, canMake := m.labelChoices()
	total := len(choices)
	if canMake {
		total++
	}
	switch k.String() {
	case "esc":
		m.mode = modeBrowse
		m.prompt.Blur()
		return nil
	case "down", "ctrl+n", "tab":
		m.labelCur = min(total-1, m.labelCur+1)
		return nil
	case "up", "ctrl+p", "shift+tab":
		m.labelCur = max(0, m.labelCur-1)
		return nil
	case "enter", "space":
		if !ok || total == 0 || (k.String() == "space" && m.labelCur >= len(choices)) {
			break
		}
		ids := m.lib.state[n.ID].Labels
		o := m.newOps()
		var done string
		if m.labelCur < len(choices) {
			l := choices[m.labelCur]
			if slices.Contains(ids, l.ID) {
				ids, _ = notes.WithoutLabel(ids, l.ID)
				done = "took off #" + l.Name
			} else {
				ids, _ = notes.WithLabel(ids, l.ID)
				done = "filed under #" + l.Name
			}
		} else {
			name := strings.TrimSpace(m.prompt.Value())
			id := config.NewID()
			o.set(protocol.Labels, id, "name", name)
			ids, _ = notes.WithLabel(ids, id)
			done = "made #" + name
			m.prompt.SetValue("")
		}
		o.set(protocol.NoteState, n.ID, "labels", ids)
		return m.send(o, done)
	}
	var cmd tea.Cmd
	m.prompt, cmd = m.prompt.Update(k)
	m.labelCur = 0
	return cmd
}

// ---- suggestions ---------------------------------------------------------

func (m *model) answer(sg protocol.Suggestion, status, label string) tea.Cmd {
	src := m.src
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = src.AnswerSuggestion(ctx, sg.ID, status, label)
		return nil
	}
}

func (m *model) acceptSuggestion(n protocol.Note, sg protocol.Suggestion) tea.Cmd {
	o := m.newOps()
	id := sg.Label
	name := ""
	if l, ok := m.lib.byLabel[id]; ok {
		name = l.Name
	} else {
		// a new name, unless a label by it has been made since
		id, name = "", sg.Name
		if l, ok := notes.LabelNamed(m.lib.snap, sg.Name); ok {
			id = l.ID
		}
		if id == "" {
			id = config.NewID()
			o.set(protocol.Labels, id, "name", sg.Name)
		}
	}
	if name == "" {
		m.say("that label is gone")
		return m.answer(sg, protocol.SuggestionDismissed, "")
	}
	ids, _ := notes.WithLabel(m.lib.state[n.ID].Labels, id)
	o.set(protocol.NoteState, n.ID, "labels", ids)
	return tea.Batch(m.send(o, "filed under #"+name), m.answer(sg, protocol.SuggestionAccepted, id))
}

// ---- the editor ----------------------------------------------------------

// edit opens a note in the editor; the program waits until it closes.
func (m *model) edit(n protocol.Note, created bool) tea.Cmd {
	items := m.lib.items[n.ID]
	f, err := os.CreateTemp("", "chit-*.md")
	if err != nil {
		m.say(err.Error())
		return nil
	}
	_, werr := f.WriteString(render(n, items))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(f.Name())
		m.say(werr.Error())
		return nil
	}
	sess := editSession{path: f.Name(), note: n, items: items, created: created}
	if created && m.shelf.kind == shelfLabel {
		sess.label = m.shelf.label
	}
	editor := m.cfg.Editor
	if len(editor) == 0 {
		editor = []string{"vi"}
	}
	c := exec.Command(editor[0], append(editor[1:], f.Name())...)
	return tea.ExecProcess(c, func(err error) tea.Msg { return editedMsg{sess, err} })
}

func (m *model) finishEdit(msg editedMsg) tea.Cmd {
	s := msg.session
	defer os.Remove(s.path)
	if msg.err != nil {
		m.say("the editor didn't finish: " + msg.err.Error())
		return nil
	}
	b, err := os.ReadFile(s.path)
	if err != nil {
		m.say(err.Error())
		return nil
	}
	d := parse(string(b), s.note.Kind == "list")
	if s.created && d.empty() {
		m.say("nothing written, so no note made")
		return nil
	}
	o := m.newOps()
	diff(o, s.note, s.items, d, s.created, config.NewID)
	if s.created && s.label != "" {
		o.set(protocol.NoteState, s.note.ID, "labels", []string{s.label})
	}
	if len(o.out) == 0 {
		m.say("no changes")
		return nil
	}
	if s.created {
		m.pendingSel = s.note.ID
		m.focus = focusNote
		return m.send(o, "made “"+notes.Title(protocol.Note{Title: d.title, Body: d.body})+"”")
	}
	return m.send(o, "saved")
}

// ---- links ---------------------------------------------------------------

var urlPattern = regexp.MustCompile(`https?://[^\s<>"')\]]+`)

func firstLink(n protocol.Note, items []protocol.Item) string {
	texts := []string{n.Title, n.Body}
	for _, it := range items {
		texts = append(texts, it.Text)
	}
	for _, t := range texts {
		if u := urlPattern.FindString(t); u != "" {
			return strings.TrimRight(u, ".,;:!?")
		}
	}
	return ""
}

func openURL(u string) tea.Cmd {
	return func() tea.Msg {
		c := exec.Command("xdg-open", u)
		if err := c.Start(); err != nil {
			return opsMsg{err: fmt.Errorf("can't open the link: %w", err), resp: &protocol.OpsResponse{}}
		}
		go c.Wait()
		return nil
	}
}
