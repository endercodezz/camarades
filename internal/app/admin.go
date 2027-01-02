package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type input struct {
	Name, Base, Protocol, Secret string
	Consent                      bool
	Provider, Team, Account      int
	Password, Role, Upstream     string
	dailyLimit
	// TokenLimit is separate from the request limit and off unless set.
	TokenLimit *tokenLimit
	Enabled    *bool
	UseDefault bool
	// Reset replaces the account password with a random one and returns it.
	Reset bool
	// Fallbacks replaces the backup provider keys of a model, in order.
	Fallbacks *[]fallback
	// Balance spreads personal keys over the provider keys of a model.
	Balance *bool
	// Models limits an API key to these models; AllModels removes that limit.
	Models    []int
	AllModels bool
}

type fallback struct {
	Provider int
	Upstream string
}

func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid JSON")
		return false
	}
	return true
}

func decode(w http.ResponseWriter, r *http.Request) (input, bool) {
	var v input
	if !decodeJSON(w, r, &v) {
		return v, false
	}
	v.Name = strings.TrimSpace(v.Name)
	v.Base = strings.TrimRight(strings.TrimSpace(v.Base), "/")
	return v, true
}

func validBase(base string) bool {
	u, err := url.Parse(base)
	return err == nil && len(base) <= 512 && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && !strings.ContainsAny(base, "?#") && !strings.Contains(u.Path, "..")
}

// validProvider checks the provider fields shared by administrators and member offers.
func validProvider(base, protocol, secret string) bool {
	return validBase(base) && (protocol == "openai" || protocol == "anthropic" || protocol == "opencode") &&
		secret != "" && len(secret) <= 4096 && !strings.ContainsAny(secret, " \r\n\t")
}

// providerContext binds a sealed key to its endpoint so it cannot be reused for another one.
func providerContext(protocol, base string) []byte { return []byte(protocol + " " + base) }

var modelID = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9._:/@+-]{0,159}$")

func (g *gateway) create(w http.ResponseWriter, r *http.Request) {
	v, ok := decode(w, r)
	if !ok {
		return
	}
	if len(v.Name) < 1 || len(v.Name) > 160 {
		fail(w, 400, "Name required (max 160 bytes)")
		return
	}
	var id int
	var err error
	result := map[string]any{}
	ctx := r.Context()
	kind := r.PathValue("kind")
	if v.Team == 0 && kind != "keys" {
		v.Team = 1
	}
	if v.UseDefault && (kind != "keys" || v.Daily != nil || v.Unlimited) {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	if v.Unlimited && kind != "teams" && kind != "keys" && kind != "models" {
		fail(w, 400, "Only teams, models and API keys can be unlimited")
		return
	}
	if v.TokenLimit != nil && !limited(kind) {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	if !v.TokenLimit.valid(w) {
		return
	}
	switch kind {
	case "accounts":
		g.createAccount(w, r, v)
		return
	case "teams":
		if !v.dailyLimit.valid(w) {
			return
		}
		err = g.db.QueryRow(ctx, "INSERT INTO team(name,daily,token_daily) VALUES($1,$2,$3) RETURNING id", v.Name, v.Daily, v.TokenLimit.value()).Scan(&id)
	case "providers":
		if !v.Consent {
			fail(w, 400, "Confirm the sharing terms")
			return
		}
		if !validProvider(v.Base, v.Protocol, v.Secret) {
			fail(w, 400, "Check HTTPS base URL, protocol and provider key")
			return
		}
		sealed := g.vault.Seal(nil, nil, []byte(v.Secret), providerContext(v.Protocol, v.Base))
		err = g.db.QueryRow(ctx, "INSERT INTO providers(name,base,protocol,secret,consented) VALUES($1,$2,$3,$4,now()) RETURNING id", v.Name, v.Base, v.Protocol, sealed).Scan(&id)
	case "models":
		if !modelID.MatchString(v.Name) || v.Provider <= 0 || (v.Upstream != "" && !modelID.MatchString(v.Upstream)) || (v.Daily != nil && (*v.Daily <= 0 || v.Unlimited)) {
			fail(w, 400, "Check provider and model ID")
			return
		}
		// A member's key was offered to one team only.
		err = g.db.QueryRow(ctx, `INSERT INTO models(name,provider,team_id,daily,upstream,token_daily)
 SELECT $1,p.id,$3,CASE WHEN $6 THEN NULL ELSE coalesce($4,1000) END,$5,$7 FROM providers p
 WHERE p.id=$2 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=$3)) RETURNING id`,
			v.Name, v.Provider, v.Team, v.Daily, v.Upstream, v.Unlimited, v.TokenLimit.value()).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 409, "Check linked models and provider")
			return
		}
	case "keys":
		if !v.UseDefault && !v.dailyLimit.valid(w) {
			return
		}
		if v.Models != nil && len(v.Models) == 0 {
			// An empty list must not turn into access to every model.
			fail(w, 400, "Select models of the key's team")
			return
		}
		if v.Account < 1 {
			fail(w, 400, "Select an account")
			return
		}
		var buf [32]byte
		rand.Read(buf[:])
		key := "sk-cm-" + hex.EncodeToString(buf[:])
		// Resolve the default and verify the selected team in the same statement.
		err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
			err := tx.QueryRow(ctx, `INSERT INTO api_keys(name,digest,daily,account,team_id,token_daily)
 SELECT $1,$2,CASE WHEN $3 THEN t.default_key_daily ELSE $4 END,a.id,t.id,$7
 FROM accounts a JOIN team t ON t.id=a.team_id
 WHERE a.id=$5 AND a.enabled AND ($6::int=0 OR t.id=$6) RETURNING id`,
				v.Name, digest(key), v.UseDefault, v.Daily, v.Account, v.Team, v.TokenLimit.value()).Scan(&id)
			if err != nil || len(v.Models) == 0 {
				return err
			}
			return limitKey(ctx, tx, id, v.Models)
		})
		if errors.Is(err, errKeyModels) {
			fail(w, 400, "Select models of the key's team")
			return
		}
		if errors.Is(err, pgx.ErrNoRows) {
			fail(w, 400, "Select an account")
			return
		}
		result["key"] = key
	default:
		fail(w, 404, "Unknown resource")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	result["id"] = id
	send(w, 201, result)
}

// limited reports whether a resource has daily limits.
func limited(kind string) bool { return kind == "teams" || kind == "keys" || kind == "models" }

func dbError(w http.ResponseWriter, err error) {
	var e *pgconn.PgError
	if errors.As(err, &e) {
		switch e.Code {
		case "23505":
			fail(w, 409, "Name already in use")
			return
		case "23502":
			fail(w, 400, "Select an account")
			return
		case "23503":
			fail(w, 409, "Check linked models and provider")
			return
		}
	}
	fail(w, 500, "Database operation failed")
}

// resume ends the pause of an account when an administrator switches it on.
const resume = `blocked_until=CASE WHEN $1 THEN NULL ELSE blocked_until END,
 diagnostic=CASE WHEN $1 AND blocked_until>now() AND diagnostic->>'kind'='limit' THEN NULL ELSE diagnostic END`

func (g *gateway) update(w http.ResponseWriter, r *http.Request) {
	v, ok := decode(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 || (v.Daily != nil && *v.Daily < 1) || (v.Unlimited && v.Daily != nil) {
		fail(w, 400, "Invalid ID or daily limit")
		return
	}
	kind := r.PathValue("kind")
	if v.Unlimited && kind != "keys" && kind != "models" {
		fail(w, 400, "Only teams, models and API keys can be unlimited")
		return
	}
	if v.TokenLimit != nil && (kind != "keys" && kind != "models" || v.Fallbacks != nil || v.Models != nil || v.AllModels) {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	if !v.TokenLimit.valid(w) {
		return
	}
	switch kind {
	case "accounts":
		g.editAccount(w, r, id, v)
		return
	case "models":
		if v.Fallbacks != nil {
			g.setFallbacks(w, r, id, *v.Fallbacks)
			return
		}
		if v.Daily != nil || v.Enabled != nil || v.Unlimited || v.Balance != nil || v.TokenLimit != nil {
			g.change(w, r, "UPDATE models SET daily=CASE WHEN $5 THEN NULL ELSE coalesce($1,daily) END,enabled=coalesce($2,enabled),balance=coalesce($6,balance),token_daily=CASE WHEN $7 THEN $8 ELSE token_daily END WHERE id=$3 AND ($4::int=0 OR team_id=$4)", v.Daily, v.Enabled, id, v.Team, v.Unlimited, v.Balance, v.TokenLimit != nil, v.TokenLimit.value())
			return
		}
	case "keys":
		if v.AllModels || v.Models != nil {
			g.setKeyModels(w, r, id, v)
			return
		}
		if v.Daily != nil || v.Enabled != nil || v.Unlimited || v.TokenLimit != nil {
			g.change(w, r, "UPDATE api_keys SET daily=CASE WHEN $4 THEN NULL ELSE coalesce($1,daily) END,enabled=coalesce($2,enabled),token_daily=CASE WHEN $6 THEN $7 ELSE token_daily END WHERE id=$3 AND ($5::int=0 OR team_id=$5)", v.Daily, v.Enabled, id, v.Unlimited, v.Team, v.TokenLimit != nil, v.TokenLimit.value())
			return
		}
	case "providers":
		if v.Secret != "" {
			g.replaceKey(w, r, id, v, 0)
			return
		}
		if v.Enabled != nil {
			g.change(w, r, "UPDATE providers SET enabled=$1,"+resume+" WHERE id=$2", *v.Enabled, id)
			return
		}
	case "gemini":
		if v.Enabled != nil {
			g.change(w, r, "UPDATE gemini_accounts SET enabled=$1,paused_models=CASE WHEN $1 THEN '{}' ELSE paused_models END,"+resume+" WHERE id=$2", *v.Enabled, id)
			return
		}
	}
	fail(w, 400, "Missing or unsupported setting")
}

// replaceKey seals a new secret for the same endpoint, so models and limits
// stay. An owner may replace the key of an own offer without a new approval:
// the destination an administrator approved does not change.
func (g *gateway) replaceKey(w http.ResponseWriter, r *http.Request, id int, v input, owner int) {
	if !v.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	var base, protocol string
	err := g.db.QueryRow(r.Context(), "SELECT base,protocol FROM providers WHERE id=$1 AND ($2::int=0 OR owner=$2)", id, owner).Scan(&base, &protocol)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 404, "Resource not found")
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	// ChatGPT and Gemini routes hold accounts, not a key.
	if !validProvider(base, protocol, v.Secret) {
		fail(w, 400, "Check HTTPS base URL, protocol and provider key")
		return
	}
	sealed := g.vault.Seal(nil, nil, []byte(v.Secret), providerContext(protocol, base))
	g.change(w, r, `UPDATE providers SET secret=$1,consented=now(),blocked_until=NULL,fault=NULL,faulted=NULL,diagnostic=NULL
 WHERE id=$2 AND ($3::int=0 OR owner=$3)`, sealed, id, owner)
}

var errKeyModels = errors.New("model outside the key's team")

// limitKey restricts a key to the listed models of its own team.
func limitKey(ctx context.Context, tx pgx.Tx, key int, models []int) error {
	models = slices.Compact(slices.Sorted(slices.Values(models)))
	if _, err := tx.Exec(ctx, "UPDATE api_keys SET restricted=true WHERE id=$1", key); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM key_models WHERE key=$1", key); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO key_models(key,model) SELECT k.id,m.id FROM api_keys k JOIN models m ON m.team_id=k.team_id
 WHERE k.id=$1 AND m.id=ANY($2)`, key, models)
	if err == nil && tag.RowsAffected() != int64(len(models)) {
		return errKeyModels
	}
	return err
}

func (g *gateway) setKeyModels(w http.ResponseWriter, r *http.Request, id int, v input) {
	// One change per request: nothing is dropped silently.
	if v.AllModels == (len(v.Models) > 0) || v.Daily != nil || v.Enabled != nil || v.Unlimited {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	if v.AllModels {
		g.change(w, r, "WITH cleared AS (DELETE FROM key_models WHERE key=$1) UPDATE api_keys SET restricted=false WHERE id=$1", id)
		return
	}
	err := g.db.WithinTransaction(r.Context(), func(tx pgx.Tx) error {
		// Lock the key: its team must not change while models are matched.
		if err := tx.QueryRow(r.Context(), "SELECT id FROM api_keys WHERE id=$1 FOR UPDATE", id).Scan(&id); err != nil {
			return err
		}
		return limitKey(r.Context(), tx, id, v.Models)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 404, "Resource not found")
	case errors.Is(err, errKeyModels):
		fail(w, 400, "Select models of the key's team")
	case err != nil:
		dbError(w, err)
	default:
		w.WriteHeader(204)
	}
}

func (g *gateway) remove(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		fail(w, 400, "Invalid ID")
		return
	}
	switch kind := r.PathValue("kind"); kind {
	case "models", "providers":
		g.change(w, r, "DELETE FROM "+kind+" WHERE id=$1", id)
	case "gemini":
		g.change(w, r, "DELETE FROM gemini_accounts WHERE id=$1", id)
	default:
		fail(w, 400, "Disable keys to preserve history")
	}
}
func (g *gateway) change(w http.ResponseWriter, r *http.Request, query string, args ...any) {
	tag, err := g.db.Exec(r.Context(), query, args...)
	if err != nil {
		dbError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, 404, "Resource not found")
		return
	}
	w.WriteHeader(204)
}
