package tui

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/charmbracelet/x/ansi/kitty"
)

// Pictures use Kitty's Unicode placeholders. A picture is sent to Kitty
// once and given a virtual placement of so many cells; the screen then
// shows it wherever placeholder characters carrying its id are drawn.
// Placeholders are ordinary text to Bubble Tea and Lip Gloss (one column
// each), so pictures scroll, clip and redraw with everything else, and no
// cursor is ever moved to draw them.
//
// https://sw.kovidgoyal.net/kitty/graphics-protocol/#unicode-placeholders

// chunk is how much base64 one escape sequence carries, as Kitty asks.
const chunk = 4096

// maxCells is the most rows or columns a placeholder can address with the
// diacritics Kitty defines.
const maxCells = 297

func apc(keys, payload string) string {
	if payload == "" {
		return "\x1b_G" + keys + "\x1b\\"
	}
	return "\x1b_G" + keys + ";" + payload + "\x1b\\"
}

// transmit stores a PNG in Kitty under id, without showing it. Kitty is
// asked not to answer (q=2), since its answers would arrive as input.
func transmit(id uint32, png []byte) string {
	data := base64.StdEncoding.EncodeToString(png)
	var b strings.Builder
	for i := 0; i < len(data); i += chunk {
		end := min(i+chunk, len(data))
		more := 0
		if end < len(data) {
			more = 1
		}
		if i == 0 {
			b.WriteString(apc(fmt.Sprintf("a=t,f=100,t=d,i=%d,q=2,m=%d", id, more), data[i:end]))
		} else {
			b.WriteString(apc(fmt.Sprintf("m=%d", more), data[i:end]))
		}
	}
	return b.String()
}

// place gives the stored picture id a virtual placement cols by rows cells:
// what the placeholders refer to. Placing again replaces the last one.
func place(id uint32, cols, rows int) string {
	return apc(fmt.Sprintf("a=p,U=1,i=%d,p=1,c=%d,r=%d,q=2", id, cols, rows), "")
}

// forget deletes the picture and its placements from Kitty's memory.
func forget(id uint32) string {
	return apc(fmt.Sprintf("a=d,d=I,i=%d,q=2", id), "")
}

// placeholders are the lines of text that draw picture id across cols by
// rows cells. The id rides in the foreground color, the cell's row and
// column in two diacritics after the placeholder character.
func placeholders(id uint32, cols, rows int) []string {
	cols, rows = min(cols, maxCells), min(rows, maxCells)
	fg := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", id>>16&0xff, id>>8&0xff, id&0xff)
	lines := make([]string, rows)
	for r := range rows {
		var b strings.Builder
		b.WriteString(fg)
		for c := range cols {
			b.WriteRune(kitty.Placeholder)
			b.WriteRune(kitty.Diacritic(r))
			b.WriteRune(kitty.Diacritic(c))
		}
		b.WriteString("\x1b[39m")
		lines[r] = b.String()
	}
	return lines
}

// fit is how many cells a w by h pixel picture takes, at most maxCols wide
// and maxRows tall, with cells of cellW by cellH pixels, keeping its shape
// and never drawing it larger than it is.
func fit(w, h, cellW, cellH, maxCols, maxRows int) (cols, rows int) {
	if w <= 0 || h <= 0 || cellW <= 0 || cellH <= 0 || maxCols <= 0 || maxRows <= 0 {
		return 0, 0
	}
	cols = min(maxCols, (w+cellW-1)/cellW)
	rows = (cols*cellW*h/w + cellH - 1) / cellH
	if rows > maxRows {
		rows = maxRows
		cols = max(1, rows*cellH*w/h/cellW)
	}
	return min(max(cols, 1), maxCells), min(max(rows, 1), maxCells)
}
