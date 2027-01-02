package app

import (
	"bufio"
	"bytes"
	"camarades/internal/anthropic"
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// The backend itself failed. Trying another account could repeat the request.
var unreachable = errors.New("ChatGPT unreachable")

type codexAccount struct {
	id     int
	name   string
	sealed []byte
}

func (a *codexAccount) account() upstream {
	return upstream{table: "chatgpt_accounts", id: a.id, label: "ChatGPT " + a.name}
}

// Publish the shared Codex provider once an account exists. Models stay explicit.
const codexProvider = `INSERT INTO providers(name,base,protocol,secret)
 VALUES('ChatGPT Codex','https://chatgpt.com/backend-api/codex','codex','') ON CONFLICT DO NOTHING`

// refreshAccount rotates tokens through the official CLI. A refresh token works
// once, so runs are serialized and the result is saved even if the client left.
func (g *gateway) refreshAccount(ctx context.Context, a *codexAccount) error {
	select {
	case g.refreshSlot <- struct{}{}:
		defer func() { <-g.refreshSlot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	var current []byte
	if err := g.db.QueryRow(ctx, "SELECT sealed FROM chatgpt_accounts WHERE id=$1", a.id).Scan(&current); err != nil {
		return err
	}
	if !bytes.Equal(current, a.sealed) {
		a.sealed = current
		return nil
	}
	raw, err := g.vault.Open(nil, nil, current, []byte("codex:"+a.name))
	if err != nil {
		return err
	}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	result, err := g.renewCodex(work, raw)
	if err != nil {
		return err
	}
	sealed := g.vault.Seal(nil, nil, result.Cache, []byte("codex:"+a.name))
	save, stop := context.WithTimeout(context.Background(), 4*time.Second)
	defer stop()
	if _, err = g.db.Exec(save, "UPDATE chatgpt_accounts SET sealed=$1,limits=coalesce($2,limits),checked=now() WHERE id=$3", sealed, result.Limits, a.id); err != nil {
		return err
	}
	a.sealed = sealed
	return nil
}

// askCodex calls the ChatGPT backend for one account. No body means GET.
func (g *gateway) askCodex(ctx context.Context, a *codexAccount, url string, body []byte) (*http.Response, error) {
	var token, workspace string
	for attempt := 0; ; attempt++ {
		raw, err := g.vault.Open(nil, nil, a.sealed, []byte("codex:"+a.name))
		if err != nil {
			return nil, err
		}
		var expires time.Time
		if token, workspace, expires, err = codex.Session(raw); err != nil {
			return nil, err
		}
		if attempt == 0 && !expires.IsZero() && time.Until(expires) < 2*time.Minute {
			if err = g.refreshAccount(ctx, a); err != nil {
				return nil, err
			}
			continue
		}
		method := "POST"
		if body == nil {
			method = "GET"
		}
		req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("ChatGPT-Account-Id", workspace)
		req.Header.Set("OpenAI-Beta", "responses=experimental")
		req.Header.Set("Originator", "camarades")
		req.Header.Set("User-Agent", "camarades")
		resp, err := g.client.Do(req)
		if err != nil {
			return nil, errors.Join(unreachable, err)
		}
		if resp.StatusCode != 401 || attempt > 0 {
			return resp, nil
		}
		resp.Body.Close()
		if err = g.refreshAccount(ctx, a); err != nil {
			return nil, err
		}
	}
}

// codexReply says which API shape the client expects back.
type codexReply struct {
	codex.ChatOptions
	chat bool
	// messages turns the chat answer into the Messages API shape.
	messages bool
	model    string
	// team limits routing to shared accounts and those of the team's members.
	team int
}

// relayCodex walks the accounts in order. It moves on only before any byte has
// reached the client and only when an account is out of quota or signed out.
func (g *gateway) relayCodex(w http.ResponseWriter, r *http.Request, base string, body []byte, reply codexReply) (status int) {
	var lastID int
	for {
		a := new(codexAccount)
		err := g.db.QueryRow(r.Context(), `SELECT id,name,sealed FROM live_chatgpt
 WHERE id>$1 AND (team_id IS NULL OR team_id=$2) AND (blocked_until IS NULL OR blocked_until<=now())
 ORDER BY id LIMIT 1`, lastID, reply.team).Scan(&a.id, &a.name, &a.sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			fail(w, 503, "Database unavailable")
			return 503
		}
		lastID = a.id
		resp, err := g.askCodex(r.Context(), a, base+"/responses", body)
		if r.Context().Err() != nil {
			if resp != nil {
				resp.Body.Close()
			}
			return 499
		}
		if errors.Is(err, unreachable) {
			g.observe(a.account(), transportEvent(exchangeStatus(r.Context(), err)), time.Time{})
			fail(w, 502, "Provider unavailable")
			return 502
		}
		if err != nil {
			log.Print("ChatGPT account unavailable ", a.id)
			note(w, "ChatGPT %s: sign-in failed, skipped", a.name)
			g.observe(a.account(), connectionEvent{Kind: "auth"}, time.Now().Add(time.Minute))
			continue
		}
		limit := func() time.Time {
			detail, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			now := time.Now()
			wait, _ := retryAfter(resp.Header.Get("Retry-After"), now)
			return codex.Blocked(detail, wait, now)
		}
		if g.setAside(w, a.account(), resp, limit) {
			continue
		}
		if resp.StatusCode < 300 {
			// A stream can still report an exhausted account before its first
			// output. Hold that prefix back so the request can move on unnoticed.
			stream, failure, err := codex.Peek(resp.Body)
			if err != nil {
				resp.Body.Close()
				g.observe(a.account(), transportEvent(exchangeStatus(r.Context(), err)), time.Time{})
				return failExchange(w, r.Context(), err)
			}
			if failure != nil && codex.LimitReached(failure) {
				resp.Body.Close()
				note(w, "ChatGPT %s: limit reached, switched", a.name)
				g.observe(a.account(), connectionEvent{Kind: "limit"}, codex.Blocked(failure, 0, time.Now()))
				continue
			}
			if failure != nil && contextExceeded(failure) {
				resp.Body.Close()
				note(w, "via ChatGPT %s", a.name)
				return failContext(w)
			}
			resp.Body = struct {
				io.Reader
				io.Closer
			}{stream, resp.Body}
		}
		defer g.finished(a.account(), resp, &status)
		defer resp.Body.Close()
		meter(w, resp, false)
		note(w, "via ChatGPT %s", a.name)
		if resp.StatusCode >= 300 {
			return g.pass(r.Context(), w, resp)
		}
		if reply.messages && reply.Stream {
			return g.streamMessages(r.Context(), w, reply.model, func(s *anthropic.Stream) error {
				return codex.ChatStream(resp.Body, reply.model, true, s.Chunk)
			})
		}
		if reply.chat && reply.Stream {
			return g.streamChat(r.Context(), w, func(emit func([]byte) error) error {
				return codex.ChatStream(resp.Body, reply.model, reply.Usage, emit)
			})
		}
		if reply.Stream {
			resp.Header.Set("Content-Type", "text/event-stream")
			return g.pass(r.Context(), w, resp)
		}
		data, err := codex.Collect(resp.Body)
		if err == nil && reply.chat {
			data, err = codex.ChatResult(data, reply.model)
		}
		if err == nil && reply.messages {
			data, err = anthropic.FromChat(data, reply.model)
		}
		if err != nil {
			return failExchange(w, r.Context(), err)
		}
		send(w, 200, json.RawMessage(data))
		return 200
	}
	var total int
	var wait *int64
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	if g.db.QueryRow(ctx, "SELECT count(*),ceil(extract(epoch FROM min(blocked_until)-now()))::bigint FROM live_chatgpt WHERE team_id IS NULL OR team_id=$1", reply.team).Scan(&total, &wait) != nil || total == 0 {
		fail(w, 503, "No ChatGPT account available")
		return 503
	}
	if wait == nil {
		wait = new(int64)
	}
	return allPaused(w, "ChatGPT accounts", *wait)
}

// The client went away; nothing more can be sent.
var gone = errors.New("client disconnected")

// streamChat sends the chunks a converter produces, flushing each one.
func (g *gateway) streamChat(ctx context.Context, w http.ResponseWriter, convert func(emit func([]byte) error) error) int {
	return g.stream(ctx, w, func(message string) string {
		return `data: {"error":{"message":"` + message + `","type":"Bad Gateway"}}`
	}, func(emit func(string) error) error {
		return convert(func(data []byte) error { return emit("data: " + string(data)) })
	})
}

// stream sends the events a converter produces, flushing each one. failure
// builds the event that reports an error after the headers are sent.
func (g *gateway) stream(ctx context.Context, w http.ResponseWriter, failure func(message string) string, convert func(emit func(event string) error) error) int {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	started := false
	flush := http.NewResponseController(w)
	write := func(event string) error {
		started = true
		if _, err := fmt.Fprintf(w, "%s\n\n", event); err != nil || flush.Flush() != nil {
			return gone
		}
		return nil
	}
	err := convert(write)
	if err == nil {
		return 200
	}
	if errors.Is(err, gone) || ctx.Err() != nil {
		return 499
	}
	if !started && errors.Is(err, bufio.ErrTooLong) {
		return failExchange(w, ctx, err)
	}
	if errors.Is(err, bufio.ErrTooLong) {
		note(w, "Provider event too large")
		_ = write(failure("Provider event too large"))
		return 502
	}
	// Headers are already sent, so report the failure inside the stream.
	_ = write(failure("Provider rejected request"))
	return 502
}
