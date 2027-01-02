package app

import (
	"bytes"
	"camarades/internal/release"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// OpenCode Console serves every text model on each API below one base URL:
// https://opencode.ai/inference for pay-as-you-go keys and
// https://opencode.ai/inference/go for Go subscriptions.
var openCodePaths = map[string]string{
	"/chat/completions": "/openai/v1/chat/completions",
	"/responses":        "/openai/v1/responses",
	"/embeddings":       "/openai/v1/embeddings",
	"/messages":         "/anthropic/v1/messages",
}

// A client may name its own conversation; anything else gets a stable ID.
var openCodeSession = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// sessionFor returns the x-opencode-session value for a request. Go routes and
// caches a conversation by it. Without a client value the ID stays stable per
// gateway key, derived from its row ID so it reveals nothing about the key.
func sessionFor(r *http.Request, key int) string {
	if s := r.Header.Get("X-Opencode-Session"); openCodeSession.MatchString(s) {
		return s
	}
	sum := sha256.Sum256([]byte("camarades opencode session " + strconv.Itoa(key)))
	return "ses_" + hex.EncodeToString(sum[:13])
}

type openCodeRoute struct {
	provider int
	base     string
	path     string
	team     int
	key      int
	strip    bool // see attempt.strip
}

// relayOpenCode tries the model's own OpenCode account first, then the other
// active accounts of the same plan that the team may use. It moves on only
// when an account answers 429, 401, 402 or 403, before anything reached the client.
func (g *gateway) relayOpenCode(w http.ResponseWriter, r *http.Request, route openCodeRoute, body []byte) (status int) {
	tried := []int{}
	for {
		k := keyRoute{protocol: "opencode", base: route.base}
		err := g.db.QueryRow(r.Context(), `SELECT id,name,secret FROM live_providers p
 WHERE protocol='opencode' AND base=$1 AND NOT id=ANY($2)
 AND (blocked_until IS NULL OR blocked_until<=now())
 AND (owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$3))
 ORDER BY id=$4 DESC,id LIMIT 1`, route.base, tried, route.team, route.provider).Scan(&k.id, &k.name, &k.sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			fail(w, 503, "Database unavailable")
			return 503
		}
		tried = append(tried, k.id)
		token, err := g.vault.Open(nil, nil, k.sealed, providerContext("opencode", route.base))
		if err != nil {
			note(w, "OpenCode %s: key unavailable, skipped", k.name)
			continue
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", route.base+openCodePaths[route.path], bytes.NewReader(body))
		if err != nil {
			fail(w, 500, "Invalid provider URL")
			return 500
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+string(token))
		req.Header.Set("User-Agent", "camarades/"+release.Version())
		req.Header.Set("X-Opencode-Session", sessionFor(r, route.key))
		if route.path == "/messages" {
			req.Header.Set("Anthropic-Version", "2023-06-01")
		}
		resp, err := g.client.Do(req)
		if err != nil {
			// The request may have reached OpenCode: do not repeat it elsewhere.
			g.observe(k.account(), transportEvent(exchangeStatus(r.Context(), err)), time.Time{})
			return failExchange(w, r.Context(), err)
		}
		account := k.account()
		account.label = "OpenCode " + k.name
		if g.setAside(w, account, resp, func() time.Time { return pauseUntil(resp.Header.Get("Retry-After"), time.Now()) }) {
			continue
		}
		defer g.finished(account, resp, &status)
		defer resp.Body.Close()
		if len(tried) > 1 {
			note(w, "via OpenCode %s", k.name)
		}
		meter(w, resp, route.strip)
		return g.pass(r.Context(), w, resp)
	}
	var total int
	var wait *int64
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if g.db.QueryRow(ctx, `SELECT count(*),ceil(extract(epoch FROM min(blocked_until)-now()))::bigint FROM live_providers p
 WHERE protocol='opencode' AND base=$1 AND (owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$2))`,
		route.base, route.team).Scan(&total, &wait) != nil || total == 0 {
		fail(w, 503, "No OpenCode account available")
		return 503
	}
	if wait == nil {
		wait = new(int64)
	}
	return allPaused(w, "OpenCode accounts", *wait)
}
