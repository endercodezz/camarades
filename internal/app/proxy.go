package app

import (
	"bytes"
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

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
	plan, supported := planRoutes(routes, path, id)
	if !supported {
		fail(w, 404, "Model unavailable for this endpoint")
		return
	}
	if reason := restrict(path, payload); reason != "" {
		fail(w, 400, reason)
		return
	}
	if len(plan.routes) == 0 {
		allPaused(w, "provider keys", plan.wait)
		return
	}
	if plan.needsBuffer && !bytes.Equal(payload["stream"], []byte("true")) {
		// Budget for decoder and encoder copies before charging quota.
		free, ok := g.reserveBody(4 * codex.MaxResponse)
		if !ok {
			fail(w, 503, "Provider response memory budget exhausted")
			return
		}
		defer free()
	}

	// Prepare locally first. Only the returned exchange may contact a provider,
	// after all three quotas and the request log entry have committed.
	var run func() int
	main := plan.routes[0]
	lw.tokenLimit = main.tokenLimit
	if keyProtocol(main.protocol) {
		run = g.prepareKeys(w, r, plan, model, path, payload)
	} else {
		run = g.prepareAccount(w, r, main, team, id, model, path, payload)
	}
	if run != nil {
		g.chargeAndRun(ctx, cancel, lw, id, model, path, run)
	}
}
