package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/client"
	"github.com/slastra/chit/internal/protocol"
)

// serve runs the routes on a real listener, so a client can be cut off
// midway as a network would.
func serve(e *env) *httptest.Server {
	srv := httptest.NewServer(e.routes())
	e.t.Cleanup(srv.Close)
	return srv
}

func authOf(t *testing.T, u *core.Record) string {
	t.Helper()
	tok, err := u.NewAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

// fileOf writes size patterned bytes to a file named name.
func fileOf(t *testing.T, name string, size int) (string, []byte) {
	t.Helper()
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i * 7)
	}
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return p, b
}

// call makes one request to the upload routes and decodes the state.
func upCall(t *testing.T, srv *httptest.Server, token, method, path string, offset int64, body io.Reader) (int, protocol.UploadState) {
	t.Helper()
	req, _ := http.NewRequest(method, srv.URL+path, body)
	req.Header.Set("Authorization", token)
	if method == http.MethodPatch {
		req.Header.Set("Upload-Offset", strconv.FormatInt(offset, 10))
	} else {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st protocol.UploadState
	_ = json.NewDecoder(resp.Body).Decode(&st)
	return resp.StatusCode, st
}

func startBody(id, name string, size int) io.Reader {
	b, _ := json.Marshal(protocol.UploadStart{ID: id, Name: name, Size: int64(size)})
	return bytes.NewReader(b)
}

func TestChunkedUpload(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note, _ := shaun.newList("Clips")
	srv := serve(e)
	c := client.New(srv.URL, authOf(t, shaun.user), "desk")

	// 9 MB: two whole pieces and a short one
	path, want := fileOf(t, "clip.bin", 9<<20)
	id := newID()
	var seen []int64
	resp, err := c.Upload(context.Background(), note, id, path, func(n int64) { seen = append(seen, n) })
	if err != nil {
		t.Fatal(err)
	}
	if a := resp.Attachment; a.ID != id || a.Size != int64(len(want)) || a.Name != "clip.bin" || resp.Seq == 0 {
		t.Fatalf("attachment = %+v, seq %d", a, resp.Seq)
	}
	for i := 1; i < len(seen); i++ {
		if seen[i] < seen[i-1] {
			t.Fatalf("progress went back: %v", seen[i-1:i+1])
		}
	}
	if seen[len(seen)-1] != int64(len(want)) {
		t.Fatalf("progress ended at %d", seen[len(seen)-1])
	}
	if got := storedBytes(t, e.app, id); !bytes.Equal(got, want) {
		t.Fatalf("stored %d bytes, not the file", len(got))
	}
	if _, err := os.Stat(filepath.Join(uploadsDir(e.app), id)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pieces were kept: %v", err)
	}

	// asking again after it landed: the attachment, not a second copy
	code, st := upCall(t, srv, c.Token, http.MethodPost, "/api/chit/notes/"+note+"/uploads", 0, startBody(id, "clip.bin", len(want)))
	if code != http.StatusOK || st.Attachment == nil || st.Attachment.ID != id {
		t.Fatalf("retry after landing: %d %+v", code, st)
	}
}

func TestChunkedUploadResumes(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note, _ := shaun.newList("Clips")
	srv := serve(e)
	token := authOf(t, shaun.user)
	path, want := fileOf(t, "long.bin", 6<<20)
	id := newID()

	code, st := upCall(t, srv, token, http.MethodPost, "/api/chit/notes/"+note+"/uploads", 0, startBody(id, "long.bin", len(want)))
	if code != http.StatusOK || st.Offset != 0 {
		t.Fatalf("start: %d %+v", code, st)
	}
	// a piece at the wrong place is told the right one
	code, st = upCall(t, srv, token, http.MethodPatch, "/api/chit/uploads/"+id, 1000, bytes.NewReader(want[1000:2000]))
	if code != http.StatusConflict || st.Offset != 0 {
		t.Fatalf("wrong offset: %d %+v", code, st)
	}

	// a piece cut off by the network keeps what arrived
	req, _ := http.NewRequest(http.MethodPatch, srv.URL+"/api/chit/uploads/"+id,
		io.MultiReader(bytes.NewReader(want[:1<<20]), failing{}))
	req.ContentLength = 4 << 20
	req.Header.Set("Authorization", token)
	req.Header.Set("Upload-Offset", "0")
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("a body that failed midway was accepted")
	}
	code, st = upCall(t, srv, token, http.MethodPost, "/api/chit/notes/"+note+"/uploads", 0, startBody(id, "long.bin", len(want)))
	if code != http.StatusOK || st.Offset <= 0 || st.Offset > 1<<20 {
		t.Fatalf("after the cut: %d %+v", code, st)
	}
	held := st.Offset

	// the client carries on from there
	c := client.New(srv.URL, token, "desk")
	first := int64(-1)
	resp, err := c.Upload(context.Background(), note, id, path, func(n int64) {
		if first < 0 {
			first = n
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if first < held {
		t.Fatalf("started again from %d, the server held %d", first, held)
	}
	if got := storedBytes(t, e.app, id); resp.Attachment.Size != int64(len(want)) || !bytes.Equal(got, want) {
		t.Fatalf("stored %d bytes, not the file", len(got))
	}
}

func TestChunkedUploadRefusals(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	pat := e.user("pat")
	note, _ := shaun.newList("Mine")
	srv := serve(e)
	token := authOf(t, shaun.user)
	start := "/api/chit/notes/" + note + "/uploads"

	if code, _ := upCall(t, srv, token, http.MethodPost, start, 0, startBody(newID(), "empty.txt", 0)); code != http.StatusBadRequest {
		t.Fatalf("empty file: %d", code)
	}
	if code, _ := upCall(t, srv, token, http.MethodPost, start, 0, startBody(newID(), "huge.bin", int(protocol.MaxAttachmentSize)+1)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too big: %d", code)
	}
	if code, _ := upCall(t, srv, authOf(t, pat), http.MethodPost, start, 0, startBody(newID(), "a.txt", 3)); code != http.StatusNotFound {
		t.Fatalf("someone else's note: %d", code)
	}
	if code, _ := upCall(t, srv, token, http.MethodPatch, "/api/chit/uploads/"+newID(), 0, bytes.NewReader([]byte("abc"))); code != http.StatusNotFound {
		t.Fatalf("unknown upload: %d", code)
	}

	// someone else can't add to it, and a piece can't run past the end
	id := newID()
	upCall(t, srv, token, http.MethodPost, start, 0, startBody(id, "a.txt", 3))
	if code, _ := upCall(t, srv, authOf(t, pat), http.MethodPatch, "/api/chit/uploads/"+id, 0, bytes.NewReader([]byte("abc"))); code != http.StatusNotFound {
		t.Fatalf("someone else's upload: %d", code)
	}
	if code, _ := upCall(t, srv, token, http.MethodPatch, "/api/chit/uploads/"+id, 0, bytes.NewReader([]byte("abcd"))); code != http.StatusBadRequest {
		t.Fatalf("past the end: %d", code)
	}
	if code, st := upCall(t, srv, token, http.MethodPost, start, 0, startBody(id, "a.txt", 3)); code != http.StatusOK || st.Offset != 0 {
		t.Fatalf("after the refusals: %d %+v", code, st)
	}
}

func TestSweepDropsAbandonedUploads(t *testing.T) {
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note, _ := shaun.newList("Clips")
	srv := serve(e)
	token := authOf(t, shaun.user)
	old, fresh := newID(), newID()
	for _, id := range []string{old, fresh} {
		upCall(t, srv, token, http.MethodPost, "/api/chit/notes/"+note+"/uploads", 0, startBody(id, "a.bin", 10))
	}
	then := time.Now().Add(-uploadIdle - time.Hour)
	if err := os.Chtimes(filepath.Join(uploadsDir(e.app), old, "a.bin"), then, then); err != nil {
		t.Fatal(err)
	}
	sweepUploads(e.app)
	if _, err := os.Stat(filepath.Join(uploadsDir(e.app), old)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the abandoned upload is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(uploadsDir(e.app), fresh)); err != nil {
		t.Fatalf("the fresh upload went too: %v", err)
	}
}

type failing struct{}

func (failing) Read([]byte) (int, error) { return 0, errors.New("the network went away") }

// storedBytes reads back what the server stored for attachment id.
func storedBytes(t *testing.T, app core.App, id string) []byte {
	t.Helper()
	rec, err := app.FindRecordById(protocol.Attachments, id)
	if err != nil {
		t.Fatal(err)
	}
	fsys, err := app.NewFilesystem()
	if err != nil {
		t.Fatal(err)
	}
	defer fsys.Close()
	r, err := fsys.GetReader(rec.BaseFilesPath() + "/" + rec.GetString("file"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
