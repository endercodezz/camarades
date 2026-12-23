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
	err = json.Unmarshal(body, &payload)
	body = nil // the payload holds its own copy
	if err != nil || json.Unmarshal(payload["model"], &model) != nil || !modelID.MatchString(model) {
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
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	team, routes, err := g.modelRoutes(ctx, id, model)
	if err != nil {
		dbError(w, err)
		return
	}
	if len(routes) == 0 {
		fail(w, 404, "Model unavailable for this endpoint")
		return
	}
	main := routes[0]
	if keyProtocol(main.protocol) {
		// Provider keys answer in order, backups included.
		g.forwardKeys(ctx, cancel, w, r, id, routes, model, path, payload)
		return
	}
	// ChatGPT, Gemini and OpenCode rotate their own accounts behind the main provider.
	protocol, provider, base := main.protocol, main.id, main.base
	_, openCode := openCodePaths[path]
	if !main.live || !(protocol == "codex" && (path == "/responses" || path == "/chat/completions" || path == "/messages") ||
		protocol == "gemini" && (path == "/chat/completions" || path == "/messages") || protocol == "opencode" && openCode) {
		fail(w, 404, "Model unavailable for this endpoint")
		return
	}
	if reason := restrict(path, payload); reason != "" {
		fail(w, 400, reason)
		return
	}
	messages := path == "/messages"
	if (protocol == "codex" || protocol == "gemini" && messages) && !bytes.Equal(payload["stream"], []byte("true")) {
		// Account for copies made by the decoder and encoder before charging quota.
		free, ok := g.reserveBody(4 * codex.MaxResponse)
		if !ok {
			fail(w, 503, "Provider response memory budget exhausted")
			return
		}
		defer free()
	}
	if main.upstream != "" {
		payload["model"], _ = json.Marshal(main.upstream)
	}
	if messages {
		switch protocol {
		case "opencode":
			payload, err = prepareMessages(base, payload)
		case "codex":
			payload, err = anthropic.ToChat(payload, anthropic.Style{Effort: true})
		case "gemini":
			fitOutput(protocol, base, payload)
			payload, err = anthropic.ToChat(payload, anthropic.Style{Signatures: true})
		}
		if err != nil {
			fail(w, 400, "Invalid request")
			return
		}
	}
	fitEffort(protocol, base, payload)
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
		g.account(ctx, cancel, w, id, model, path, func() int {
			return g.relayGemini(w, r.Context(), team, body, func(resp *http.Response) int {
				if messages {
					return g.answerMessages(w, r.Context(), resp, model)
				}
				return g.pass(r.Context(), w, resp)
			})
		})
		return
	}
	if protocol == "codex" {
		reply := codexReply{chat: path != "/responses", messages: messages, model: model, team: team}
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

// contextWindow tells clients that the conversation no longer fits the model.
// Coding agents recognize this wording and compact their history.
const contextWindow = "prompt is too long: context_length_exceeded"

// contextExceeded recognizes the ways providers report a full context window.
// Only the fact is used: the text itself may quote the request.
func contextExceeded(body []byte) bool {
	s := strings.ToLower(string(body))
	for _, sign := range []string{"context_length_exceeded", "prompt is too long", "maximum context length", "exceeds the maximum number of tokens", "exceeds the context window"} {
		if strings.Contains(s, sign) {
			return true
		}
	}
	return false
}

func failContext(w http.ResponseWriter) int {
	note(w, "%s", contextWindow)
	send(w, 400, map[string]any{"error": map[string]string{"message": contextWindow, "type": "invalid_request_error", "code": "context_length_exceeded"}})
	return 400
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
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		note(w, "Provider HTTP %d %s", resp.StatusCode, providerError(reason))
		if contextExceeded(reason) {
			return failContext(w)
		}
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
