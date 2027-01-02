package app

import (
	"camarades/internal/codex"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Members may offer their own provider keys and subscription accounts. An offer
// records the member's consent and is unused until an administrator approves it.
const (
	maxProviderOffers = 3
	maxChatGPTOffers  = 2
	maxGeminiOffers   = 2
	maxOfferedModels  = 10
)

var offerLimit = errors.New("Offer limit reached")

type offerer struct{ id, team int }

// offerer resolves the signed-in member who makes or withdraws an offer.
func (g *gateway) offerer(w http.ResponseWriter, r *http.Request) (*offerer, bool) {
	token := sessionToken(r)
	if token == "" {
		fail(w, 401, "Sign in again")
		return nil, false
	}
	o := new(offerer)
	err := g.db.QueryRow(r.Context(), `SELECT a.id,a.team_id FROM sessions s JOIN accounts a ON a.id=s.account
 WHERE s.digest=$1 AND s.expires>now() AND a.enabled AND a.role='user'
 AND (a.blocked_until IS NULL OR a.blocked_until<=now())`, digest(token)).Scan(&o.id, &o.team)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 401, "Sign in again")
		return nil, false
	}
	if err != nil {
		dbError(w, err)
		return nil, false
	}
	g.touch(r.Context(), token)
	return o, true
}

func (g *gateway) offerProvider(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	from, ok := g.offerer(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var v struct {
		Name, Base, Protocol, Secret string
		Models                       []string
		Consent                      bool
	}
	if !decodeJSON(w, r, &v) {
		return
	}
	v.Name = strings.TrimSpace(v.Name)
	v.Base = strings.TrimRight(strings.TrimSpace(v.Base), "/")
	if !v.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	if len(v.Name) < 1 || len(v.Name) > 160 || !validProvider(v.Base, v.Protocol, v.Secret) {
		fail(w, 400, "Check HTTPS base URL, protocol and provider key")
		return
	}
	slices.Sort(v.Models)
	v.Models = slices.Compact(v.Models)
	if len(v.Models) < 1 || len(v.Models) > maxOfferedModels || slices.ContainsFunc(v.Models, func(m string) bool { return !modelID.MatchString(m) }) {
		fail(w, 400, "Check provider and model ID")
		return
	}
	sealed := g.vault.Seal(nil, nil, []byte(v.Secret), providerContext(v.Protocol, v.Base))
	var id int
	err := g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		// Lock the member so parallel offers cannot pass the limit together.
		var offers int
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM providers WHERE owner=$1 AND status<>'rejected')
 FROM accounts WHERE id=$1 FOR UPDATE`, from.id).Scan(&offers); err != nil {
			return err
		}
		if offers >= maxProviderOffers {
			return offerLimit
		}
		if err := tx.QueryRow(ctx, `INSERT INTO providers(name,base,protocol,secret,owner,status,consented)
 VALUES($1,$2,$3,$4,$5,'pending',now()) RETURNING id`, v.Name, v.Base, v.Protocol, sealed, from.id).Scan(&id); err != nil {
			return err
		}
		for _, model := range v.Models {
			if _, err := tx.Exec(ctx, "INSERT INTO models(name,provider,team_id) VALUES($1,$2,$3)", model, id, from.team); err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, offerLimit) {
		fail(w, 409, offerLimit.Error())
		return
	}
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 201, map[string]int{"id": id})
}

func (g *gateway) offerChatGPT(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "login" && action != "import" {
		fail(w, 404, "Unknown resource")
		return
	}
	lookup, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	from, ok := g.offerer(w, r.WithContext(lookup))
	cancel()
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, codex.MaxFile+1024)
	g.connectChatGPT(w, r, action == "login", from)
}

// replaceOffer changes the key of the member's own provider offer.
func (g *gateway) replaceOffer(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	from, ok := g.offerer(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		fail(w, 400, "Invalid ID")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16384)
	var v struct {
		Secret  string
		Consent bool
	}
	if decodeJSON(w, r, &v) {
		g.replaceKey(w, r, id, input{Secret: v.Secret, Consent: v.Consent}, from.id)
	}
}

// withdraw removes the member's own offer, approved or not.
func (g *gateway) withdraw(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	r = r.WithContext(ctx)
	from, ok := g.offerer(w, r)
	if !ok {
		return
	}
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		fail(w, 400, "Invalid ID")
		return
	}
	var removed int64
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		if kind := r.PathValue("kind"); kind == "chatgpt" || kind == "gemini" {
			tag, err := tx.Exec(ctx, "DELETE FROM "+kind+"_accounts WHERE id=$1 AND owner=$2", id, from.id)
			removed = tag.RowsAffected()
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM models WHERE provider=(SELECT id FROM providers WHERE id=$1 AND owner=$2)", id, from.id); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, "DELETE FROM providers WHERE id=$1 AND owner=$2", id, from.id)
		removed = tag.RowsAffected()
		return err
	})
	if err != nil {
		dbError(w, err)
		return
	}
	if removed == 0 {
		fail(w, 404, "Resource not found")
		return
	}
	w.WriteHeader(204)
}

// decide approves or rejects a pending member offer.
func (g *gateway) decide(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	status := map[string]string{"approve": "approved", "reject": "rejected"}[r.PathValue("decision")]
	if err != nil || id < 1 || status == "" {
		fail(w, 404, "Unknown resource")
		return
	}
	table := "providers"
	if strings.HasPrefix(r.URL.Path, "/admin/chatgpt/") {
		table = "chatgpt_accounts"
	} else if strings.HasPrefix(r.URL.Path, "/admin/gemini/") {
		table = "gemini_accounts"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	var tag pgconn.CommandTag
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		var err error
		tag, err = tx.Exec(ctx, "UPDATE "+table+" SET status=$1 WHERE id=$2 AND status='pending'", status, id)
		if err == nil && tag.RowsAffected() == 1 && table == "gemini_accounts" && status == "approved" {
			var kind string
			if err = tx.QueryRow(ctx, "SELECT kind FROM gemini_accounts WHERE id=$1", id).Scan(&kind); err == nil {
				_, err = tx.Exec(ctx, googleProvider(kind))
			}
			return err
		}
		if err != nil || table != "providers" || status != "rejected" || tag.RowsAffected() == 0 {
			return err
		}
		// Free the model names so the member can offer them again.
		_, err = tx.Exec(ctx, "DELETE FROM models WHERE provider=$1", id)
		return err
	})
	if err != nil {
		dbError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		fail(w, 404, "Resource not found")
		return
	}
	if table == "chatgpt_accounts" && status == "approved" {
		// The shared Codex route appears with the first approved account.
		if _, err = g.db.Exec(ctx, codexProvider); err != nil {
			dbError(w, err)
			return
		}
	}
	w.WriteHeader(204)
}
