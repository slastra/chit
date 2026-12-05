package server

import (
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

func TestSensitivePermissionsAndValidation(t *testing.T) {
	e := newEnv(t)
	owner := e.user("shaun")
	editor := e.user("angelica")
	viewer := e.user("guest")
	od := e.device(owner, "owner1")
	ed := e.device(editor, "edit1")
	vd := e.device(viewer, "view1")

	noteID := newID()
	od.mustApply(
		op(protocol.Notes, noteID, "kind", "text", od.clock.Now()),
		op(protocol.Notes, noteID, "title", "House Wi-Fi", od.clock.Now()),
	)
	if _, err := share(e.app, owner, od.id, noteID, editor.Id, "editor"); err != nil {
		t.Fatal(err)
	}
	if _, err := share(e.app, owner, od.id, noteID, viewer.Id, "viewer"); err != nil {
		t.Fatal(err)
	}

	// Clients may not write server-only values ("auto", "ai") or arbitrary strings.
	for _, bad := range []string{protocol.SensitiveAuto, protocol.SensitiveAI, "secret"} {
		res := od.send(op(protocol.Notes, noteID, "sensitive", bad, od.clock.Now())).Results[0]
		if res.Error == "" {
			t.Fatalf("expected error for client sensitive=%q, got %+v", bad, res)
		}
	}

	// Viewer cannot mark sensitive.
	if res := vd.send(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveUser, vd.clock.Now())).Results[0]; res.Error == "" {
		t.Fatalf("viewer should not be able to mark sensitive: %+v", res)
	}

	// Editor CAN lock a shared note as sensitive ("user").
	ed.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveUser, ed.clock.Now()))
	snap, err := snapshot(e.app, owner.Id)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Notes[0].Sensitive != protocol.SensitiveUser {
		t.Fatalf("sensitive = %q, want %q", snap.Notes[0].Sensitive, protocol.SensitiveUser)
	}

	// Editor CANNOT clear or override sensitive.
	for _, clearVal := range []string{protocol.SensitiveNone, protocol.SensitiveOff} {
		res := ed.send(op(protocol.Notes, noteID, "sensitive", clearVal, ed.clock.Now())).Results[0]
		if res.Error == "" {
			t.Fatalf("editor should not clear sensitive to %q: %+v", clearVal, res)
		}
	}

	// Owner CAN clear sensitive.
	od.clock.Observe(snap.Notes[0].Clocks["sensitive"])
	od.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveNone, od.clock.Now()))
	snap, err = snapshot(e.app, owner.Id)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Notes[0].Sensitive != "" {
		t.Fatalf("sensitive after owner clear = %q, want empty", snap.Notes[0].Sensitive)
	}
}

func TestMarkSensitiveSilentChangeAndOverride(t *testing.T) {
	e := newEnv(t)
	owner := e.user("shaun")
	od := e.device(owner, "owner1")
	noteID := newID()
	od.mustApply(
		op(protocol.Notes, noteID, "kind", "text", od.clock.Now()),
		op(protocol.Notes, noteID, "title", "Keys", od.clock.Now()),
	)
	seqBefore, err := head(e.app)
	if err != nil {
		t.Fatal(err)
	}

	changed, err := markSensitive(e.app, nil, noteID, protocol.SensitiveAuto)
	if err != nil || !changed {
		t.Fatalf("markSensitive = (%v, %v), want (true, nil)", changed, err)
	}

	// Feed delivers a silent KindSet (by == "") to the owner's device too.
	ch, err := changesFor(e.app, owner.Id, od.id, seqBefore)
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Changes) != 1 {
		t.Fatalf("changes = %d, want 1", len(ch.Changes))
	}
	c := ch.Changes[0]
	if c.Kind != protocol.KindSet || c.Field != "sensitive" || c.By != "" || string(c.Value) != `"auto"` {
		t.Fatalf("unexpected change: %+v (val=%s)", c, string(c.Value))
	}

	// Owner can override with "off" after observing server clock.
	od.clock.Observe(c.HLC)
	od.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveOff, od.clock.Now()))

	// Once marked "user", markSensitive must not downgrade to "auto".
	od.mustApply(op(protocol.Notes, noteID, "sensitive", protocol.SensitiveUser, od.clock.Now()))
	changed, err = markSensitive(e.app, nil, noteID, protocol.SensitiveAuto)
	if err != nil || changed {
		t.Fatalf("markSensitive over user = (%v, %v), want (false, nil)", changed, err)
	}
}

func TestScanAndGuardNoteAutoLocksSecretsAndSparesGroceries(t *testing.T) {
	e := newEnv(t)
	owner := e.user("shaun")
	od := e.device(owner, "owner1")

	// 1. Note with a Wi-Fi password gets auto-locked.
	wifiID := newID()
	od.mustApply(
		op(protocol.Notes, wifiID, "kind", "text", od.clock.Now()),
		op(protocol.Notes, wifiID, "title", "House Wi-Fi", od.clock.Now()),
		op(protocol.Notes, wifiID, "body", "password: K9!mPx2qL", od.clock.Now()),
	)
	if err := scanAndGuardNote(e.app, nil, wifiID); err != nil {
		t.Fatal(err)
	}
	rec, err := e.app.FindRecordById(protocol.Notes, wifiID)
	if err != nil {
		t.Fatal(err)
	}
	if got := rec.GetString("sensitive"); got != protocol.SensitiveAuto {
		t.Fatalf("wifi note sensitive = %q, want %q", got, protocol.SensitiveAuto)
	}

	// 2. Family grocery list with 12 BIP39 food words stays unlocked.
	grocID := newID()
	ops := []protocol.Op{
		op(protocol.Notes, grocID, "kind", "list", od.clock.Now()),
		op(protocol.Notes, grocID, "title", "Groceries", od.clock.Now()),
	}
	for i, w := range []string{"milk", "egg", "bread", "butter", "cheese", "coffee", "sugar", "rice", "onion", "potato", "tomato", "lemon"} {
		itID := newID()
		ops = append(ops,
			op(protocol.Items, itID, "note", grocID, od.clock.Now()),
			op(protocol.Items, itID, "text", w, od.clock.Now()),
			op(protocol.Items, itID, "order", string(rune('a'+i)), od.clock.Now()),
		)
	}
	od.mustApply(ops...)
	if err := scanAndGuardNote(e.app, nil, grocID); err != nil {
		t.Fatal(err)
	}
	grec, err := e.app.FindRecordById(protocol.Notes, grocID)
	if err != nil {
		t.Fatal(err)
	}
	if got := grec.GetString("sensitive"); got != "" {
		t.Fatalf("grocery list sensitive = %q, want empty", got)
	}

	// 3. Verify noteTouched enqueued chit_jobs for the unlocked note, and the
	// sensitive Wi-Fi note remains findable by its own words in local search.
	var queued int
	if err := e.app.DB().NewQuery("SELECT count(*) FROM chit_jobs WHERE target_id = {:id}").
		Bind(map[string]any{"id": grocID}).Row(&queued); err != nil || queued != 1 {
		t.Fatalf("queued jobs for grocery list = %d, err=%v; want 1", queued, err)
	}
	if got := od.found("maple"); len(got) != 0 {
		t.Fatalf("unexpected hit: %v", got)
	}
	if got := od.found("wi-fi"); len(got) != 1 || got[0] != wifiID {
		t.Fatalf("sensitive note should stay findable by its own words: got %v, want [%s]", got, wifiID)
	}
}
