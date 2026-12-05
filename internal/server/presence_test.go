package server

import (
	"testing"
	"time"
)

func TestPresenceComesGoesAndStopsTyping(t *testing.T) {
	p := &presences{seen: map[presenceKey]*presence{}, subs: map[chan PresenceEvent]struct{}{}}
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	ch := p.subscribe()
	next := func() PresenceEvent {
		t.Helper()
		select {
		case ev := <-ch:
			return ev
		default:
			t.Fatal("no event")
			return PresenceEvent{}
		}
	}
	quiet := func() {
		t.Helper()
		select {
		case ev := <-ch:
			t.Fatalf("unexpected %+v", ev)
		default:
		}
	}

	p.set("note00000000001", "angelica", "pixel", false, false, true)
	if ev := next(); ev.Editing || ev.Gone || ev.User != "angelica" {
		t.Fatalf("arrive = %+v", ev)
	}
	p.set("note00000000001", "angelica", "pixel", false, false, true)
	quiet() // still here: nothing new to show

	p.set("note00000000001", "angelica", "pixel", true, false, true)
	if ev := next(); !ev.Editing {
		t.Fatalf("typing = %+v", ev)
	}
	now = now.Add(editingFor + time.Second)
	p.expire()
	if ev := next(); ev.Editing || ev.Gone {
		t.Fatalf("stopped typing = %+v", ev)
	}
	now = now.Add(presenceFor)
	p.expire()
	if ev := next(); !ev.Gone {
		t.Fatalf("left = %+v", ev)
	}
	if len(p.current()) != 0 {
		t.Fatal("still listed after leaving")
	}
}

func TestPresencePrivateNoteSilentAndFiresOnAllGone(t *testing.T) {
	var closed []string
	p := &presences{
		seen:      map[presenceKey]*presence{},
		subs:      map[chan PresenceEvent]struct{}{},
		onAllGone: func(noteID string) { closed = append(closed, noteID) },
	}
	now := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return now }
	ch := p.subscribe()
	quiet := func() {
		t.Helper()
		select {
		case ev := <-ch:
			t.Fatalf("unexpected broadcast for private note: %+v", ev)
		default:
		}
	}

	// Two devices open the same private note: nothing broadcast, not in current().
	p.set("priv00000000001", "shaun", "phone", true, false, false)
	p.set("priv00000000001", "shaun", "desk", false, false, false)
	quiet()
	if len(p.current()) != 0 {
		t.Fatalf("private note leaked into current(): %+v", p.current())
	}

	// First device leaves -> second still open, so onAllGone must not fire yet.
	p.set("priv00000000001", "shaun", "phone", false, true, false)
	quiet()
	if len(closed) != 0 {
		t.Fatalf("onAllGone fired early: %v", closed)
	}

	// Second device leaves -> onAllGone fires once.
	p.set("priv00000000001", "shaun", "desk", false, true, false)
	quiet()
	if len(closed) != 1 || closed[0] != "priv00000000001" {
		t.Fatalf("closed = %v, want [priv00000000001]", closed)
	}

	// Expiry also fires onAllGone when the last device times out.
	p.set("priv00000000002", "shaun", "phone", false, false, false)
	now = now.Add(presenceFor + time.Second)
	p.expire()
	quiet()
	if len(closed) != 2 || closed[1] != "priv00000000002" {
		t.Fatalf("closed after expire = %v, want priv00000000002", closed)
	}
}
