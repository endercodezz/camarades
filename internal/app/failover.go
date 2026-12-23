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
	"mime"
	"net"
	"net/http"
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
	// faulty is set while the panel shows a refused credential for this key.
	faulty bool
	// balance spreads personal keys over the provider keys of the model.
	balance bool
}

// attempt is a request prepared for one provider key.
type attempt struct {
	body      []byte
	target    string
	translate bool
	opts      anthropic.Options
	// messages is set when a Messages request was turned into Chat Completions.
	messages bool
}

// keyProtocols switch between provider keys through model_fallbacks. ChatGPT,
// Gemini and OpenCode rotate their own accounts instead.
func keyProtocol(protocol string) bool { return protocol == "openai" || protocol == "anthropic" }

func (k *keyRoute) account() upstream {
	return upstream{table: "providers", id: k.id, label: "Provider key " + k.name, secret: k.sealed}
}

// modelRoutes finds a model the key may use with one query and lists its
// providers in order. The main provider (position 0) is always listed, so its
// protocol decides the route even when it is switched off; live says whether
// it may serve. Backups are listed only when live.
func (g *gateway) modelRoutes(ctx context.Context, key int, model string) (team int, routes []keyRoute, err error) {
	rows, err := g.db.Query(ctx, `SELECT m.team_id,m.balance,p.id,p.name,p.protocol,p.base,p.secret,coalesce(r.upstream,''),
 l.model IS NOT NULL,p.fault IS NOT NULL,coalesce(p.blocked_until>now(),false),coalesce(ceil(extract(epoch FROM p.blocked_until-now()))::bigint,0)
 FROM api_keys k JOIN models m ON m.team_id=k.team_id JOIN model_routes r ON r.model=m.id JOIN providers p ON p.id=r.provider
 LEFT JOIN live_routes l ON l.model=r.model AND l.provider=r.provider
 WHERE k.id=$2 AND m.name=$1 AND m.enabled AND key_allows(k,m.id)
 AND (r.position=0 OR (l.model IS NOT NULL AND p.protocol IN ('openai','anthropic')))
 ORDER BY r.position`, model, key)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k keyRoute
		if err := rows.Scan(&team, &k.balance, &k.id, &k.name, &k.protocol, &k.base, &k.sealed, &k.upstream, &k.live, &k.faulty, &k.paused, &k.wait); err != nil {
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
		// Chat works everywhere through translation, the other routes only natively.
		if path == "/messages/count_tokens" && !k.nativeMessages() || k.protocol == "anthropic" && (path == "/responses" || path == "/embeddings") {
			continue
		}
		if k.paused && (wait == 0 || k.wait < wait) {
			wait = k.wait
		}
		routes = append(routes, k)
	}
	return routes, wait
}

// prepare builds the provider request for one route from the client payload.
func (k *keyRoute) prepare(payload map[string]json.RawMessage, path string) (a attempt, err error) {
	p := maps.Clone(payload)
	if k.upstream != "" {
		p["model"], _ = json.Marshal(k.upstream)
	}
	fitEffort(k.protocol, k.base, p)
	a.target = path
	if strings.HasPrefix(path, "/messages") {
		if k.nativeMessages() {
			p, err = prepareMessages(k.base, p)
		} else {
			a.messages, a.target = true, "/chat/completions"
			fitOutput(k.protocol, k.base, p)
			p, err = anthropic.ToChat(p, chatStyle(k.base))
		}
		if err != nil {
			return a, err
		}
	}
	if k.protocol == "openai" && a.target == "/chat/completions" {
		if err := prepareCompatible(k.base, p); err != nil {
			return a, err
		}
	}
	// Anthropic models also answer Chat Completions clients through translation.
	if a.translate = k.protocol == "anthropic" && path == "/chat/completions"; a.translate {
		a.target = "/messages"
		a.body, a.opts, err = anthropic.ChatRequest(p)
	} else {
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		a.body, err = json.Marshal(p)
	}
	return a, err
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
			reserve = reserve || k.protocol == "anthropic" && path == "/chat/completions" || path == "/messages" && !k.nativeMessages()
			routes = append(routes, k)
		}
	}
	if len(routes) == 0 {
		allPaused(w, "provider keys", wait)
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
	if routes[0].balance {
		// The same personal key keeps its provider key, so prompt caches stay warm.
		n := id % len(routes)
		routes = append(routes[n:len(routes):len(routes)], routes[:n]...)
	}
	// Only the first body is built now: a request the gateway cannot convert is
	// refused before it costs quota. Later bodies are built when their turn comes.
	first, err := routes[0].prepare(payload, path)
	if err != nil {
		fail(w, 400, "Invalid request")
		return
	}
	// A model with a single key passes its errors to the client and never pauses.
	backups := len(all) > 1
	g.account(ctx, cancel, w, id, model, path, func() int {
		return g.relayKeys(w, r, routes, first, func(k keyRoute) (attempt, error) { return k.prepare(payload, path) }, model, backups)
	})
}

// unsent reports whether the connection was never established, so the provider
// cannot have run the request.
func unsent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// relayKeys tries the routes in order, before anything reached the client. It
// moves on when a key is out of quota or refused (429, 401, 402, 403) and when
// the provider certainly did not run the request: no connection, 503 or 529.
// Any other failure is final, because repeating it could run the request twice.
func (g *gateway) relayKeys(w http.ResponseWriter, r *http.Request, routes []keyRoute, next attempt, prepare func(keyRoute) (attempt, error), model string, backups bool) int {
	for i, k := range routes {
		last := i == len(routes)-1
		if i > 0 {
			// Drop the previous body first: one prepared copy per request.
			next = attempt{}
			var err error
			if next, err = prepare(k); err != nil {
				if !last {
					note(w, "Provider key %s: request not supported, skipped", k.name)
					continue
				}
				fail(w, 400, "Invalid request")
				return 400
			}
		}
		token, err := g.vault.Open(nil, nil, k.sealed, providerContext(k.protocol, k.base))
		if err != nil {
			if !last {
				note(w, "Provider key %s: key unavailable, skipped", k.name)
				continue
			}
			fail(w, 503, "Provider credentials unavailable")
			return 503
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", k.base+next.target, bytes.NewReader(next.body))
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
			if strings.HasPrefix(next.target, "/messages") {
				req.Header.Set("Anthropic-Version", "2023-06-01")
			}
		}
		resp, err := g.client.Do(req)
		if err != nil {
			if !last && unsent(err) && r.Context().Err() == nil {
				note(w, "Provider key %s: no connection, switched", k.name)
				g.pause(k.account(), time.Now().Add(time.Minute))
				continue
			}
			return failExchange(w, r.Context(), err)
		}
		g.trackFault(k, resp.StatusCode)
		if !last {
			limit := func() time.Time { return pauseUntil(resp.Header.Get("Retry-After"), time.Now()) }
			if g.setAside(w, k.account(), resp, limit) {
				continue
			}
			if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == 529 {
				resp.Body.Close()
				note(w, "Provider key %s: HTTP %d, skipped", k.name, resp.StatusCode)
				g.pause(k.account(), time.Now().Add(time.Minute))
				continue
			}
		} else if backups {
			// The last key passes its own error on, and rests like the others.
			switch resp.StatusCode {
			case 429:
				g.pause(k.account(), pauseUntil(resp.Header.Get("Retry-After"), time.Now()))
			case 401, 402, 403:
				g.pause(k.account(), time.Now().Add(refusedPause))
			}
		}
		defer resp.Body.Close()
		if i > 0 {
			note(w, "via provider key %s", k.name)
		}
		if next.translate {
			return g.answerAnthropicChat(w, r.Context(), resp, next.opts, model)
		}
		if next.messages {
			return g.answerMessages(w, r.Context(), resp, model)
		}
		return g.pass(r.Context(), w, resp)
	}
	// Unreachable: the last route always answers.
	fail(w, 502, "Provider unavailable")
	return 502
}

// trackFault remembers a refused credential for the panel and forgets it after
// the first accepted request. Healthy keys cost no extra write.
func (g *gateway) trackFault(k keyRoute, status int) {
	refused := status == 401 || status == 402 || status == 403
	if !refused && (!k.faulty || status >= 300) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	query := "UPDATE providers SET fault=NULL,faulted=NULL WHERE id=$1 AND secret=$2 AND $3::int>0"
	if refused {
		query = "UPDATE providers SET fault=$3,faulted=now() WHERE id=$1 AND secret=$2"
	}
	if _, err := g.db.Exec(ctx, query, k.id, k.sealed, status); err != nil {
		log.Print("could not update provider state ", k.id)
	}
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

// answerMessages returns a Chat Completions answer in the Messages API shape.
func (g *gateway) answerMessages(w http.ResponseWriter, ctx context.Context, resp *http.Response, model string) int {
	if resp.StatusCode >= 300 {
		return g.pass(ctx, w, resp)
	}
	if kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil && kind == "text/event-stream" {
		return g.streamMessages(ctx, w, model, func(s *anthropic.Stream) error { return s.Read(resp.Body) })
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, codex.MaxResponse+1))
	if len(data) > codex.MaxResponse {
		err = bufio.ErrTooLong
	}
	if err == nil {
		data, err = anthropic.FromChat(data, model)
	}
	if err != nil {
		return failExchange(w, ctx, err)
	}
	send(w, 200, json.RawMessage(data))
	return 200
}

// streamMessages sends the Messages API events convert produces.
func (g *gateway) streamMessages(ctx context.Context, w http.ResponseWriter, model string, convert func(*anthropic.Stream) error) int {
	return g.stream(ctx, w, func(message string) string {
		return `event: error` + "\n" + `data: {"type":"error","error":{"type":"api_error","message":"` + message + `"}}`
	}, func(emit func(string) error) error {
		return convert(anthropic.NewStream(model, func(event string, data []byte) error {
			return emit("event: " + event + "\ndata: " + string(data))
		}))
	})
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
