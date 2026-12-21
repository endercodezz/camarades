package app

import (
	"bytes"
	"camarades/internal/release"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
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
}

func (g *gateway) pauseOpenCode(id int, until time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := g.db.Exec(ctx, "UPDATE providers SET blocked_until=$1 WHERE id=$2", until, id); err != nil {
		log.Print("could not pause OpenCode account ", id)
	}
}

// openCodePause reads Retry-After in seconds and keeps the pause within bounds.
func openCodePause(header string, now time.Time) time.Time {
	seconds, err := strconv.Atoi(header)
	if err != nil || seconds <= 0 {
		return now.Add(30 * time.Minute)
	}
	return now.Add(time.Duration(min(max(seconds, 60), 7*86400)) * time.Second)
}

// relayOpenCode tries the model's own OpenCode account first, then the other
// active accounts of the same plan that the team may use. It moves on only
// when an account answers 429, 401, 402 or 403, before anything reached the client.
func (g *gateway) relayOpenCode(w http.ResponseWriter, r *http.Request, route openCodeRoute, body []byte) int {
	tried := []int{}
	for {
		var id int
		var name string
		var sealed []byte
		err := g.db.QueryRow(r.Context(), `SELECT id,name,secret FROM live_providers p
 WHERE protocol='opencode' AND base=$1 AND NOT id=ANY($2)
 AND (blocked_until IS NULL OR blocked_until<=now())
 AND (owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$3))
 ORDER BY id=$4 DESC,id LIMIT 1`, route.base, tried, route.team, route.provider).Scan(&id, &name, &sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			fail(w, 503, "Database unavailable")
			return 503
		}
		tried = append(tried, id)
		token, err := g.vault.Open(nil, nil, sealed, providerContext("opencode", route.base))
		if err != nil {
			note(w, "OpenCode %s: key unavailable, skipped", name)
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
			return failExchange(w, r.Context(), err)
		}
		switch resp.StatusCode {
		case 429:
			resp.Body.Close()
			note(w, "OpenCode %s: limit reached, switched", name)
			g.pauseOpenCode(id, openCodePause(resp.Header.Get("Retry-After"), time.Now()))
			continue
		case 401, 402, 403:
			resp.Body.Close()
			note(w, "OpenCode %s: HTTP %d, skipped", name, resp.StatusCode)
			g.pauseOpenCode(id, time.Now().Add(5*time.Minute))
			continue
		}
		defer resp.Body.Close()
		if len(tried) > 1 {
			note(w, "via OpenCode %s", name)
		}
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
	if wait != nil && *wait > 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(*wait, 10))
	}
	fail(w, 429, "All OpenCode accounts are paused")
	return 429
}
