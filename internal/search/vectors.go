package search

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"

	"github.com/slastra/chit/internal/enrich"
	"github.com/slastra/chit/internal/protocol"
)

// Dims is the width of a note's vector, fixed by the notes_vec table.
const Dims = enrich.EmbedDims

// vecVersion names how a note becomes the text that is embedded, and with
// what model. Change it when either changes: every vector is then made
// again, a few at a time, by the backfill, and until a note's is, search
// leaves it out (vectors from two models can't be compared).
//
// e1: openai/text-embedding-3-small. e2: qwen/qwen3-embedding-8b.
const vecVersion = "e2"

// currentVec is the SQL condition that a chit_search_docs row's vector was
// made the current way.
const currentVec = "vec_hash LIKE '" + vecVersion + ":%'"

// maxEmbedChars caps the text sent for one note. The model reads about
// 8,000 tokens; this stays well inside that for any language.
const maxEmbedChars = 12000

// embedText is what stands for the note when it is embedded: its words
// first, then what was read out of its links and files.
func (d doc) embedText() string {
	var parts []string
	for _, c := range d.columns() {
		if c = strings.TrimSpace(c); c != "" {
			parts = append(parts, c)
		}
	}
	text := strings.Join(parts, "\n")
	if r := []rune(text); len(r) > maxEmbedChars {
		text = string(r[:maxEmbedChars])
	}
	return text
}

func vecHash(text string) string {
	h := sha256.Sum256([]byte(text))
	return vecVersion + ":" + hex.EncodeToString(h[:16])
}

// blob is a vector as sqlite-vec stores it: little-endian float32s.
func blob(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

// dropVector removes a note's vector, if it has one. tx may be the app or a
// transaction.
func dropVector(tx core.App, noteID string) error {
	return exec(tx, `
		DELETE FROM notes_vec WHERE note_id = {:n};
		UPDATE chit_search_docs SET vec_hash = '' WHERE note = {:n} AND vec_hash != ''`,
		dbx.Params{"n": noteID})
}

// EmbedNote makes sure noteID's vector is the one for its words as they
// are now. It is the only thing in search that sends a note's text off the
// server, so it asks enrich.MayLeave first, and again before it stores what
// came back: a note that became sensitive, was deleted or has no words ends
// up with no vector.
//
// The call to the embedder happens outside any transaction. A note edited
// while it was out is left for the edit's own job; nothing stale is stored.
// It is safe to call at any time and does nothing when the vector is
// current.
func EmbedNote(ctx context.Context, app core.App, emb enrich.Embedder, noteID string) error {
	text, hash, err := embeddable(app, noteID)
	if err != nil {
		return err
	}
	if text == "" {
		return dropVector(app, noteID)
	}
	var have string
	err = app.DB().NewQuery("SELECT vec_hash FROM chit_search_docs WHERE note = {:n}").
		Bind(dbx.Params{"n": noteID}).Row(&have)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if have == hash {
		return nil
	}

	vecs, err := emb.Embed(ctx, []string{text})
	if err != nil {
		return err
	}
	if len(vecs) != 1 || len(vecs[0]) != Dims {
		return fmt.Errorf("the embedder answered %d vectors of the wrong width, want one of %d", len(vecs), Dims)
	}

	return app.RunInTransaction(func(tx core.App) error {
		// what came back is for the text that went out: store it only if
		// that is still the note's text, and the note may still leave
		_, now, err := embeddable(tx, noteID)
		if err != nil {
			return err
		}
		if now != hash {
			if now == "" {
				return dropVector(tx, noteID)
			}
			return nil
		}
		if err := Reindex(tx, noteID); err != nil { // the docs row, if it was missing
			return err
		}
		return exec(tx, `
			DELETE FROM notes_vec WHERE note_id = {:n};
			INSERT INTO notes_vec (note_id, embedding) VALUES ({:n}, {:v});
			UPDATE chit_search_docs SET vec_hash = {:h} WHERE note = {:n}`,
			dbx.Params{"n": noteID, "v": blob(vecs[0]), "h": hash})
	})
}

// embeddable is the text to embed for a note and its hash, or "" for both
// when the note should have no vector: unknown, deleted, without words, or
// not allowed to leave the server.
func embeddable(tx core.App, noteID string) (text, hash string, err error) {
	note, err := tx.FindRecordById(protocol.Notes, noteID)
	if err != nil || note.GetBool("deleted") || !enrich.MayLeave(note) {
		return "", "", nil
	}
	d, err := read(tx, note)
	if err != nil {
		return "", "", err
	}
	if text = d.embedText(); text == "" {
		return "", "", nil
	}
	return text, vecHash(text), nil
}

// NeedVectors lists the notes whose vector is missing or was made from
// other words or an older version: all of them when embedding is first
// turned on, none on an ordinary start. Sensitive and deleted notes are
// never listed.
func NeedVectors(app core.App) ([]string, error) {
	var rows []struct {
		Note      string `db:"note"`
		Sensitive string `db:"sensitive"`
		VecHash   string `db:"vec_hash"`
	}
	err := app.DB().NewQuery(`
		SELECT n.id AS note, n.sensitive AS sensitive, coalesce(d.vec_hash, '') AS vec_hash
		FROM notes n LEFT JOIN chit_search_docs d ON d.note = n.id
		WHERE n.deleted = false AND coalesce(d.vec_hash, '') NOT LIKE {:v}`).
		Bind(dbx.Params{"v": vecVersion + ":%"}).All(&rows)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range rows {
		if enrich.MayLeaveValue(r.Sensitive) {
			ids = append(ids, r.Note)
		}
	}
	return ids, nil
}
