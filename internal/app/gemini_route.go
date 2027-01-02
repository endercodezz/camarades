package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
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
	// Never use a configurable provider URL with a Google Cloud access token.
	target := "https://aiplatform.googleapis.com/v1beta1/projects/" + a.project + "/locations/global/endpoints/openapi/chat/completions"
	return g.withGoogle(ctx, a, team, func(access string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "POST", target, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+access)
		return g.client.Do(req)
	})
}

// withGoogle calls Google with the account's access token. It refreshes the
// token once: before the call when it is about to expire, or after a 401.
func (g *gateway) withGoogle(ctx context.Context, a geminiAccount, team int, call func(access string) (*http.Response, error)) (*http.Response, error) {
	tokens, err := g.googleSession(a)
	if err != nil || !projectID.MatchString(a.project) {
		return nil, googleDenied
	}
	refresh := time.Until(tokens.Expiry) < time.Minute
	for {
		if refresh {
			tokens, err = g.refreshGoogle(ctx, a, team, tokens)
			if err != nil {
				return nil, err
			}
		}
		resp, err := call(tokens.Access)
		if err != nil || resp.StatusCode != 401 || refresh {
			return resp, err
		}
		resp.Body.Close()
		refresh = true
	}
}

// googleCall is one client request to a kind of Google account.
type googleCall struct {
	kind, label string
	// model is set when the accounts have separate limits per model.
	model  string
	ask    func(context.Context, geminiAccount) (*http.Response, error)
	answer func(*http.Response) int
}

// relayGemini walks the accounts in order. It moves on only before any output
// and only when an account is out of quota, refused or signed out. All attempts
// share the single reservation made by account. answer sends the reply.
func (g *gateway) relayGemini(w http.ResponseWriter, ctx context.Context, team int, c googleCall) (status int) {
	last := 0
	for {
		var a geminiAccount
		err := g.db.QueryRow(ctx, `SELECT id,name,project,sealed FROM live_gemini
   WHERE id>$1 AND (team_id IS NULL OR team_id=$2) AND (blocked_until IS NULL OR blocked_until<=now())
   AND kind=$3 AND coalesce((paused_models->>$4)::timestamptz<=now(),true)
   ORDER BY id LIMIT 1`, last, team, c.kind, c.model).Scan(&a.id, &a.name, &a.project, &a.sealed)
		if errors.Is(err, pgx.ErrNoRows) {
			break
		}
		if err != nil {
			return failExchange(w, ctx, err)
		}
		last = a.id
		resp, err := c.ask(ctx, a)
		if err != nil {
			if errors.Is(err, googleDenied) {
				// A revoked account must not take the other ones down with it.
				note(w, "%s %s: sign-in failed, skipped", c.label, a.name)
				g.observe(a.account(), connectionEvent{Kind: "auth"}, time.Now().Add(refusedPause))
				continue
			}
			g.observe(a.account(), transportEvent(exchangeStatus(ctx, err)), time.Time{})
			return failExchange(w, ctx, err)
		}
		if resp.StatusCode == 429 && c.model != "" {
			resp.Body.Close()
			note(w, "%s %s: limit reached, switched", c.label, a.name)
			g.pauseModel(a, c.model, resp.Header.Get("Retry-After"))
			continue
		}
		if g.setAside(w, a.account(), resp, func() time.Time { return geminiPause(resp.Header.Get("Retry-After"), time.Now()) }) {
			continue
		}
		defer g.finished(a.account(), resp, &status)
		defer resp.Body.Close()
		note(w, "via %s %s", c.label, a.name)
		return c.answer(resp)
	}
	var wait *int64
	if err := g.db.QueryRow(ctx, `SELECT ceil(extract(epoch FROM min(greatest(blocked_until,(paused_models->>$3)::timestamptz))-now()))::bigint
 FROM live_gemini WHERE (team_id IS NULL OR team_id=$1) AND kind=$2`, team, c.kind, c.model).Scan(&wait); err != nil {
		return failExchange(w, ctx, err)
	}
	if wait == nil {
		fail(w, 503, "No "+c.label+" account available")
		return 503
	}
	return allPaused(w, c.label+" accounts", *wait)
}

// pauseModel rests one model of a subscription; its other models keep working.
func (g *gateway) pauseModel(a geminiAccount, model, retry string) {
	until := geminiPause(retry, time.Now())
	g.observe(a.account(), connectionEvent{Kind: "limit", HTTP: 429, RetryAt: &until}, time.Time{})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := g.db.Exec(ctx, "UPDATE gemini_accounts SET paused_models=paused_models||jsonb_build_object($1::text,$2::timestamptz) WHERE id=$3", model, until, a.id); err != nil {
		log.Printf("could not pause a model of account %d", a.id)
	}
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
