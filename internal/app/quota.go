package app

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

var exhausted = errors.New("daily quota reached")

// quota names the limit that stopped a request; it matches exhausted.
type quota string

func (q quota) Error() string        { return string(q) }
func (q quota) Is(target error) bool { return target == exhausted }

// counter is one daily request limit. The counter restarts on a new UTC day
// and is charged only while it stays under the limit.
type counter struct {
	query  string
	reason quota
}

// newCounter charges the rows of table matched by scope and returns their team.
func newCounter(table, team, scope string, reason quota) counter {
	return counter{"UPDATE " + table + " SET used=CASE WHEN day=current_date THEN used+1 ELSE 1 END,day=current_date WHERE " +
		scope + " AND (daily IS NULL OR day<>current_date OR used<daily) RETURNING " + team, reason}
}

func (c counter) charge(ctx context.Context, tx pgx.Tx, args ...any) (int, error) {
	var team int
	err := tx.QueryRow(ctx, c.query, args...).Scan(&team)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, c.reason
	}
	return team, err
}

var (
	keyQuota = newCounter("api_keys", "team_id",
		"id=$1 AND enabled AND (account IS NULL OR EXISTS(SELECT 1 FROM accounts a WHERE a.id=api_keys.account AND a.enabled))", "Key daily limit reached")
	teamQuota  = newCounter("team", "id", "id=$1", "Team daily limit reached")
	modelQuota = newCounter("models", "team_id", "team_id=$1 AND name=$2 AND enabled", "Model daily limit reached")
)

// All three counters and the audit row commit together. Never hold locks during inference.
func (g *gateway) reserve(ctx context.Context, id int, model, path string) (int64, error) {
	var event int64
	err := g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		team, err := keyQuota.charge(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err = teamQuota.charge(ctx, tx, team); err != nil {
			return err
		}
		if _, err = modelQuota.charge(ctx, tx, team, model); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO requests(member,model,endpoint) VALUES($1,$2,$3) RETURNING id", id, model, path).Scan(&event)
	})
	return event, err
}

func quotaRetryAfter(now time.Time) string {
	// Unix seconds round down, so the remaining interval rounds up.
	return strconv.FormatInt(86400-now.Unix()%86400, 10)
}

// chargeAndRun charges the quotas once, runs the exchange and records its outcome.
func (g *gateway) chargeAndRun(ctx context.Context, cancel context.CancelFunc, w *logWriter, id int, model, path string, run func() int) {
	event, err := g.reserve(ctx, id, model, path)
	if errors.Is(err, exhausted) {
		note(w, "%s", err)
		w.Header().Set("Retry-After", quotaRetryAfter(time.Now()))
		fail(w, 429, "Daily request quota reached")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	cancel()
	w.logged = true
	start := time.Now()
	status := run()
	detail := w.detail()
	cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	if _, err = g.db.Exec(cleanup, "UPDATE requests SET status=$1,ms=$2,detail=NULLIF($3,'') WHERE id=$4", status, time.Since(start).Milliseconds(), detail, event); err != nil {
		log.Print("could not finalize request ", event)
	}
}
