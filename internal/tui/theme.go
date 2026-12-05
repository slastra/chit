package tui

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"

	"charm.land/lipgloss/v2"
)

// The screen is mostly the terminal's own text on its own background.
// Color marks only what needs it, and comes from the terminal's palette
// (so it follows the Kitty theme) or the accent the desktop's theme.json
// names. The ten note colors are the exception: they belong to the notes,
// which are shared, so they are the same hues the app shows.

type theme struct {
	accent   lipgloss.Style // the selection, the active shelf, the cursor
	faint    lipgloss.Style
	bold     lipgloss.Style
	title    lipgloss.Style
	label    lipgloss.Style
	remind   lipgloss.Style
	warn     lipgloss.Style
	ok       lipgloss.Style
	checked  lipgloss.Style
	link     lipgloss.Style
	selected lipgloss.Style // the row under the cursor
	rule     lipgloss.Style
	key      lipgloss.Style // a key in the help
}

func newTheme(accent color.Color) theme {
	if accent == nil {
		accent = lipgloss.ANSIColor(4)
	}
	return theme{
		accent:   lipgloss.NewStyle().Foreground(accent),
		faint:    lipgloss.NewStyle().Faint(true),
		bold:     lipgloss.NewStyle().Bold(true),
		title:    lipgloss.NewStyle().Bold(true),
		label:    lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(6)),
		remind:   lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(3)),
		warn:     lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(1)),
		ok:       lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(2)),
		checked:  lipgloss.NewStyle().Faint(true).Strikethrough(true),
		link:     lipgloss.NewStyle().Foreground(accent).Underline(true),
		selected: lipgloss.NewStyle().Foreground(accent).Bold(true),
		rule:     lipgloss.NewStyle().Faint(true),
		key:      lipgloss.NewStyle().Foreground(accent).Bold(true),
	}
}

// noteHues are the note colors, as the app draws them.
var noteHues = map[string]string{
	"red": "#E06C75", "orange": "#E5965B", "yellow": "#E5C07B", "green": "#8FBF6F", "teal": "#56B6C2",
	"blue": "#61AFEF", "purple": "#A98BE0", "pink": "#E88FC1", "brown": "#B08A68", "gray": "#8A9099",
}

func hue(name string) (color.Color, bool) {
	h, ok := noteHues[name]
	if !ok {
		return nil, false
	}
	return lipgloss.Color(h), true
}

// Accent reads the accent from the desktop theme file the app also reads
// (~/.config/chit/theme.json), or nil when there is none.
func Accent() color.Color {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil
	}
	b, err := os.ReadFile(filepath.Join(dir, "chit", "theme.json"))
	if err != nil {
		return nil
	}
	var t struct {
		Accent string `json:"accent"`
	}
	if json.Unmarshal(b, &t) != nil || len(t.Accent) != 7 || t.Accent[0] != '#' {
		return nil
	}
	return lipgloss.Color(t.Accent)
}
