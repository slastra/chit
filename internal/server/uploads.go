package server

import (
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/apis"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/slastra/chit/internal/protocol"
)

// Chunked uploads (docs/design.md, Attachments). Each upload in progress is
// a folder under pb_data/chit_uploads named by the attachment id, holding
// upload.json (whose upload it is) and the file so far, under its own name
// so the stored attachment gets that name. pb_data is the server's volume,
// so an upload survives a redeploy.

// uploadIdle is how long an upload nobody touches is kept.
const uploadIdle = 24 * time.Hour

type partial struct {
	User string `json:"user"`
	Note string `json:"note"`
	Name string `json:"name"`
	Size int64  `json:"size"`
}

func uploadsDir(app core.App) string { return filepath.Join(app.DataDir(), "chit_uploads") }

// keyedLocks serialize the work on one key. Keys hash onto a fixed set, so
// the locks need no cleanup; two keys may share one now and then.
type keyedLocks [64]sync.Mutex

func (l *keyedLocks) lock(key string) func() {
	h := fnv.New32a()
	h.Write([]byte(key))
	mu := &l[h.Sum32()%uint32(len(l))]
	mu.Lock()
	return mu.Unlock
}

// uploadLocks serialize the requests for one upload: two pieces at once
// would both pass the offset check.
var uploadLocks keyedLocks

func lockUpload(id string) func() { return uploadLocks.lock(id) }

// fileName is the name an upload is stored under: its last path element,
// never empty or a dot.
func fileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	if name == "." || name == "/" || name == ".." || name == "" {
		return "file"
	}
	return name
}

type upload struct {
	dir  string
	meta partial
}

func (u upload) path() string { return filepath.Join(u.dir, fileName(u.meta.Name)) }

// held is how much of the file the server has.
func (u upload) held() (int64, error) {
	st, err := os.Stat(u.path())
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// findUpload reads upload id's record; ok is false when there is none.
func findUpload(app core.App, id string) (u upload, ok bool, err error) {
	u.dir = filepath.Join(uploadsDir(app), id)
	b, err := os.ReadFile(filepath.Join(u.dir, "upload.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return u, false, nil
	}
	if err != nil {
		return u, false, err
	}
	return u, true, json.Unmarshal(b, &u.meta)
}

// landed answers for an upload whose attachment is already stored: the
// answer to it got lost, and the client asks again.
func landed(app core.App, me, noteID, id string) (*protocol.UploadState, error) {
	rec, err := app.FindRecordById(protocol.Attachments, id)
	if err != nil {
		return nil, nil
	}
	if noteID != "" && rec.GetString("note") != noteID {
		return nil, errBadRequest
	}
	if acc, _, err := noteAccess(app, me, rec.GetString("note")); err != nil || acc == noAccess {
		return nil, errNotFound
	}
	seq, err := head(app)
	if err != nil {
		return nil, err
	}
	a := attachmentOf(rec)
	return &protocol.UploadState{Offset: a.Size, Seq: seq, Attachment: &a}, nil
}

func handleStartUpload(e *core.RequestEvent) error {
	var req protocol.UploadStart
	if err := e.BindBody(&req); err != nil {
		return apis.NewBadRequestError("bad body", err)
	}
	if !recordID.MatchString(req.ID) {
		return apis.NewBadRequestError("\"id\" must be a new 15-character id", nil)
	}
	if req.Size <= 0 {
		return apis.NewBadRequestError("the file is empty", nil)
	}
	if req.Size > protocol.MaxAttachmentSize {
		return e.Error(http.StatusRequestEntityTooLarge,
			"files can be at most "+strconv.FormatInt(protocol.MaxAttachmentSize>>20, 10)+" MB", nil)
	}
	noteID := e.Request.PathValue("id")
	me := e.Auth.Id
	unlock := lockUpload(req.ID)
	defer unlock()

	if st, err := landed(e.App, me, noteID, req.ID); err != nil || st != nil {
		if err != nil {
			return uploadErr(err)
		}
		return e.JSON(http.StatusOK, st)
	}
	acc, note, err := noteAccess(e.App, me, noteID)
	if err != nil {
		return err
	}
	if note == nil || acc == noAccess || note.GetBool("deleted") {
		return mapErr(errNotFound)
	}
	if acc < canEdit {
		return mapErr(errNotAllowed)
	}

	want := partial{User: me, Note: noteID, Name: fileName(req.Name), Size: req.Size}
	u, ok, err := findUpload(e.App, req.ID)
	if err != nil {
		return err
	}
	if ok && u.meta != want {
		return apis.NewBadRequestError("that id belongs to another upload", nil)
	}
	if !ok {
		u.meta = want
		if err := os.MkdirAll(u.dir, 0o700); err != nil {
			return err
		}
		b, _ := json.Marshal(u.meta)
		if err := os.WriteFile(filepath.Join(u.dir, "upload.json"), b, 0o600); err != nil {
			return err
		}
		if err := os.WriteFile(u.path(), nil, 0o600); err != nil {
			return err
		}
	}
	held, err := u.held()
	if err != nil {
		return err
	}
	// resuming counts as a touch, so the sweep leaves it be
	now := time.Now()
	_ = os.Chtimes(u.path(), now, now)
	return e.JSON(http.StatusOK, protocol.UploadState{Offset: held})
}

func handleUploadPiece(e *core.RequestEvent, b *Broker) error {
	id := e.Request.PathValue("id")
	offset, err := strconv.ParseInt(e.Request.Header.Get("Upload-Offset"), 10, 64)
	if err != nil || offset < 0 {
		return apis.NewBadRequestError("send the piece's place in the file as Upload-Offset", nil)
	}
	me := e.Auth.Id
	unlock := lockUpload(id)
	defer unlock()

	u, ok, err := findUpload(e.App, id)
	if err != nil {
		return err
	}
	if !ok || u.meta.User != me {
		if st, err := landed(e.App, me, "", id); err != nil || st != nil {
			if err != nil {
				return uploadErr(err)
			}
			return e.JSON(http.StatusOK, st)
		}
		return e.NotFoundError("no such upload; start it again", nil)
	}
	held, err := u.held()
	if err != nil {
		return err
	}
	if offset != held {
		return e.JSON(http.StatusConflict, protocol.UploadState{Offset: held})
	}
	left := u.meta.Size - held
	if e.Request.ContentLength > left {
		return apis.NewBadRequestError("the piece runs past the end of the file", nil)
	}

	f, err := os.OpenFile(u.path(), os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(e.Request.Body, left))
	if copyErr == nil && n == left {
		// a body without a length could still run on
		if extra, _ := e.Request.Body.Read(make([]byte, 1)); extra > 0 {
			_ = f.Truncate(held)
			f.Close()
			return apis.NewBadRequestError("the piece runs past the end of the file", nil)
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	// what arrived of a piece cut off stays: the client asks where to go on
	if copyErr != nil {
		return apis.NewBadRequestError("the piece was cut off", copyErr)
	}
	held += n
	if held < u.meta.Size {
		return e.JSON(http.StatusOK, protocol.UploadState{Offset: held})
	}

	file, err := filesystem.NewFileFromPath(u.path())
	if err != nil {
		return err
	}
	a, seq, err := attach(e.App, e.Auth, deviceOf(e), u.meta.Note, id, file)
	if err != nil {
		if errors.Is(err, errBadRequest) || errors.Is(err, errNotFound) || errors.Is(err, errNotAllowed) {
			// it will never land: the note is gone, or they no longer edit it
			_ = os.RemoveAll(u.dir)
			return uploadErr(err)
		}
		// kept: a retry of the last piece (an empty one at the end) stores it
		return apis.NewBadRequestError("upload rejected: "+strings.TrimRight(err.Error(), "."), nil)
	}
	_ = os.RemoveAll(u.dir)
	b.Notify()
	return e.JSON(http.StatusOK, protocol.UploadState{Offset: held, Seq: seq, Attachment: a})
}

func uploadErr(err error) error {
	if errors.Is(err, errBadRequest) {
		return apis.NewBadRequestError("that id belongs to another note's file", nil)
	}
	return mapErr(err)
}

// sweepUploads drops uploads nobody has touched for a day.
func sweepUploads(app core.App) {
	entries, err := os.ReadDir(uploadsDir(app))
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-uploadIdle)
	for _, ent := range entries {
		id := ent.Name()
		unlock := lockUpload(id)
		u, ok, err := findUpload(app, id)
		last := time.Time{}
		if ok && err == nil {
			if st, err := os.Stat(u.path()); err == nil {
				last = st.ModTime()
			}
		} else if info, err := ent.Info(); err == nil {
			last = info.ModTime() // a folder without its record: whenever it was made
		}
		if last.Before(cutoff) {
			if err := os.RemoveAll(u.dir); err != nil {
				app.Logger().Warn("dropping an abandoned upload", "id", id, "error", err)
			}
		}
		unlock()
	}
}
