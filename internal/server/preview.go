package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"
	"github.com/pocketbase/pocketbase/tools/types"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"github.com/slastra/chit/internal/protocol"
)

const (
	linkPreviews = "link_previews"

	maxLinkLen      = 2048
	maxPageRead     = 1 << 20 // the head is near the top; a page past this has its tags late or not at all
	maxPreviewImage = 5 << 20

	previewKeep     = 7 * 24 * time.Hour // a page's preview, before it's read again
	previewNoneKeep = 24 * time.Hour     // a page that gave none
	previewDownKeep = time.Hour          // a page that didn't answer
)

// previews reads linked pages. Tests swap it for one that may reach
// loopback.
var previews = newPreviewer(false)

// previewLocks keep two requests for one link from both reading the page.
var previewLocks keyedLocks

// previewer fetches pages for their previews. Its client only dials public
// addresses, so a link can't point the server at itself, the LAN or a
// cloud metadata service: the check is on the address actually dialed, so
// redirects and DNS answers that change between lookups are covered too.
type previewer struct {
	client *http.Client
	slots  chan struct{} // reads at once

	// where YouTube's oEmbed and thumbnails are, so tests can stand in
	oembed  string
	ytImage string
}

func newPreviewer(allowPrivate bool) *previewer {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || !publicAddr(ip) {
				return errNotPublic
			}
			return nil
		}
	}
	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
	}
	return &previewer{
		client: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("redirect off the web")
				}
				return nil
			},
		},
		slots:   make(chan struct{}, 4),
		oembed:  "https://www.youtube.com/oembed",
		ytImage: "https://i.ytimg.com/vi/",
	}
}

var errNotPublic = errors.New("not a public address")

// Ranges that are no one's public address, beyond what netip names:
// carrier NAT, "this network", IETF and benchmark blocks, the reserved
// top, and IPv6 prefixes that carry an IPv4 address inside them.
var notPublic = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("2001::/32"),
}

func publicAddr(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, p := range notPublic {
		if p.Contains(ip) {
			return false
		}
	}
	return true
}

// normalizeLink is the form a link is read and cached under: the web
// only, no fragment, no credentials.
func normalizeLink(raw string) (*url.URL, error) {
	if raw == "" || len(raw) > maxLinkLen {
		return nil, errors.New("send a link of up to 2048 characters as ?url=")
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	u.Scheme = strings.ToLower(u.Scheme)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return nil, errors.New("only http and https links have previews")
	}
	u.Host = strings.ToLower(u.Host)
	u.Fragment, u.RawFragment, u.User = "", "", nil
	if u.Path == "" {
		u.Path = "/"
	}
	return u, nil
}

// fetchPreview returns the cached (or freshly read) LinkPreview for rawURL.
// ok is false when the page has no preview or could not be read.
func fetchPreview(ctx context.Context, app core.App, rawURL string) (protocol.LinkPreview, bool, error) {
	u, err := normalizeLink(rawURL)
	if err != nil {
		return protocol.LinkPreview{}, false, err
	}
	key := u.String()
	defer previewLocks.lock(key)()

	rec, err := app.FindFirstRecordByData(linkPreviews, "url", key)
	if err != nil {
		rec = nil
	}
	if rec == nil || rec.GetDateTime("expires").Time().Before(time.Now()) {
		rec, err = refreshPreview(ctx, app, rec, u)
		if err != nil {
			return protocol.LinkPreview{}, false, err
		}
	}
	if rec.GetString("status") != "ok" {
		return protocol.LinkPreview{}, false, nil
	}
	return previewOf(rec), true, nil
}

// handlePreview answers GET /api/chit/preview?url=: what the linked page
// says it is, read once and kept a week. A page with nothing to show is a
// 404, which clients take as "show the plain link".
func handlePreview(e *core.RequestEvent) error {
	if _, err := normalizeLink(e.Request.URL.Query().Get("url")); err != nil {
		return apis.NewBadRequestError(err.Error(), nil)
	}
	// not the request's context: a reader who leaves shouldn't make the
	// page look down to the next one
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pv, ok, err := fetchPreview(ctx, e.App, e.Request.URL.Query().Get("url"))
	if err != nil {
		return err
	}
	if !ok {
		return apis.NewNotFoundError("that link has no preview", nil)
	}
	return e.JSON(http.StatusOK, pv)
}

// refreshPreview reads u and saves what it found on rec (a new record when
// nil), a failure included, so the page isn't read on every request.
func refreshPreview(ctx context.Context, app core.App, rec *core.Record, u *url.URL) (*core.Record, error) {
	if rec == nil {
		c, err := app.FindCollectionByNameOrId(linkPreviews)
		if err != nil {
			return nil, err
		}
		rec = core.NewRecord(c)
		rec.Set("url", u.String())
	}
	pg, err := previews.read(ctx, u)
	keep := previewKeep
	switch {
	case err == nil:
		rec.Set("status", "ok")
	case errors.Is(err, errPageDown):
		rec.Set("status", "failed")
		keep = previewDownKeep
	default:
		rec.Set("status", "failed")
		keep = previewNoneKeep
	}
	if err != nil {
		app.Logger().Debug("link preview", "url", u.String(), "error", err)
		pg = page{}
	}
	if pg.kind == "" {
		pg.kind = "page"
	}
	rec.Set("kind", pg.kind)
	rec.Set("title", clip(pg.title, 500))
	rec.Set("description", clip(pg.description, 1000))
	rec.Set("site", clip(pg.site, 200))
	rec.Set("image_width", pg.width)
	rec.Set("image_height", pg.height)
	if pg.image != nil {
		f, ferr := filesystem.NewFileFromBytes(pg.image, "preview"+pg.imageExt)
		if ferr != nil {
			return nil, ferr
		}
		rec.Set("image", f)
	} else {
		rec.Set("image", nil)
	}
	expires, _ := types.ParseDateTime(time.Now().Add(keep))
	rec.Set("expires", expires)
	if err := app.Save(rec); err != nil {
		return nil, err
	}
	return rec, nil
}

func previewOf(rec *core.Record) protocol.LinkPreview {
	p := protocol.LinkPreview{
		URL:         rec.GetString("url"),
		Kind:        rec.GetString("kind"),
		Title:       rec.GetString("title"),
		Description: rec.GetString("description"),
		Site:        rec.GetString("site"),
		ImageWidth:  rec.GetInt("image_width"),
		ImageHeight: rec.GetInt("image_height"),
	}
	if f := rec.GetString("image"); f != "" {
		p.Image = "/api/files/" + linkPreviews + "/" + rec.Id + "/" + f
	}
	return p
}

// page is what a read found.
type page struct {
	kind, title, description, site string
	image                          []byte
	imageExt                       string
	width, height                  int
}

// errPageDown is a page that didn't answer, or answered with a server
// error: worth trying again sooner than one that answered with nothing.
var errPageDown = errors.New("the page didn't answer")

func (p *previewer) read(ctx context.Context, u *url.URL) (page, error) {
	select {
	case p.slots <- struct{}{}:
		defer func() { <-p.slots }()
	case <-ctx.Done():
		return page{}, errPageDown
	}
	if id := youtubeID(u); id != "" {
		return p.readYouTube(ctx, id)
	}

	resp, err := p.get(ctx, u.String(), "text/html,application/xhtml+xml;q=0.9,image/*;q=0.8,*/*;q=0.5")
	if err != nil {
		return page{}, err
	}
	defer resp.Body.Close()
	final := resp.Request.URL
	site := strings.TrimPrefix(final.Hostname(), "www.")
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))

	// a link straight to a picture is its own preview
	if strings.HasPrefix(mediaType, "image/") {
		img, ext, w, h, ok := readImage(resp.Body)
		if !ok {
			return page{}, errors.New("not a picture we can show")
		}
		name := path.Base(final.Path)
		if name == "/" || name == "." {
			name = site
		}
		return page{kind: "page", title: name, site: site, image: img, imageExt: ext, width: w, height: h}, nil
	}
	if mediaType != "text/html" && mediaType != "application/xhtml+xml" {
		return page{}, fmt.Errorf("a %s isn't a page", mediaType)
	}

	body, err := charset.NewReader(io.LimitReader(resp.Body, maxPageRead), resp.Header.Get("Content-Type"))
	if err != nil {
		return page{}, err
	}
	tags := headTags(body)
	pg := page{
		kind:        "page",
		title:       first(tags["og:title"], tags["twitter:title"], tags["title"]),
		description: first(tags["og:description"], tags["twitter:description"], tags["description"]),
		site:        first(tags["og:site_name"], site),
	}
	if strings.HasPrefix(tags["og:type"], "video") {
		pg.kind = "video"
	}
	if src := first(tags["og:image:secure_url"], tags["og:image"], tags["og:image:url"], tags["twitter:image"], tags["twitter:image:src"]); src != "" {
		if ref, err := final.Parse(src); err == nil && (ref.Scheme == "http" || ref.Scheme == "https") {
			pg.image, pg.imageExt, pg.width, pg.height, _ = p.fetchImage(ctx, ref.String())
		}
	}
	if pg.title == "" && pg.image == nil {
		return page{}, errors.New("the page says nothing about itself")
	}
	return pg, nil
}

// get is one GET through the guarded client; a status of 400 and up is an
// error, and 5xx or no answer is errPageDown.
func (p *previewer) get(ctx context.Context, link, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; chit link preview)")
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "en-US,en;q=0.8")
	resp, err := p.client.Do(req)
	if err != nil {
		if errors.Is(err, errNotPublic) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", errPageDown, err)
	}
	if resp.StatusCode >= 400 {
		resp.Body.Close()
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("%w: %s", errPageDown, resp.Status)
		}
		return nil, errors.New(resp.Status)
	}
	return resp, nil
}

// fetchImage downloads a page's picture, if it is one we can show.
func (p *previewer) fetchImage(ctx context.Context, link string) (img []byte, ext string, w, h int, ok bool) {
	resp, err := p.get(ctx, link, "image/*")
	if err != nil {
		return nil, "", 0, 0, false
	}
	defer resp.Body.Close()
	return readImage(resp.Body)
}

// readImage reads a JPEG, PNG, GIF or WebP of up to maxPreviewImage bytes.
func readImage(r io.Reader) (img []byte, ext string, w, h int, ok bool) {
	b, err := io.ReadAll(io.LimitReader(r, maxPreviewImage+1))
	if err != nil || len(b) == 0 || len(b) > maxPreviewImage {
		return nil, "", 0, 0, false
	}
	switch http.DetectContentType(b) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/gif":
		ext = ".gif"
	case "image/webp":
		ext = ".webp"
	default:
		return nil, "", 0, 0, false
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 16 || cfg.Height < 16 {
		return nil, "", 0, 0, false // a tracking pixel, or not an image after all
	}
	return b, ext, cfg.Width, cfg.Height, true
}

// headTags are a page's meta tags and title, keyed by lowercased property
// or name ("og:title", "description") and "title". The first of each
// wins. Reading stops at <body>.
func headTags(r io.Reader) map[string]string {
	tags := map[string]string{}
	z := html.NewTokenizer(r)
	inTitle := false
	for {
		switch z.Next() {
		case html.ErrorToken:
			return tags
		case html.TextToken:
			if inTitle {
				if _, seen := tags["title"]; !seen {
					tags["title"] = squash(string(z.Text()))
				}
			}
		case html.EndTagToken:
			if name, _ := z.TagName(); string(name) == "title" {
				inTitle = false
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "body":
				return tags
			case "title":
				inTitle = true
			case "meta":
				var key, content string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					switch string(k) {
					case "property", "name", "itemprop":
						if key == "" {
							key = strings.ToLower(strings.TrimSpace(string(v)))
						}
					case "content":
						content = squash(string(v))
					}
				}
				if key != "" && content != "" {
					if _, seen := tags[key]; !seen {
						tags[key] = content
					}
				}
			}
		}
	}
}

// readYouTube reads a video's title and channel from YouTube's oEmbed (its
// pages ask servers to accept cookies first) and its widest thumbnail.
func (p *previewer) readYouTube(ctx context.Context, id string) (page, error) {
	q := url.Values{"format": {"json"}, "url": {"https://www.youtube.com/watch?v=" + id}}
	resp, err := p.get(ctx, p.oembed+"?"+q.Encode(), "application/json")
	if err != nil {
		return page{}, err
	}
	defer resp.Body.Close()
	var o struct {
		Title        string `json:"title"`
		AuthorName   string `json:"author_name"`
		ThumbnailURL string `json:"thumbnail_url"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&o); err != nil {
		return page{}, err
	}
	pg := page{kind: "video", title: squash(o.Title), description: squash(o.AuthorName), site: "YouTube"}
	// maxresdefault is 1280x720 when the video has one; mqdefault is always
	// there, also 16:9 (hqdefault, oEmbed's, is 4:3 with bars)
	for _, src := range []string{p.ytImage + id + "/maxresdefault.jpg", p.ytImage + id + "/mqdefault.jpg", o.ThumbnailURL} {
		if src == "" {
			continue
		}
		if img, ext, w, h, ok := p.fetchImage(ctx, src); ok {
			pg.image, pg.imageExt, pg.width, pg.height = img, ext, w, h
			break
		}
	}
	if pg.title == "" {
		return page{}, errors.New("no such video")
	}
	return pg, nil
}

// youtubeID is the video a YouTube link plays, or "" for any other link.
func youtubeID(u *url.URL) string {
	host := strings.TrimPrefix(u.Hostname(), "www.")
	var id string
	switch host {
	case "youtu.be":
		id = strings.Trim(u.Path, "/")
	case "youtube.com", "m.youtube.com", "music.youtube.com", "youtube-nocookie.com":
		switch p := strings.Split(strings.Trim(u.Path, "/"), "/"); {
		case len(p) == 1 && p[0] == "watch":
			id = u.Query().Get("v")
		case len(p) == 2 && (p[0] == "shorts" || p[0] == "embed" || p[0] == "live" || p[0] == "v"):
			id = p[1]
		}
	}
	if len(id) != 11 {
		return ""
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return ""
		}
	}
	return id
}

func first(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// squash trims s and folds its runs of white space to one space.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip cuts s to at most n characters, at a character boundary.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n-1])) + "…"
}
