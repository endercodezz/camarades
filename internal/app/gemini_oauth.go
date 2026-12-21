package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// GoogleOAuth is optional. Only the configured redirect is sent to Google.
type GoogleOAuth struct {
	ClientID, ClientSecret, RedirectURI string
}

const (
	googleCallback = "/auth/gemini/callback"
	verifierCookie = "camarades-gemini"
	googleScope    = "https://www.googleapis.com/auth/cloud-platform"
	geminiProvider = `INSERT INTO providers(name,base,protocol,secret)
 VALUES('Gemini OAuth','https://aiplatform.googleapis.com','gemini','')
 ON CONFLICT (protocol) WHERE protocol='gemini' DO NOTHING`
)

var projectID = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

func (o GoogleOAuth) configured() bool {
	u, err := url.Parse(o.RedirectURI)
	if err != nil || o.ClientID == "" || o.ClientSecret == "" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != googleCallback || strings.ContainsAny(o.RedirectURI, "?#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

func (g *gateway) startGemini(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var team *int
	if r.URL.Path == "/me/gemini/login" {
		from, ok := g.offerer(w, r.WithContext(ctx))
		if !ok {
			return
		}
		team = &from.team
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var input struct {
		Name, Project string
		Consent       bool
	}
	if !decodeJSON(w, r, &input) {
		return
	}
	if !input.Consent {
		fail(w, 400, "Confirm the sharing terms")
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 120 || !projectID.MatchString(input.Project) {
		fail(w, 400, "Check the account label and Google Cloud project ID")
		return
	}
	if !g.google.configured() {
		fail(w, 503, "Google OAuth is not configured")
		return
	}
	// The verifier stays in the initiating browser. A forwarded authorization
	// link cannot be used to attach someone else's Google account.
	state := rand.Text()
	verifier := rand.Text() + rand.Text()
	session := digest(sessionToken(r))
	_, err := g.db.Exec(ctx, `INSERT INTO gemini_logins(session_digest,challenge,name,project,team_id)
 VALUES($1,$2,$3,$4,$5) ON CONFLICT(session_digest) DO UPDATE SET
 challenge=excluded.challenge,name=excluded.name,project=excluded.project,team_id=excluded.team_id,consented=now()`,
		session, digest(state+"."+verifier), input.Name, input.Project, team)
	if err != nil {
		dbError(w, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: verifierCookie, Value: verifier, Path: googleCallback, MaxAge: 600, HttpOnly: true,
		Secure: strings.HasPrefix(g.google.RedirectURI, "https://"), SameSite: http.SameSiteLaxMode})
	query := url.Values{
		"client_id": {g.google.ClientID}, "redirect_uri": {g.google.RedirectURI},
		"scope": {googleScope}, "response_type": {"code"}, "access_type": {"offline"}, "prompt": {"consent"},
		"state": {state}, "code_challenge_method": {"S256"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(digest(verifier))},
	}
	send(w, 200, map[string]string{"url": "https://accounts.google.com/o/oauth2/v2/auth?" + query.Encode()})
}

type googleTokens struct {
	Access, Refresh string
	Expiry          time.Time
}

var googleDenied = errors.New("Google authorization failed")

// exchange never returns the provider's error body or request URL.
func (g *gateway) exchange(ctx context.Context, form url.Values) (googleTokens, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	form.Set("client_id", g.google.ClientID)
	form.Set("client_secret", g.google.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://oauth2.googleapis.com/token", strings.NewReader(form.Encode()))
	if err != nil {
		return googleTokens{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := g.client.Do(req)
	if err != nil {
		return googleTokens{}, err
	}
	defer resp.Body.Close()
	var grant struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Seconds int    `json:"expires_in"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&grant) != nil ||
		grant.Access == "" || grant.Seconds <= 0 || grant.Seconds > 86400 {
		return googleTokens{}, googleDenied
	}
	if grant.Refresh == "" {
		grant.Refresh = form.Get("refresh_token")
	}
	if grant.Refresh == "" {
		return googleTokens{}, googleDenied
	}
	return googleTokens{grant.Access, grant.Refresh, time.Now().Add(time.Duration(grant.Seconds) * time.Second)}, nil
}

func (g *gateway) sealGoogle(tokens googleTokens, name, project string) []byte {
	data, _ := json.Marshal(tokens)
	return g.vault.Seal(nil, nil, data, googleContext(name, project))
}

func googleContext(name, project string) []byte { return []byte("gemini:" + project + ":" + name) }

func (g *gateway) finishGemini(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cookie, err := r.Cookie(verifierCookie)
	q := r.URL.Query()
	if !g.google.configured() || err != nil || cookie.Value == "" || q.Get("state") == "" {
		fail(w, 400, "Invalid or expired Google sign-in")
		return
	}
	// Consume state atomically, before making any outbound call.
	var session []byte
	var name, project string
	var team *int
	var consented time.Time
	err = g.db.QueryRow(ctx, `DELETE FROM gemini_logins WHERE challenge=$1
 AND consented>now()-interval '10 minutes'
 AND EXISTS(SELECT 1 FROM sessions WHERE digest=session_digest AND expires>now())
 RETURNING session_digest,name,project,team_id,consented`, digest(q.Get("state")+"."+cookie.Value)).Scan(&session, &name, &project, &team, &consented)
	if err != nil || q.Get("code") == "" || q.Get("error") != "" {
		fail(w, 400, "Invalid or expired Google sign-in")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: verifierCookie, Path: googleCallback, MaxAge: -1, HttpOnly: true,
		Secure: strings.HasPrefix(g.google.RedirectURI, "https://"), SameSite: http.SameSiteLaxMode})
	tokens, err := g.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {q.Get("code")},
		"redirect_uri": {g.google.RedirectURI}, "code_verifier": {cookie.Value}})
	if err != nil {
		fail(w, 502, "Google authorization failed")
		return
	}
	sealed := g.sealGoogle(tokens, name, project)
	err = g.db.WithinTransaction(ctx, func(tx pgx.Tx) error {
		// Recheck identity, role, team and 2FA after the redirect. Lock the owner
		// so concurrent logins cannot exceed the member's offer limit.
		var id int
		if err := tx.QueryRow(ctx, `SELECT a.id FROM accounts a JOIN sessions s ON s.account=a.id
   WHERE s.digest=$1 AND s.expires>now() AND a.enabled AND (a.blocked_until IS NULL OR a.blocked_until<=now())
   AND (($2::int IS NULL AND a.role='admin' AND (NOT $3 OR a.totp_secret IS NOT NULL))
    OR (a.role='user' AND a.team_id=$2)) FOR UPDATE OF a`, session, team, g.requireFactor).Scan(&id); err != nil {
			return err
		}
		var owner *int
		status := "approved"
		if team != nil {
			var count int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM gemini_accounts WHERE owner=$1 AND status<>'rejected'", id).Scan(&count); err != nil {
				return err
			}
			if count >= maxGeminiOffers {
				return offerLimit
			}
			owner = &id
			status = "pending"
		} else if _, err := tx.Exec(ctx, geminiProvider); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO gemini_accounts(name,project,sealed,owner,team_id,status,consented)
  VALUES($1,$2,$3,$4,$5,$6,$7)`, name, project, sealed, owner, team, status, consented)
		return err
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		fail(w, 401, "Sign in again")
	case errors.Is(err, offerLimit):
		fail(w, 409, offerLimit.Error())
	case err != nil:
		dbError(w, err)
	default:
		// The panel receives only a completion signal, never the code or tokens.
		http.Redirect(w, r, "/#gemini-connected", http.StatusSeeOther)
	}
}
