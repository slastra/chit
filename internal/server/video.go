package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	_ "image/jpeg" // DecodeConfig on the poster
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/filesystem"

	"github.com/slastra/chit/internal/protocol"
)

// videoInfo is what ffprobe and ffmpeg make of a video: the picture's size
// as it plays (rotation applied), its length, and a JPEG frame from near
// its start.
type videoInfo struct {
	Width, Height int
	Duration      float64
	Poster        []byte
}

// ffmpegPath and ffprobePath are found once; empty when not installed, and
// videos then go without posters.
var ffmpegPath, ffprobePath = sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffmpeg")
	return p
}), sync.OnceValue(func() string {
	p, _ := exec.LookPath("ffprobe")
	return p
})

// hasFFmpeg reports whether videos can be read here.
func hasFFmpeg() bool { return ffmpegPath() != "" && ffprobePath() != "" }

// posterWidth is the poster's widest: enough for a card and a detail pane.
const posterWidth = 1280

// probeVideo reads the video at path. A video ffmpeg can't read is an error;
// one with a size but no frame to show comes back without a poster.
func probeVideo(ctx context.Context, path string) (videoInfo, error) {
	if !hasFFmpeg() {
		return videoInfo{}, errors.New("ffmpeg is not installed")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, ffprobePath(), "-v", "error",
		"-select_streams", "v:0",
		"-show_entries", "stream=width,height:stream_tags=rotate:stream_side_data=rotation:format=duration",
		"-of", "json", path).Output()
	if err != nil {
		return videoInfo{}, err
	}
	info, err := parseProbe(out)
	if err != nil {
		return videoInfo{}, err
	}

	// a frame a second in (past a fade from black), or halfway through a
	// shorter clip; ffmpeg turns it upright
	at := 1.0
	if info.Duration > 0 && info.Duration < 2 {
		at = info.Duration / 2
	}
	for _, seek := range []float64{at, 0} {
		frame, err := exec.CommandContext(ctx, ffmpegPath(), "-v", "error",
			"-ss", strconv.FormatFloat(seek, 'f', 3, 64), "-i", path,
			"-frames:v", "1", "-an",
			"-vf", "scale='min("+strconv.Itoa(posterWidth)+",iw)':-2",
			"-q:v", "4", "-f", "image2", "-c:v", "mjpeg", "pipe:1").Output()
		if err == nil && len(frame) > 0 {
			info.Poster = frame
			break
		}
	}
	// no size from the stream (rare): the upright poster's will do
	if (info.Width == 0 || info.Height == 0) && info.Poster != nil {
		if c, _, err := image.DecodeConfig(bytes.NewReader(info.Poster)); err == nil {
			info.Width, info.Height = c.Width, c.Height
		}
	}
	return info, nil
}

// hasPicture reports whether the file at path has a moving picture: a
// video stream that isn't cover art. When ffprobe can't say, it answers
// true, and the file is read as the video it claims to be.
func hasPicture(ctx context.Context, path string) bool {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, ffprobePath(), "-v", "error",
		"-select_streams", "v", "-show_entries", "stream_disposition=attached_pic",
		"-of", "csv=p=0", path).Output()
	if err != nil {
		return true
	}
	return pictureIn(string(out))
}

// pictureIn reads hasPicture's ffprobe output: one line per video stream,
// "1" when it is cover art.
func pictureIn(out string) bool {
	for _, line := range strings.Fields(out) {
		if strings.TrimSpace(line) == "0" {
			return true
		}
	}
	return false
}

// parseProbe reads ffprobe's JSON. A quarter turn (a phone held upright)
// swaps the stored width and height.
func parseProbe(out []byte) (videoInfo, error) {
	var p struct {
		Streams []struct {
			Width    int               `json:"width"`
			Height   int               `json:"height"`
			Tags     map[string]string `json:"tags"`
			SideData []struct {
				Rotation float64 `json:"rotation"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
		} `json:"format"`
	}
	if err := json.Unmarshal(out, &p); err != nil {
		return videoInfo{}, err
	}
	if len(p.Streams) == 0 {
		return videoInfo{}, errors.New("no video stream")
	}
	s := p.Streams[0]
	info := videoInfo{Width: s.Width, Height: s.Height}
	info.Duration, _ = strconv.ParseFloat(p.Format.Duration, 64)
	rotation := 0.0
	if r, err := strconv.ParseFloat(s.Tags["rotate"], 64); err == nil {
		rotation = r
	}
	for _, sd := range s.SideData {
		if sd.Rotation != 0 {
			rotation = sd.Rotation
		}
	}
	if int(math.Abs(math.Round(rotation)))%180 == 90 {
		info.Width, info.Height = info.Height, info.Width
	}
	return info, nil
}

// probeUpload reads an uploaded video: in place when it sits on disk, else
// through a temporary copy (ffmpeg has to seek, so a pipe won't do).
func probeUpload(ctx context.Context, f *filesystem.File) (videoInfo, error) {
	if p, ok := f.Reader.(*filesystem.PathReader); ok {
		return probeVideo(ctx, p.Path)
	}
	r, err := f.Reader.Open()
	if err != nil {
		return videoInfo{}, err
	}
	defer r.Close()
	if osf, ok := r.(*os.File); ok {
		return probeVideo(ctx, osf.Name())
	}
	return probeReader(ctx, r)
}

// probeReader copies r to a temporary file and reads that.
func probeReader(ctx context.Context, r io.Reader) (videoInfo, error) {
	tmp, err := os.CreateTemp("", "chit-video-*")
	if err != nil {
		return videoInfo{}, err
	}
	defer os.Remove(tmp.Name())
	_, err = io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return videoInfo{}, err
	}
	return probeVideo(ctx, tmp.Name())
}

// setVideo puts what was read from a video on its record.
func setVideo(rec *core.Record, info videoInfo) error {
	rec.Set("width", info.Width)
	rec.Set("height", info.Height)
	rec.Set("duration", math.Round(info.Duration*1000)/1000)
	if info.Poster != nil {
		p, err := filesystem.NewFileFromBytes(info.Poster, "poster.jpg")
		if err != nil {
			return err
		}
		rec.Set("poster", p)
	}
	return nil
}

func isVideo(contentType string) bool { return strings.HasPrefix(contentType, "video/") }

// backfillVideos reads the videos uploaded before the server read them (or
// while ffmpeg was missing), and sends what it learns to everyone on their
// notes. One at a time, in the background; a video ffmpeg can't read is
// tried again on the next start.
func backfillVideos(app core.App, b *Broker) {
	if !hasFFmpeg() {
		app.Logger().Warn("ffmpeg not found: videos get no posters")
		return
	}
	var ids []string
	err := app.DB().NewQuery(`SELECT id FROM attachments
		WHERE type LIKE 'video/%' AND deleted = FALSE AND (poster = '' OR poster IS NULL) AND width = 0`).Column(&ids)
	if err != nil {
		app.Logger().Error("video backfill", "error", err)
		return
	}
	if len(ids) == 0 {
		return
	}
	fsys, err := app.NewFilesystem()
	if err != nil {
		app.Logger().Error("video backfill", "error", err)
		return
	}
	defer fsys.Close()
	done := 0
	for _, id := range ids {
		if err := backfillVideo(app, fsys, id); err != nil {
			app.Logger().Warn("video backfill", "attachment", id, "error", err)
			continue
		}
		done++
		b.Notify()
	}
	app.Logger().Info("video backfill", "read", done, "of", len(ids))
}

func backfillVideo(app core.App, fsys *filesystem.System, id string) error {
	rec, err := app.FindRecordById(protocol.Attachments, id)
	if err != nil {
		return err
	}
	r, err := fsys.GetReader(rec.BaseFilesPath() + "/" + rec.GetString("file"))
	if err != nil {
		return err
	}
	info, err := probeReader(context.Background(), r)
	r.Close()
	if err != nil {
		return err
	}
	return app.RunInTransaction(func(tx core.App) error {
		rec, err := tx.FindRecordById(protocol.Attachments, id)
		if err != nil {
			return err
		}
		if err := setVideo(rec, info); err != nil {
			return err
		}
		if err := tx.Save(rec); err != nil {
			return err
		}
		// no author and no device: every device takes it, and nobody is
		// told someone edited the note
		_, err = appendChange(tx, entry{
			scope: "note", note: rec.GetString("note"), kind: protocol.KindRecord,
			collection: protocol.Attachments, record: id, value: wireRecord(rec),
		})
		return err
	})
}
