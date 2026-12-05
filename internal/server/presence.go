package server

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
)

// Presence is who has which note open, and who is typing in it: kept in
// memory only, never in the log, and gone when a device stops saying so.
//
// A device with a note open says so every 15 seconds (POST /presence), and
// as it types (editing). It counts as there for presenceFor after its last
// word, and as editing for editingFor after its last keystroke.
const (
	presenceFor = 40 * time.Second
	editingFor  = 8 * time.Second
)

// PresenceEvent is one device's presence on one note, as streams send it.
type PresenceEvent struct {
	Note    string `json:"note"`
	User    string `json:"user"`
	Device  string `json:"device"`
	Editing bool   `json:"editing"`
	Gone    bool   `json:"gone,omitempty"`
}

type presence struct {
	user           string
	here, editing  time.Time // until when
	editingWasSent bool
	broadcast      bool // true for shared notes; false for server-only private-note tracking
}

type presenceKey struct{ note, device string }

// presences holds every device's presence and tells the streams of changes.
// Private notes are tracked in memory without broadcasting so the server knows
// when the last editor closes a note (triggering enrichment pull-forward).
type presences struct {
	mu        sync.Mutex
	now       func() time.Time
	seen      map[presenceKey]*presence
	subs      map[chan PresenceEvent]struct{}
	onAllGone func(noteID string)
}

func newPresences() *presences {
	p := &presences{now: time.Now, seen: map[presenceKey]*presence{}, subs: map[chan PresenceEvent]struct{}{}}
	go func() {
		for range time.Tick(2 * time.Second) {
			p.expire()
		}
	}()
	return p
}

func (p *presences) subscribe() chan PresenceEvent {
	ch := make(chan PresenceEvent, 64)
	p.mu.Lock()
	p.subs[ch] = struct{}{}
	p.mu.Unlock()
	return ch
}

func (p *presences) unsubscribe(ch chan PresenceEvent) {
	p.mu.Lock()
	delete(p.subs, ch)
	p.mu.Unlock()
}

// publish hands ev to every stream; one too far behind to take it misses
// it (the next word from that device sets it right). Called with p.mu held.
func (p *presences) publish(ev PresenceEvent) {
	for ch := range p.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

// hasObservers reports whether any device currently has note open. Called with p.mu held.
func (p *presences) hasObservers(note string) bool {
	for k := range p.seen {
		if k.note == note {
			return true
		}
	}
	return false
}

// set records what a device said: here (and maybe editing), or gone.
// When broadcast is false (private note), nothing is published to streams.
func (p *presences) set(note, user, device string, editing, gone, broadcast bool) {
	var allGone func(string)
	p.mu.Lock()
	k := presenceKey{note, device}
	if gone {
		if cur, ok := p.seen[k]; ok {
			delete(p.seen, k)
			if cur.broadcast {
				p.publish(PresenceEvent{Note: note, User: user, Device: device, Gone: true})
			}
			if !p.hasObservers(note) {
				allGone = p.onAllGone
			}
		}
		p.mu.Unlock()
		if allGone != nil {
			allGone(note)
		}
		return
	}
	now := p.now()
	cur, ok := p.seen[k]
	if !ok {
		cur = &presence{user: user, broadcast: broadcast}
		p.seen[k] = cur
	} else if broadcast && !cur.broadcast {
		// Note became shared while open.
		cur.broadcast = true
		ok = false
	}
	cur.here = now.Add(presenceFor)
	if editing {
		cur.editing = now.Add(editingFor)
	}
	isEditing := cur.editing.After(now)
	// tell the streams only of what changed: arriving, starting or
	// stopping typing (a plain "still here" changes nothing they show)
	if cur.broadcast && (!ok || isEditing != cur.editingWasSent) {
		cur.editingWasSent = isEditing
		p.publish(PresenceEvent{Note: note, User: user, Device: device, Editing: isEditing})
	}
	p.mu.Unlock()
}

// expire drops devices that stopped saying they are there, and marks those
// that stopped typing.
func (p *presences) expire() {
	var closed []string
	p.mu.Lock()
	now := p.now()
	var expiredNotes []string
	for k, cur := range p.seen {
		switch {
		case !cur.here.After(now):
			delete(p.seen, k)
			if cur.broadcast {
				p.publish(PresenceEvent{Note: k.note, User: cur.user, Device: k.device, Gone: true})
			}
			expiredNotes = append(expiredNotes, k.note)
		case cur.broadcast && cur.editingWasSent && !cur.editing.After(now):
			cur.editingWasSent = false
			p.publish(PresenceEvent{Note: k.note, User: cur.user, Device: k.device})
		}
	}
	cb := p.onAllGone
	if cb != nil {
		seenClosed := map[string]bool{}
		for _, note := range expiredNotes {
			if !seenClosed[note] && !p.hasObservers(note) {
				seenClosed[note] = true
				closed = append(closed, note)
			}
		}
	}
	p.mu.Unlock()
	for _, note := range closed {
		cb(note)
	}
}

// current is every broadcast presence now, for a stream that has just opened.
func (p *presences) current() []PresenceEvent {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	out := make([]PresenceEvent, 0, len(p.seen))
	for k, cur := range p.seen {
		if !cur.broadcast {
			continue
		}
		out = append(out, PresenceEvent{Note: k.note, User: cur.user, Device: k.device, Editing: cur.editing.After(now)})
	}
	return out
}

func isSharedNote(app core.App, noteID string) bool {
	var one int
	err := app.DB().NewQuery("SELECT 1 FROM note_members WHERE note = {:n} LIMIT 1").
		Bind(dbx.Params{"n": noteID}).Row(&one)
	return err == nil && one == 1
}

// handlePresence takes a device's word that it has a note open (editing,
// if it is typing), or that it has left it (gone).
func handlePresence(e *core.RequestEvent, b *Broker) error {
	var body struct {
		Note    string `json:"note"`
		Editing bool   `json:"editing"`
		Gone    bool   `json:"gone"`
	}
	if err := json.NewDecoder(e.Request.Body).Decode(&body); err != nil || !recordID.MatchString(body.Note) {
		return apis.NewBadRequestError("send {\"note\": id, \"editing\": bool, \"gone\": bool}", nil)
	}
	device := deviceOf(e)
	if device == "" {
		return apis.NewBadRequestError("name this device (X-Chit-Device)", nil)
	}
	acc, note, err := noteAccess(e.App, e.Auth.Id, body.Note)
	if err != nil {
		return err
	}
	if note == nil || acc == noAccess {
		return apis.NewNotFoundError("", nil)
	}
	shared := isSharedNote(e.App, body.Note)
	b.presence.set(body.Note, e.Auth.Id, device, body.Editing && acc >= canEdit, body.Gone, shared)
	return e.NoContent(http.StatusNoContent)
}
