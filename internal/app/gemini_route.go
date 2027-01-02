package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var geminiModel = regexp.MustCompile(`^gemini-[a-zA-Z0-9._-]+$`)

type geminiAccount struct {
	id            int
	name, project string
	sealed        []byte
}

func (a *geminiAccount) account() upstream {
	return upstream{table: "gemini_accounts", id: a.id, label: "Gemini " + a.name}
}

func (g *gateway) googleSession(a geminiAccount) (googleTokens, error) {
	var tokens googleTokens
	raw, err := g.vault.Open(nil, nil, a.sealed, googleContext(a.name, a.project))
	if err != nil || json.Unmarshal(raw, &tokens) != nil || tokens.Access == "" || tokens.Refresh == "" {
		return tokens, googleDenied
	}
	return tokens, nil
}

// Serialize refreshes, reusing a concurrent caller's result. The guarded
// write cannot resurrect a removed account or overwrite a newer refresh.
func (g *gateway) refreshGoogle(ctx context.Context, a geminiAccount, team int, tokens googleTokens) (googleTokens, error) {
	select {
	case g.geminiRefresh <- struct{}{}:
		defer func() { <-g.geminiRefresh }()
	case <-ctx.Done():
		return googleTokens{}, ctx.Err()
	}
	previous := a.sealed
	if err := g.db.QueryRow(ctx, "SELECT sealed FROM live_gemini WHERE id=$1 AND (team_id IS NULL OR team_id=$2)", a.id, team).Scan(&a.sealed); err != nil {
		return googleTokens{}, err
	}
	if !bytes.Equal(previous, a.sealed) {
		return g.googleSession(a)
	}
	// Accounts created before migration 019 adopt the dashboard client on first refresh.
	client := tokens.Client
	if client == (GoogleOAuth{}) {
		var err error
		client, err = g.defaultClient(ctx)
		if err != nil {
			return googleTokens{}, googleDenied
		}
	}
	fresh, err := g.exchange(ctx, client, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.Refresh}})
	if err != nil {
		return googleTokens{}, err
	}
	sealed := g.sealGoogle(fresh, a.name, a.project)
	// Persist a rotated refresh token even if the client just disconnected.
	save, stop := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
	defer stop()
	tag, err := g.db.Exec(save, "UPDATE gemini_accounts SET sealed=$1 WHERE id=$2 AND sealed=$3", sealed, a.id, previous)
	if err != nil || tag.RowsAffected() != 1 {
		return googleTokens{}, googleDenied
	}
	return fresh, nil
}

func (g *gateway) askGemini(ctx context.Context, a geminiAccount, team int, body []byte) (*http.Response, error) {
	tokens, err := g.googleSession(a)
	if err != nil || !projectID.MatchString(a.project) {
		return nil, googleDenied
	}
	// Never use a configurable provider URL with a Google Cloud access token.
	target := "https://aiplatform.googleapis.com/v1beta1/projects/" + a.project + "/locations/global/endpoints/openapi/chat/completions"
	refresh := time.Until(tokens.Expiry) < time.Minute
	for {
		if refresh {
			tokens, err = g.refreshGoogle(ctx, a, team, tokens)
			if err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+tokens.Access)
		resp, err := g.client.Do(req)
		if err != nil || resp.StatusCode != 401 || refresh {
			return resp, err
		}
		resp.Body.Close()
		refresh = true
	}
}

// relayGemini walks the accounts in order. It moves on only before any output
// and only when an account is out of quota, refused or signed out. All attempts
// share the single reservation made by account. answer sends the reply.
func (g *gateway) relayGemini(w http.ResponseWriter, ctx context.Context, team int, body []byte, answer func(*http.Response) int) (status int) {
	last := 0
	for {
		var a geminiAccount
		err := g.db.QueryRow(ctx, `SELECT id,name,project,sealed FROM live_gemini
   WHERE id>$1 AND (team_id IS NULL OR team_id=$2) AND (blocked_until IS NULL OR blocked_until<=now())
   ORDER BY id LIMIT 1`, last, team).Scan(&a.id, &a.name, &a.project, &a.sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return failExchange(w, ctx, err)
		}
		last = a.id
		resp, err := g.askGemini(ctx, a, team, body)
		if err != nil {
			if errors.Is(err, googleDenied) {
				// A revoked account must not take the other ones down with it.
				note(w, "Gemini %s: sign-in failed, skipped", a.name)
				g.observe(a.account(), connectionEvent{Kind: "auth"}, time.Now().Add(refusedPause))
				continue
			}
			g.observe(a.account(), transportEvent(exchangeStatus(ctx, err)), time.Time{})
			return failExchange(w, ctx, err)
		}
		if g.setAside(w, a.account(), resp, func() time.Time { return geminiPause(resp.Header.Get("Retry-After"), time.Now()) }) {
			continue
		}
		defer g.finished(a.account(), resp, &status)
		defer resp.Body.Close()
		note(w, "via Gemini %s", a.name)
		return answer(resp)
	}
	var wait *int64
	if err := g.db.QueryRow(ctx, `SELECT ceil(extract(epoch FROM min(blocked_until)-now()))::bigint
 FROM live_gemini WHERE team_id IS NULL OR team_id=$1`, team).Scan(&wait); err != nil {
		return failExchange(w, ctx, err)
	}
	if wait == nil {
		fail(w, 503, "No Gemini account available")
		return 503
	}
	return allPaused(w, "Gemini accounts", *wait)
}

func geminiChat(payload map[string]json.RawMessage) ([]byte, error) {
	var id string
	if err := json.Unmarshal(payload["model"], &id); err != nil {
		return nil, err
	}
	id = strings.TrimPrefix(id, "google/")
	if !geminiModel.MatchString(id) {
		return nil, errors.New("invalid Gemini model")
	}
	payload["model"], _ = json.Marshal("google/" + id)
	delete(payload, "store")
	if err := adaptHistory(payload, history{dropReasoning: true, signed: signsCalls(id)}); err != nil {
		return nil, err
	}
	return json.Marshal(payload)
}
