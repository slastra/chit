// Package client talks to chit-server. It has no PocketBase dependency, so
// the CLI and chitd stay small.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/slastra/chit/internal/protocol"
)

// ErrUnauthorized means the token is missing, expired or revoked.
var ErrUnauthorized = errors.New("not signed in, or the session expired: run chit login")

type Client struct {
	Server string
	Token  string
	Device string
	HTTP   *http.Client
}

func New(server, token, device string) *Client {
	return &Client{
		Server: strings.TrimRight(server, "/"),
		Token:  token,
		Device: device,
		HTTP:   &http.Client{Timeout: 30 * time.Second},
	}
}

// APIError is an error response from the server.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("server: %s (%d)", e.Message, e.Status) }

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, r)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", c.Token)
	}
	if c.Device != "" {
		req.Header.Set("X-Chit-Device", c.Device)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return decodeResponse(resp, out)
}

// decodeResponse turns an error status into an error, or decodes a JSON body
// into out (when out is not nil).
func decodeResponse(resp *http.Response, out any) error {
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Message == "" {
			e.Message = resp.Status
		}
		return &APIError{Status: resp.StatusCode, Message: e.Message}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// Auth is a signed-in session.
type Auth struct {
	Token string
	User  protocol.Person
}

type authResponse struct {
	Token  string          `json:"token"`
	Record protocol.Person `json:"record"`
}

func (c *Client) Login(ctx context.Context, email, password string) (*Auth, error) {
	var resp authResponse
	err := c.do(ctx, http.MethodPost, "/api/collections/users/auth-with-password",
		map[string]string{"identity": email, "password": password}, &resp)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Status == http.StatusBadRequest {
			return nil, errors.New("wrong email or password")
		}
		return nil, err
	}
	return &Auth{Token: resp.Token, User: resp.Record}, nil
}

// Refresh trades the current token for a fresh one.
func (c *Client) Refresh(ctx context.Context) (*Auth, error) {
	var resp authResponse
	if err := c.do(ctx, http.MethodPost, "/api/collections/users/auth-refresh", nil, &resp); err != nil {
		return nil, err
	}
	return &Auth{Token: resp.Token, User: resp.Record}, nil
}

// TokenExpiry reads the exp claim of a PocketBase token. It does not verify
// the signature; the server does that.
func TokenExpiry(token string) (time.Time, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return time.Time{}, false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(b, &claims) != nil || claims.Exp == 0 {
		return time.Time{}, false
	}
	return time.Unix(claims.Exp, 0), true
}

func (c *Client) People(ctx context.Context) ([]protocol.Person, error) {
	var resp struct {
		Items []protocol.Person `json:"items"`
	}
	err := c.do(ctx, http.MethodGet, "/api/collections/users/records?perPage=500&sort=name&fields=id,name,email", nil, &resp)
	return resp.Items, err
}

func (c *Client) Snapshot(ctx context.Context) (*protocol.Snapshot, error) {
	var s protocol.Snapshot
	err := c.do(ctx, http.MethodGet, "/api/chit/snapshot", nil, &s)
	return &s, err
}

// Search asks the server for the notes that match q. An error that is not
// an *APIError means the server could not be reached.
func (c *Client) Search(ctx context.Context, q string) (*protocol.SearchResponse, error) {
	var resp protocol.SearchResponse
	err := c.do(ctx, http.MethodGet, "/api/chit/search?q="+url.QueryEscape(q), nil, &resp)
	return &resp, err
}

// Features asks which optional parts the server has on. A server from
// before them answers 404, an *APIError.
func (c *Client) Features(ctx context.Context) (*protocol.Features, error) {
	var f protocol.Features
	err := c.do(ctx, http.MethodGet, "/api/chit/features", nil, &f)
	return &f, err
}

// Suggestions is the caller's label suggestions waiting for an answer.
func (c *Client) Suggestions(ctx context.Context) (*protocol.SuggestionsResponse, error) {
	var resp protocol.SuggestionsResponse
	err := c.do(ctx, http.MethodGet, "/api/chit/suggestions", nil, &resp)
	return &resp, err
}

// AnswerSuggestion records what was done with a suggestion: status is
// protocol.SuggestionAccepted (label is what the note was filed under) or
// protocol.SuggestionDismissed. It applies nothing; labels are set with ops.
func (c *Client) AnswerSuggestion(ctx context.Context, id, status, label string) error {
	return c.do(ctx, http.MethodPost, "/api/chit/suggestions/"+url.PathEscape(id),
		protocol.SuggestionAnswer{Status: status, Label: label}, nil)
}

// SetSuggestions turns the caller's label suggestions on or off.
func (c *Client) SetSuggestions(ctx context.Context, enabled bool) error {
	return c.do(ctx, http.MethodPost, "/api/chit/suggestions/settings", protocol.SuggestionSettings{Enabled: enabled}, nil)
}

func (c *Client) Ops(ctx context.Context, ops []protocol.Op) (*protocol.OpsResponse, error) {
	var resp protocol.OpsResponse
	err := c.do(ctx, http.MethodPost, "/api/chit/ops", protocol.OpsRequest{Device: c.Device, Ops: ops}, &resp)
	return &resp, err
}

func (c *Client) Changes(ctx context.Context, since int64) (*protocol.ChangesResponse, error) {
	var resp protocol.ChangesResponse
	err := c.do(ctx, http.MethodGet, "/api/chit/changes?since="+strconv.FormatInt(since, 10), nil, &resp)
	return &resp, err
}

func (c *Client) Share(ctx context.Context, note, user, role string) (int64, error) {
	var resp protocol.SeqResponse
	err := c.do(ctx, http.MethodPost, "/api/chit/notes/"+url.PathEscape(note)+"/members",
		protocol.ShareRequest{User: user, Role: role}, &resp)
	return resp.Seq, err
}

// Invite invites someone by email, sharing note with them when given.
func (c *Client) Invite(ctx context.Context, email, note, role string) (*protocol.InviteResponse, error) {
	var resp protocol.InviteResponse
	err := c.do(ctx, http.MethodPost, "/api/chit/invites", protocol.InviteRequest{Email: email, Note: note, Role: role}, &resp)
	return &resp, err
}

func (c *Client) Unshare(ctx context.Context, note, user string) (int64, error) {
	var resp protocol.SeqResponse
	err := c.do(ctx, http.MethodDelete, "/api/chit/notes/"+url.PathEscape(note)+"/members/"+url.PathEscape(user), nil, &resp)
	return resp.Seq, err
}

// pieceTries is how many times in a row a piece may fail before Upload
// gives up (and the caller tries again later, from where it got to).
const pieceTries = 4

// Upload sends the file at path to noteID as attachment id, in pieces of
// protocol.UploadChunk read straight from disk. An upload the server
// already holds part of carries on from there, and a piece that fails is
// tried again from wherever the server says it got to. progress, if not
// nil, hears how many bytes have gone.
func (c *Client) Upload(ctx context.Context, noteID, id, path string, progress func(sent int64)) (*protocol.AttachResponse, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	size := st.Size()
	start := protocol.UploadStart{ID: id, Name: filepath.Base(path), Size: size}
	var state protocol.UploadState
	if err := c.do(ctx, http.MethodPost, "/api/chit/notes/"+url.PathEscape(noteID)+"/uploads", start, &state); err != nil {
		return nil, err
	}
	for failed := 0; state.Attachment == nil; {
		n := min(protocol.UploadChunk, size-state.Offset)
		next, err := c.sendPiece(ctx, id, state.Offset, io.NewSectionReader(f, state.Offset, n), n, progress)
		if err == nil {
			state, failed = *next, 0
			continue
		}
		var ae *APIError
		lost := errors.As(err, &ae) && ae.Status == http.StatusNotFound // dropped by the server: start over
		if ctx.Err() != nil || errors.Is(err, ErrUnauthorized) || (ae != nil && !lost && !transient(ae.Status)) {
			return nil, err
		}
		if failed++; failed >= pieceTries {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Duration(failed) * 2 * time.Second):
		}
		// ask where it got to
		if err := c.do(ctx, http.MethodPost, "/api/chit/notes/"+url.PathEscape(noteID)+"/uploads", start, &state); err != nil {
			return nil, err
		}
	}
	if progress != nil {
		progress(size)
	}
	return &protocol.AttachResponse{Seq: state.Seq, Attachment: *state.Attachment}, nil
}

// transient is an error status worth another try.
func transient(status int) bool {
	return status >= 500 || status == http.StatusRequestTimeout || status == http.StatusTooManyRequests
}

// sendPiece sends n bytes of the file at offset. A 409 (the server holds a
// different amount) is not an error: the state it carries says where to go
// on from.
func (c *Client) sendPiece(ctx context.Context, id string, offset int64, body io.Reader, n int64, progress func(int64)) (*protocol.UploadState, error) {
	if progress != nil {
		body = &counting{r: body, at: offset, report: progress}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.Server+"/api/chit/uploads/"+url.PathEscape(id), body)
	if err != nil {
		return nil, err
	}
	req.ContentLength = n
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("X-Chit-Device", c.Device)
	// 4 MB at 1 Mbps is half a minute; the last piece also waits for the
	// server to store the file (and read a video)
	resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var state protocol.UploadState
	if resp.StatusCode == http.StatusConflict {
		if err := json.NewDecoder(resp.Body).Decode(&state); err != nil {
			return nil, err
		}
		return &state, nil
	}
	if err := decodeResponse(resp, &state); err != nil {
		return nil, err
	}
	return &state, nil
}

// counting reports the running total of bytes read through it.
type counting struct {
	r      io.Reader
	at     int64
	report func(int64)
}

func (c *counting) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.at += int64(n)
	c.report(c.at)
	return n, err
}

// Download writes an attachment to w, fetching a short-lived file token first.
// thumb is "" for the original, or one of the sizes in protocol.Attachment.
func (c *Client) Download(ctx context.Context, a protocol.Attachment, thumb string, w io.Writer) error {
	var tok struct {
		Token string `json:"token"`
	}
	if err := c.do(ctx, http.MethodPost, "/api/files/token", nil, &tok); err != nil {
		return err
	}
	q := url.Values{"token": {tok.Token}}
	if thumb != "" {
		q.Set("thumb", thumb)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Server+a.FilePath()+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := (&http.Client{Timeout: 10 * time.Minute}).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return decodeResponse(resp, nil)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// Stream follows the live feed from since, calling fn for each change, and
// reconnects with Last-Event-ID until ctx ends. A connection with no bytes
// for staleAfter (two missed pings) counts as dead.
func (c *Client) Stream(ctx context.Context, since int64, fn func(protocol.Change) error) error {
	return c.StreamWith(ctx, since, fn, StreamHooks{})
}

// StreamHooks report stream life to a long-running client (chitd). Each may
// be nil.
type StreamHooks struct {
	OnConnect    func()
	OnDisconnect func(error)
	// OnCursor gets every cursor move, including the payload-free "cursor"
	// events that skip rows the reader cannot see.
	OnCursor func(int64)
}

// StreamWith is Stream with hooks.
func (c *Client) StreamWith(ctx context.Context, since int64, fn func(protocol.Change) error, hooks StreamHooks) error {
	const staleAfter = 2*time.Minute + 10*time.Second
	cursor := since
	backoff := time.Second
	for {
		err := c.streamOnce(ctx, &cursor, staleAfter, fn, hooks)
		if hooks.OnDisconnect != nil && ctx.Err() == nil {
			hooks.OnDisconnect(err)
		}
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, ErrUnauthorized) {
			return err
		}
		var fnErr *callbackError
		if errors.As(err, &fnErr) {
			return fnErr.err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

type callbackError struct{ err error }

func (e *callbackError) Error() string { return e.err.Error() }

func (c *Client) streamOnce(ctx context.Context, cursor *int64, staleAfter time.Duration, fn func(protocol.Change) error, hooks StreamHooks) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Server+"/api/chit/stream?since="+strconv.FormatInt(*cursor, 10), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", c.Token)
	req.Header.Set("X-Chit-Device", c.Device)
	if *cursor > 0 {
		req.Header.Set("Last-Event-ID", strconv.FormatInt(*cursor, 10))
	}
	resp, err := (&http.Client{}).Do(req) // no overall timeout: the stream is long-lived
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return ErrUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("stream: %s", resp.Status)
	}
	if hooks.OnConnect != nil {
		hooks.OnConnect()
	}

	// Watchdog: any line (data or ping) proves the connection is alive.
	alive := make(chan struct{}, 1)
	go func() {
		t := time.NewTimer(staleAfter)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-alive:
				t.Reset(staleAfter)
			case <-t.C:
				cancel()
				return
			}
		}
	}()

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var id, event string
	var data strings.Builder
	for sc.Scan() {
		select {
		case alive <- struct{}{}:
		default:
		}
		line := sc.Text()
		switch {
		case line == "":
			moved := false
			if id != "" {
				if n, err := strconv.ParseInt(id, 10, 64); err == nil && n != *cursor {
					*cursor, moved = n, true
				}
			}
			if event == "change" && data.Len() > 0 {
				var ch protocol.Change
				if err := json.Unmarshal([]byte(data.String()), &ch); err == nil {
					if err := fn(ch); err != nil {
						return &callbackError{err}
					}
				}
			} else if moved && hooks.OnCursor != nil {
				hooks.OnCursor(*cursor)
			}
			id, event = "", ""
			data.Reset()
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(line[3:])
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(line[6:])
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(line[5:], " "))
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return io.ErrUnexpectedEOF
}
