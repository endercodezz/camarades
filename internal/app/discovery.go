package app

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (g *gateway) checkOffer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	from, ok := g.offerer(w, r)
	if !ok {
		return
	}
	// Each check is an outgoing request to an address the member chose.
	if !g.checkRate.allow(from.id, 10, time.Now()) {
		fail(w, 429, "Too many checks. Try again in a minute.")
		return
	}
	g.checkProvider(w, r)
}

func (g *gateway) checkProvider(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var v struct {
		Base, Secret string
		Consent      bool
	}
	if !decodeJSON(w, r, &v) {
		return
	}
	if !v.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	v.Base = strings.TrimRight(strings.TrimSpace(v.Base), "/")
	if !validProvider(v.Base, "openai", v.Secret) {
		fail(w, 400, "Check HTTPS base URL, protocol and provider key")
		return
	}
	g.discover(w, r, v.Base, v.Secret)
}

type listedModel struct {
	ID string `json:"id"`
	// Chat is false for embeddings, images, speech and the like.
	Chat bool `json:"chat"`
}

// providerModels lists the models a saved provider offers. Saved keys may only
// be used with their original endpoint.
func (g *gateway) providerModels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		fail(w, 400, "Check provider and model ID")
		return
	}
	var base, protocol string
	var sealed []byte
	err = g.db.QueryRow(r.Context(), "SELECT base,protocol,secret FROM live_providers WHERE id=$1 AND owner IS NULL", id).Scan(&base, &protocol, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "Resource not found")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	var ids []string
	ok := true
	switch protocol {
	case "codex":
		ids, ok = g.codexModels(w, r, base)
	case "antigravity":
		ids, ok = g.antigravityModels(w, r)
	case "gemini":
		// Vertex AI has no list for its OpenAI-compatible endpoint.
		for name := range catalog["google"] {
			if geminiModel.MatchString(name) {
				ids = append(ids, name)
			}
		}
		slices.Sort(ids)
	default:
		key, err := g.vault.Open(nil, nil, sealed, providerContext(protocol, base))
		if err != nil {
			fail(w, 503, "Provider unavailable")
			return
		}
		ids, ok = g.listModels(w, r, protocol, base, string(key), upstream{table: "providers", id: id, secret: sealed})
	}
	if !ok {
		return
	}
	list := make([]listedModel, 0, len(ids))
	for _, name := range ids {
		list = append(list, listedModel{name, chats(protocol, base, name)})
	}
	send(w, 200, list)
}

// codexModels asks the ChatGPT backend with the first working account.
func (g *gateway) codexModels(w http.ResponseWriter, r *http.Request, base string) ([]string, bool) {
	a := new(codexAccount)
	err := g.db.QueryRow(r.Context(), "SELECT id,name,sealed FROM live_chatgpt ORDER BY team_id IS NOT NULL,blocked_until NULLS FIRST,id LIMIT 1").Scan(&a.id, &a.name, &a.sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 503, "No ChatGPT account available")
		return nil, false
	}
	if err != nil {
		dbError(w, err)
		return nil, false
	}
	// The backend hides models newer than the client version it is told.
	resp, err := g.askCodex(r.Context(), a, base+"/models?client_version=99.0.0", nil)
	if err != nil {
		fail(w, 502, "Provider unavailable")
		return nil, false
	}
	defer resp.Body.Close()
	body, ok := readList(w, r.Context(), resp)
	if !ok {
		return nil, false
	}
	var list struct {
		Models []struct{ Slug, Visibility string }
	}
	if json.Unmarshal(body, &list) != nil || list.Models == nil {
		fail(w, 502, "Invalid model list")
		return nil, false
	}
	var ids []string
	for _, m := range list.Models {
		if modelID.MatchString(m.Slug) && m.Visibility != "hide" {
			ids = append(ids, m.Slug)
		}
	}
	return ids, true
}

func (g *gateway) discover(w http.ResponseWriter, r *http.Request, base, key string) {
	if ids, ok := g.listModels(w, r, "openai", base, key, upstream{}); ok {
		send(w, 200, ids)
	}
}

// listModels reads the model list of a provider key, or answers with the error.
func (g *gateway) listModels(w http.ResponseWriter, r *http.Request, protocol, base, key string, u upstream) ([]string, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	target := base + "/models"
	switch protocol {
	case "anthropic":
		target += "?limit=1000"
	case "opencode":
		target = base + "/openai/v1/models"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		fail(w, 400, "Check HTTPS base URL, protocol and provider key")
		return nil, false
	}
	if protocol == "anthropic" {
		req.Header.Set("X-Api-Key", key)
		req.Header.Set("Anthropic-Version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := g.client.Do(req)
	if err != nil {
		g.observe(u, transportEvent(exchangeStatus(ctx, err)), time.Time{})
		failExchange(w, ctx, err)
		return nil, false
	}
	defer resp.Body.Close()
	body, ok := readList(w, ctx, resp)
	if resp.StatusCode >= 300 {
		g.observe(u, httpEvent(resp.StatusCode, resp.Header.Get("Retry-After")), time.Time{})
	}
	if !ok {
		return nil, false
	}
	var list struct{ Data []struct{ ID string } }
	if json.Unmarshal(body, &list) != nil || list.Data == nil {
		fail(w, 502, "Invalid model list")
		return nil, false
	}
	g.observe(u, httpEvent(200, ""), time.Time{})
	ids := []string{}
	for _, m := range list.Data {
		// Google lists its models as models/NAME and accepts the bare name.
		id := strings.TrimPrefix(m.ID, "models/")
		if modelID.MatchString(id) && m.ID != key {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids), true
}

func readList(w http.ResponseWriter, ctx context.Context, resp *http.Response) ([]byte, bool) {
	switch resp.StatusCode {
	case 401, 403:
		fail(w, 502, "Provider rejected the API key (401/403)")
		return nil, false
	case 404:
		fail(w, 502, "Models endpoint not found (404). Check the base URL.")
		return nil, false
	case 200:
	default:
		fail(w, 502, "Provider unavailable")
		return nil, false
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		failExchange(w, ctx, err)
		return nil, false
	}
	if len(body) > limit {
		fail(w, 502, "Invalid model list")
		return nil, false
	}
	return body, true
}

const maxPublished = 400

// publishModels opens several models of a provider to a team under their own
// names. Names the team already uses are left alone and reported.
func (g *gateway) publishModels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	var v struct {
		Team   int
		Models []string
		dailyLimit
	}
	if !decodeJSON(w, r, &v) || !v.dailyLimit.valid(w) {
		return
	}
	if err != nil || id < 1 || v.Team < 1 || len(v.Models) < 1 || len(v.Models) > maxPublished ||
		slices.ContainsFunc(v.Models, func(m string) bool { return !modelID.MatchString(m) }) {
		fail(w, 400, "Check provider and model ID")
		return
	}
	// A member's key was offered to one team only.
	var allowed bool
	err = g.db.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM providers p WHERE p.id=$1 AND p.status='approved'
 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$2)))`, id, v.Team).Scan(&allowed)
	if err != nil {
		dbError(w, err)
		return
	}
	if !allowed {
		fail(w, 409, "Check linked models and provider")
		return
	}
	tag, err := g.db.Exec(r.Context(), `INSERT INTO models(name,provider,team_id,daily,upstream)
 SELECT DISTINCT n,$1::int,$2::int,$3::int,'' FROM unnest($4::text[]) n ON CONFLICT DO NOTHING`, id, v.Team, v.Daily, v.Models)
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 201, map[string]int64{"added": tag.RowsAffected()})
}
