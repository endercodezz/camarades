package app

import (
	"bufio"
	"bytes"
	"camarades/internal/anthropic"
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// keyRoute is one provider key that can answer for a model. Position 0 is the
// model's main provider; backups follow in the order the administrator chose.
type keyRoute struct {
	id             int
	name, protocol string
	base, upstream string
	sealed         []byte
	live, paused   bool
	wait           int64
	body           []byte
	target         string
	translate      bool
	opts           anthropic.Options
}

// keyProtocols switch between provider keys through model_fallbacks. ChatGPT,
// Gemini and OpenCode rotate their own accounts instead.
func keyProtocol(protocol string) bool { return protocol == "openai" || protocol == "anthropic" }

// modelRoutes finds a model of the key's team with one query and lists its
// providers in order. The main provider (position 0) is always listed, so its
// protocol decides the route even when it is switched off; live says whether
// it may serve. Backups are listed only when live, and those owned by a member
// serve only that member's team.
func (g *gateway) modelRoutes(ctx context.Context, key int, model string) (team int, routes []keyRoute, err error) {
	rows, err := g.db.Query(ctx, `SELECT m.team_id,p.id,p.name,p.protocol,p.base,p.secret,coalesce(r.upstream,''),
 p.id IN (SELECT id FROM live_providers),coalesce(p.blocked_until>now(),false),coalesce(ceil(extract(epoch FROM p.blocked_until-now()))::bigint,0)
 FROM models m JOIN model_routes r ON r.model=m.id JOIN providers p ON p.id=r.provider
 WHERE m.name=$1 AND m.enabled AND m.team_id=(SELECT team_id FROM api_keys WHERE id=$2)
 AND (r.position=0 OR (p.id IN (SELECT id FROM live_providers) AND p.protocol IN ('openai','anthropic')
 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=m.team_id))))
 ORDER BY r.position`, model, key)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k keyRoute
		if err := rows.Scan(&team, &k.id, &k.name, &k.protocol, &k.base, &k.sealed, &k.upstream, &k.live, &k.paused, &k.wait); err != nil {
			return 0, nil, err
		}
		routes = append(routes, k)
	}
	return team, routes, rows.Err()
}

// keyRoutes keeps the live provider keys that serve path, in order, and the
// shortest wait among the paused ones.
func keyRoutes(all []keyRoute, path string) ([]keyRoute, int64) {
	var routes []keyRoute
	var wait int64
	for _, k := range all {
		if !k.live || !keyProtocol(k.protocol) {
			continue
		}
		messages := strings.HasPrefix(path, "/messages")
		if k.protocol == "openai" && messages || k.protocol == "anthropic" && !messages && path != "/chat/completions" {
			continue
		}
		if k.paused && (wait == 0 || k.wait < wait) {
			wait = k.wait
		}
		routes = append(routes, k)
	}
	return routes, wait
}

// prepare builds the provider request body for one route from the client payload.
func (k *keyRoute) prepare(payload map[string]json.RawMessage, path string) error {
	p := maps.Clone(payload)
	if k.upstream != "" {
		p["model"], _ = json.Marshal(k.upstream)
	}
	if k.protocol == "openai" && path == "/chat/completions" {
		if err := prepareCompatible(k.base, p); err != nil {
			return err
		}
	}
	// Anthropic models also answer Chat Completions clients through translation.
	k.translate = k.protocol == "anthropic" && path == "/chat/completions"
	k.target = path
	var err error
	if k.translate {
		k.body, k.opts, err = anthropic.ChatRequest(p)
		k.target = "/messages"
	} else {
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		k.body, err = json.Marshal(p)
	}
	return err
}

// forwardKeys serves a model from its main provider key and its backups.
func (g *gateway) forwardKeys(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, r *http.Request, id int, listed []keyRoute, model, path string, payload map[string]json.RawMessage) {
	all, wait := keyRoutes(listed, path)
	if len(all) == 0 {
		fail(w, 404, "Model unavailable for this endpoint")
		return
	}
	if reason := restrict(path, payload); reason != "" {
		fail(w, 400, reason)
		return
	}
	var routes []keyRoute
	reserve := false
	for _, k := range all {
		if !k.paused {
			reserve = reserve || k.protocol == "anthropic" && path == "/chat/completions"
			routes = append(routes, k)
		}
	}
	if len(routes) == 0 {
		w.Header().Set("Retry-After", strconv.FormatInt(max(wait, 1), 10))
		fail(w, 429, "All provider keys are paused")
		return
	}
	if reserve && !bytes.Equal(payload["stream"], []byte("true")) {
		// Account for copies made by the decoder and encoder before charging quota.
		free, ok := g.reserveBody(4 * codex.MaxResponse)
		if !ok {
			fail(w, 503, "Provider response memory budget exhausted")
			return
		}
		defer free()
	}
	for i := range routes {
		if err := routes[i].prepare(payload, path); err != nil {
			fail(w, 400, "Invalid request")
			return
		}
	}
	// A model with a single key behaves as before: its errors reach the client
	// and nothing is paused.
	backups := len(all) > 1
	g.account(ctx, cancel, w, id, model, path, func() int { return g.relayKeys(w, r, routes, model, backups) })
}

// relayKeys tries the routes in order. It moves on only when a key answers
// 429, 401, 402 or 403, before anything reached the client. A network error
// is not repeated: the provider may already have run the request.
func (g *gateway) relayKeys(w http.ResponseWriter, r *http.Request, routes []keyRoute, model string, backups bool) int {
	for i, k := range routes {
		token, err := g.vault.Open(nil, nil, k.sealed, providerContext(k.protocol, k.base))
		if err != nil {
			if i < len(routes)-1 {
				note(w, "Provider key %s: key unavailable, skipped", k.name)
				continue
			}
			fail(w, 503, "Provider credentials unavailable")
			return 503
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", k.base+k.target, bytes.NewReader(k.body))
		if err != nil {
			fail(w, 500, "Invalid provider URL")
			return 500
		}
		req.Header.Set("Content-Type", "application/json")
		if k.protocol == "anthropic" {
			req.Header.Set("X-Api-Key", string(token))
			req.Header.Set("Anthropic-Version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+string(token))
		}
		resp, err := g.client.Do(req)
		if err != nil {
			return failExchange(w, r.Context(), err)
		}
		if backups {
			switch resp.StatusCode {
			case 429:
				g.pauseProvider(k.id, pauseUntil(resp.Header.Get("Retry-After"), time.Now()))
				if i < len(routes)-1 {
					resp.Body.Close()
					note(w, "Provider key %s: limit reached, switched", k.name)
					continue
				}
			case 401, 402, 403:
				g.pauseProvider(k.id, time.Now().Add(5*time.Minute))
				if i < len(routes)-1 {
					resp.Body.Close()
					note(w, "Provider key %s: HTTP %d, skipped", k.name, resp.StatusCode)
					continue
				}
			}
		}
		defer resp.Body.Close()
		if i > 0 {
			note(w, "via provider key %s", k.name)
		}
		if k.translate {
			return g.answerAnthropicChat(w, r.Context(), resp, k.opts, model)
		}
		return g.pass(r.Context(), w, resp)
	}
	// Unreachable: the last route always answers.
	fail(w, 502, "Provider unavailable")
	return 502
}

func (g *gateway) pauseProvider(id int, until time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := g.db.Exec(ctx, "UPDATE providers SET blocked_until=$1 WHERE id=$2", until, id); err != nil {
		log.Print("could not pause provider ", id)
	}
}

// pauseUntil reads Retry-After in seconds and keeps the pause within bounds.
func pauseUntil(header string, now time.Time) time.Time {
	seconds, err := strconv.Atoi(header)
	if err != nil || seconds <= 0 {
		return now.Add(30 * time.Minute)
	}
	return now.Add(time.Duration(min(max(seconds, 60), 7*86400)) * time.Second)
}

// answerAnthropicChat returns a Messages API answer in the Chat Completions shape.
func (g *gateway) answerAnthropicChat(w http.ResponseWriter, ctx context.Context, resp *http.Response, opts anthropic.Options, model string) int {
	if resp.StatusCode >= 300 {
		return g.pass(ctx, w, resp)
	}
	if opts.Stream {
		return g.streamChat(ctx, w, func(emit func([]byte) error) error {
			return anthropic.ChatStream(resp.Body, model, opts.Usage, emit)
		})
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, codex.MaxResponse+1))
	if len(data) > codex.MaxResponse {
		err = bufio.ErrTooLong
	}
	if err == nil {
		data, err = anthropic.ChatResult(data, model)
	}
	if err != nil {
		return failExchange(w, ctx, err)
	}
	send(w, 200, json.RawMessage(data))
	return 200
}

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
