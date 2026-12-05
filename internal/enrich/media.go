package enrich

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/disintegration/imaging"
	_ "golang.org/x/image/webp"
)

const (
	maxExtractImageDim = 1280
	extractJPEGQuality = 82
	maxVideoSeconds    = 600 // cap video sent to VLM at 10 minutes
	maxLinksPerNote    = 8
)

var ffmpegBin = sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffmpeg")
	return p
})

// PrepareImage decodes an image or rendered drawing, resizes it so its longest
// edge is at most 1280px, and encodes it as JPEG for low-token VLM extraction.
func PrepareImage(r io.Reader) ([]byte, error) {
	img, _, err := image.Decode(r)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > maxExtractImageDim || h > maxExtractImageDim {
		img = imaging.Fit(img, maxExtractImageDim, maxExtractImageDim, imaging.Lanczos)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: extractJPEGQuality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type videoParams struct {
	fps        string
	maxWidth   int
	maxSeconds int
}

// adaptiveVideoParams chooses frame rate and resolution based on duration to
// keep VLM token usage bounded on long recordings.
func adaptiveVideoParams(durationSec float64) videoParams {
	switch {
	case durationSec <= 120:
		return videoParams{fps: "1", maxWidth: 1280, maxSeconds: 120}
	case durationSec <= 600:
		return videoParams{fps: "0.5", maxWidth: 960, maxSeconds: 600}
	default:
		return videoParams{fps: "0.25", maxWidth: 720, maxSeconds: maxVideoSeconds}
	}
}

// PrepareVideo downsamples a video to a compact low-fps MP4 with mono audio
// using ffmpeg so OpenRouter video+audio extraction stays inexpensive.
func PrepareVideo(ctx context.Context, inputPath string, durationSec float64) ([]byte, error) {
	ff := ffmpegBin()
	if ff == "" {
		return nil, errors.New("ffmpeg is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	p := adaptiveVideoParams(durationSec)
	outFile, err := os.CreateTemp("", "chit-enrich-vid-*.mp4")
	if err != nil {
		return nil, err
	}
	outPath := outFile.Name()
	outFile.Close()
	defer os.Remove(outPath)

	vf := fmt.Sprintf("fps=%s,scale='min(%d,iw)':-2", p.fps, p.maxWidth)
	args := []string{
		"-y", "-v", "error",
		"-i", inputPath,
		"-t", strconv.Itoa(p.maxSeconds),
		"-vf", vf,
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "30", "-pix_fmt", "yuv420p",
		"-c:a", "aac", "-ac", "1", "-b:a", "48k",
		"-movflags", "+faststart",
		outPath,
	}
	if out, err := exec.CommandContext(ctx, ff, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg downsample: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(outPath)
}

// PrepareAudio transcodes an audio clip to compact mono MP3 (capped at 10 min)
// for OpenRouter input_audio transcription.
func PrepareAudio(ctx context.Context, inputPath string) ([]byte, error) {
	ff := ffmpegBin()
	if ff == "" {
		return nil, errors.New("ffmpeg is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()

	outFile, err := os.CreateTemp("", "chit-enrich-aud-*.mp3")
	if err != nil {
		return nil, err
	}
	outPath := outFile.Name()
	outFile.Close()
	defer os.Remove(outPath)

	args := []string{
		"-y", "-v", "error",
		"-i", inputPath,
		"-t", strconv.Itoa(maxVideoSeconds),
		"-vn", "-ac", "1", "-b:a", "48k", "-f", "mp3",
		outPath,
	}
	if out, err := exec.CommandContext(ctx, ff, args...).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg audio: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return os.ReadFile(outPath)
}

var reHTTPURL = regexp.MustCompile(`https?://[^\s<>()\[\]"']+`)

var sensitiveQueryKeys = map[string]bool{
	"token": true, "access_token": true, "api_key": true, "apikey": true,
	"auth": true, "sig": true, "signature": true, "secret": true,
	"password": true, "passwd": true, "key": true, "session": true,
}

// ExtractSafeLinks finds deduplicated http(s) URLs in text, skipping any URL
// carrying embedded userinfo (user:pass@) or sensitive auth query parameters.
func ExtractSafeLinks(text string) []string {
	matches := reHTTPURL.FindAllString(text, -1)
	seen := map[string]bool{}
	var out []string
	for _, raw := range matches {
		clean := strings.TrimRight(raw, ".,;:!?)'\"")
		u, err := url.Parse(clean)
		if err != nil || u.Host == "" {
			continue
		}
		if u.User != nil {
			continue
		}
		if hasSensitiveQuery(u) {
			continue
		}
		u.Fragment = ""
		norm := u.String()
		if seen[norm] {
			continue
		}
		seen[norm] = true
		out = append(out, norm)
		if len(out) >= maxLinksPerNote {
			break
		}
	}
	return out
}

func hasSensitiveQuery(u *url.URL) bool {
	for k := range u.Query() {
		if sensitiveQueryKeys[strings.ToLower(k)] {
			return true
		}
	}
	return false
}
