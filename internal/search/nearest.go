package search

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/pocketbase/dbx"
	"github.com/pocketbase/pocketbase/core"
)

// maxK is the most rows sqlite-vec returns from one nearest-neighbor query.
const maxK = 4096

// NearestAmong orders candidates by how near each is to noteID, nearest
// first, leaving out the ones that have no vector. It returns nil when
// noteID itself has none (search by meaning is off, or the note hasn't been
// embedded): the caller falls back to whatever order it had.
func NearestAmong(app core.App, noteID string, candidates []string) ([]string, error) {
	if len(candidates) == 0 {
		return nil, nil
	}
	var vec []byte
	err := app.DB().NewQuery(`SELECT embedding FROM notes_vec WHERE note_id = {:n}
		AND note_id IN (SELECT note FROM chit_search_docs WHERE ` + currentVec + `)`).
		Bind(dbx.Params{"n": noteID}).Row(&vec)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && len(vec) == 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(candidates) > maxK {
		candidates = candidates[:maxK]
	}
	p := dbx.Params{"q": vec, "k": len(candidates)}
	marks := make([]string, len(candidates))
	for i, id := range candidates {
		key := fmt.Sprintf("c%d", i)
		p[key] = id
		marks[i] = "{:" + key + "}"
	}
	var ids []string
	// only keys the table holds may be named in the IN list: see semantic
	err = app.DB().NewQuery(`
		SELECT note_id FROM notes_vec
		WHERE embedding MATCH {:q} AND k = {:k} AND note_id IN (
			SELECT note FROM chit_search_docs WHERE ` + currentVec + ` AND note IN (` + strings.Join(marks, ", ") + `)
		)
		ORDER BY distance`).Bind(p).Column(&ids)
	return ids, err
}
