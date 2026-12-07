package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/labels"
	"github.com/slastra/chit/internal/search"
)

// pingEvery keeps proxies and mobile NAT from dropping an idle stream.
var pingEvery = 50 * time.Second

// maxPing is the longest ping a client may ask for (?ping=, in seconds):
// a phone holding the stream in the background trades a slower check on
// the connection for a radio that wakes less often.
const maxPing = 300 * time.Second

// pingInterval is the ping a stream asked for with ?ping=, held between
// pingEvery and maxPing. Missing or unreadable means pingEvery.
func pingInterval(q string) time.Duration {
	n, err := strconv.Atoi(q)
	if err != nil {
		return pingEvery
	}
	return min(max(time.Duration(n)*time.Second, pingEvery), maxPing)
}

// Broker wakes every open stream after a write. Streams then re-read the
// feed from their own cursor, so visibility rules live in one place
// (changesFor) and a missed wake-up only delays delivery.
type Broker struct {
	mu   sync.Mutex
	subs map[chan struct{}]struct{}

	// who has which note open, for the streams of those who can see it
	presence *presences

	// search by keyword, and by meaning once SetEmbedders is called
	search       search.Searcher
	noteEmbedder enrich.Embedder

	// enrichment runtime (OpenRouter client, ledger, worker) once OnServe runs
	enrich *enrichRuntime

	// label suggestions, once SetLabeler is called, and the events that
	// carry a new one to its person's streams
	decider labels.Decider
	namer   labels.Namer
	events  *userEvents
}

func NewBroker() *Broker {
	return &Broker{subs: map[chan struct{}]struct{}{}, presence: newPresences(), events: newUserEvents()}
}

func (b *Broker) subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *Broker) unsubscribe(ch chan struct{}) {
	b.mu.Lock()
	delete(b.subs, ch)
	b.mu.Unlock()
}

// Notify wakes all streams. It never blocks: a stream that already has a
// wake-up pending needs no second one.
func (b *Broker) Notify() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// handleStream serves the feed as server-sent events. The cursor comes from
// Last-Event-ID (a reconnect) or ?since=.
func handleStream(e *core.RequestEvent, b *Broker) error {
	cursor, _ := strconv.ParseInt(e.Request.Header.Get("Last-Event-ID"), 10, 64)
	if cursor == 0 {
		cursor, _ = strconv.ParseInt(e.Request.URL.Query().Get("since"), 10, 64)
	}
	userID, dev := e.Auth.Id, deviceOf(e)

	// The server's 5-minute WriteTimeout would cut every stream; lift it for
	// this response the way PocketBase's own realtime route does.
	if err := http.NewResponseController(e.Response).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
	}
	w := e.Response
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, ": connected\n\n")
	if err := e.Flush(); err != nil {
		return nil
	}

	ch := b.subscribe()
	defer b.unsubscribe(ch)
	pres := b.presence.subscribe()
	defer b.presence.unsubscribe(pres)
	mine := b.events.subscribe(userID)
	defer b.events.unsubscribe(mine)
	ping := time.NewTicker(pingInterval(e.Request.URL.Query().Get("ping")))
	defer ping.Stop()

	// Presence goes to those who can see the note, other devices than the
	// one it is about, without an id: it is not in the log, and a client's
	// Last-Event-ID must not move for it.
	sendPresence := func(ev PresenceEvent) error {
		if ev.Device == dev {
			return nil
		}
		if acc, _, err := noteAccess(e.App, userID, ev.Note); err != nil || acc == noAccess {
			return err
		}
		data, _ := json.Marshal(ev)
		if _, err := fmt.Fprintf(w, "event: presence\ndata: %s\n\n", data); err != nil {
			return err
		}
		return e.Flush()
	}

	send := func() error {
		for {
			resp, err := changesFor(e.App, userID, dev, cursor)
			if err != nil {
				return err
			}
			for _, c := range resp.Changes {
				data, _ := json.Marshal(c)
				if _, err := fmt.Fprintf(w, "id: %d\nevent: change\ndata: %s\n\n", c.Seq, data); err != nil {
					return err
				}
			}
			if resp.Seq != cursor && len(resp.Changes) == 0 {
				// Only other people's rows moved the cursor: tell the client
				// so its Last-Event-ID stays current, without a payload.
				if _, err := fmt.Fprintf(w, "id: %d\nevent: cursor\ndata: {}\n\n", resp.Seq); err != nil {
					return err
				}
			}
			cursor = resp.Seq
			if err := e.Flush(); err != nil {
				return err
			}
			if !resp.More {
				return nil
			}
		}
	}

	if err := send(); err != nil {
		return nil
	}
	for _, ev := range b.presence.current() {
		if err := sendPresence(ev); err != nil {
			return nil
		}
	}
	ctx := e.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
			if err := send(); err != nil {
				return nil
			}
		case ev := <-mine:
			// for this person only, and like presence without an id
			if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", ev.name, ev.data); err != nil {
				return nil
			}
			if err := e.Flush(); err != nil {
				return nil
			}
		case ev := <-pres:
			if err := sendPresence(ev); err != nil {
				return nil
			}
		case <-ping.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return nil
			}
			if e.Flush() != nil {
				return nil
			}
		}
	}
}
