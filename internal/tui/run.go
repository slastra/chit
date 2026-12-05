package tui

import (
	"context"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/slastra/chit/internal/protocol"
)

// Run shows the TUI until it is quit. It loads the notes first, so a
// signed-out session fails here, before the screen changes.
func Run(ctx context.Context, cfg Config) error {
	snap, err := cfg.Source.Snapshot(ctx)
	if err != nil {
		return err
	}
	m := newModel(cfg, snap)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	opts := []tea.ProgramOption{tea.WithContext(ctx)}
	if cfg.Images {
		// a picture's id rides in its placeholders' true color: it must
		// reach Kitty exactly, never rounded to a palette color
		opts = append(opts, tea.WithColorProfile(colorprofile.TrueColor))
	}
	p := tea.NewProgram(m, opts...)

	// changes from elsewhere: each one asks for a reload, and the model
	// gathers a burst of them into one
	go func() {
		since := snap.Seq
		for ctx.Err() == nil {
			_ = cfg.Source.Stream(ctx, since, func(c protocol.Change) error {
				if c.Seq > since {
					since = c.Seq
				}
				p.Send(changedMsg{})
				return nil
			})
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				p.Send(changedMsg{}) // catch up on what the gap missed
			}
		}
	}()
	_, err = p.Run()
	return err
}
