// Package search is chit's search: a keyword index over every note, kept
// current as notes change, and the query that reads it. The contract is in
// docs/design.md, under Search.
package search

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
)

// version names how a note is turned into an index row. Change it when the
// columns, the tokenizer or what goes into a column changes: rows written
// under an older version are rebuilt by Backfill.
const version = "v1"

// doc is what one note contributes to the index, a column each.
type doc struct {
	title, body, items, linkText, ocr, caption, transcript string
}

func (d doc) columns() []string {
	return []string{d.title, d.body, d.items, d.linkText, d.ocr, d.caption, d.transcript}
}

func (d doc) hash() string {
	h := sha256.New()
	for _, c := range d.columns() {
		h.Write([]byte(c))
		h.Write([]byte{0})
	}
	return version + ":" + hex.EncodeToString(h.Sum(nil)[:16])
}

// Reindex brings noteID's row in the keyword index in line with what is
// stored, inside the caller's transaction, so the index never disagrees with
// a committed note. A deleted or unknown note loses its row. A note whose
// words did not change (a color, a checkbox) costs one read and no write.
//
// A sensitive note's words are indexed like any other's: they never leave
// the server here. Its vector, which was made by sending them out, is
// dropped. What the server reads out of links and files comes from
// columns the enrichment workers fill (attachments.ocr, caption, transcript,
// notes.link_text) and is empty until they do.
func Reindex(tx core.App, noteID string) error {
	var row struct {
		ID   int64  `db:"id"`
		Hash string `db:"hash"`
	}
	err := tx.DB().NewQuery("SELECT id, hash FROM chit_search_docs WHERE note = {:n}").
		Bind(dbx.Params{"n": noteID}).One(&row)
	known := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	note, err := tx.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") {
		if !known {
			return nil
		}
		return exec(tx, `
			DELETE FROM notes_fts WHERE rowid = {:id};
			DELETE FROM chit_search_docs WHERE id = {:id};
			DELETE FROM notes_vec WHERE note_id = {:n}`,
			dbx.Params{"id": row.ID, "n": noteID})
	}
	// a note that may no longer leave the server loses its vector here, in
	// the transaction that locked it; its words stay in the keyword index
	if known && !enrich.MayLeave(note) {
		if err := dropVector(tx, noteID); err != nil {
			return err
		}
	}

	d, err := read(tx, note)
	if err != nil {
		return err
	}
	hash := d.hash()
	if known && row.Hash == hash {
		return nil
	}
	if known {
		if err := exec(tx, "UPDATE chit_search_docs SET hash = {:h} WHERE id = {:id}",
			dbx.Params{"h": hash, "id": row.ID}); err != nil {
			return err
		}
		if err := exec(tx, "DELETE FROM notes_fts WHERE rowid = {:id}", dbx.Params{"id": row.ID}); err != nil {
			return err
		}
	} else {
		err := tx.DB().NewQuery("INSERT INTO chit_search_docs (note, hash) VALUES ({:n}, {:h}) RETURNING id").
			Bind(dbx.Params{"n": noteID, "h": hash}).Row(&row.ID)
		if err != nil {
			return err
		}
	}
	return exec(tx, `
		INSERT INTO notes_fts (rowid, title, body, items, link_text, ocr, caption, transcript)
		VALUES ({:id}, {:title}, {:body}, {:items}, {:link}, {:ocr}, {:caption}, {:transcript})`,
		dbx.Params{
			"id": row.ID, "title": d.title, "body": d.body, "items": d.items, "link": d.linkText,
			"ocr": d.ocr, "caption": d.caption, "transcript": d.transcript,
		})
}

// read gathers a note's words: its own, its items' (checked or not), and
// what was read out of its links and its files.
func read(tx core.App, note *core.Record) (doc, error) {
	d := doc{
		title:    note.GetString("title"),
		body:     note.GetString("body"),
		linkText: note.GetString("link_text"),
	}
	live := dbx.Params{"n": note.Id}
	items, err := tx.FindRecordsByFilter(protocol.Items, "note = {:n} && deleted = false", "order", 0, 0, live)
	if err != nil {
		return d, err
	}
	var lines []string
	for _, it := range items {
		if t := it.GetString("text"); t != "" {
			lines = append(lines, t)
		}
	}
	d.items = strings.Join(lines, "\n")

	files, err := tx.FindRecordsByFilter(protocol.Attachments, "note = {:n} && deleted = false", "created", 0, 0, live)
	if err != nil {
		return d, err
	}
	var ocr, caption, transcript []string
	add := func(to *[]string, s string) {
		if s != "" {
			*to = append(*to, s)
		}
	}
	for _, f := range files {
		add(&ocr, f.GetString("ocr"))
		add(&caption, f.GetString("caption"))
		add(&transcript, f.GetString("transcript"))
	}
	d.ocr, d.caption, d.transcript = strings.Join(ocr, "\n"), strings.Join(caption, "\n"), strings.Join(transcript, "\n")
	return d, nil
}

// Backfill indexes every note the index does not hold as this version wants
// it: all of them the first time, the ones written under an older version
// after an upgrade, and none on an ordinary start. Each note is its own
// short transaction, so a large first run never holds up a writer for long.
func Backfill(app core.App) (int, error) {
	var ids []string
	err := app.DB().NewQuery(`
		SELECT n.id FROM notes n LEFT JOIN chit_search_docs d ON d.note = n.id
		WHERE n.deleted = false AND (d.id IS NULL OR d.hash NOT LIKE {:v})
		UNION
		SELECT d.note FROM chit_search_docs d LEFT JOIN notes n ON n.id = d.note
		WHERE n.id IS NULL OR n.deleted = true`).
		Bind(dbx.Params{"v": version + ":%"}).Column(&ids)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := app.RunInTransaction(func(tx core.App) error { return Reindex(tx, id) }); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func exec(tx core.App, query string, p dbx.Params) error {
	for _, q := range strings.Split(query, ";") {
		if strings.TrimSpace(q) == "" {
			continue
		}
		if _, err := tx.DB().NewQuery(q).Bind(p).Execute(); err != nil {
			return err
		}
	}
	return nil
}
