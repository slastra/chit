package server

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/slastra/chit/internal/protocol"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	img.Set(1, 1, color.RGBA{R: 200, A: 255})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// origin is a stand-in for the web: pages, pictures, and YouTube.
type origin struct {
	*httptest.Server
	hits atomic.Int32
}

func newOrigin(t *testing.T) *origin {
	t.Helper()
	picture := pngOf(t, 64, 32)
	o := &origin{}
	mux := http.NewServeMux()
	mux.HandleFunc("/article", func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html><html><head>
			<title>Plain title</title>
			<meta property="og:title" content="  The   real &amp; title ">
			<meta name="description" content="Fallback">
			<meta property="og:description" content="What it's about">
			<meta property="og:site_name" content="The Paper">
			<meta property="og:image" content="/pics/wide.png">
			</head><body><meta property="og:title" content="too late"></body></html>`))
	})
	mux.HandleFunc("/latin", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=windows-1252")
		w.Write([]byte("<html><head><title>Caf\xe9 menu</title></head></html>"))
	})
	mux.HandleFunc("/bare", func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		w.Header().Set("Content-Type", "text/html")
		w.Write([]byte("<html><body>nothing here</body></html>"))
	})
	mux.HandleFunc("/down", func(w http.ResponseWriter, r *http.Request) {
		o.hits.Add(1)
		http.Error(w, "oops", http.StatusBadGateway)
	})
	mux.HandleFunc("/pics/wide.png", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		w.Write(picture)
	})
	mux.HandleFunc("/oembed", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("url") != "https://www.youtube.com/watch?v=dQw4w9WgXcQ" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"title":"A song","author_name":"A channel","thumbnail_url":""}`))
	})
	mux.HandleFunc("/vi/dQw4w9WgXcQ/mqdefault.jpg", func(w http.ResponseWriter, r *http.Request) {
		w.Write(picture)
	})
	o.Server = httptest.NewServer(mux)
	t.Cleanup(o.Close)
	return o
}

// usePreviewer swaps in a previewer that may reach the test origin.
func usePreviewer(t *testing.T, o *origin) {
	t.Helper()
	p := newPreviewer(true)
	p.oembed = o.URL + "/oembed"
	p.ytImage = o.URL + "/vi/"
	old := previews
	previews = p
	t.Cleanup(func() { previews = old })
}

func previewPath(link string) string { return "/api/chit/preview?url=" + url.QueryEscape(link) }

func TestPreviewReadsOpenGraph(t *testing.T) {
	e := newEnv(t)
	o := newOrigin(t)
	usePreviewer(t, o)
	h, shaun := e.routes(), e.user("shaun")

	var p protocol.LinkPreview
	if code := call(t, h, shaun, http.MethodGet, previewPath(o.URL+"/article#top"), nil, &p); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if p.Title != "The real & title" || p.Description != "What it's about" || p.Site != "The Paper" || p.Kind != "page" {
		t.Fatalf("preview = %+v", p)
	}
	if p.URL != o.URL+"/article" {
		t.Fatalf("url = %q, want the fragment gone", p.URL)
	}
	if !strings.HasPrefix(p.Image, "/api/files/link_previews/") || p.ImageWidth != 64 || p.ImageHeight != 32 {
		t.Fatalf("image = %q %dx%d", p.Image, p.ImageWidth, p.ImageHeight)
	}

	// the picture is public, thumbnails too: no file token
	for _, q := range []string{"", "?thumb=160x160"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p.Image+q, nil))
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "image/") {
			t.Fatalf("GET %s%s: %d %s", p.Image, q, rec.Code, rec.Header().Get("Content-Type"))
		}
	}

	// kept: the page isn't read again
	call(t, h, shaun, http.MethodGet, previewPath(o.URL+"/article"), nil, &p)
	if n := o.hits.Load(); n != 1 {
		t.Fatalf("page read %d times", n)
	}
}

func TestPreviewDecodesCharset(t *testing.T) {
	o := newOrigin(t)
	p := newPreviewer(true)
	u, _ := url.Parse(o.URL + "/latin")
	pg, err := p.read(context.Background(), u)
	if err != nil || pg.title != "Café menu" {
		t.Fatalf("title %q, err %v", pg.title, err)
	}
}

func TestPreviewOfYouTube(t *testing.T) {
	e := newEnv(t)
	o := newOrigin(t)
	usePreviewer(t, o)
	h, shaun := e.routes(), e.user("shaun")

	var p protocol.LinkPreview
	if code := call(t, h, shaun, http.MethodGet, previewPath("https://youtu.be/dQw4w9WgXcQ?si=abc"), nil, &p); code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	if p.Kind != "video" || p.Title != "A song" || p.Description != "A channel" || p.Site != "YouTube" || p.Image == "" {
		t.Fatalf("preview = %+v", p)
	}
}

func TestYouTubeIDs(t *testing.T) {
	for link, want := range map[string]string{
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ&t=42": "dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ":        "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ":                     "dQw4w9WgXcQ",
		"https://youtube.com/shorts/dQw4w9WgXcQ":           "dQw4w9WgXcQ",
		"https://music.youtube.com/watch?v=dQw4w9WgXcQ":    "dQw4w9WgXcQ",
		"https://www.youtube.com/@channel":                 "",
		"https://www.youtube.com/watch?v=short":            "",
		"https://youtu.be/dQw4w9WgXc!":                     "",
		"https://example.com/watch?v=dQw4w9WgXcQ":          "",
	} {
		u, _ := url.Parse(link)
		if got := youtubeID(u); got != want {
			t.Errorf("%s: %q, want %q", link, got, want)
		}
	}
}

func TestPreviewFailuresAreKept(t *testing.T) {
	e := newEnv(t)
	o := newOrigin(t)
	usePreviewer(t, o)
	h, shaun := e.routes(), e.user("shaun")

	for _, p := range []string{"/bare", "/bare", "/down", "/down"} {
		if code := call(t, h, shaun, http.MethodGet, previewPath(o.URL+p), nil, nil); code != http.StatusNotFound {
			t.Fatalf("%s: status %d, want 404", p, code)
		}
	}
	if n := o.hits.Load(); n != 2 {
		t.Fatalf("pages read %d times, want once each", n)
	}
	down, err := e.app.FindFirstRecordByData(linkPreviews, "url", o.URL+"/down")
	if err != nil {
		t.Fatal(err)
	}
	if left := time.Until(down.GetDateTime("expires").Time()); left > previewDownKeep {
		t.Fatalf("a page that was down is kept %v", left)
	}
}

func TestPreviewRefusals(t *testing.T) {
	e := newEnv(t)
	h := e.routes()
	if code := call(t, h, nil, http.MethodGet, previewPath("https://example.com/"), nil, nil); code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", code)
	}
	shaun := e.user("shaun")
	for _, link := range []string{"", "ftp://example.com/x", "javascript:alert(1)", "/relative", "https://example.com/" + strings.Repeat("a", maxLinkLen)} {
		if code := call(t, h, shaun, http.MethodGet, previewPath(link), nil, nil); code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", link, code)
		}
	}
}

func TestPreviewerOnlyDialsPublicAddresses(t *testing.T) {
	o := newOrigin(t)
	p := newPreviewer(false)
	u, _ := url.Parse(o.URL + "/article")
	if _, err := p.read(context.Background(), u); !errors.Is(err, errNotPublic) {
		t.Fatalf("read of %s: %v, want errNotPublic", u, err)
	}
	for addr, want := range map[string]bool{
		"127.0.0.1":         false,
		"10.1.2.3":          false,
		"172.16.0.1":        false,
		"192.168.11.82":     false,
		"169.254.169.254":   false,
		"100.68.20.87":      false,
		"0.0.0.0":           false,
		"::1":               false,
		"fe80::1":           false,
		"fd00::1":           false,
		"::ffff:10.0.0.1":   false,
		"64:ff9b::a00:1":    false,
		"8.8.8.8":           true,
		"179.236.94.150":    true,
		"2606:4700::6810:1": true,
	} {
		if got := publicAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s public = %v, want %v", addr, got, want)
		}
	}
}
