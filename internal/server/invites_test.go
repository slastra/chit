package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/slastra/chit/internal/protocol"
)

// routes mounts chit's routes on a router for e's app and returns it as a
// handler, the way PocketBase's own API tests do.
func (e *env) routes() http.Handler {
	e.t.Helper()
	Register(e.app)
	r, err := apis.NewRouter(e.app)
	if err != nil {
		e.t.Fatal(err)
	}
	var mux http.Handler
	err = e.app.OnServe().Trigger(&core.ServeEvent{App: e.app, Router: r}, func(se *core.ServeEvent) error {
		m, err := se.Router.BuildMux()
		mux = m
		return err
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return mux
}

// call sends one request as who (nil: signed out) and decodes the reply
// into out when given. Returns the status.
func call(t *testing.T, h http.Handler, who *core.Record, method, path string, body, out any) int {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	req := httptest.NewRequest(method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	if who != nil {
		tok, err := who.NewAuthToken()
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", tok)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if out != nil && rec.Code < 300 {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, rec.Body)
		}
	}
	return rec.Code
}

func tokenOf(t *testing.T, link string) string {
	t.Helper()
	i := strings.LastIndex(link, "/invite/")
	if i < 0 {
		t.Fatalf("no token in %q", link)
	}
	return link[i+len("/invite/"):]
}

func TestInviteJoinAndShare(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun := e.user("shaun")
	note, _ := e.device(shaun, "d1").newList("Groceries", "Eggs")

	var inv protocol.InviteResponse
	if st := call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: " New@Example.com ", Note: note}, &inv); st != 200 {
		t.Fatalf("invite: %d", st)
	}
	if inv.Emailed || inv.Link == "" || inv.Invite == nil || inv.Invite.Email != "new@example.com" {
		t.Fatalf("invite = %+v", inv)
	}
	token := tokenOf(t, inv.Link)

	// the raw token is stored nowhere
	if n, _ := e.app.CountRecords(invitesCollection, dbx.HashExp{"token_hash": token}); n != 0 {
		t.Fatal("token stored in the clear")
	}

	var look protocol.InviteLookup
	if st := call(t, h, nil, "GET", "/api/chit/join/"+token, nil, &look); st != 200 {
		t.Fatalf("lookup: %d", st)
	}
	if look.Inviter != "shaun" || look.Note != "Groceries" || look.Email != "new@example.com" {
		t.Fatalf("lookup = %+v", look)
	}

	if st := call(t, h, nil, "POST", "/api/chit/join/"+token, protocol.AcceptRequest{Name: "Ana", Password: "short"}, nil); st != 400 {
		t.Fatalf("short password: %d", st)
	}
	var auth struct {
		Token  string `json:"token"`
		Record struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"record"`
	}
	if st := call(t, h, nil, "POST", "/api/chit/join/"+token, protocol.AcceptRequest{Name: "Ana", Password: "a long password"}, &auth); st != 200 {
		t.Fatalf("accept: %d", st)
	}
	if auth.Token == "" || auth.Record.Email != "new@example.com" {
		t.Fatalf("auth = %+v", auth)
	}
	ana, err := e.app.FindRecordById("users", auth.Record.ID)
	if err != nil || !ana.Verified() || ana.GetString("name") != "Ana" {
		t.Fatalf("new user = %v, %v", ana, err)
	}
	// the note came with the invite
	if n, _ := e.app.CountRecords(protocol.Members, dbx.HashExp{"note": note, "user": ana.Id, "role": "editor"}); n != 1 {
		t.Fatal("note not shared on join")
	}
	if s := e.device(ana, "d2").snapshot(); len(s.Notes) != 1 || len(s.Items) != 1 {
		t.Fatalf("new member sees %d notes, %d items", len(s.Notes), len(s.Items))
	}

	// spent
	if st := call(t, h, nil, "GET", "/api/chit/join/"+token, nil, nil); st != 404 {
		t.Fatalf("lookup after use: %d", st)
	}
	if st := call(t, h, nil, "POST", "/api/chit/join/"+token, protocol.AcceptRequest{Name: "Eve", Password: "another password"}, nil); st != 404 {
		t.Fatalf("second accept: %d", st)
	}
}

func TestInviteExistingAccountJustShares(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun, ana := e.user("shaun"), e.user("ana")
	note, _ := e.device(shaun, "d1").newList("Trip")

	var r protocol.InviteResponse
	if st := call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "ANA@example.com", Note: note, Role: "viewer"}, &r); st != 200 {
		t.Fatalf("invite: %d", st)
	}
	if !r.Existing || r.User != ana.Id || r.Link != "" {
		t.Fatalf("resp = %+v", r)
	}
	if n, _ := e.app.CountRecords(protocol.Members, dbx.HashExp{"note": note, "user": ana.Id, "role": "viewer"}); n != 1 {
		t.Fatal("not shared")
	}
	if n, _ := e.app.CountRecords(invitesCollection); n != 0 {
		t.Fatal("invite made for an existing account")
	}
}

func TestInviteRules(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun, ana := e.user("shaun"), e.user("ana")
	note, _ := e.device(shaun, "d1").newList("Mine")

	if st := call(t, h, nil, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "x@example.com"}, nil); st != 401 {
		t.Fatalf("signed out: %d", st)
	}
	if st := call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "not an email"}, nil); st != 400 {
		t.Fatalf("bad email: %d", st)
	}
	// only a note's owner can hand it out
	if st := call(t, h, ana, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "x@example.com", Note: note}, nil); st != 404 {
		t.Fatalf("someone else's note: %d", st)
	}
	if _, err := share(e.app, shaun, "d1", note, ana.Id, "editor"); err != nil {
		t.Fatal(err)
	}
	if st := call(t, h, ana, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "x@example.com", Note: note}, nil); st != 403 {
		t.Fatalf("member, not owner: %d", st)
	}

	// a day's worth, then no more
	for i := range invitesPerDay {
		if st := call(t, h, ana, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "p" + string(rune('a'+i)) + "@example.com"}, nil); st != 200 {
			t.Fatalf("invite %d: %d", i, st)
		}
	}
	if st := call(t, h, ana, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "one@example.com"}, nil); st != 429 {
		t.Fatalf("over the limit: %d", st)
	}
}

func TestInviteListCancelAndExpiry(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun, ana := e.user("shaun"), e.user("ana")

	var a, b protocol.InviteResponse
	call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "a@example.com"}, &a)
	call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "b@example.com"}, &b)

	var mine []protocol.Invite
	call(t, h, shaun, "GET", "/api/chit/invites", nil, &mine)
	if len(mine) != 2 {
		t.Fatalf("listed %d", len(mine))
	}
	// someone else's invite is not there to cancel
	if st := call(t, h, ana, "DELETE", "/api/chit/invites/"+a.Invite.ID, nil, nil); st != 404 {
		t.Fatalf("cancel by another: %d", st)
	}
	if st := call(t, h, shaun, "DELETE", "/api/chit/invites/"+a.Invite.ID, nil, nil); st != 204 {
		t.Fatalf("cancel: %d", st)
	}
	if st := call(t, h, nil, "GET", "/api/chit/join/"+tokenOf(t, a.Link), nil, nil); st != 404 {
		t.Fatalf("cancelled link: %d", st)
	}

	// an expired one stops working and leaves the list
	r, _ := e.app.FindRecordById(invitesCollection, b.Invite.ID)
	r.Set("expires", types.NowDateTime().AddDate(0, 0, -1))
	if err := e.app.Save(r); err != nil {
		t.Fatal(err)
	}
	if st := call(t, h, nil, "POST", "/api/chit/join/"+tokenOf(t, b.Link), protocol.AcceptRequest{Name: "B", Password: "a long password"}, nil); st != 404 {
		t.Fatalf("expired accept: %d", st)
	}
	mine = nil
	call(t, h, shaun, "GET", "/api/chit/invites", nil, &mine)
	if len(mine) != 0 {
		t.Fatalf("listed %d after cancel and expiry", len(mine))
	}
}

func TestInviteEmail(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun := e.user("shaun")
	note, _ := e.device(shaun, "d1").newList("Groceries")
	s := e.app.Settings()
	s.SMTP.Enabled = true
	s.Meta.SenderAddress = "noreply@chit.example"
	s.Meta.SenderName = "chit"

	var r protocol.InviteResponse
	call(t, h, shaun, "POST", "/api/chit/invites", protocol.InviteRequest{Email: "new@example.com", Note: note}, &r)
	if !r.Emailed {
		t.Fatal("not emailed")
	}
	m := e.app.TestMailer.LastMessage()
	if m.To[0].Address != "new@example.com" || m.From.Address != "noreply@chit.example" {
		t.Fatalf("addressed %v from %v", m.To, m.From)
	}
	if !strings.Contains(m.Subject, "Groceries") || !strings.Contains(m.Text, r.Link) || !strings.Contains(m.HTML, r.Link) {
		t.Fatalf("subject %q, link missing from body", m.Subject)
	}
	if !strings.Contains(m.Headers["Reply-To"], "shaun@example.com") {
		t.Fatalf("reply-to %q", m.Headers["Reply-To"])
	}
}
