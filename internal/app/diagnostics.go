package app

import (
	"context"
	"log"
	"net/http"
	"time"
)

// connectionEvent is the only provider result exposed in /admin/state.
// Keep raw errors, headers and bodies out of this record.
type connectionEvent struct {
	Kind    string     `json:"kind"`
	HTTP    int        `json:"http,omitempty"`
	At      time.Time  `json:"at"`
	RetryAt *time.Time `json:"retryAt,omitempty"`
}

func httpEvent(code int, retry string) connectionEvent {
	e := connectionEvent{HTTP: code, At: time.Now().UTC()}
	switch {
	case code >= 200 && code < 300:
		e.Kind = "ok"
	case code == 401 || code == 403:
		e.Kind = "auth"
	case code == 402:
		e.Kind = "billing"
	case code == 429:
		e.Kind = "limit"
	case code >= 500:
		e.Kind = "service"
	default:
		return connectionEvent{} // e.g. invalid input does not diagnose the connection
	}
	if code == 429 || code == 503 {
		if d, ok := retryAfter(retry, e.At); ok {
			until := e.At.Add(d)
			e.RetryAt = &until
		}
	}
	return e
}

// Observe the completed response, not just its headers. A client disconnect
// says nothing about the provider. Streaming starts without a database write.
func (g *gateway) finished(u upstream, resp *http.Response, status *int) {
	if *status == 499 {
		return
	}
	e := httpEvent(resp.StatusCode, resp.Header.Get("Retry-After"))
	if resp.StatusCode < 300 && *status >= 500 {
		e = transportEvent(*status)
	}
	g.observe(u, e, time.Time{})
}

func transportEvent(status int) connectionEvent {
	if status == 499 {
		return connectionEvent{}
	}
	kind := "network"
	if status == http.StatusGatewayTimeout {
		kind = "timeout"
	}
	return connectionEvent{Kind: kind}
}

// A pause changes routing. A Retry-After on a single key is advisory only.
// Keep the existing fault fields for clients which predate diagnostics.
func (g *gateway) observe(u upstream, e connectionEvent, pause time.Time) {
	if e.Kind == "" || u.id == 0 || g.db == nil {
		return
	}
	if e.At.IsZero() {
		e.At = time.Now().UTC()
	}
	var until *time.Time
	if !pause.IsZero() {
		until = &pause
		if e.RetryAt == nil && e.Kind == "limit" {
			e.RetryAt = until
		}
	}
	var query string
	args := []any{e, until, u.id}
	switch u.table {
	case "providers":
		var fault *int
		if e.HTTP == 401 || e.HTTP == 402 || e.HTTP == 403 {
			fault = &e.HTTP
		}
		query = `UPDATE providers SET diagnostic=$1,blocked_until=greatest(blocked_until,$2),
 fault=$5::smallint,faulted=CASE WHEN $5::smallint IS NOT NULL THEN now() END
 WHERE id=$3 AND secret=$4`
		args = append(args, u.secret, fault)
	case "chatgpt_accounts", "gemini_accounts":
		query = "UPDATE " + u.table + " SET diagnostic=$1,blocked_until=greatest(blocked_until,$2) WHERE id=$3"
	default:
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := g.db.Exec(ctx, query, args...); err != nil {
		log.Printf("could not update connection status %s %d", u.table, u.id)
	}
}
