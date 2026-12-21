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

// Saved keys may only be used with their original endpoint.
func (g *gateway) providerModels(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		fail(w, 400, "Check provider and model ID")
		return
	}
	var base string
	var sealed []byte
	err = g.db.QueryRow(r.Context(), "SELECT base,secret FROM live_providers WHERE id=$1 AND protocol='openai' AND owner IS NULL", id).Scan(&base, &sealed)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "Resource not found")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	key, err := g.vault.Open(nil, nil, sealed, providerContext("openai", base))
	if err != nil {
		fail(w, 503, "Provider unavailable")
		return
	}
	g.discover(w, r, base, string(key))
}

func (g *gateway) discover(w http.ResponseWriter, r *http.Request, base, key string) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		fail(w, 400, "Check HTTPS base URL, protocol and provider key")
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := g.client.Do(req)
	if err != nil {
		failExchange(w, ctx, err)
		return
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403:
		fail(w, 502, "Provider rejected the API key (401/403)")
		return
	case 404:
		fail(w, 502, "Models endpoint not found (404). Check the base URL.")
		return
	case 200:
	default:
		fail(w, 502, "Provider unavailable")
		return
	}
	const limit = 2 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		failExchange(w, ctx, err)
		return
	}
	var list struct{ Data []struct{ ID string } }
	if len(body) > limit || json.Unmarshal(body, &list) != nil || list.Data == nil {
		fail(w, 502, "Invalid model list")
		return
	}
	ids := []string{}
	for _, m := range list.Data {
		if modelID.MatchString(m.ID) && m.ID != key {
			ids = append(ids, m.ID)
		}
	}
	slices.Sort(ids)
	send(w, 200, slices.Compact(ids))
}
