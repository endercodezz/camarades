package app

import (
	"net/http"
	"strconv"
	"strings"
)

type dailyLimit struct {
	Daily     *int32
	Unlimited bool
}

// A missing number alone must never remove a limit.
func (v dailyLimit) valid(w http.ResponseWriter) bool {
	if v.Unlimited == (v.Daily != nil) || (v.Daily != nil && *v.Daily <= 0) {
		fail(w, 400, "Set a positive daily request limit or choose unlimited")
		return false
	}
	return true
}

// tokenLimit is an optional daily token limit. Unlimited removes it.
type tokenLimit struct {
	Daily     *int64
	Unlimited bool
}

// maxTokenLimit stays exact in JavaScript numbers.
const maxTokenLimit = 1_000_000_000_000_000

func (v *tokenLimit) valid(w http.ResponseWriter) bool {
	if v != nil && (v.Unlimited == (v.Daily != nil) || v.Daily != nil && (*v.Daily <= 0 || *v.Daily > maxTokenLimit)) {
		fail(w, 400, "Set a positive daily token limit or choose unlimited")
		return false
	}
	return true
}

// value returns the limit to store, nil for none.
func (v *tokenLimit) value() *int64 {
	if v == nil {
		return nil
	}
	return v.Daily
}

func (g *gateway) updateTeam(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id < 1 {
		fail(w, 400, "Invalid ID or daily limit")
		return
	}
	var v struct {
		Name *string
		dailyLimit
		DefaultKeyLimit *dailyLimit
		TokenLimit      *tokenLimit
	}
	if !decodeJSON(w, r, &v) {
		return
	}
	if v.Name != nil {
		*v.Name = strings.TrimSpace(*v.Name)
		if len(*v.Name) < 1 || len(*v.Name) > 160 {
			fail(w, 400, "Name required (max 160 bytes)")
			return
		}
	}
	setDaily := v.Daily != nil || v.Unlimited
	if !setDaily && v.DefaultKeyLimit == nil && v.TokenLimit == nil && v.Name == nil {
		fail(w, 400, "Missing or unsupported setting")
		return
	}
	if setDaily && !v.dailyLimit.valid(w) || !v.TokenLimit.valid(w) {
		return
	}
	var keyDaily *int32
	if v.DefaultKeyLimit != nil {
		if !v.DefaultKeyLimit.valid(w) {
			return
		}
		keyDaily = v.DefaultKeyLimit.Daily
	}
	g.change(w, r, `UPDATE team SET name=coalesce($2,name),
 daily=CASE WHEN $3 THEN $4 ELSE daily END,
 default_key_daily=CASE WHEN $5 THEN $6 ELSE default_key_daily END,
 token_daily=CASE WHEN $7 THEN $8 ELSE token_daily END WHERE id=$1`,
		id, v.Name, setDaily, v.Daily, v.DefaultKeyLimit != nil, keyDaily, v.TokenLimit != nil, v.TokenLimit.value())
}

// Each reset affects one team, model or key: its requests and tokens. Other quotas and request history stay intact.
func (g *gateway) resetUsage(w http.ResponseWriter, r *http.Request) {
	team, err := strconv.Atoi(r.PathValue("id"))
	var v struct {
		Confirm bool
		Scope   string
		ID      int
	}
	if !decodeJSON(w, r, &v) {
		return
	}
	if err != nil || team < 1 || !v.Confirm {
		fail(w, 400, "Invalid request")
		return
	}
	switch {
	case v.Scope == "team" && v.ID == 0:
		g.change(w, r, "UPDATE team SET used=0,tokens=0,day=current_date WHERE id=$1", team)
	case v.Scope == "model" && v.ID > 0:
		g.change(w, r, "UPDATE models SET used=0,tokens=0,day=current_date WHERE team_id=$1 AND id=$2", team, v.ID)
	case v.Scope == "key" && v.ID > 0:
		g.change(w, r, "UPDATE api_keys SET used=0,tokens=0,day=current_date WHERE team_id=$1 AND id=$2", team, v.ID)
	default:
		fail(w, 400, "Invalid request")
	}
}
