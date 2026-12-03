// Command play releases the Android app through the Google Play Developer
// API, so a test build needs no trip to Play Console. It signs in as a
// service account whose key is ~/.config/play-chit.json (or -key, or
// $PLAY_KEY); app/tool/play-release.sh builds and uploads in one go.
//
//	play upload [-track internal] [-status completed] [-notes text] app-release.aab
//	play promote -from internal -to production [-fraction 0.2]
//	play tracks
//	play next-code
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"google.golang.org/api/androidpublisher/v3"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/option"
)

const pkg = "us.lastra.chit"

const usage = `play releases chit for Android through Google Play.

  play upload [-track internal] [-status completed] [-notes text] BUNDLE.aab
      upload a bundle and release it on a track (internal testing by default)
  play promote -from internal -to production [-fraction 0.2]
      release the newest build on one track to another (-fraction: staged rollout)
  play tracks
      list each track's releases (and check the key works)
  play next-code
      print the next version code Play will take

Every command takes -key (default $PLAY_KEY, then ~/.config/play-chit.json).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]
	fs := flag.NewFlagSet("play "+cmd, flag.ExitOnError)
	key := fs.String("key", defaultKey(), "service account key (JSON)")
	ctx := context.Background()

	var run func(*androidpublisher.Service) error
	switch cmd {
	case "upload":
		track := fs.String("track", "internal", "track to release on: internal, alpha, beta, production")
		status := fs.String("status", "completed", "release status; draft while the app has never been published")
		notes := fs.String("notes", "", "what's new, in English")
		_ = fs.Parse(args)
		if fs.NArg() != 1 {
			fail(errors.New("upload needs the bundle (.aab) to send"))
		}
		run = func(s *androidpublisher.Service) error { return upload(ctx, s, fs.Arg(0), *track, *status, *notes) }
	case "promote":
		from := fs.String("from", "internal", "track to take the newest release from")
		to := fs.String("to", "production", "track to release it on")
		fraction := fs.Float64("fraction", 0, "share of users for a staged rollout, 0 to 1 (0: everyone)")
		_ = fs.Parse(args)
		run = func(s *androidpublisher.Service) error { return promote(ctx, s, *from, *to, *fraction) }
	case "tracks":
		_ = fs.Parse(args)
		run = func(s *androidpublisher.Service) error { return tracks(ctx, s) }
	case "next-code":
		_ = fs.Parse(args)
		run = func(s *androidpublisher.Service) error { return nextCode(ctx, s) }
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}

	if _, err := os.Stat(*key); err != nil {
		fail(fmt.Errorf("no service account key at %s (see app/tool/play/README.md)", *key))
	}
	s, err := androidpublisher.NewService(ctx, option.WithAuthCredentialsFile(option.ServiceAccount, *key))
	if err != nil {
		fail(err)
	}
	if err := run(s); err != nil {
		fail(explain(err))
	}
}

func defaultKey() string {
	if k := os.Getenv("PLAY_KEY"); k != "" {
		return k
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "play-chit.json")
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "play:", err)
	os.Exit(1)
}

// explain adds what usually causes the API's common refusals.
func explain(err error) error {
	var ge *googleapi.Error
	if !errors.As(err, &ge) {
		return err
	}
	switch {
	case ge.Code == http.StatusUnauthorized || ge.Code == http.StatusForbidden:
		return fmt.Errorf("%w\n(is the service account invited in Play Console, Users and permissions, with release rights for chit?)", err)
	case strings.Contains(ge.Message, "draft app"):
		return fmt.Errorf("%w\n(the app has never been published: pass -status draft, then roll it out in Play Console once)", err)
	case strings.Contains(ge.Message, "already been used"):
		return fmt.Errorf("%w\n(build with --build-number=$(go run . next-code), as play-release.sh does)", err)
	}
	return err
}

// edit runs fn inside a Play edit, Play's unit of change: committed when
// commit is set and fn succeeds, thrown away otherwise.
func edit(ctx context.Context, s *androidpublisher.Service, commit bool, fn func(id string) error) error {
	e, err := s.Edits.Insert(pkg, &androidpublisher.AppEdit{}).Context(ctx).Do()
	if err != nil {
		return err
	}
	if err := fn(e.Id); err != nil || !commit {
		_ = s.Edits.Delete(pkg, e.Id).Context(ctx).Do()
		return err
	}
	_, err = s.Edits.Commit(pkg, e.Id).Context(ctx).Do()
	return err
}

func upload(ctx context.Context, s *androidpublisher.Service, path, track, status, notes string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return edit(ctx, s, true, func(id string) error {
		fmt.Printf("Uploading %s (%.1f MB)...\n", filepath.Base(path), float64(st.Size())/(1<<20))
		b, err := s.Edits.Bundles.Upload(pkg, id).
			Media(f, googleapi.ContentType("application/octet-stream"), googleapi.ChunkSize(8<<20)).
			Context(ctx).Do()
		if err != nil {
			return err
		}
		rel := &androidpublisher.TrackRelease{VersionCodes: googleapi.Int64s{b.VersionCode}, Status: status}
		if notes != "" {
			rel.ReleaseNotes = []*androidpublisher.LocalizedText{{Language: "en-US", Text: notes}}
		}
		if _, err := s.Edits.Tracks.Update(pkg, id, track, &androidpublisher.Track{
			Track: track, Releases: []*androidpublisher.TrackRelease{rel},
		}).Context(ctx).Do(); err != nil {
			return err
		}
		fmt.Printf("Version code %d released on %s (%s).\n", b.VersionCode, track, status)
		return nil
	})
}

func promote(ctx context.Context, s *androidpublisher.Service, from, to string, fraction float64) error {
	if fraction < 0 || fraction > 1 {
		return errors.New("-fraction is a share of users, 0 to 1")
	}
	return edit(ctx, s, true, func(id string) error {
		t, err := s.Edits.Tracks.Get(pkg, id, from).Context(ctx).Do()
		if err != nil {
			return err
		}
		var newest *androidpublisher.TrackRelease
		for _, r := range t.Releases {
			if r.Status == "draft" || len(r.VersionCodes) == 0 {
				continue
			}
			if newest == nil || slices.Max(r.VersionCodes) > slices.Max(newest.VersionCodes) {
				newest = r
			}
		}
		if newest == nil {
			return fmt.Errorf("nothing released on %s to promote", from)
		}
		rel := &androidpublisher.TrackRelease{
			Name: newest.Name, VersionCodes: newest.VersionCodes, ReleaseNotes: newest.ReleaseNotes, Status: "completed",
		}
		if fraction > 0 && fraction < 1 {
			rel.Status, rel.UserFraction = "inProgress", fraction
		}
		if _, err := s.Edits.Tracks.Update(pkg, id, to, &androidpublisher.Track{
			Track: to, Releases: []*androidpublisher.TrackRelease{rel},
		}).Context(ctx).Do(); err != nil {
			return err
		}
		fmt.Printf("%s (codes %v) released on %s", releaseName(newest), newest.VersionCodes, to)
		if rel.UserFraction > 0 {
			fmt.Printf(" to %.0f%% of users", rel.UserFraction*100)
		}
		fmt.Println(".")
		return nil
	})
}

func tracks(ctx context.Context, s *androidpublisher.Service) error {
	return edit(ctx, s, false, func(id string) error {
		list, err := s.Edits.Tracks.List(pkg, id).Context(ctx).Do()
		if err != nil {
			return err
		}
		for _, t := range list.Tracks {
			if len(t.Releases) == 0 {
				fmt.Printf("%-12s (nothing)\n", t.Track)
			}
			for _, r := range t.Releases {
				line := fmt.Sprintf("%-12s %-14s codes %v, %s", t.Track, releaseName(r), r.VersionCodes, r.Status)
				if r.UserFraction > 0 {
					line += fmt.Sprintf(" to %.0f%%", r.UserFraction*100)
				}
				fmt.Println(line)
			}
		}
		return nil
	})
}

// nextCode prints one past the highest version code Play has seen, which
// is the lowest it will take.
func nextCode(ctx context.Context, s *androidpublisher.Service) error {
	return edit(ctx, s, false, func(id string) error {
		list, err := s.Edits.Bundles.List(pkg, id).Context(ctx).Do()
		if err != nil {
			return err
		}
		var top int64
		for _, b := range list.Bundles {
			top = max(top, b.VersionCode)
		}
		fmt.Println(top + 1)
		return nil
	})
}

func releaseName(r *androidpublisher.TrackRelease) string {
	if r.Name != "" {
		return r.Name
	}
	return "(unnamed)"
}
