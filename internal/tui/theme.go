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
// names. Tints (the selection band, the pills) are the accent blended into
// the terminal's actual background, which the TUI asks the terminal for.
// The ten note colors are the exception: they belong to the notes, which
// are shared, so they are the hues the app shows.

type theme struct {
	accentColor color.Color
	bg          color.Color // the terminal's background, once it says
	icons       icons

	accent   lipgloss.Style
	faint    lipgloss.Style
	bold     lipgloss.Style
	title    lipgloss.Style
	label    lipgloss.Style
	remind   lipgloss.Style
	warn     lipgloss.Style
	ok       lipgloss.Style
	checked  lipgloss.Style
	link     lipgloss.Style
	selected lipgloss.Style // the selected note's title
	rule     lipgloss.Style
	key      lipgloss.Style // a key in the hints

	band    color.Color // the selected row's background
	dimBand color.Color // the same, while the note has focus
	tint    color.Color // pills and chips
}

// icons are the glyphs the screen uses: Nerd Font icons when the
// terminal's font has them, plain Unicode otherwise. Each is followed by a
// space where it's drawn, which Kitty lets a wide icon spill into.
type icons struct {
	open, done, picture, video, file, remind, shared, lock, label, search, online, offline string
}

var nerdIcons = icons{
	open: "\U000F0131", done: "\U000F0132", picture: "\U000F02E9", video: "\U000F0567", file: "\U000F0214",
	remind: "\U000F0020", shared: "\U000F0849", lock: "\U000F033E", label: "\U000F0315", search: "\U000F0349",
	online: "●", offline: "○",
}

var plainIcons = icons{
	open: "☐", done: "☑", picture: "▣", video: "▶", file: "▤", remind: "◷", shared: "⇄", lock: "⊘",
	label: "#", search: "/", online: "●", offline: "○",
}

func newTheme(accent color.Color, nerd bool) theme {
	t := theme{accentColor: accent, icons: plainIcons}
	if nerd {
		t.icons = nerdIcons
	}
	if accent == nil {
		accent = lipgloss.ANSIColor(4)
	}
	t.accent = lipgloss.NewStyle().Foreground(accent)
	t.faint = lipgloss.NewStyle().Faint(true)
	t.bold = lipgloss.NewStyle().Bold(true)
	t.title = lipgloss.NewStyle().Bold(true)
	t.label = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(6))
	t.remind = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(3))
	t.warn = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(1))
	t.ok = lipgloss.NewStyle().Foreground(lipgloss.ANSIColor(2))
	t.checked = lipgloss.NewStyle().Faint(true).Strikethrough(true)
	t.link = lipgloss.NewStyle().Foreground(accent).Underline(true)
	t.selected = lipgloss.NewStyle().Foreground(accent).Bold(true)
	t.rule = lipgloss.NewStyle().Faint(true)
	t.key = lipgloss.NewStyle().Foreground(accent).Bold(true)
	t.setBackground(lipgloss.Color("#000000"))
	return t
}

// setBackground mixes the tints for the terminal's background. Without an
// accent of known color there is nothing to mix: the selection is shown
// by its bar and its bold title alone.
func (t *theme) setBackground(bg color.Color) {
	t.bg = bg
	t.band, t.dimBand, t.tint = nil, nil, nil
	if t.accentColor == nil || bg == nil {
		return
	}
	t.band = blend(bg, t.accentColor, 0.16)
	t.dimBand = blend(bg, t.accentColor, 0.07)
	t.tint = blend(bg, t.accentColor, 0.22)
}

// blend is a mixed with b, f of the way to b.
func blend(a, b color.Color, f float64) color.Color {
	ar, ag, ab, _ := a.RGBA()
	br, bg, bb, _ := b.RGBA()
	mix := func(x, y uint32) uint8 { return uint8((float64(x>>8)*(1-f) + float64(y>>8)*f) + 0.5) }
	return color.RGBA{mix(ar, br), mix(ag, bg), mix(ab, bb), 255}
}

// pill is text on a tinted chip, colored by fg (the accent when nil).
func (t theme) pill(text string, fg lipgloss.Style) string {
	s := fg.Padding(0, 1)
	if t.tint != nil {
		s = s.Background(t.tint)
	} else {
		s = s.Padding(0, 0)
	}
	return s.Render(text)
}

// activePill is the selected tab: the accent itself as the chip, with the
// background's color for the text.
func (t theme) activePill(text string) string {
	s := lipgloss.NewStyle().Bold(true).Padding(0, 1)
	if t.accentColor != nil && t.bg != nil {
		return s.Background(t.accentColor).Foreground(t.bg).Render(text)
	}
	return s.Reverse(true).Render(text)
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
