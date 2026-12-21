package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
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
	Enabled    *bool
	UseDefault bool
	// Reset replaces the account password with a random one and returns it.
	Reset bool
	// Fallbacks replaces the backup provider keys of a model, in order.
	Fallbacks *[]fallback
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
	if v.Unlimited && kind != "teams" && kind != "keys" {
		fail(w, 400, "Only teams and API keys can be unlimited")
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
		err = g.db.QueryRow(ctx, "INSERT INTO team(name,daily) VALUES($1,$2) RETURNING id", v.Name, v.Daily).Scan(&id)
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
		if !modelID.MatchString(v.Name) || v.Provider <= 0 || (v.Upstream != "" && !modelID.MatchString(v.Upstream)) || (v.Daily != nil && *v.Daily <= 0) {
			fail(w, 400, "Check provider and model ID")
			return
		}
		err = g.db.QueryRow(ctx, "INSERT INTO models(name,provider,team_id,daily,upstream) VALUES($1,$2,$3,coalesce($4,1000),$5) RETURNING id", v.Name, v.Provider, v.Team, v.Daily, v.Upstream).Scan(&id)
	case "keys":
		if !v.UseDefault && !v.dailyLimit.valid(w) {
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
		err = g.db.QueryRow(ctx, `INSERT INTO api_keys(name,digest,daily,account,team_id)
 SELECT $1,$2,CASE WHEN $3 THEN t.default_key_daily ELSE $4 END,a.id,t.id
 FROM accounts a JOIN team t ON t.id=a.team_id
 WHERE a.id=$5 AND a.enabled AND ($6::int=0 OR t.id=$6) RETURNING id`,
			v.Name, digest(key), v.UseDefault, v.Daily, v.Account, v.Team).Scan(&id)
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
	if v.Unlimited && kind != "keys" {
		fail(w, 400, "Only teams and API keys can be unlimited")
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
		if v.Daily != nil || v.Enabled != nil {
			g.change(w, r, "UPDATE models SET daily=coalesce($1,daily),enabled=coalesce($2,enabled) WHERE id=$3 AND ($4::int=0 OR team_id=$4)", v.Daily, v.Enabled, id, v.Team)
			return
		}
	case "keys":
		if v.Daily != nil || v.Enabled != nil || v.Unlimited {
			g.change(w, r, "UPDATE api_keys SET daily=CASE WHEN $4 THEN NULL ELSE coalesce($1,daily) END,enabled=coalesce($2,enabled) WHERE id=$3 AND ($5::int=0 OR team_id=$5)", v.Daily, v.Enabled, id, v.Unlimited, v.Team)
			return
		}
	case "providers":
		if v.Enabled != nil {
			g.change(w, r, "UPDATE "+kind+" SET enabled=$1 WHERE id=$2", *v.Enabled, id)
			return
		}
	case "gemini":
		if v.Enabled != nil {
			g.change(w, r, "UPDATE gemini_accounts SET enabled=$1 WHERE id=$2", *v.Enabled, id)
			return
		}
	}
	fail(w, 400, "Missing or unsupported setting")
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
