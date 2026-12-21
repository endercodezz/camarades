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
	"mime"
	"net"
	"net/http"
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

const maxBody = 8 << 20
const bodyBudget = 64 << 20

// Reserve the full limit for chunked uploads. Keep the reservation until
// forwarding finishes because the HTTP transport may still hold the body.
func (g *gateway) reserveBody(size int64) (func(), bool) {
	if size < 0 {
		size = maxBody
	}
	if g.bodyBytes.Add(size) > bodyBudget {
		g.bodyBytes.Add(-size)
		return nil, false
	}
	return func() { g.bodyBytes.Add(-size) }, true
}

func (g *gateway) forward(w http.ResponseWriter, r *http.Request) {
	id := g.member(w, r)
	if id == 0 {
		return
	}
	// Requests refused before quotas are charged still reach the log.
	lw := &logWriter{ResponseWriter: w}
	w = lw
	start, model, path := time.Now(), "", strings.TrimPrefix(r.URL.Path, "/v1")
	defer func() {
		if !lw.logged && lw.status >= 400 {
			g.logRejected(id, model, path, lw, start)
		}
	}()
	if !g.active.take(id) {
		fail(w, 429, "Too many concurrent requests for this key")
		return
	}
	defer g.active.release(id)
	if r.ContentLength > maxBody {
		fail(w, 413, "Cannot read request (8 MiB maximum)")
		return
	}
	release, ok := g.reserveBody(r.ContentLength)
	if !ok {
		fail(w, 503, "Server busy")
		return
	}
	defer release()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		fail(w, 413, "Cannot read request (8 MiB maximum)")
		return
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(body, &payload) != nil || json.Unmarshal(payload["model"], &model) != nil || !modelID.MatchString(model) {
		model = ""
		fail(w, 400, "Invalid model or JSON")
		return
	}
	for k := range payload {
		if k != "model" && strings.EqualFold(k, "model") {
			fail(w, 400, "Ambiguous model")
			return
		}
	}
	protocol := "openai"
	if strings.HasPrefix(path, "/messages") {
		protocol = "anthropic"
	}
	var base, upstream string
	var sealed []byte
	var team, provider int
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	_, openCode := openCodePaths[path]
	err = g.db.QueryRow(ctx, `SELECT p.id,p.protocol,base,secret,coalesce(m.upstream,''),m.team_id
 FROM live_providers p JOIN models m ON p.id=m.provider
 WHERE m.name=$1 AND (p.protocol=$2 OR (p.protocol='codex' AND $4) OR (p.protocol IN ('anthropic','gemini') AND $5) OR (p.protocol='opencode' AND $6))
 AND m.enabled AND m.team_id=(SELECT team_id FROM api_keys WHERE id=$3)`, model, protocol, id, path == "/responses" || path == "/chat/completions", path == "/chat/completions", openCode).Scan(&provider, &protocol, &base, &sealed, &upstream, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "Model unavailable for this endpoint")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	if reason := restrict(path, payload); reason != "" {
		fail(w, 400, reason)
		return
	}
	if protocol == "codex" || protocol == "anthropic" && path == "/chat/completions" {
		// Account for copies made by the decoder and encoder before charging quota.
		if !bytes.Equal(payload["stream"], []byte("true")) {
			free, ok := g.reserveBody(4 * codex.MaxResponse)
			if !ok {
				fail(w, 503, "Provider response memory budget exhausted")
				return
			}
			defer free()
		}
	}
	if upstream != "" {
		payload["model"], _ = json.Marshal(upstream)
	}
	if protocol == "openai" && path == "/chat/completions" {
		if err := prepareCompatible(base, payload); err != nil {
			fail(w, 400, "Invalid request")
			return
		}
	}
	if protocol == "gemini" {
		if !g.google.configured() {
			fail(w, 503, "Google OAuth is not configured")
			return
		}
		body, err := geminiChat(payload)
		if err != nil {
			fail(w, 400, "Invalid Gemini model")
			return
		}
		g.account(ctx, cancel, w, id, model, path, func() int { return g.relayGemini(w, r.Context(), team, body) })
		return
	}
	if protocol == "codex" {
		reply := codexReply{chat: path == "/chat/completions", model: model, team: team}
		var body []byte
		if reply.chat {
			body, reply.ChatOptions, err = codex.ChatRequest(payload)
		} else {
			body, reply.Stream, err = codex.Prepare(payload)
		}
		if err != nil {
			fail(w, 400, "Invalid request")
			return
		}
		g.account(ctx, cancel, w, id, model, path, func() int { return g.relayCodex(w, r, base, body, reply) })
		return
	}
	if protocol == "opencode" {
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		if body, err = json.Marshal(payload); err != nil {
			fail(w, 400, "Invalid request")
			return
		}
		route := openCodeRoute{provider: provider, base: base, path: path, team: team, key: id}
		g.account(ctx, cancel, w, id, model, path, func() int { return g.relayOpenCode(w, r, route, body) })
		return
	}
	// Anthropic models also answer Chat Completions clients through translation.
	translate := protocol == "anthropic" && path == "/chat/completions"
	target := path
	var opts anthropic.Options
	if translate {
		body, opts, err = anthropic.ChatRequest(payload)
		target = "/messages"
	} else {
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		body, err = json.Marshal(payload)
	}
	if err != nil {
		fail(w, 400, "Invalid request")
		return
	}
	token, err := g.vault.Open(nil, nil, sealed, providerContext(protocol, base))
	if err != nil {
		fail(w, 503, "Provider credentials unavailable")
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), "POST", base+target, bytes.NewReader(body))
	if err != nil {
		fail(w, 500, "Invalid provider URL")
		return
	}
	req.Header.Set("Content-Type", "application/json")
	if protocol == "anthropic" {
		req.Header.Set("X-Api-Key", string(token))
		req.Header.Set("Anthropic-Version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+string(token))
	}
	if translate {
		g.account(ctx, cancel, w, id, model, path, func() int { return g.relayAnthropicChat(w, req, opts, model) })
		return
	}
	g.account(ctx, cancel, w, id, model, path, func() int { return g.relay(w, req) })
}

// relayAnthropicChat returns a Messages API answer in the Chat Completions shape.
func (g *gateway) relayAnthropicChat(w http.ResponseWriter, req *http.Request, opts anthropic.Options, model string) int {
	resp, err := g.client.Do(req)
	if err != nil {
		return failExchange(w, req.Context(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return g.pass(req.Context(), w, resp)
	}
	if opts.Stream {
		return g.streamChat(req.Context(), w, func(emit func([]byte) error) error {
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
		return failExchange(w, req.Context(), err)
	}
	send(w, 200, json.RawMessage(data))
	return 200
}

// failExchange reports a failed provider call; a departed client gets nothing.
func failExchange(w http.ResponseWriter, ctx context.Context, err error) int {
	status := exchangeStatus(ctx, err)
	switch status {
	case http.StatusGatewayTimeout:
		fail(w, status, "Provider timed out")
	case http.StatusBadGateway:
		if errors.Is(err, errPrivateProvider) {
			note(w, "Provider address in an internal network")
			fail(w, status, "Provider unavailable")
		} else if errors.Is(err, bufio.ErrTooLong) {
			fail(w, status, "Provider response or event too large")
		} else {
			fail(w, status, "Provider unavailable")
		}
	}
	return status
}

func quotaRetryAfter(now time.Time) string {
	// Unix seconds round down, so the remaining interval rounds up.
	return strconv.FormatInt(86400-now.Unix()%86400, 10)
}

// account charges the quotas once, runs the exchange and records its outcome.
func (g *gateway) account(ctx context.Context, cancel context.CancelFunc, w http.ResponseWriter, id int, model, path string, run func() int) {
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
	lw, _ := w.(*logWriter)
	if lw != nil {
		lw.logged = true
	}
	start := time.Now()
	status := run()
	detail := ""
	if lw != nil {
		detail = lw.detail()
	}
	cleanup, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	if _, err = g.db.Exec(cleanup, "UPDATE requests SET status=$1,ms=$2,detail=NULLIF($3,'') WHERE id=$4", status, time.Since(start).Milliseconds(), detail, event); err != nil {
		log.Print("could not finalize request ", event)
	}
}

func exchangeStatus(ctx context.Context, err error) int {
	if errors.Is(ctx.Err(), context.Canceled) {
		return 499
	}
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

func (g *gateway) relay(w http.ResponseWriter, req *http.Request) int {
	resp, err := g.client.Do(req)
	if err != nil {
		return failExchange(w, req.Context(), err)
	}
	defer resp.Body.Close()
	return g.pass(req.Context(), w, resp)
}

func (g *gateway) pass(ctx context.Context, w http.ResponseWriter, resp *http.Response) int {
	if resp.StatusCode >= 300 {
		code := resp.StatusCode
		if code < 400 {
			code = 502
		}
		if retry := resp.Header.Get("Retry-After"); retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		note(w, "Provider HTTP %d %s", resp.StatusCode, providerError(resp.Body))
		fail(w, code, "Provider rejected request")
		return code
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	stream := err == nil && mediaType == "text/event-stream"
	w.Header().Set("Content-Type", "application/json")
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(resp.StatusCode)
	buf := make([]byte, 32768)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return 499
			}
			if stream && http.NewResponseController(w).Flush() != nil {
				return 499
			}
		}
		if err == io.EOF {
			return resp.StatusCode
		}
		if err != nil {
			return exchangeStatus(ctx, err)
		}
	}
}
