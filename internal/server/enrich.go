package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
	"github.com/pocketbase/pocketbase/tools/types"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
	"github.com/slastra/chit/internal/search"
)

const (
	// enrichVersion bumps whenever the extraction prompt, link format, or
	// schema changes so the low-priority backfill sweeper refreshes stale rows.
	enrichVersion = 1

	// maxEnrichTextRunes matches the TextField Max on link_text, ocr, caption
	// and transcript so an unexpectedly long response never fails validation.
	maxEnrichTextRunes = 200_000

	enrichPullForwardDelay = 15 * time.Second
	enrichInactivityDelay  = 2 * time.Minute
	enrichLinksDelay       = 5 * time.Second
	enrichMediaDelay       = 15 * time.Second
	enrichDrawingDelay     = 60 * time.Second
)

// enrichRuntime bundles the OpenRouter client, spend ledger, and job worker.
type enrichRuntime struct {
	app    core.App
	broker *Broker
	ai     *enrich.OpenRouter
	ledger *enrich.Ledger
	worker *enrich.Worker
}

// startEnrichWorker initializes the OpenRouter client (when configured), wires
// chit_jobs workers (KindIndex, KindLinks, KindMedia), binds presence close
// pull-forward, and schedules a low-priority startup + hourly backfill feeder.
func startEnrichWorker(app core.App, b *Broker) *enrichRuntime {
	ledger := enrich.NewLedger(app.DB(), enrich.DefaultBudgetConfig())
	ai := enrich.NewOpenRouter(enrich.ConfigFromEnv(), ledger)
	rt := &enrichRuntime{app: app, broker: b, ai: ai, ledger: ledger}
	if ai.Enabled() && b != nil {
		b.SetEmbedders(
			ai.EmbedderFor(enrich.UsageIndexEmbed, enrich.PriorityLive),
			ai.EmbedderFor(enrich.UsageSearchEmbed, enrich.PriorityLive),
		)
	}

	ctx, cancel := context.WithCancel(context.Background())
	app.OnTerminate().BindFunc(func(e *core.TerminateEvent) error {
		cancel()
		return e.Next()
	})

	rt.worker = enrich.NewWorker(app, 2, map[string]enrich.Handler{
		enrich.KindIndex: rt.handleIndex,
		enrich.KindLinks: rt.handleLinks,
		enrich.KindMedia: rt.handleMedia,
	})
	b.presence.onAllGone = func(noteID string) {
		if err := enrich.PullForward(app.DB(), noteID, time.Now().Add(enrichPullForwardDelay)); err != nil {
			app.Logger().Warn("enrich: pull forward", "note", noteID, "error", err)
			return
		}
		rt.worker.Notify()
	}
	go rt.worker.Run(ctx)
	go rt.backfill()
	app.Cron().MustAdd("chitBackfillEnrich", "43 * * * *", rt.backfill)
	return rt
}

// Embedder returns the OpenRouter Embedder when an API key is configured, or
// nil when the server runs without OpenRouter.
func (r *enrichRuntime) Embedder() enrich.Embedder {
	if r == nil || !r.ai.Enabled() {
		return nil
	}
	return r.ai
}

// enqueueNoteEnrich debounces an enrichment/scan job for noteID inside tx.
// Deleted notes drop pending jobs; newly locked sensitive notes purge derived
// link/media text and drop pending jobs in the same transaction.
func enqueueNoteEnrich(tx core.App, noteID string, now time.Time) error {
	note, err := tx.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") {
		_, derr := tx.DB().NewQuery("DELETE FROM chit_jobs WHERE target_id = {:id} AND leased_at = ''").
			Bind(dbx.Params{"id": noteID}).Execute()
		return derr
	}
	if !enrich.MayLeave(note) {
		if err := purgeDerivedEnrichment(tx, noteID); err != nil {
			return err
		}
		return search.Reindex(tx, noteID)
	}
	return enrich.Enqueue(tx.DB(), enrich.KindIndex, noteID, enrich.PriorityLive, now.Add(enrichInactivityDelay))
}

// enqueueAttachmentEnrich schedules a media extraction job for a newly
// uploaded attachment (60s debounce for drawings, 15s for photos/videos/audio).
func enqueueAttachmentEnrich(tx core.App, note *core.Record, attID, name, contentType string, now time.Time) error {
	if !enrich.MayLeave(note) || !isEnrichableMedia(contentType) {
		return nil
	}
	delay := enrichMediaDelay
	if strings.HasPrefix(name, "Drawing, ") {
		delay = enrichDrawingDelay
	}
	return enrich.Enqueue(tx.DB(), enrich.KindMedia, attID, enrich.PriorityLive, now.Add(delay))
}

func isEnrichableMedia(contentType string) bool {
	return strings.HasPrefix(contentType, "image/") ||
		strings.HasPrefix(contentType, "video/") ||
		strings.HasPrefix(contentType, "audio/")
}

func noteItemTexts(app core.App, noteID string) ([]string, error) {
	var itemRecs []*core.Record
	if err := app.RecordQuery(protocol.Items).
		AndWhere(dbx.HashExp{"note": noteID, "deleted": false}).
		OrderBy("order ASC").
		All(&itemRecs); err != nil {
		return nil, err
	}
	out := make([]string, len(itemRecs))
	for i, it := range itemRecs {
		out[i] = it.GetString("text")
	}
	return out, nil
}

// scanAndGuardNote runs Layer 1 local secret detection on a note and its live
// checklist items, locking the note as sensitive="auto" if a secret matches.
func scanAndGuardNote(app core.App, b *Broker, noteID string) error {
	_, err := scanAndBlockNote(app, b, noteID)
	return err
}

// scanAndBlockNote runs Layer 1 local secret detection and reports whether the
// note is blocked from leaving the server (deleted, already sensitive, or just
// quarantined).
func scanAndBlockNote(app core.App, b *Broker, noteID string) (bool, error) {
	note, err := app.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") {
		return true, nil
	}
	if !enrich.MayLeave(note) {
		return true, nil
	}
	items, err := noteItemTexts(app, noteID)
	if err != nil {
		return false, err
	}
	res := enrich.ScanNote(note.GetString("title"), note.GetString("body"), items, note.GetString("sensitive"))
	if !res.Sensitive {
		return false, nil
	}
	_, err = markSensitive(app, b, noteID, protocol.SensitiveAuto)
	return true, err
}

func (r *enrichRuntime) handleIndex(ctx context.Context, j *enrich.Job) error {
	blocked, err := scanAndBlockNote(r.app, r.broker, j.TargetID)
	if err != nil || blocked {
		return err
	}
	note, err := r.app.FindRecordById(protocol.Notes, j.TargetID)
	if err != nil || note.GetBool("deleted") || !enrich.MayLeave(note) {
		return nil
	}
	items, err := noteItemTexts(r.app, j.TargetID)
	if err != nil {
		return err
	}
	links := enrich.ExtractSafeLinks(note.GetString("title") + "\n" + note.GetString("body") + "\n" + strings.Join(items, "\n"))
	linkHash := hashStrings(links...)
	if len(links) > 0 && (note.GetString("enriched_hash") != linkHash || note.GetInt("enriched_v") < enrichVersion) {
		if err := enrich.Enqueue(r.app.DB(), enrich.KindLinks, j.TargetID, j.Priority, time.Now().Add(enrichLinksDelay)); err != nil {
			return err
		}
		if r.worker != nil {
			r.worker.Notify()
		}
		// Skip embedding on this pass: handleLinks will re-enqueue KindIndex
		// once link_text is saved, avoiding a duplicate embedding call.
		return nil
	} else if len(links) == 0 && (note.GetString("link_text") != "" || note.GetInt("enriched_v") < enrichVersion) {
		// Plain note (or all links removed): clear any stale link_text and
		// stamp enriched_v so the hourly backfill doesn't pick it up again.
		// Raw SQL leaves PocketBase's autodate "updated" column untouched.
		hadLinkText := note.GetString("link_text") != ""
		if err := r.app.RunInTransaction(func(tx core.App) error {
			if _, err := tx.DB().NewQuery(`
				UPDATE notes
				SET link_text = '', enriched_hash = '', enriched_v = {:v}, enriched_at = {:at}
				WHERE id = {:id}
			`).Bind(dbx.Params{
				"v":  enrichVersion,
				"at": types.NowDateTime().String(),
				"id": j.TargetID,
			}).Execute(); err != nil {
				return err
			}
			if hadLinkText {
				return search.Reindex(tx, j.TargetID)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	if r.broker != nil {
		ectx := enrich.WithUsageContext(ctx, enrich.UsageIndexEmbed, j.Priority, j.TargetID, "")
		if err := r.broker.embedNote(ectx, r.app, j.TargetID); err != nil {
			if errors.Is(err, enrich.ErrBudget) {
				return nil // pause quietly; backfill picks it up when budget resets
			}
			return err
		}
	}
	return nil
}

func (r *enrichRuntime) handleLinks(ctx context.Context, j *enrich.Job) error {
	blocked, err := scanAndBlockNote(r.app, r.broker, j.TargetID)
	if err != nil || blocked {
		return err
	}
	note, err := r.app.FindRecordById(protocol.Notes, j.TargetID)
	if err != nil || note.GetBool("deleted") || !enrich.MayLeave(note) {
		return nil
	}
	items, err := noteItemTexts(r.app, j.TargetID)
	if err != nil {
		return err
	}
	links := enrich.ExtractSafeLinks(note.GetString("title") + "\n" + note.GetString("body") + "\n" + strings.Join(items, "\n"))
	linkHash := hashStrings(links...)
	if note.GetString("enriched_hash") == linkHash && note.GetInt("enriched_v") >= enrichVersion {
		return nil
	}

	var parts []string
	for _, u := range links {
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		pv, ok, err := fetchPreview(pctx, r.app, u)
		cancel()
		if err != nil || !ok {
			continue
		}
		var line []string
		if pv.Title != "" {
			line = append(line, pv.Title)
		}
		if pv.Site != "" {
			line = append(line, pv.Site)
		}
		if pv.Description != "" {
			line = append(line, pv.Description)
		}
		if len(line) > 0 {
			parts = append(parts, strings.Join(line, " · "))
		}
	}
	linkText := clipRunes(strings.Join(parts, "\n"), maxEnrichTextRunes)

	err = r.app.RunInTransaction(func(tx core.App) error {
		n, err := tx.FindRecordById(protocol.Notes, j.TargetID)
		if err != nil || n.GetBool("deleted") || !enrich.MayLeave(n) {
			return nil
		}
		// Raw SQL leaves PocketBase's autodate "updated" column untouched.
		if _, err := tx.DB().NewQuery(`
			UPDATE notes
			SET link_text = {:lt}, enriched_hash = {:h}, enriched_v = {:v}, enriched_at = {:at}
			WHERE id = {:id}
		`).Bind(dbx.Params{
			"lt": linkText,
			"h":  linkHash,
			"v":  enrichVersion,
			"at": types.NowDateTime().String(),
			"id": j.TargetID,
		}).Execute(); err != nil {
			return err
		}
		if err := search.Reindex(tx, j.TargetID); err != nil {
			return err
		}
		return enrich.Enqueue(tx.DB(), enrich.KindIndex, j.TargetID, j.Priority, time.Now())
	})
	if err == nil && r.worker != nil {
		r.worker.Notify()
	}
	return err
}

func (r *enrichRuntime) handleMedia(ctx context.Context, j *enrich.Job) error {
	if !r.ai.Enabled() {
		return nil
	}
	att, err := r.app.FindRecordById(protocol.Attachments, j.TargetID)
	if err != nil || att.GetBool("deleted") {
		return nil
	}
	noteID := att.GetString("note")
	blocked, err := scanAndBlockNote(r.app, r.broker, noteID)
	if err != nil || blocked {
		return err
	}
	note, err := r.app.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") || !enrich.MayLeave(note) {
		return nil
	}
	ctype := att.GetString("type")
	if !isEnrichableMedia(ctype) {
		return nil
	}
	// Attachments are immutable in chit (edits upload a new record), so an
	// attachment already stamped at enrichVersion needs no disk read.
	if att.GetInt("enriched_v") >= enrichVersion && att.GetString("content_hash") != "" {
		return nil
	}

	// Read file once to compute content_hash (CocoIndex-style lineage skip).
	fsys, err := r.app.NewFilesystem()
	if err != nil {
		return err
	}
	defer fsys.Close()

	reader, err := fsys.GetReader(att.BaseFilesPath() + "/" + att.GetString("file"))
	if err != nil {
		return err
	}
	tmp, contentHash, err := copyAndHashTemp(reader)
	reader.Close()
	if err != nil {
		return err
	}
	defer os.Remove(tmp)

	if att.GetString("content_hash") == contentHash && att.GetInt("enriched_v") >= enrichVersion {
		return nil
	}

	// An empty file has nothing to read: it is stamped as read, with
	// nothing found, rather than failed (and retried every day). A "video"
	// with no picture in it (an .m4a uploaded as video/mp4, say) is read as
	// the audio it is; sent as a video, it is refused for having 0 frames.
	if st, err := os.Stat(tmp); err == nil && st.Size() == 0 {
		ctype = ""
	} else if strings.HasPrefix(ctype, "video/") && hasFFmpeg() && !hasPicture(ctx, tmp) {
		ctype = "audio/mp4"
	}

	var ext enrich.MediaExtraction
	switch {
	case strings.HasPrefix(ctype, "image/"):
		f, err := os.Open(tmp)
		if err != nil {
			return err
		}
		jpegBytes, err := enrich.PrepareImage(f)
		f.Close()
		if err != nil {
			return err
		}
		ectx := enrich.WithUsageContext(ctx, enrich.UsageImage, j.Priority, noteID, att.Id)
		ext, err = r.ai.ExtractImage(ectx, jpegBytes, noteID, att.Id)
		if err != nil {
			if errors.Is(err, enrich.ErrBudgetExceeded) {
				return nil // leave un-enriched; backfill picks it up next day
			}
			return err
		}
	case strings.HasPrefix(ctype, "video/"):
		mp4Bytes, err := enrich.PrepareVideo(ctx, tmp, att.GetFloat("duration"))
		if err != nil {
			return err
		}
		ectx := enrich.WithUsageContext(ctx, enrich.UsageVideo, j.Priority, noteID, att.Id)
		ext, err = r.ai.ExtractVideo(ectx, mp4Bytes, noteID, att.Id)
		if err != nil {
			if errors.Is(err, enrich.ErrBudgetExceeded) {
				return nil
			}
			return err
		}
	case strings.HasPrefix(ctype, "audio/"):
		mp3Bytes, err := enrich.PrepareAudio(ctx, tmp)
		if err != nil {
			return err
		}
		ectx := enrich.WithUsageContext(ctx, enrich.UsageAudio, j.Priority, noteID, att.Id)
		ext, err = r.ai.ExtractAudio(ectx, mp3Bytes, "mp3", noteID, att.Id)
		if err != nil {
			if errors.Is(err, enrich.ErrBudgetExceeded) {
				return nil
			}
			return err
		}
	}

	if ext.Truncated {
		r.app.Logger().Warn("enrich: the model's answer was cut off; kept what came through",
			"attachment", att.Id, "model", r.ai.Model())
	}

	// Layer 3 safety net: if the VLM flags credentials/IDs (unless the owner
	// explicitly set sensitive="off") OR the extracted OCR/transcript trips
	// the local scanner (Tier A still applies under "off"), purge and lock.
	isOff := note.GetString("sensitive") == protocol.SensitiveOff
	if (!isOff && ext.ContainsSensitiveData) || enrich.ScanNote("", ext.OCR+"\n"+ext.Transcript, nil, note.GetString("sensitive")).Sensitive {
		_, err := markSensitive(r.app, r.broker, noteID, protocol.SensitiveAI)
		return err
	}

	ocr := clipRunes(ext.OCR, maxEnrichTextRunes)
	caption := clipRunes(ext.Caption, maxEnrichTextRunes)
	transcript := clipRunes(ext.Transcript, maxEnrichTextRunes)

	err = r.app.RunInTransaction(func(tx core.App) error {
		n, err := tx.FindRecordById(protocol.Notes, noteID)
		if err != nil || n.GetBool("deleted") || !enrich.MayLeave(n) {
			return nil
		}
		a, err := tx.FindRecordById(protocol.Attachments, att.Id)
		if err != nil || a.GetBool("deleted") {
			return nil
		}
		// Raw SQL leaves PocketBase's autodate "updated" column untouched.
		if _, err := tx.DB().NewQuery(`
			UPDATE attachments
			SET content_hash = {:h}, ocr = {:ocr}, caption = {:cap}, transcript = {:tr}, enriched_v = {:v}, enriched_at = {:at}
			WHERE id = {:id}
		`).Bind(dbx.Params{
			"h":   contentHash,
			"ocr": ocr,
			"cap": caption,
			"tr":  transcript,
			"v":   enrichVersion,
			"at":  types.NowDateTime().String(),
			"id":  att.Id,
		}).Execute(); err != nil {
			return err
		}
		if err := search.Reindex(tx, noteID); err != nil {
			return err
		}
		return enrich.Enqueue(tx.DB(), enrich.KindIndex, noteID, j.Priority, time.Now())
	})
	if err == nil && r.worker != nil {
		r.worker.Notify()
	}
	return err
}

// backfill discovers un-enriched (or older enrichVersion) notes and
// attachments and feeds them into chit_jobs at PriorityBackfill without
// disturbing any live jobs.
func (r *enrichRuntime) backfill() {
	now := time.Now()
	var noteIDs []string
	_ = r.app.DB().NewQuery(`
		SELECT id FROM notes
		WHERE deleted = FALSE
		  AND sensitive NOT IN ('user', 'auto', 'ai')
		  AND enriched_v < {:v}
		LIMIT 200
	`).Bind(dbx.Params{"v": enrichVersion}).Column(&noteIDs)
	for _, id := range noteIDs {
		_ = enrich.EnqueueBackfill(r.app.DB(), enrich.KindIndex, id, now)
	}

	if r.ai.Enabled() {
		var attIDs []string
		_ = r.app.DB().NewQuery(`
			SELECT a.id FROM attachments a
			JOIN notes n ON n.id = a.note
			WHERE a.deleted = FALSE AND n.deleted = FALSE
			  AND n.sensitive NOT IN ('user', 'auto', 'ai')
			  AND a.enriched_v < {:v}
			  AND (a.type LIKE 'image/%' OR a.type LIKE 'video/%' OR a.type LIKE 'audio/%')
			LIMIT 200
		`).Bind(dbx.Params{"v": enrichVersion}).Column(&attIDs)
		for _, id := range attIDs {
			_ = enrich.EnqueueBackfill(r.app.DB(), enrich.KindMedia, id, now)
		}
	}
	if r.worker != nil {
		r.worker.Notify()
	}
}

func hashStrings(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func copyAndHashTemp(r io.Reader) (string, string, error) {
	tmp, err := os.CreateTemp("", "chit-enrich-src-*")
	if err != nil {
		return "", "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, h), r); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return "", "", err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", "", err
	}
	return tmp.Name(), hex.EncodeToString(h.Sum(nil)), nil
}

func clipRunes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// bytesReader helper kept minimal if needed for tests.
var _ = bytes.NewReader
