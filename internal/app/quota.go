package app

import (
	"context"
	"errors"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var exhausted = errors.New("daily quota reached")

// quota names the limit that stopped a request; it matches exhausted.
type quota string

func (q quota) Error() string        { return string(q) }
func (q quota) Is(target error) bool { return target == exhausted }

// message tells the client which kind of limit to wait for.
func (q quota) message() string {
	if strings.Contains(string(q), "token") {
		return "Daily token quota reached"
	}
	return "Daily request quota reached"
}

// counter is one level of daily limits. Requests are charged before the call
// and only under both limits. Tokens are known afterwards, so the request that
// crosses the token limit still finishes. Both restart on a new UTC day.
type counter struct {
	query, spent, record string
	reason, tokenReason  quota
}

// newCounter charges the rows of table matched by scope and returns column.
func newCounter(table, column, scope, level string) counter {
	return counter{
		query: "UPDATE " + table + " SET used=CASE WHEN day=current_date THEN used+1 ELSE 1 END," +
			"tokens=CASE WHEN day=current_date THEN tokens ELSE 0 END,day=current_date WHERE " + scope +
			" AND (day<>current_date OR (daily IS NULL OR used<daily) AND (token_daily IS NULL OR tokens<token_daily)) RETURNING " + column,
		spent: "SELECT EXISTS(SELECT FROM " + table + " WHERE " + scope +
			" AND day=current_date AND tokens>=token_daily AND (daily IS NULL OR used<daily))",
		record: "UPDATE " + table + " SET tokens=CASE WHEN day=current_date THEN tokens ELSE 0 END+$2," +
			"used=CASE WHEN day=current_date THEN used ELSE 0 END,day=current_date WHERE id=$1",
		reason:      quota(level + " daily limit reached"),
		tokenReason: quota(level + " daily token limit reached"),
	}
}

func (c counter) charge(ctx context.Context, tx pgx.Tx, args ...any) (int, error) {
	var id int
	err := tx.QueryRow(ctx, c.query, args...).Scan(&id)
	if !errors.Is(err, pgx.ErrNoRows) {
		return id, err
	}
	var tokens bool
	if err = tx.QueryRow(ctx, c.spent, args...).Scan(&tokens); err != nil {
		return 0, err
	}
	if tokens {
		return 0, c.tokenReason
	}
	return 0, c.reason
}

var (
	keyQuota = newCounter("api_keys", "team_id",
		"id=$1 AND enabled AND (account IS NULL OR EXISTS(SELECT 1 FROM accounts a WHERE a.id=api_keys.account AND a.enabled))", "Key")
	teamQuota  = newCounter("team", "id", "id=$1", "Team")
	modelQuota = newCounter("models", "id", "team_id=$1 AND name=$2 AND enabled", "Model")
)

// reservation remembers what a request was charged to. Tokens go to the same
// rows even if the key moved or the model was renamed meanwhile.
type reservation struct {
	event            int64
	key, team, model int
}

// All three counters and the audit row commit together. Never hold locks during inference.
func (g *gateway) reserve(ctx context.Context, id int, model, path string) (reservation, error) {
	v := reservation{key: id}
	err := g.db.WithinTransaction(ctx, func(tx pgx.Tx) (err error) {
		if v.team, err = keyQuota.charge(ctx, tx, id); err != nil {
			return err
		}
		if _, err = teamQuota.charge(ctx, tx, v.team); err != nil {
			return err
		}
		if v.model, err = modelQuota.charge(ctx, tx, v.team, model); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "INSERT INTO requests(member,model,endpoint) VALUES($1,$2,$3) RETURNING id", id, model, path).Scan(&v.event)
	})
	return v, err
}

// finish closes the audit row and adds the reported tokens, once per request.
// Rows lock in the same order as in reserve.
func (g *gateway) finish(ctx context.Context, v reservation, status int, took time.Duration, detail string, usage *tokenUsage) error {
	return g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		var tokens *int64
		if usage.reported {
			n := usage.tokens()
			tokens = &n
		}
		if tokens != nil && *tokens > 0 {
			for _, c := range []struct {
				counter
				id int
			}{{keyQuota, v.key}, {teamQuota, v.team}, {modelQuota, v.model}} {
				if _, err := tx.Exec(ctx, c.record, c.id, *tokens); err != nil {
					return err
				}
			}
		}
		_, err := tx.Exec(ctx, "UPDATE requests SET status=$1,ms=$2,detail=NULLIF($3,''),tokens=$4 WHERE id=$5", status, took.Milliseconds(), detail, tokens, v.event)
		return err
	})
}

func quotaRetryAfter(now time.Time) string {
	// Unix seconds round down, so the remaining interval rounds up.
	return strconv.FormatInt(86400-now.Unix()%86400, 10)
}

// chargeAndRun charges the quotas once, runs the exchange and records its outcome.
func (g *gateway) chargeAndRun(ctx context.Context, cancel context.CancelFunc, w *logWriter, id int, model, path string, run func() int) {
	charged, err := g.reserve(ctx, id, model, path)
	var limit quota
	if errors.As(err, &limit) {
		note(w, "%s", limit)
		w.Header().Set("Retry-After", quotaRetryAfter(time.Now()))
		fail(w, 429, limit.message())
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
	if w.tokenLimit && status < 300 && !w.usage.reported && path != "/messages/count_tokens" {
		note(w, "Token usage not reported")
	}
	cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	if err = g.finish(cleanup, charged, status, time.Since(start), w.detail(), &w.usage); err != nil {
		log.Print("could not finalize request ", charged.event)
	}
}
