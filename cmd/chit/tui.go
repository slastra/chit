package main

// chit tui: the terminal interface.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/slastra/chit/internal/client"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/sock"
	"github.com/slastra/chit/internal/tui"
)

func tuiCmd() *cobra.Command {
	var noImages bool
	cmd := &cobra.Command{
		Use:   "tui",
		Short: "Browse, search and edit notes in the terminal",
		Long: "A list of your notes beside the open one. / searches as you type, e edits a\n" +
			"note in $VISUAL or $EDITOR (nvim when neither is set), and ? lists the keys.\n" +
			"It works through chitd when it is running, so it works offline and updates\n" +
			"live. In Kitty it draws pictures, drawings and video posters.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			s, err := open(ctx)
			if err != nil {
				return err
			}
			src := &tuiSource{s: s}
			if s.chitd {
				src.sock = sock.New(sock.DefaultPath())
			}
			return tui.Run(ctx, tui.Config{
				Source:    src,
				Me:        s.cfg.User.ID,
				Clock:     s.clock,
				Editor:    editorCommand(),
				ParseWhen: parseWhen,
				Images:    !noImages && kittyGraphics(),
				Accent:    tui.Accent(),
				NerdIcons: nerdFont(),
			})
		},
	}
	cmd.Flags().BoolVar(&noImages, "no-images", false, "don't draw pictures, even in Kitty")
	return cmd
}

// kittyGraphics reports whether the terminal is Kitty, talking to us
// directly. Inside tmux or screen the graphics escapes don't get through.
func kittyGraphics() bool {
	if os.Getenv("TMUX") != "" || strings.HasPrefix(os.Getenv("TERM"), "screen") {
		return false
	}
	return os.Getenv("TERM") == "xterm-kitty" || os.Getenv("KITTY_WINDOW_ID") != ""
}

// nerdFont reports whether the terminal's font has Nerd Font icons:
// CHIT_ICONS=nerd or plain says, else Kitty's font settings are read.
func nerdFont() bool {
	switch os.Getenv("CHIT_ICONS") {
	case "nerd":
		return true
	case "plain":
		return false
	}
	if !kittyGraphics() {
		return false
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return false
	}
	files, _ := filepath.Glob(filepath.Join(dir, "kitty", "*.conf"))
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "font_family") && strings.Contains(strings.ToLower(line), "nerd") {
				return true
			}
		}
	}
	return false
}

// editorCommand is $VISUAL, else $EDITOR, else nvim if it's installed, else vi.
func editorCommand() []string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(os.Getenv(v)); len(f) > 0 {
			return f
		}
	}
	if _, err := exec.LookPath("nvim"); err == nil {
		return []string{"nvim"}
	}
	return []string{"vi"}
}

// tuiSource reads and writes through the session's backend (chitd when it
// runs), and asks the server directly for what only it has: search,
// suggestions, and pictures chitd can't fetch.
type tuiSource struct {
	s    *session
	sock *sock.Client
}

func (t *tuiSource) Snapshot(ctx context.Context) (*protocol.Snapshot, error) {
	return t.s.b.Snapshot(ctx)
}

func (t *tuiSource) Ops(ctx context.Context, ops []protocol.Op) (*protocol.OpsResponse, error) {
	return t.s.b.Ops(ctx, ops)
}

func (t *tuiSource) Stream(ctx context.Context, since int64, fn func(protocol.Change) error) error {
	return t.s.b.Stream(ctx, since, fn)
}

func (t *tuiSource) People(ctx context.Context) ([]protocol.Person, error) { return t.s.b.People(ctx) }

func (t *tuiSource) Search(ctx context.Context, q string) (*protocol.SearchResponse, error) {
	return t.s.c.Search(ctx, q)
}

func (t *tuiSource) Suggestions(ctx context.Context) (*protocol.SuggestionsResponse, error) {
	return t.s.c.Suggestions(ctx)
}

func (t *tuiSource) AnswerSuggestion(ctx context.Context, id, status, label string) error {
	return t.s.c.AnswerSuggestion(ctx, id, status, label)
}

// thumb is the size pictures are asked for: wide enough for any pane.
const thumb = "1080x0"

func (t *tuiSource) Image(ctx context.Context, a protocol.Attachment, small bool) (string, error) {
	size := thumb
	if small {
		size = "320x320"
	}
	// a file still waiting to upload is on this computer already
	if a.Pending && a.Local != "" {
		if _, err := os.Stat(a.Local); err == nil {
			return a.Local, nil
		}
	}
	poster := strings.HasPrefix(a.Type, "video/")
	if !poster && t.sock != nil {
		r, err := t.sock.Call(ctx, sock.Request{Op: "fetch", ID: a.ID, Thumb: size})
		if err == nil && r.OK && r.Path != "" {
			return r.Path, nil
		}
	}
	// straight from the server, kept in the cache so it's there offline
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	kind := "image"
	if poster {
		kind = "poster"
		a.File = a.Poster
	}
	path := filepath.Join(dir, "chit", "tui", kind, size, a.ID, filepath.Base(a.File))
	if _, err := os.Stat(path); err == nil {
		return path, nil
	}
	if a.File == "" {
		return "", errors.New("no picture yet")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	tmp := path + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return "", err
	}
	err = t.s.c.Download(ctx, a, size, f)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return "", err
	}
	return path, os.Rename(tmp, path)
}

func (t *tuiSource) Status(ctx context.Context) tui.Status {
	if t.sock != nil {
		st, err := t.sock.Status(ctx)
		if err != nil {
			return tui.Status{Via: "chitd", Error: err.Error()}
		}
		return tui.Status{Online: st.Online, Pending: st.Pending, Via: "chitd", Error: st.Error}
	}
	// the server answering at all, even "no such route", means it's there
	_, err := t.s.c.Features(ctx)
	var api *client.APIError
	return tui.Status{Online: err == nil || errors.As(err, &api), Via: "server"}
}
