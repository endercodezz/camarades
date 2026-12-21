package app

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Doctor checks local configuration in one snapshot without reserving quota.
func Doctor(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) ([]string, error) {
	var admin, unguarded, provider, model, key, paired, available bool
	err := db.QueryRow(ctx, `
WITH routes AS (
 SELECT m.team_id, bool_or(m.daily IS NULL OR m.day<>current_date OR m.used<m.daily) AS available
 FROM models m WHERE m.enabled AND EXISTS(SELECT FROM live_routes l WHERE l.model=m.id) GROUP BY m.team_id
), members AS (
 SELECT k.team_id, bool_or(k.daily IS NULL OR k.day<>current_date OR k.used<k.daily) AS available
 FROM api_keys k JOIN accounts a ON a.id=k.account AND a.team_id=k.team_id
 WHERE k.enabled AND a.enabled GROUP BY k.team_id
), matches AS (
 SELECT r.available AND k.available AND (t.daily IS NULL OR t.day<>current_date OR t.used<t.daily) AS available
 FROM routes r JOIN members k USING(team_id) JOIN team t ON t.id=r.team_id
)
SELECT EXISTS(SELECT FROM accounts WHERE enabled AND role='admin'),
       EXISTS(SELECT FROM accounts WHERE enabled AND role='admin' AND totp_secret IS NULL),
       EXISTS(SELECT FROM live_providers),
       EXISTS(SELECT FROM routes), EXISTS(SELECT FROM members),
       EXISTS(SELECT FROM matches), EXISTS(SELECT FROM matches WHERE available)`).
		Scan(&admin, &unguarded, &provider, &model, &key, &paired, &available)
	if err != nil {
		return nil, err
	}
	var steps []string
	if !admin {
		steps = append(steps, "Create or enable an administrator.")
	}
	if unguarded {
		steps = append(steps, "Enable two-factor authentication for every administrator. The panel stays closed to them until then.")
	}
	if !provider {
		steps = append(steps, "Add or enable an API provider.")
	}
	if !model {
		steps = append(steps, "Publish an enabled model on an active provider.")
	}
	if !key {
		steps = append(steps, "Issue or enable a personal API key for an active account.")
	}
	if model && key && !paired {
		steps = append(steps, "Publish a model in the same team as the key owner.")
	}
	if paired && !available {
		steps = append(steps, "Check daily team, model and key quotas or wait until 00:00 UTC.")
	}
	return steps, nil
}
