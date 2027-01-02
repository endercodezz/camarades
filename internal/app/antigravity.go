package app

import (
	"bytes"
	"camarades/internal/antigravity"
	"camarades/internal/codex"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// An Antigravity subscription answers only its own application: its OAuth
// client, its API and a client version Google still supports.
const (
	antigravityBase     = "https://daily-cloudcode-pa.googleapis.com"
	antigravityLoad     = "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist"
	antigravityVersion  = "2.9.1"
	antigravityRedirect = "http://localhost:51121/oauth-callback"
	antigravityScopes   = "https://www.googleapis.com/auth/cloud-platform https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/userinfo.profile https://www.googleapis.com/auth/cclog https://www.googleapis.com/auth/experimentsandconfigs"
	antigravityProvider = `INSERT INTO providers(name,base,protocol,secret)
 VALUES('Google Antigravity','` + antigravityBase + `','antigravity','')
 ON CONFLICT (protocol) WHERE protocol='antigravity' DO NOTHING`
)

var antigravityClient = GoogleOAuth{antigravityClientID, antigravityClientSecret, antigravityRedirect}

// googleProvider creates the shared route of a kind of Google account.
func googleProvider(kind string) string {
	if kind == "antigravity" {
		return antigravityProvider
	}
	return geminiProvider
}

// signInTicket keeps an unfinished sign-in in the browser that started it. It
// is sealed for that session, so a forwarded link attaches nobody's account.
type signInTicket struct {
	State, Verifier string
	Expires         time.Time
}

func ticketContext(r *http.Request) []byte {
	return append([]byte("antigravity:"), digest(sessionToken(r))...)
}

// antigravitySignIn starts a sign-in. Google returns to an address on the
// user's own computer; the user pastes it back, and importAntigravity ends it.
func (g *gateway) antigravitySignIn(w http.ResponseWriter, r *http.Request) {
	if _, ok := g.antigravityOwner(w, r); !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var in struct{ Consent bool }
	if !decodeJSON(w, r, &in) {
		return
	}
	if !in.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	t := signInTicket{rand.Text(), rand.Text() + rand.Text(), time.Now().Add(10 * time.Minute)}
	data, _ := json.Marshal(t)
	query := url.Values{
		"client_id": {antigravityClient.ClientID}, "redirect_uri": {antigravityRedirect}, "scope": {antigravityScopes},
		"response_type": {"code"}, "access_type": {"offline"}, "prompt": {"consent"}, "state": {t.State},
		"code_challenge_method": {"S256"}, "code_challenge": {base64.RawURLEncoding.EncodeToString(digest(t.Verifier))},
	}
	send(w, 200, map[string]string{
		"url":    "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode(),
		"ticket": base64.RawURLEncoding.EncodeToString(g.vault.Seal(nil, nil, data, ticketContext(r))),
	})
}

// antigravityOwner is nil for an administrator, whose routes are checked already.
func (g *gateway) antigravityOwner(w http.ResponseWriter, r *http.Request) (*offerer, bool) {
	if !strings.HasPrefix(r.URL.Path, "/me/") {
		return nil, true
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	return g.offerer(w, r.WithContext(ctx))
}

// importAntigravity connects an account from a finished sign-in or from saved
// credentials. A member's account waits for approval and serves only the team.
func (g *gateway) importAntigravity(w http.ResponseWriter, r *http.Request) {
	from, ok := g.antigravityOwner(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var in struct {
		Name, Ticket, Callback string
		Auth                   json.RawMessage
		Consent                bool
	}
	if !decodeJSON(w, r, &in) {
		return
	}
	if !in.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 120 {
		fail(w, 400, "Enter an account label")
		return
	}
	form, project := url.Values{}, ""
	if in.Callback != "" {
		code, verifier, ok := g.openTicket(r, in.Ticket, in.Callback)
		if !ok {
			fail(w, 400, "Invalid or expired Google sign-in")
			return
		}
		form = url.Values{"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {antigravityRedirect}}
	} else {
		var saved struct {
			Refresh string `json:"refresh_token"`
			Project string `json:"project_id"`
		}
		if json.Unmarshal(in.Auth, &saved) != nil || strings.TrimSpace(saved.Refresh) == "" {
			fail(w, 400, "Invalid Antigravity account file")
			return
		}
		project = saved.Project
		form = url.Values{"grant_type": {"refresh_token"}, "refresh_token": {strings.TrimSpace(saved.Refresh)}}
	}
	if from != nil && !g.checkRate.allow(from.id, 10, time.Now()) {
		fail(w, 429, "Too many checks. Try again in a minute.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	tokens, err := g.exchange(ctx, antigravityClient, form)
	if err != nil {
		fail(w, 502, "Google authorization failed")
		return
	}
	if !projectID.MatchString(project) {
		if project, err = g.antigravityProject(ctx, tokens.Access); err != nil {
			fail(w, 502, "Antigravity is not available for this Google account")
			return
		}
	}
	var id int
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		var owner, team *int
		status := "approved"
		if from != nil {
			// Recheck the member after the network calls and lock the row, so
			// parallel imports cannot pass the limit together.
			if err := tx.QueryRow(ctx, "SELECT id FROM accounts WHERE id=$1 AND enabled AND role='user' AND team_id=$2 FOR UPDATE", from.id, from.team).Scan(new(int)); err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM gemini_accounts WHERE owner=$1 AND status<>'rejected'", from.id).Scan(&count); err != nil {
				return err
			}
			if count >= maxGeminiOffers {
				return offerLimit
			}
			owner, team, status = &from.id, &from.team, "pending"
		} else if _, err := tx.Exec(ctx, antigravityProvider); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO gemini_accounts(name,project,sealed,owner,team_id,status,consented,kind)
 VALUES($1,$2,$3,$4,$5,$6,now(),'antigravity') RETURNING id`, in.Name, project, g.sealGoogle(tokens, in.Name, project), owner, team, status).Scan(&id)
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 401, "Sign in again")
	case errors.Is(err, offerLimit):
		fail(w, 409, offerLimit.Error())
	case err != nil:
		dbError(w, err)
	default:
		send(w, 201, map[string]int{"id": id})
	}
}

func (g *gateway) openTicket(r *http.Request, ticket, callback string) (code, verifier string, ok bool) {
	var t signInTicket
	sealed, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil {
		return
	}
	data, err := g.vault.Open(nil, nil, sealed, ticketContext(r))
	if err != nil || json.Unmarshal(data, &t) != nil || time.Now().After(t.Expires) {
		return
	}
	u, err := url.Parse(strings.TrimSpace(callback))
	if err != nil {
		return
	}
	q := u.Query()
	code = q.Get("code")
	return code, t.Verifier, code != "" && q.Get("state") == t.State
}

// callAntigravity posts to a fixed Google address, never a configurable one.
func (g *gateway) callAntigravity(ctx context.Context, target, access string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("User-Agent", fmt.Sprintf("antigravity/hub/%s %s/%s", antigravityVersion, runtime.GOOS, runtime.GOARCH))
	return g.client.Do(req)
}

// antigravityProject finds the project Google keeps for the subscription, and
// has it created on the first use.
func (g *gateway) antigravityProject(ctx context.Context, access string) (string, error) {
	type reply struct {
		Project json.RawMessage `json:"cloudaicompanionProject"`
		Tiers   []struct {
			ID      string
			Default bool `json:"isDefault"`
		} `json:"allowedTiers"`
		Done     bool
		Response struct {
			Project json.RawMessage `json:"cloudaicompanionProject"`
		}
	}
	call := func(target string, body any) (out reply, err error) {
		data, _ := json.Marshal(body)
		resp, err := g.callAntigravity(ctx, target, access, data)
		if err != nil {
			return out, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return out, googleDenied
		}
		return out, json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
	}
	name := func(raw json.RawMessage) string {
		var id string
		var object struct{ ID string }
		if json.Unmarshal(raw, &id) != nil && json.Unmarshal(raw, &object) == nil {
			id = object.ID
		}
		if projectID.MatchString(id) {
			return id
		}
		return ""
	}
	found, err := call(antigravityLoad, map[string]any{"metadata": map[string]string{"ideType": "ANTIGRAVITY"}})
	if err != nil {
		return "", err
	}
	if id := name(found.Project); id != "" {
		return id, nil
	}
	tier := "free-tier"
	for _, t := range found.Tiers {
		if t.Default && t.ID != "" {
			tier = t.ID
		}
	}
	for range 5 {
		made, err := call(antigravityBase+"/v1internal:onboardUser", map[string]any{"tier_id": tier,
			"metadata": map[string]string{"ide_type": "ANTIGRAVITY", "ide_version": antigravityVersion, "ide_name": "antigravity"}})
		if err != nil {
			return "", err
		}
		if made.Done {
			if id := name(made.Response.Project); id != "" {
				return id, nil
			}
			return "", googleDenied
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return "", googleDenied
}

// askAntigravity sends one translated request with an account. The answer
// always arrives as events; serveAntigravity gives it the client's shape.
func (g *gateway) askAntigravity(ctx context.Context, a geminiAccount, team int, in *antigravity.Request) (*http.Response, error) {
	body, err := in.Body(a.project)
	if err != nil {
		return nil, err
	}
	resp, err := g.withGoogle(ctx, a, team, func(access string) (*http.Response, error) {
		return g.callAntigravity(ctx, antigravityBase+"/v1internal:streamGenerateContent?alt=sse", access, body)
	})
	if err == nil && resp.StatusCode == 429 && resp.Header.Get("Retry-After") == "" {
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		resp.Body = io.NopCloser(bytes.NewReader(reason))
		if wait := retryDelay(reason); wait > 0 {
			resp.Header.Set("Retry-After", strconv.FormatInt(wait, 10))
		}
	}
	return resp, err
}

// retryDelay reads the seconds to wait from a Google error.
func retryDelay(body []byte) int64 {
	type failure struct {
		Error struct {
			Details []struct{ RetryDelay string }
		}
	}
	var one failure
	if json.Unmarshal(body, &one) != nil {
		var many []failure
		if json.Unmarshal(body, &many) != nil || len(many) == 0 {
			return 0
		}
		one = many[0]
	}
	for _, d := range one.Error.Details {
		if wait, err := time.ParseDuration(d.RetryDelay); err == nil && wait > 0 {
			return int64(math.Ceil(wait.Seconds()))
		}
	}
	return 0
}

// serveAntigravity rewrites a successful answer as Chat Completions.
func serveAntigravity(resp *http.Response, in *antigravity.Request) error {
	if resp.StatusCode >= 300 {
		return nil
	}
	resp.Header = http.Header{"Content-Type": {"application/json"}}
	if in.Stream {
		resp.Header.Set("Content-Type", "text/event-stream")
		resp.Body = in.ToChatStream(resp.Body)
		return nil
	}
	data, err := in.ToChat(resp.Body, 2*codex.MaxResponse)
	if err != nil {
		return err
	}
	resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return nil
}

// antigravityModels asks Google with the first working shared account.
func (g *gateway) antigravityModels(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	var a geminiAccount
	var team *int
	err := g.db.QueryRow(ctx, `SELECT id,name,project,sealed,team_id FROM live_gemini WHERE kind='antigravity'
 ORDER BY team_id IS NOT NULL,blocked_until NULLS FIRST,id LIMIT 1`).Scan(&a.id, &a.name, &a.project, &a.sealed, &team)
	if errors.Is(err, pgx.ErrNoRows) {
		fail(w, 503, "No Antigravity account available")
		return nil, false
	}
	if err != nil {
		dbError(w, err)
		return nil, false
	}
	scope := 0
	if team != nil {
		scope = *team
	}
	body, _ := json.Marshal(map[string]string{"project": a.project})
	resp, err := g.withGoogle(ctx, a, scope, func(access string) (*http.Response, error) {
		return g.callAntigravity(ctx, antigravityBase+"/v1internal:fetchAvailableModels", access, body)
	})
	if err != nil {
		fail(w, 502, "Provider unavailable")
		return nil, false
	}
	defer resp.Body.Close()
	data, ok := readList(w, ctx, resp)
	if !ok {
		return nil, false
	}
	var list struct{ Models map[string]json.RawMessage }
	if json.Unmarshal(data, &list) != nil || list.Models == nil {
		fail(w, 502, "Invalid model list")
		return nil, false
	}
	ids := []string{}
	for id := range list.Models {
		if modelID.MatchString(id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, true
}
