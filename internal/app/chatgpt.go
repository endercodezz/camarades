package app

import (
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Serialize CLI runs per gateway to bound resource use and prevent simultaneous
// refreshes of one local credential. The request owns the subprocess lifetime.
func (g *gateway) chatgpt(w http.ResponseWriter, r *http.Request) {
	g.connectChatGPT(w, r, r.URL.Path == "/admin/chatgpt/login", nil)
}

// connectChatGPT signs in, imports or refreshes an account. A member's new
// account waits for approval and serves only that member's team.
func (g *gateway) connectChatGPT(w http.ResponseWriter, r *http.Request, device bool, from *offerer) {
	slot := g.codexSlot
	if r.PathValue("id") != "" {
		slot = g.refreshSlot
	}
	select {
	case slot <- struct{}{}:
		defer func() { <-slot }()
	default:
		fail(w, 429, "Try again later")
		return
	}
	var name string
	var raw, previous []byte
	var id int
	var err error
	if key := r.PathValue("id"); key != "" {
		id, err = strconv.Atoi(key)
		if err != nil || id < 1 {
			fail(w, 400, "Invalid ID")
			return
		}
		if g.db.QueryRow(r.Context(), "SELECT name,sealed FROM chatgpt_accounts WHERE id=$1", id).Scan(&name, &previous) != nil {
			fail(w, 404, "Resource not found")
			return
		}
		raw, err = g.vault.Open(nil, nil, previous, []byte("codex:"+name))
		if err != nil {
			fail(w, 500, "Cannot open credentials")
			return
		}
	} else {
		var input struct {
			Name    string
			Auth    json.RawMessage
			Consent bool
		}
		if json.NewDecoder(r.Body).Decode(&input) != nil || len(input.Name) > 120 || strings.TrimSpace(input.Name) == "" {
			fail(w, 400, "Enter an account label")
			return
		}
		if !input.Consent {
			fail(w, 400, "Confirm the sharing terms")
			return
		}
		if from != nil {
			var offers int
			if err = g.db.QueryRow(r.Context(), "SELECT count(*) FROM chatgpt_accounts WHERE owner=$1 AND status<>'rejected'", from.id).Scan(&offers); err != nil {
				dbError(w, err)
				return
			}
			if offers >= maxChatGPTOffers {
				fail(w, 409, "Offer limit reached")
				return
			}
		}
		name = strings.TrimSpace(input.Name)
		if !device {
			raw, err = codex.Normalize(input.Auth)
			if err != nil {
				fail(w, 400, "Invalid Codex auth.json")
				return
			}
		}
		var exists bool
		if err = g.db.QueryRow(r.Context(), "SELECT EXISTS(SELECT 1 FROM chatgpt_accounts WHERE name=$1)", name).Scan(&exists); err != nil {
			dbError(w, err)
			return
		}
		if exists {
			fail(w, 409, "Name already in use")
			return
		}
	}
	timeout := 45 * time.Second
	if device {
		timeout = 9 * time.Minute
	}
	ctx, cancel := context.WithTimeout(r.Context(), timeout)
	defer cancel()
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("X-Accel-Buffering", "no")
	enc := json.NewEncoder(w)
	result, err := g.runCodex(ctx, raw, func(p codex.Prompt) error {
		if err := enc.Encode(map[string]string{"code": p.Code, "url": p.URL}); err != nil {
			return err
		}
		return http.NewResponseController(w).Flush()
	})
	if err != nil || ctx.Err() != nil {
		msg := "Codex connection failed"
		if errors.Is(err, codex.Invalid) {
			msg = "Invalid Codex auth.json"
		}
		_ = enc.Encode(map[string]string{"failure": msg})
		return
	}
	sealed := g.vault.Seal(nil, nil, result.Cache, []byte("codex:"+name))
	if id == 0 && from != nil {
		err = g.db.QueryRow(ctx, `INSERT INTO chatgpt_accounts(name,sealed,limits,owner,team_id,status,consented)
 VALUES($1,$2,$3,$4,$5,'pending',now()) RETURNING id`, name, sealed, result.Limits, from.id, from.team).Scan(&id)
	} else if id == 0 {
		err = g.db.QueryRow(ctx, "INSERT INTO chatgpt_accounts(name,sealed,limits,consented) VALUES($1,$2,$3,now()) RETURNING id", name, sealed, result.Limits).Scan(&id)
	} else {
		err = g.db.QueryRow(ctx, "UPDATE chatgpt_accounts SET sealed=$1,limits=$2,checked=now(),blocked_until=NULL,diagnostic=NULL WHERE id=$3 AND sealed=$4 RETURNING id", sealed, result.Limits, id, previous).Scan(&id)
	}
	if err == nil && from == nil {
		_, err = g.db.Exec(ctx, codexProvider)
	}
	if err != nil {
		_ = enc.Encode(map[string]string{"failure": "Database operation failed"})
		return
	}
	_ = enc.Encode(map[string]int{"id": id})
}

func (g *gateway) toggleChatGPT(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		fail(w, 400, "Invalid ID")
		return
	}
	v, ok := decode(w, r)
	if !ok {
		return
	}
	if v.Enabled == nil {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	g.change(w, r, "UPDATE chatgpt_accounts SET enabled=$1,"+resume+" WHERE id=$2", *v.Enabled, id)
}

func (g *gateway) deleteChatGPT(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		fail(w, 400, "Invalid ID")
		return
	}
	g.change(w, r, "DELETE FROM chatgpt_accounts WHERE id=$1", id)
}
