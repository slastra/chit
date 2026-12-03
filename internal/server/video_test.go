package server

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/slastra/chit/internal/protocol"
)

func TestParseProbe(t *testing.T) {
	for _, c := range []struct {
		name, json string
		w, h       int
		dur        float64
	}{
		{"landscape", `{"streams":[{"width":1920,"height":1080}],"format":{"duration":"12.5"}}`, 1920, 1080, 12.5},
		// a phone held upright stores a landscape picture and a quarter turn
		{"side data", `{"streams":[{"width":1920,"height":1080,"side_data_list":[{"rotation":-90}]}],"format":{"duration":"3"}}`, 1080, 1920, 3},
		{"rotate tag", `{"streams":[{"width":640,"height":480,"tags":{"rotate":"270"}}],"format":{}}`, 480, 640, 0},
		{"half turn", `{"streams":[{"width":640,"height":480,"side_data_list":[{"rotation":180}]}],"format":{}}`, 640, 480, 0},
	} {
		info, err := parseProbe([]byte(c.json))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if info.Width != c.w || info.Height != c.h || info.Duration != c.dur {
			t.Errorf("%s: got %dx%d %gs, want %dx%d %gs", c.name, info.Width, info.Height, info.Duration, c.w, c.h, c.dur)
		}
	}
	if _, err := parseProbe([]byte(`{"streams":[],"format":{}}`)); err == nil {
		t.Error("no video stream: want an error")
	}
}

// testClip makes a short portrait clip with ffmpeg, or skips.
func testClip(t *testing.T) []byte {
	t.Helper()
	if !hasFFmpeg() {
		t.Skip("ffmpeg not installed")
	}
	path := filepath.Join(t.TempDir(), "clip.mp4")
	out, err := exec.Command(ffmpegPath(), "-v", "error", "-f", "lavfi", "-i", "testsrc=size=180x320:rate=10:duration=2",
		"-pix_fmt", "yuv420p", path).CombinedOutput()
	if err != nil {
		t.Fatalf("ffmpeg: %v\n%s", err, out)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestVideoUploadGetsPoster(t *testing.T) {
	clip := testClip(t)
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	note, _ := shaun.newList("Clips")

	a, err := shaun.attach(note, newID(), "clip.mp4", clip)
	if err != nil {
		t.Fatal(err)
	}
	if a.Type != "video/mp4" || a.Width != 180 || a.Height != 320 || a.Duration < 1.9 || a.Duration > 2.1 || a.Poster == "" {
		t.Fatalf("attachment = %+v", a)
	}
	if s := shaun.snapshot(); s.Attachments[0].Poster != a.Poster {
		t.Fatalf("snapshot poster = %q, want %q", s.Attachments[0].Poster, a.Poster)
	}
}

func TestBackfillReadsOldVideos(t *testing.T) {
	clip := testClip(t)
	e := newEnv(t)
	shaun := e.device(e.user("shaun"), "desk")
	angelica := e.device(e.user("angelica"), "pixel")
	note, _ := shaun.newList("Clips")
	if _, err := share(e.app, shaun.user, shaun.id, note, angelica.user.Id, "editor"); err != nil {
		t.Fatal(err)
	}
	a, err := shaun.attach(note, newID(), "clip.mp4", clip)
	if err != nil {
		t.Fatal(err)
	}
	// as a video uploaded before the server read them
	rec, err := e.app.FindRecordById(protocol.Attachments, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Set("poster", nil)
	rec.Set("width", 0)
	rec.Set("height", 0)
	rec.Set("duration", 0)
	if err := e.app.Save(rec); err != nil {
		t.Fatal(err)
	}
	cursor := angelica.changes(0).Seq

	backfillVideos(e.app, NewBroker())

	var got protocol.Attachment
	for _, c := range angelica.changes(cursor).Changes {
		if c.Collection == protocol.Attachments && c.Record == a.ID && c.Kind == protocol.KindRecord {
			if err := json.Unmarshal(c.Value, &got); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got.Width != 180 || got.Height != 320 || got.Poster == "" {
		t.Fatalf("backfilled change = %+v", got)
	}
	// read now: not again on the next start
	var left int
	if err := e.app.DB().NewQuery(`SELECT COUNT(*) FROM attachments WHERE width = 0`).Row(&left); err != nil || left != 0 {
		t.Fatalf("videos left to read = %d (%v)", left, err)
	}
}
