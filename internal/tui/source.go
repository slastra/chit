// Package tui is chit in the terminal: a list of notes beside the open one,
// search as you type, edits in $EDITOR, and pictures drawn by Kitty. It
// reads and writes through a Source (chitd when it runs, else the server)
// and updates live.
package tui

import (
	"context"
	"image/color"
	"time"

	"github.com/slastra/chit/internal/hlc"
	"github.com/slastra/chit/internal/protocol"
)

// Source is where notes come from and edits go. The CLI provides one that
// goes through chitd when it is running (offline, instant) and to the
// server when it isn't.
type Source interface {
	Snapshot(ctx context.Context) (*protocol.Snapshot, error)
	Ops(ctx context.Context, ops []protocol.Op) (*protocol.OpsResponse, error)
	// Stream calls fn for each change after since, until ctx ends or the
	// connection drops.
	Stream(ctx context.Context, since int64, fn func(protocol.Change) error) error
	People(ctx context.Context) ([]protocol.Person, error)
	// Search asks the server. An error means it couldn't be asked, and the
	// TUI searches its own copy instead.
	Search(ctx context.Context, q string) (*protocol.SearchResponse, error)
	Suggestions(ctx context.Context) (*protocol.SuggestionsResponse, error)
	AnswerSuggestion(ctx context.Context, id, status, label string) error
	// Image is a local file with a picture of the attachment: a picture,
	// or a video's poster frame; small (a square crop) when thumb is set.
	// It may download it first.
	Image(ctx context.Context, a protocol.Attachment, thumb bool) (string, error)
	Status(ctx context.Context) Status
}

// Status is how the connection stands, for the corner of the screen.
type Status struct {
	Online  bool
	Pending int    // edits waiting to be sent
	Via     string // "chitd" or "server"
	Error   string
}

// Config is what Run needs.
type Config struct {
	Source Source
	Me     string     // the signed-in user's id
	Clock  *hlc.Clock // stamps edits; observes every snapshot
	// Editor is the command a note opens in, e.g. ["nvim"].
	Editor []string
	// ParseWhen reads a reminder time ("17:30", "tomorrow 9:00").
	ParseWhen func(s string, now time.Time) (time.Time, error)
	// Images turns on pictures, drawn with Kitty's graphics protocol.
	Images bool
	// Accent colors the selection and the active shelf. Nil uses the
	// terminal's own blue.
	Accent color.Color
	// NerdIcons uses a Nerd Font's icons; otherwise plain Unicode.
	NerdIcons bool
}
