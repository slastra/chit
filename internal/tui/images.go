package tui

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"

	"github.com/slastra/chit/internal/protocol"
)

// pictureOf reports whether an attachment has a picture to draw: an image
// (drawings included) or a video with a poster frame.
func pictureOf(a protocol.Attachment) bool {
	return strings.HasPrefix(a.Type, "image/") || (strings.HasPrefix(a.Type, "video/") && a.Poster != "")
}

// maxPixels is the widest a picture is sent to Kitty: plenty for a pane,
// small enough to send in a blink.
const maxPixels = 1400

// picture is one attachment's picture as the screen knows it.
type picture struct {
	id         uint32
	w, h       int // pixels, as sent
	loading    bool
	failed     string
	png        []byte // loaded and not yet sent
	sent       bool   // Kitty holds it
	cols, rows int    // its placement, when placed
}

type pictureMsg struct {
	key  string
	png  []byte
	w, h int
	err  error
}

// loadPicture gets an attachment's picture as a PNG small enough to send,
// full size or as a thumbnail, for the picture keyed key.
func loadPicture(src Source, a protocol.Attachment, thumb bool, key string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		path, err := src.Image(ctx, a, thumb)
		if err != nil {
			return pictureMsg{key: key, err: err}
		}
		f, err := os.Open(path)
		if err != nil {
			return pictureMsg{key: key, err: err}
		}
		defer f.Close()
		img, _, err := image.Decode(f)
		if err != nil {
			return pictureMsg{key: key, err: fmt.Errorf("can't read the picture: %w", err)}
		}
		switch b := img.Bounds(); {
		case thumb:
			// a square from the middle, whatever the server sent (a file
			// still waiting to upload comes whole), so rows line up
			img = imaging.Fill(img, 160, 160, imaging.Center, imaging.Lanczos)
		case b.Dx() > maxPixels || b.Dy() > maxPixels:
			img = imaging.Fit(img, maxPixels, maxPixels, imaging.Lanczos)
		}
		var buf bytes.Buffer
		if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&buf, img); err != nil {
			return pictureMsg{key: key, err: err}
		}
		b := img.Bounds()
		return pictureMsg{key: key, png: buf.Bytes(), w: b.Dx(), h: b.Dy()}
	}
}

// The chit mark, for the header and the empty pane: the small cut (eye
// dots and a smile) and the full face.
var (
	//go:embed mark.png
	markPNG []byte
	//go:embed mark-full.png
	markFullPNG []byte
)

// stillPicture is a picture known from the start, ready to send.
func stillPicture(id uint32, data []byte) *picture {
	cfg, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return &picture{id: id, failed: err.Error()}
	}
	return &picture{id: id, png: data, w: cfg.Width, h: cfg.Height}
}
