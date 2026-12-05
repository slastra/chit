package tui

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/kitty"

	"github.com/slastra/chit/internal/hlc"
	"github.com/slastra/chit/internal/protocol"
)

const me = "me0000000000001"

// fakeSource keeps every op it is sent, and answers searches it is told.
type fakeSource struct {
	snap   *protocol.Snapshot
	sent   []protocol.Op
	search *protocol.SearchResponse
	image  string
}

func (f *fakeSource) Snapshot(context.Context) (*protocol.Snapshot, error) { return f.snap, nil }
func (f *fakeSource) Ops(_ context.Context, ops []protocol.Op) (*protocol.OpsResponse, error) {
	f.sent = append(f.sent, ops...)
	return &protocol.OpsResponse{Results: make([]protocol.OpResult, len(ops))}, nil
}
func (f *fakeSource) Stream(ctx context.Context, _ int64, _ func(protocol.Change) error) error {
	<-ctx.Done()
	return ctx.Err()
}
func (f *fakeSource) People(context.Context) ([]protocol.Person, error) { return nil, nil }
func (f *fakeSource) Search(context.Context, string) (*protocol.SearchResponse, error) {
	if f.search == nil {
		return nil, errors.New("offline")
	}
	return f.search, nil
}
func (f *fakeSource) Suggestions(context.Context) (*protocol.SuggestionsResponse, error) {
	return &protocol.SuggestionsResponse{}, nil
}
func (f *fakeSource) AnswerSuggestion(context.Context, string, string, string) error { return nil }
func (f *fakeSource) Image(context.Context, protocol.Attachment, bool) (string, error) {
	return f.image, nil
}
func (f *fakeSource) Status(context.Context) Status { return Status{Online: true, Via: "chitd"} }

func snapshot() *protocol.Snapshot {
	return &protocol.Snapshot{
		Notes: []protocol.Note{
			{ID: "groceries000001", Owner: me, Kind: "list", Title: "Groceries", Color: "green", Created: "2026-12-01 10:00:00.000Z"},
			{ID: "vet000000000001", Owner: me, Kind: "text", Title: "Vet", Body: "Happy Paws Clinic, see https://example.com/paws.", Created: "2026-12-02 10:00:00.000Z"},
			{ID: "trip00000000001", Owner: me, Kind: "text", Title: "Lisbon", Body: "flights in May", Created: "2026-12-03 10:00:00.000Z"},
		},
		Items: []protocol.Item{
			{ID: "item00000000001", Note: "groceries000001", Text: "milk", Order: "1"},
			{ID: "item00000000002", Note: "groceries000001", Text: "eggs", Order: "2", Checked: true},
		},
		State: []protocol.State{{Note: "trip00000000001", Pinned: true}},
		Attachments: []protocol.Attachment{
			{ID: "photo0000000001", Note: "vet000000000001", Name: "receipt.png", Type: "image/png", File: "receipt.png"},
		},
	}
}

func newTestModel(t *testing.T, images bool) (*model, *fakeSource) {
	t.Helper()
	src := &fakeSource{snap: snapshot()}
	m := newModel(Config{Source: src, Me: me, Clock: hlc.New("test"), Images: images,
		ParseWhen: func(s string, now time.Time) (time.Time, error) { return now.Add(time.Hour), nil }}, src.snap)
	m.Update(drawnMsg{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	return m, src
}

// run applies a command and everything it leads to, the way the program
// would, until nothing is left.
func run(m *model, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0 && steps < 200; steps++ {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		switch msg := msg.(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
			continue
		case nil:
			continue
		}
		// ticks would sleep; a test doesn't wait for them
		if _, ok := msg.(statusTick); ok {
			continue
		}
		_, next := m.Update(msg)
		queue = append(queue, next)
	}
}

func press(m *model, keys ...string) {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		_, cmd := m.Update(msg)
		run(m, cmd)
	}
}

func values(ops []protocol.Op) []string {
	var out []string
	for _, op := range ops {
		var v any
		json.Unmarshal(op.Value, &v)
		b, _ := json.Marshal(v)
		out = append(out, op.Field+"="+string(b))
	}
	return out
}

func TestScreenFitsTheTerminal(t *testing.T) {
	for _, w := range []int{60, 89, 90, 140} {
		m, _ := newTestModel(t, false)
		m.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		for _, keys := range [][]string{nil, {"enter"}, {"?"}} {
			press(m, keys...)
			lines := strings.Split(m.render(), "\n")
			if len(lines) != 20 {
				t.Errorf("width %d, after %v: %d lines, want 20", w, keys, len(lines))
			}
			for i, l := range lines {
				if got := ansi.StringWidth(l); got > w {
					t.Errorf("width %d, after %v: line %d is %d wide: %q", w, keys, i, got, ansi.Strip(l))
				}
			}
			press(m, "esc")
		}
	}
}

func TestBoardOrderAndShelves(t *testing.T) {
	m, _ := newTestModel(t, false)
	// the pinned note heads the board, under its heading
	if m.rows[0].header != "Pinned" || m.rows[1].note != "trip00000000001" || m.rows[2].header != "Others" {
		t.Fatalf("rows = %+v", m.rows)
	}
	if m.sel != "trip00000000001" {
		t.Fatalf("selected %q, want the first note", m.sel)
	}
	press(m, "tab") // Reminders: none
	if m.shelf.kind != shelfReminders || len(m.rows) != 0 || !strings.Contains(m.render(), "Nothing here.") {
		t.Fatalf("reminders shelf: %+v", m.rows)
	}
	press(m, "1")
	if m.shelf.kind != shelfNotes {
		t.Fatalf("1 didn't go back to Notes")
	}
}

func TestCheckingAndAddingItems(t *testing.T) {
	m, src := newTestModel(t, false)
	m.sel = "groceries000001"
	press(m, "enter") // into the note
	press(m, "space") // milk, the first open item
	if got := values(src.sent); len(got) != 1 || got[0] != "checked=true" || src.sent[0].ID != "item00000000001" {
		t.Fatalf("checking sent %v", got)
	}
	src.sent = nil
	press(m, "a")
	for _, r := range "bread" {
		press(m, string(r))
	}
	press(m, "enter")
	got := values(src.sent)
	if len(got) != 3 || got[0] != `note="groceries000001"` || got[1] != `text="bread"` || !strings.HasPrefix(got[2], `order="`) {
		t.Fatalf("adding sent %v", got)
	}
	var key string
	json.Unmarshal(src.sent[2].Value, &key)
	if key <= "2" {
		t.Fatalf("the new item's key %q doesn't sort after the last item's", key)
	}
	if m.mode != modePrompt {
		t.Fatal("the prompt should stay open for the next item")
	}
	press(m, "esc")
}

func TestSearchJoinsTheServersAnswer(t *testing.T) {
	m, src := newTestModel(t, false)
	src.search = &protocol.SearchResponse{Mode: protocol.SearchHybrid, Results: []protocol.SearchResult{
		{Note: "vet000000000001", Matches: []protocol.SearchMatch{{Source: protocol.SourceSemantic}}},
	}}
	press(m, "/")
	for _, r := range "milk" {
		press(m, string(r))
	}
	// this device found the list at once; the server's answer, run here
	// without waiting, put the vet note first
	run(m, m.askServer(m.query))
	if len(m.rows) != 2 || m.rows[0].note != "vet000000000001" || m.rows[1].note != "groceries000001" {
		t.Fatalf("rows = %+v", m.rows)
	}
	if !strings.Contains(ansi.Strip(m.render()), "related") || !strings.Contains(m.searchNote(), "meaning") {
		t.Fatalf("the screen doesn't say why or how: %q", m.searchNote())
	}
	press(m, "esc")
	if m.query != "" || len(m.rows) != 5 {
		t.Fatalf("esc should clear the search: %q, %d rows", m.query, len(m.rows))
	}
}

func TestLabelsPickerMakesAndAppliesALabel(t *testing.T) {
	m, src := newTestModel(t, false)
	press(m, "L")
	for _, r := range "Travel" {
		press(m, string(r))
	}
	press(m, "enter")
	got := values(src.sent)
	if len(got) != 2 || got[0] != `name="Travel"` || !strings.HasPrefix(got[1], `labels=["`) {
		t.Fatalf("making a label sent %v", got)
	}
}

func TestPicturesAreDrawnWithPlaceholders(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "receipt.png")
	img := image.NewRGBA(image.Rect(0, 0, 200, 100))
	for x := range 200 {
		img.Set(x, 50, color.RGBA{255, 0, 0, 255})
	}
	f, _ := os.Create(path)
	png.Encode(f, img)
	f.Close()

	m, src := newTestModel(t, true)
	src.image = path
	m.cellW, m.cellH = 10, 20
	// set up before the source had its file: start the pictures over
	for k := range m.pics {
		if strings.HasSuffix(k, "/thumb") || strings.HasSuffix(k, "/full") {
			delete(m.pics, k)
		}
	}
	m.sel = "vet000000000001"
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'l', Text: "l"}) // open it
	var raw []string
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case tea.RawMsg:
			raw = append(raw, msg.Msg.(string))
		case nil:
		default:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
	all := strings.Join(raw, "")
	p := m.pics["photo0000000001/full"]
	if p == nil || !p.sent || p.cols != 20 || p.rows != 5 {
		t.Fatalf("picture = %+v, want sent and placed at 20x5 cells", p)
	}
	if !strings.Contains(all, "a=t,f=100") || !strings.Contains(all, "a=p,U=1") || !strings.Contains(all, "q=2") {
		t.Fatalf("raw output doesn't transmit and place: %.120q", all)
	}
	screen := m.render()
	// the picture (20x5) and its row's thumbnail
	thumb := m.pics["photo0000000001/thumb"]
	if thumb == nil || !thumb.sent || thumb.rows != 2 {
		t.Fatalf("thumbnail = %+v, want sent, two rows tall", thumb)
	}
	want := 100 + thumb.cols*thumb.rows
	if n := strings.Count(screen, string(kitty.Placeholder)); n != want {
		t.Fatalf("screen has %d placeholder cells, want %d", n, want)
	}
	for i, l := range strings.Split(screen, "\n") {
		if w := ansi.StringWidth(l); w > 120 {
			t.Fatalf("line %d is %d wide with a picture on it", i, w)
		}
	}
	// quitting takes the pictures out of Kitty
	if seq := m.forgetPictures(); !strings.Contains(seq, "a=d,d=I") {
		t.Fatalf("quitting doesn't forget the picture: %q", seq)
	}
}

func TestFitKeepsTheShape(t *testing.T) {
	for _, c := range []struct{ w, h, maxC, maxR, cols, rows int }{
		{200, 100, 80, 40, 20, 5},    // small: its own size
		{2000, 1000, 80, 40, 80, 20}, // wide: the pane's width
		{1000, 2000, 80, 10, 10, 10}, // tall: limited by rows
		{4000, 10, 80, 40, 80, 1},    // a sliver keeps a row
	} {
		cols, rows := fit(c.w, c.h, 10, 20, c.maxC, c.maxR)
		if cols != c.cols || rows != c.rows {
			t.Errorf("fit(%dx%d in %dx%d) = %dx%d, want %dx%d", c.w, c.h, c.maxC, c.maxR, cols, rows, c.cols, c.rows)
		}
	}
	if c, r := fit(0, 0, 10, 20, 80, 40); c != 0 || r != 0 {
		t.Error("an empty picture should take no cells")
	}
}

func TestTransmitChunks(t *testing.T) {
	big := make([]byte, 10000)
	s := transmit(7, big)
	if n := strings.Count(s, "\x1b_G"); n != 4 {
		t.Fatalf("%d chunks, want 4 for 13,336 bytes of base64", n)
	}
	if !strings.Contains(s, "i=7,q=2,m=1;") || !strings.HasSuffix(s, "\x1b\\") || strings.Count(s, "m=0") != 1 {
		t.Fatalf("chunking is off: %.80q", s)
	}
}

func TestSnippetsLeaveOutMarkdown(t *testing.T) {
	got := plainText("# Saturday\n- [ ] book the **campsite**\n2. call `Mom`\n* bread")
	if want := "Saturday\nbook the campsite\ncall Mom\nbread"; got != want {
		t.Fatalf("plainText = %q, want %q", got, want)
	}
	if got := plainText("…Sunday · - [ ] book the campsite · - [x] check"); got != "…Sunday · book the campsite · check" {
		t.Fatalf("a server snippet = %q", got)
	}
}

func TestSnippetSkipsATitleTheBodyRepeats(t *testing.T) {
	l := newLibrary(&protocol.Snapshot{Notes: []protocol.Note{
		{ID: "a", Title: "Grandma's lasagna", Body: "# Grandma's lasagna\nBake at 375°F"},
		{ID: "b", Title: "Vet", Body: "Happy Paws"},
	}})
	if got := l.snippet("a", nil); got != "Bake at 375°F" {
		t.Errorf("snippet = %q", got)
	}
	if got := l.snippet("b", nil); got != "Happy Paws" {
		t.Errorf("snippet = %q", got)
	}
}
