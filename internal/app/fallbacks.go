package app

import (
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
)

const maxFallbacks = 8

// setFallbacks replaces the backup provider keys of a model. Backups must be
// approved OpenAI or Anthropic providers other than the main one, shared or
// owned by a member of the model's team.
func (g *gateway) setFallbacks(w http.ResponseWriter, r *http.Request, model int, list []fallback) {
	seen := map[int]bool{}
	for _, f := range list {
		if f.Provider < 1 || seen[f.Provider] || (f.Upstream != "" && !modelID.MatchString(f.Upstream)) {
			fail(w, 400, "Check backup providers")
			return
		}
		seen[f.Provider] = true
	}
	if len(list) > maxFallbacks {
		fail(w, 400, "Check backup providers")
		return
	}
	ctx := r.Context()
	invalid, missing := false, false
	err := g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		var team, main int
		var protocol string
		err := tx.QueryRow(ctx, `SELECT m.team_id,m.provider,p.protocol FROM models m JOIN providers p ON p.id=m.provider
 WHERE m.id=$1 FOR UPDATE OF m`, model).Scan(&team, &main, &protocol)
		if errors.Is(err, pgx.ErrNoRows) {
			missing = true
			return nil
		}
		if err != nil {
			return err
		}
		if len(list) > 0 && !keyProtocol(protocol) {
			invalid = true
			return nil
		}
		if _, err = tx.Exec(ctx, "DELETE FROM model_fallbacks WHERE model=$1", model); err != nil {
			return err
		}
		for i, f := range list {
			tag, err := tx.Exec(ctx, `INSERT INTO model_fallbacks(model,provider,position,upstream)
 SELECT $1,p.id,$3,NULLIF($4,'') FROM providers p WHERE p.id=$2 AND p.id<>$5 AND p.protocol IN ('openai','anthropic')
 AND p.status='approved' AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$6))`,
				model, f.Provider, i+1, f.Upstream, main, team)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				invalid = true
				return errFallback
			}
		}
		return nil
	})
	switch {
	case missing:
		fail(w, 404, "Resource not found")
	case invalid:
		fail(w, 400, "Check backup providers")
	case err != nil:
		dbError(w, err)
	default:
		w.WriteHeader(204)
	}
}

// errFallback rolls back a partly written backup list.
var errFallback = errors.New("invalid backup provider")
