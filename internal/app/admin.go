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

	"github.com/jackc/pgx/v5/pgconn"
)

type input struct {
	Name, Base, Protocol, Secret string
	Provider                     int
	Daily                        *int32
	Enabled                      *bool
}

func decode(w http.ResponseWriter, r *http.Request) (input, bool) {
	var v input
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if d.Decode(&v) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid JSON")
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
	switch r.PathValue("kind") {
	case "providers":
		if !validBase(v.Base) || (v.Protocol != "openai" && v.Protocol != "anthropic") || v.Secret == "" || strings.ContainsAny(v.Secret, " \r\n\t") {
			fail(w, 400, "Check HTTPS base URL, protocol and provider key")
			return
		}
		sealed := g.vault.Seal(nil, nil, []byte(v.Secret), []byte(v.Protocol+" "+v.Base))
		err = g.db.QueryRow(ctx, "INSERT INTO providers(name,base,protocol,secret) VALUES($1,$2,$3,$4) RETURNING id", v.Name, v.Base, v.Protocol, sealed).Scan(&id)
	case "models":
		if !modelID.MatchString(v.Name) || v.Provider <= 0 {
			fail(w, 400, "Check provider and model ID")
			return
		}
		err = g.db.QueryRow(ctx, "INSERT INTO models(name,provider) VALUES($1,$2) RETURNING id", v.Name, v.Provider).Scan(&id)
	case "keys":
		if v.Daily == nil || *v.Daily <= 0 {
			fail(w, 400, "Set a positive daily request limit")
			return
		}
		var buf [32]byte
		rand.Read(buf[:])
		key := "sk-cm-" + hex.EncodeToString(buf[:])
		err = g.db.QueryRow(ctx, "INSERT INTO api_keys(name,digest,daily) VALUES($1,$2,$3) RETURNING id", v.Name, digest(key), *v.Daily).Scan(&id)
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
	if err != nil || id < 1 || (v.Daily != nil && *v.Daily < 1) {
		fail(w, 400, "Invalid ID or daily limit")
		return
	}
	switch kind := r.PathValue("kind"); kind {
	case "team":
		if v.Daily != nil && id == 1 {
			g.change(w, r, "UPDATE team SET daily=$1", *v.Daily)
			return
		}
	case "keys":
		if v.Daily != nil || v.Enabled != nil {
			g.change(w, r, "UPDATE api_keys SET daily=coalesce($1,daily),enabled=coalesce($2,enabled) WHERE id=$3", v.Daily, v.Enabled, id)
			return
		}
	case "providers", "models":
		if v.Enabled != nil {
			g.change(w, r, "UPDATE "+kind+" SET enabled=$1 WHERE id=$2", *v.Enabled, id)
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
