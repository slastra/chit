package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPasswordReset(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	e.user("shaun")
	const ask = "/api/collections/users/request-password-reset"

	// no mail: the server says so, the same for any address
	for _, addr := range []string{"shaun@example.com", "nobody@example.com"} {
		if st := call(t, h, nil, "POST", ask, map[string]string{"email": addr}, nil); st != http.StatusServiceUnavailable {
			t.Fatalf("no mail, %s: %d", addr, st)
		}
	}

	s := e.app.Settings()
	s.SMTP.Enabled = true
	s.Meta.SenderAddress = "noreply@chit.example"
	s.Meta.AppURL = "https://chit.example"

	if st := call(t, h, nil, "POST", ask, map[string]string{"email": "nobody@example.com"}, nil); st != http.StatusNoContent {
		t.Fatalf("unknown address: %d", st)
	}
	// as a phone keyboard capitalizes it
	if st := call(t, h, nil, "POST", ask, map[string]string{"email": "Shaun@example.com"}, nil); st != http.StatusNoContent {
		t.Fatalf("request: %d", st)
	}
	// PocketBase sends in the background
	deadline := time.Now().Add(2 * time.Second)
	for e.app.TestMailer.TotalSend() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := e.app.TestMailer.TotalSend(); n != 1 {
		t.Fatalf("sent %d emails", n)
	}
	m := e.app.TestMailer.LastMessage()
	if m.To[0].Address != "shaun@example.com" || m.Subject != "Reset your chit password" {
		t.Fatalf("to %v, subject %q", m.To, m.Subject)
	}
	const prefix = "https://chit.example/reset/"
	i := strings.Index(m.Text, prefix)
	if i < 0 || !strings.Contains(m.HTML, prefix) || !strings.Contains(m.Text, "30 minutes") {
		t.Fatalf("no reset link in %q", m.Text)
	}
	token := strings.Fields(m.Text[i+len(prefix):])[0]

	confirm := map[string]string{"token": token, "password": "a new long password", "passwordConfirm": "a new long password"}
	if st := call(t, h, nil, "POST", "/api/collections/users/confirm-password-reset", confirm, nil); st != http.StatusNoContent {
		t.Fatalf("confirm: %d", st)
	}
	login := func(pw string) int {
		return call(t, h, nil, "POST", "/api/collections/users/auth-with-password", map[string]string{"identity": "SHAUN@example.com", "password": pw}, nil)
	}
	if st := login("a new long password"); st != http.StatusOK {
		t.Fatalf("new password: %d", st)
	}
	if st := login("correct horse battery"); st == http.StatusOK {
		t.Fatal("old password still works")
	}
	// the link is spent
	if st := call(t, h, nil, "POST", "/api/collections/users/confirm-password-reset", confirm, nil); st == http.StatusNoContent {
		t.Fatal("reset link worked twice")
	}
}

func TestChangePassword(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	shaun := e.user("shaun")
	path := "/api/collections/users/records/" + shaun.Id
	change := func(old string) int {
		return call(t, h, shaun, "PATCH", path, map[string]string{"oldPassword": old, "password": "a new long password", "passwordConfirm": "a new long password"}, nil)
	}
	if st := change("not my password"); st != http.StatusBadRequest {
		t.Fatalf("wrong current password: %d", st)
	}
	tok, _ := shaun.NewAuthToken()
	if st := change("correct horse battery"); st != http.StatusOK {
		t.Fatalf("change: %d", st)
	}
	// the server refuses the tokens it issued before
	req := httptest.NewRequest("GET", "/api/chit/snapshot", nil)
	req.Header.Set("Authorization", tok)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("old token after change: %d", rec.Code)
	}
	if st := call(t, h, nil, "POST", "/api/collections/users/auth-with-password", map[string]string{"identity": "shaun@example.com", "password": "a new long password"}, nil); st != http.StatusOK {
		t.Fatalf("new password: %d", st)
	}
}
