package app

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client setup. The panel turns a personal key into a short-lived code, and the
// command the user runs carries only that code: no key in the shell history, in
// a URL or in a proxy log. A client is a builder of its configuration here plus
// connect/NAME.ps1 and connect/NAME.sh.

//go:embed connect
var connectFiles embed.FS

// client describes one supported tool. entries returns the blocks its script
// adds to the user's configuration, config the whole file for manual setup.
type client struct {
	entries func(origin string, models []keyModel) []any
	config  func(entries []any) any
}

const openCodeKey = "{file:~/.config/camarades/opencode.key}"

var clients = map[string]client{"opencode": {
	// OpenCode 1 reads the first block with a fixed list of models. OpenCode 2
	// prefers the second one and keeps its list fresh from /v1/models.
	entries: func(origin string, models []keyModel) []any {
		list := make(map[string]any, len(models))
		for _, m := range models {
			if chats(m.Protocol, m.Base, m.Upstream) {
				list[m.Name] = openCodeModel(m)
			}
		}
		settings := map[string]string{"baseURL": origin + "/v1", "apiKey": openCodeKey}
		return []any{
			map[string]any{"npm": "@ai-sdk/openai-compatible", "name": "Camarades", "options": settings, "models": list},
			map[string]any{"package": "@opencode/ai/providers/openai-compatible", "name": "Camarades", "settings": settings,
				"discovery": map[string]string{"format": "openrouter"}},
		}
	},
	config: func(entries []any) any {
		return map[string]any{"$schema": "https://opencode.ai/config.json",
			"provider": map[string]any{"camarades": entries[0]}, "providers": map[string]any{"camarades": entries[1]}}
	},
}}

// openCodeModel tells OpenCode 1 what is known about a model. Without a context
// size it cannot compact a long conversation before the provider refuses it.
func openCodeModel(m keyModel) map[string]any {
	model := map[string]any{"name": m.Name}
	spec, known := describe(m.Protocol, m.Base, m.Upstream)
	if known {
		limit := map[string]int{"context": spec.context, "output": spec.output}
		if spec.input > 0 {
			limit["input"] = spec.input
		}
		model["limit"], model["reasoning"], model["tool_call"] = limit, spec.reasoning, spec.tools
		// OpenCode offers low, medium and high unless told otherwise.
		if len(spec.efforts) > 0 {
			variants := map[string]any{}
			for _, level := range []string{"low", "medium", "high"} {
				variants[level] = map[string]bool{"disabled": true}
			}
			for _, level := range spec.efforts {
				variants[level] = map[string]string{"reasoningEffort": level}
			}
			model["variants"] = variants
		}
		if spec.replay {
			model["interleaved"] = map[string]string{"field": "reasoning_content"}
		}
	}
	if seesImages(m.Protocol, spec, known) {
		model["attachment"] = true
		model["modalities"] = map[string][]string{"input": {"text", "image"}, "output": {"text"}}
	}
	return model
}

const (
	linkLife = 15 * time.Minute
	maxLinks = 1024
)

type setupLink struct {
	client, origin, key string
	expires             time.Time
}

// setupLinks keeps pending codes in memory only: a restart or 15 minutes end
// them, and neither the database nor a backup ever holds a personal key.
type setupLinks struct {
	sync.Mutex
	pending map[string]setupLink
}

func (l *setupLinks) add(link setupLink, now time.Time) (string, bool) {
	l.Lock()
	defer l.Unlock()
	for code, old := range l.pending {
		if !old.expires.After(now) {
			delete(l.pending, code)
		}
	}
	if len(l.pending) >= maxLinks {
		return "", false
	}
	if l.pending == nil {
		l.pending = make(map[string]setupLink)
	}
	code := rand.Text()
	l.pending[code] = link
	return code, true
}

// take returns a link once.
func (l *setupLinks) take(code string, now time.Time) (setupLink, bool) {
	l.Lock()
	defer l.Unlock()
	link, ok := l.pending[code]
	delete(l.pending, code)
	return link, ok && link.expires.After(now)
}

// validOrigin accepts the address the panel was opened at, without a path.
func validOrigin(origin string) bool {
	u, err := url.Parse(origin)
	return err == nil && len(origin) <= 300 && (u.Scheme == "https" || u.Scheme == "http") &&
		u.Hostname() != "" && origin == u.Scheme+"://"+u.Host && !strings.ContainsAny(origin, "'\"`$\\ ")
}

// keyModel is a model a personal key can use now. Upstream is its real ID.
type keyModel struct{ Name, Protocol, Base, Upstream string }

func (g *gateway) keyModels(ctx context.Context, key int) (models []keyModel, err error) {
	var data []byte
	err = g.db.QueryRow(ctx, `SELECT coalesce(json_agg(json_build_object('name',m.name,'protocol',p.protocol,'base',p.base,'upstream',coalesce(nullif(m.upstream,''),m.name)) ORDER BY m.name),'[]')
 FROM api_keys k JOIN models m ON m.team_id=k.team_id JOIN providers p ON p.id=m.provider
 WHERE k.id=$1 AND m.enabled AND key_allows(k,m.id) AND EXISTS(SELECT 1 FROM live_routes l WHERE l.model=m.id)`, key).Scan(&data)
	if err == nil {
		err = json.Unmarshal(data, &models)
	}
	return models, err
}

// createLink exchanges a personal key for a setup code and a ready configuration.
func (g *gateway) createLink(w http.ResponseWriter, r *http.Request) {
	id := g.member(w, r)
	if id == 0 {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1024)
	var v struct{ Client, Origin string }
	if !decodeJSON(w, r, &v) {
		return
	}
	c, known := clients[v.Client]
	if !known || !validOrigin(v.Origin) {
		fail(w, 400, "Unknown client or address")
		return
	}
	if !g.linkRate.allow(id, 10, time.Now()) {
		fail(w, 429, "Try again later")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	models, err := g.keyModels(ctx, id)
	if err != nil {
		dbError(w, err)
		return
	}
	if len(models) == 0 {
		fail(w, 409, "This key has no available models yet")
		return
	}
	key, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if key == "" {
		key = r.Header.Get("X-Api-Key")
	}
	expires := time.Now().Add(linkLife)
	code, ok := g.links.add(setupLink{client: v.Client, origin: v.Origin, key: key, expires: expires}, time.Now())
	if !ok {
		fail(w, 503, "Server busy")
		return
	}
	send(w, 201, map[string]any{"code": code, "expires": expires.UTC(), "models": len(models), "config": c.config(c.entries(v.Origin, models))})
}

// redeemLink answers the setup script: the key on the first line and a block of
// the configuration on each next one, so a POSIX shell needs no JSON parser.
func (g *gateway) redeemLink(w http.ResponseWriter, r *http.Request) {
	if !g.redeemRate.allow(clientIP(r, g.proxy), 30, time.Now()) {
		fail(w, 429, "Try again later")
		return
	}
	code, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 128))
	if err != nil {
		fail(w, 400, "Invalid request")
		return
	}
	link, ok := g.links.take(strings.TrimSpace(string(code)), time.Now())
	if !ok {
		fail(w, 404, "Setup code expired or already used")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	// The key may have been disabled since the code was made.
	check := r.Clone(ctx)
	check.Header = http.Header{"Authorization": {"Bearer " + link.key}}
	id := g.member(w, check)
	if id == 0 {
		return
	}
	models, err := g.keyModels(ctx, id)
	if err != nil {
		dbError(w, err)
		return
	}
	answer := link.key + "\n"
	for _, entry := range clients[link.client].entries(link.origin, models) {
		line, err := json.Marshal(entry)
		if err != nil {
			fail(w, 500, "Invalid request")
			return
		}
		answer += string(line) + "\n"
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, answer)
}

// connectScript serves the setup scripts. They contain nothing secret.
func connectScript(w http.ResponseWriter, r *http.Request) {
	data, err := connectFiles.ReadFile("connect/" + r.PathValue("script"))
	if err != nil {
		fail(w, 404, "Unknown resource")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(data)
}
