package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/slastra/chit/internal/client"
	"github.com/slastra/chit/internal/config"
)

// tokenExpiring is an unsigned token whose exp claim is at.
func tokenExpiring(at time.Time, tag string) string {
	claims := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"exp":%d,"tag":%q}`, at.Unix(), tag))
	return "eyJhbGciOiJIUzI1NiJ9." + claims + ".sig"
}

// authServer answers auth-refresh: with fresh, or 401 when fresh is empty.
// It counts the calls.
func authServer(t *testing.T, fresh string) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/collections/users/auth-refresh" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		if fresh == "" {
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"status":401,"message":"The request requires valid record authorization token."}`)
			return
		}
		fmt.Fprintf(w, `{"token":%q,"record":{"id":%q,"name":"Shaun"}}`, fresh, me)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestSignedOutWaitAsksNothingOfTheServer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	srv, calls := authServer(t, "")
	d := newDaemon(t, &fakeNotifier{})
	cfg := &config.Config{Server: srv.URL, User: d.cfg.User}
	d.opts.LoadConfig = func() (*config.Config, error) { return cfg, nil }

	// expired: it can only be refused
	cfg.Token = tokenExpiring(time.Now().Add(-time.Minute), "old")
	for range 3 {
		if _, err := d.signIn(context.Background()); !errors.Is(err, client.ErrUnauthorized) {
			t.Fatalf("expired token: err = %v", err)
		}
	}
	if n := calls.Load(); n != 0 {
		t.Fatalf("expired token sent to the server %d times", n)
	}

	// refused once (revoked by a password change, say): not sent again
	cfg.Token = tokenExpiring(time.Now().Add(time.Hour), "revoked")
	for range 3 {
		if _, err := d.signIn(context.Background()); !errors.Is(err, client.ErrUnauthorized) {
			t.Fatalf("revoked token: err = %v", err)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Fatalf("revoked token sent %d times, want once", n)
	}
}

func TestRefreshWhileConnected(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	fresh := tokenExpiring(time.Now().Add(14*24*time.Hour), "fresh")
	srv, calls := authServer(t, fresh)
	d := newDaemon(t, &fakeNotifier{})

	// two weeks left: nothing to do
	d.cl = client.New(srv.URL, tokenExpiring(time.Now().Add(10*24*time.Hour), "young"), "desk")
	d.cfg.Server, d.cfg.Token, d.signedIn = srv.URL, d.cl.Token, true
	if err := d.refreshIfDue(context.Background()); err != nil || calls.Load() != 0 {
		t.Fatalf("young token: err = %v, calls = %d", err, calls.Load())
	}

	// in its last three days: traded, saved, and the client swapped
	old := d.cl
	old.Token = tokenExpiring(time.Now().Add(2*time.Hour), "due")
	if err := d.refreshIfDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if d.client() == old || d.client().Token != fresh || d.cfg.Token != fresh {
		t.Fatalf("client token = %q, config token = %q", d.client().Token, d.cfg.Token)
	}
	saved, err := config.Load()
	if err != nil || saved.Token != fresh {
		t.Fatalf("saved token = %+v (%v)", saved, err)
	}
}
