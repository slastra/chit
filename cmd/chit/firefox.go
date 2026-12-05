package main

// The Firefox extension's other half: a native messaging host that saves
// what the right-click menu sends, and the commands that register it.

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/slastra/chit/internal/config"
	"github.com/slastra/chit/internal/notes"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/sock"
)

const (
	// nativeHost is the name the extension connects to.
	nativeHost = "us.lastra.chit"
	// extensionID is the extension's id, the only caller the host allows.
	extensionID = "chit@lastra.us"
	// maxMessage is the most a message to the host may be: an image up to
	// the attachment limit, base64-encoded, with room to spare.
	maxMessage = protocol.MaxAttachmentSize/3*4 + 1<<20
)

func firefoxCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "firefox",
		Short: "Set up the Firefox extension's connection to chit",
		Long: "The chit Firefox extension adds \"Save to chit\" to the right-click menu. It\n" +
			"hands what you clicked to chit on this computer, which saves it through chitd\n" +
			"(so it works offline) or straight to the server. Run `chit firefox install`\n" +
			"once so Firefox can find chit, then restart Firefox.",
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "install",
		Short: "Let the Firefox extension reach chit (once per computer)",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			manifest, wrapper, err := installNativeHost()
			if err != nil {
				return err
			}
			fmt.Printf("Firefox can reach chit now.\n  %s\n  %s\nRestart Firefox if it's running.\n", manifest, wrapper)
			return nil
		},
	}, &cobra.Command{
		Use:   "uninstall",
		Short: "Remove what install added",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			manifest, wrapper, err := nativeHostPaths()
			if err != nil {
				return err
			}
			for _, p := range []string{manifest, wrapper} {
				if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
			}
			fmt.Println("Removed. The extension can't reach chit until you install again.")
			return nil
		},
	})
	return cmd
}

func nativeHostPaths() (manifest, wrapper string, err error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "", err
	}
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" {
		data = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(home, ".mozilla", "native-messaging-hosts", nativeHost+".json"),
		filepath.Join(data, "chit", "firefox-host"), nil
}

// installNativeHost registers the host with Firefox. Firefox runs a host's
// path with no arguments of ours, so the path is a small script that runs
// this chit as `chit native-host`.
func installNativeHost() (manifest, wrapper string, err error) {
	manifest, wrapper, err = nativeHostPaths()
	if err != nil {
		return "", "", err
	}
	self, err := os.Executable()
	if err != nil {
		return "", "", err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(filepath.Dir(wrapper), 0o755); err != nil {
		return "", "", err
	}
	script := fmt.Sprintf("#!/bin/sh\n# Firefox runs this for the chit extension; written by `chit firefox install`.\nexec %q native-host \"$@\"\n", self)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		return "", "", err
	}
	b, _ := json.MarshalIndent(map[string]any{
		"name":               nativeHost,
		"description":        "chit: save from Firefox's right-click menu",
		"path":               wrapper,
		"type":               "stdio",
		"allowed_extensions": []string{extensionID},
	}, "", "  ")
	if err := os.MkdirAll(filepath.Dir(manifest), 0o755); err != nil {
		return "", "", err
	}
	return manifest, wrapper, os.WriteFile(manifest, append(b, '\n'), 0o644)
}

func nativeHostCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "native-host",
		Short:  "Talk to the Firefox extension (Firefox runs this)",
		Hidden: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return serveNative(cmd.Context(), os.Stdin, os.Stdout)
		},
	}
}

// ---- the wire ------------------------------------------------------------

// Native messaging frames each JSON message with its length, a 32-bit
// integer in the machine's byte order.

func readNative(r io.Reader) ([]byte, error) {
	var n uint32
	if err := binary.Read(r, binary.NativeEndian, &n); err != nil {
		return nil, err
	}
	if int64(n) > maxMessage {
		return nil, fmt.Errorf("a %d-byte message is too large", n)
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return b, err
}

func writeNative(w io.Writer, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := binary.Write(w, binary.NativeEndian, uint32(len(b))); err != nil {
		return err
	}
	_, err = w.Write(b)
	return err
}

type nativeRequest struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type nativeReply struct {
	ID     int    `json:"id"`
	Result any    `json:"result,omitempty"`
	Error  string `json:"error,omitempty"`
}

// clip is what the menu sends: what was clicked on, and where.
type clip struct {
	Kind      string `json:"kind"` // selection, image, video or page
	PageURL   string `json:"pageUrl"`
	PageTitle string `json:"pageTitle"`
	Selection string `json:"selection"`
	// SrcURL is the picture's or video's own address.
	SrcURL string `json:"srcUrl"`
	// Media is the picture's or video's bytes, which the extension fetches
	// itself (with the page's cookies; data: and blob: URLs included).
	// Missing when it couldn't: a streamed video, or one too large.
	Media *struct {
		Name string `json:"name"`
		Type string `json:"type"`
		Data string `json:"data"` // base64
	} `json:"media"`
}

// serveNative answers messages until Firefox closes the pipe. The session
// is opened once, on the first message.
func serveNative(ctx context.Context, in io.Reader, out io.Writer) error {
	r, w := bufio.NewReader(in), bufio.NewWriter(out)
	var s *session
	for {
		b, err := readNative(r)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var req nativeRequest
		reply := nativeReply{}
		if err := json.Unmarshal(b, &req); err != nil {
			reply.Error = "bad message: " + err.Error()
		} else {
			reply.ID = req.ID
			if s == nil {
				s, err = open(ctx)
			}
			if err != nil {
				reply.Error = "chit isn't signed in on this computer: run `chit login`"
			} else {
				cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
				reply.Result, err = handleNative(cctx, s, req)
				cancel()
				if err != nil {
					reply.Error = err.Error()
				}
			}
		}
		if err := writeNative(w, reply); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
}

func handleNative(ctx context.Context, s *session, req nativeRequest) (any, error) {
	if req.Method != "save" {
		return nil, fmt.Errorf("unknown method %q", req.Method)
	}
	var c clip
	if err := json.Unmarshal(req.Params, &c); err != nil {
		return nil, err
	}
	return saveClip(ctx, s, c)
}

// clipNote is the title and text of the note a clip makes: the page's
// title, and what was selected or the page's address. A picture or video
// that couldn't come along leaves its address instead.
func clipNote(c clip) (title, body string) {
	title = strings.TrimSpace(c.PageTitle)
	var parts []string
	if c.Kind == "selection" {
		parts = append(parts, strings.TrimSpace(c.Selection))
	}
	if c.Media == nil && c.SrcURL != "" && !strings.HasPrefix(c.SrcURL, "blob:") && !strings.HasPrefix(c.SrcURL, "data:") {
		parts = append(parts, c.SrcURL)
	}
	if c.PageURL != "" && c.PageURL != c.SrcURL {
		parts = append(parts, c.PageURL)
	}
	if r := []rune(title); len(r) > 200 {
		title = string(r[:200])
	}
	return title, strings.Join(parts, "\n\n")
}

// saveClip makes a note from a clip.
func saveClip(ctx context.Context, s *session, c clip) (any, error) {
	title, body := clipNote(c)
	if title == "" && body == "" && c.Media == nil {
		return nil, errors.New("nothing to save")
	}
	id := config.NewID()
	ops := []protocol.Op{s.op(protocol.Notes, id, "kind", "text")}
	if title != "" {
		ops = append(ops, s.op(protocol.Notes, id, "title", title))
	}
	if body != "" {
		ops = append(ops, s.op(protocol.Notes, id, "body", body))
	}
	if err := s.send(ctx, ops...); err != nil {
		return nil, err
	}
	name := notes.Title(protocol.Note{Title: title, Body: body})
	if c.Media != nil {
		if err := attachClip(ctx, s, id, c); err != nil {
			return nil, fmt.Errorf("the note is saved, but not the %s: %w", c.Kind, err)
		}
	}
	return map[string]string{"note": id, "title": name}, nil
}

// attachClip writes the clip's picture or video to a file and attaches it: through
// chitd, which copies it into its upload queue (so it waits out being
// offline), or straight to the server.
func attachClip(ctx context.Context, s *session, noteID string, c clip) error {
	data, err := base64.StdEncoding.DecodeString(c.Media.Data)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("it came through empty")
	}
	if int64(len(data)) > protocol.MaxAttachmentSize {
		return errors.New("it is over the 250 MB limit")
	}
	dir, err := os.MkdirTemp("", "chit-clip-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, clipName(c.Media.Name, c.Media.Type))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return err
	}
	if s.chitd {
		r, err := sock.New(sock.DefaultPath()).Call(ctx, sock.Request{Op: "attach", Note: noteID, Paths: []string{path}})
		if err != nil {
			return err
		}
		if !r.OK {
			return errors.New(r.Error)
		}
		return nil
	}
	_, err = s.c.Upload(ctx, noteID, config.NewID(), path, nil)
	return err
}

// clipName is a safe file name for a clipped picture or video, with an extension
// that matches its type.
func clipName(name, typ string) string {
	name = filepath.Base(strings.TrimSpace(name))
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < ' ' {
			return '-'
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		name = "clip"
	}
	if filepath.Ext(name) == "" {
		if ext, ok := usualExt[typ]; ok {
			name += ext
		} else if exts, _ := mime.ExtensionsByType(typ); len(exts) > 0 {
			name += exts[0]
		}
	}
	if r := []rune(name); len(r) > 100 {
		name = string(r[len(r)-100:])
	}
	return name
}

// usualExt is the extension a type's files usually have, where Go's table
// would pick an odd one (video/mp4 is .f4v there, first by name).
var usualExt = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/gif": ".gif", "image/webp": ".webp",
	"image/avif": ".avif", "image/svg+xml": ".svg", "video/mp4": ".mp4", "video/webm": ".webm",
	"video/quicktime": ".mov", "video/ogg": ".ogv",
}
