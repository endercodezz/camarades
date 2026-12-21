package app

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// retryAfter reads a Retry-After header: whole seconds or an HTTP date.
func retryAfter(header string, now time.Time) (time.Duration, bool) {
	header = strings.TrimSpace(header)
	if n, err := strconv.ParseInt(header, 10, 32); err == nil && n > 0 {
		return time.Duration(n) * time.Second, true
	}
	if until, err := http.ParseTime(header); err == nil && until.After(now) {
		return until.Sub(now), true
	}
	return 0, false
}

// pauseUntil bounds the pause of a provider key between a minute and a week.
func pauseUntil(header string, now time.Time) time.Time {
	wait, ok := retryAfter(header, now)
	if !ok {
		return now.Add(30 * time.Minute)
	}
	return now.Add(min(max(wait, time.Minute), 7*24*time.Hour))
}

// geminiPause is shorter: Vertex AI quotas refill every minute.
func geminiPause(header string, now time.Time) time.Time {
	wait, ok := retryAfter(header, now)
	if !ok {
		return now.Add(time.Minute)
	}
	return now.Add(min(wait, 32*24*time.Hour))
}

// refusedPause applies after HTTP 401, 402 or 403.
const refusedPause = 5 * time.Minute

// upstream is one provider key or account that can answer a request.
type upstream struct {
	table string
	id    int
	// label starts the notes in the request log.
	label string
	// secret is the sealed provider key that was used. An administrator may
	// replace it meanwhile, and the old one must not pause the new one.
	secret []byte
}

// pause sets an account aside. A shorter pause never replaces a longer one.
func (g *gateway) pause(u upstream, until time.Time) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	query, args := "UPDATE "+u.table+" SET blocked_until=greatest(blocked_until,$1) WHERE id=$2", []any{until, u.id}
	if u.secret != nil {
		query, args = query+" AND secret=$3", append(args, u.secret)
	}
	if _, err := g.db.Exec(ctx, query, args...); err != nil {
		log.Printf("could not pause %s %d", u.table, u.id)
	}
}

// setAside handles an answer that belongs to the account rather than to the
// request: an exhausted limit or a refused credential. It reports whether
// another account may take over, pauses this one and closes the answer.
func (g *gateway) setAside(w http.ResponseWriter, u upstream, resp *http.Response, limit func() time.Time) bool {
	switch resp.StatusCode {
	case http.StatusTooManyRequests:
		note(w, "%s: limit reached, switched", u.label)
		g.pause(u, limit())
	case 401, 402, 403:
		note(w, "%s: HTTP %d, skipped", u.label, resp.StatusCode)
		g.pause(u, time.Now().Add(refusedPause))
	default:
		return false
	}
	resp.Body.Close()
	return true
}

// allPaused tells the client when the first paused account returns.
func allPaused(w http.ResponseWriter, kind string, wait int64) int {
	w.Header().Set("Retry-After", strconv.FormatInt(max(wait, 1), 10))
	fail(w, 429, fmt.Sprintf("All %s are paused", kind))
	return 429
}
