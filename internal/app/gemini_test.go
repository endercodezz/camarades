package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGoogleSettings(t *testing.T) {
	for _, base := range []string{"http://public.test", "https://user@host", "https://host?key=value", "https://host/other"} {
		if (GoogleOAuth{"id", "secret", base + googleCallback}).configured() {
			t.Fatal("unsafe OAuth redirect")
		}
	}
	now := time.Now().UTC().Truncate(time.Second)
	if geminiPause(now.Add(time.Hour).Format(http.TimeFormat), now) != now.Add(time.Hour) || geminiPause("", now) != now.Add(time.Minute) {
		t.Fatal("wrong pause interval")
	}
}

func (f *providerFixture) testGemini(upstream *providerTransport) {
	const chat = "/v1/chat/completions"
	const body = `{"model":"oauth","messages":[{"role":"user","content":"hello"}]}`
	const sse = "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	var verifier string
	var attempts []string
	refreshes := 0
	limited := false
	revoked := false
	*upstream = func(r *http.Request) *http.Response {
		if r.URL.String() == "https://oauth2.googleapis.com/token" {
			if err := r.ParseForm(); err != nil {
				f.Fatal(err)
			}
			expected := "test-secret"
			if r.Form.Get("code") == "shared" || r.Form.Get("grant_type") == "refresh_token" {
				expected = "member-secret"
			}
			if r.Form.Get("client_secret") != expected || r.Form.Get("client_id") != "test-client" {
				f.Fatal("wrong OAuth client")
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshes++
				if r.Form.Get("refresh_token") != "refresh-shared" {
					f.Fatal("missing refresh token")
				}
				if revoked {
					return upstreamReply(400, `{"error":"invalid_grant"}`)
				}
				return upstreamReply(200, `{"access_token":"fresh","expires_in":3600}`)
			}
			if r.Form.Get("code_verifier") != verifier || r.Form.Get("redirect_uri") != "https://gateway.test/auth/gemini/callback" {
				f.Fatal("wrong PKCE or redirect")
			}
			code := r.Form.Get("code")
			return upstreamReply(200, fmt.Sprintf(`{"access_token":"access-%s","refresh_token":"refresh-%s","expires_in":3600}`, code, code))
		}
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		attempts = append(attempts, token)
		project := "team-project"
		if token == "access-admin" {
			project = "admin-project"
		}
		if r.URL.String() != "https://aiplatform.googleapis.com/v1beta1/projects/"+project+"/locations/global/endpoints/openapi/chat/completions" {
			f.Fatal("wrong Vertex destination")
		}
		b, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(b), `"model":"google/gemini-flash"`) {
			f.Fatal("model alias not resolved")
		}
		if token == "access-admin" || limited {
			resp := upstreamReply(429, "private")
			resp.Header.Set("Retry-After", "180")
			return resp
		}
		if token == "access-shared" || revoked {
			return upstreamReply(401, "private")
		}
		if token != "fresh" {
			f.Fatal("wrong account")
		}
		if strings.Contains(string(b), `"stream":true`) {
			return upstreamReply(200, sse)
		}
		return upstreamReply(200, `{"choices":[{"message":{"content":"hi"}}]}`)
	}
	login := func(path, token, name, project string) int {
		f.Helper()
		input := fmt.Sprintf(`{"name":%q,"project":%q,"consent":true}`, name, project)
		f.request("POST", path, token, strings.Replace(input, "true", "false", 1), 400)
		if name == "shared" {
			input = strings.TrimSuffix(input, "}") + `,"client":{"clientID":"test-client","clientSecret":"member-secret","redirectURI":"https://gateway.test/auth/gemini/callback"}}`
		}
		w := f.request("POST", path, token, input, 200)
		var link struct{ URL string }
		if json.Unmarshal(w.Body.Bytes(), &link) != nil || strings.Contains(link.URL, "secret") {
			f.Fatal("unsafe authorization link")
		}
		u, err := url.Parse(link.URL)
		if err != nil || u.Host != "accounts.google.com" || u.Query().Get("state") == "" || u.Query().Get("access_type") != "offline" {
			f.Fatal("invalid authorization link")
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteLaxMode {
			f.Fatal("invalid verifier cookie")
		}
		verifier = cookies[0].Value
		if u.Query().Get("code_challenge") != base64.RawURLEncoding.EncodeToString(digest(verifier)) {
			f.Fatal("wrong code challenge")
		}
		callback := googleCallback + "?code=" + name + "&state=" + u.Query().Get("state")
		f.request("GET", callback, "", "", 400)
		f.request("GET", callback+"x", "", "", 400, cookies...)
		w = f.request("GET", callback, "", "", 303, cookies...)
		if w.Header().Get("Location") != "/#gemini-connected" {
			f.Fatal("unsafe callback location")
		}
		f.request("GET", callback, "", "", 400, cookies...)
		var id int
		var sealed []byte
		if err := f.db.QueryRow(f.Context(), "SELECT id,sealed FROM gemini_accounts WHERE name=$1 AND consented IS NOT NULL", name).Scan(&id, &sealed); err != nil || strings.Contains(string(sealed), "access-") || strings.Contains(string(sealed), "refresh-") || strings.Contains(string(sealed), "secret") {
			f.Fatal("credentials not encrypted", err)
		}
		return id
	}
	f.request("POST", "/admin/gemini/login", f.member, "{}", 401)
	f.request("POST", "/me/gemini/login", f.admin, "{}", 401)
	f.request("POST", "/admin/gemini/login", f.admin, `{"name":"bad","project":"../other","consent":true}`, 400)
	const config = "/admin/gemini/client"
	const settings = `{"client":{"clientID":"test-client","clientSecret":"test-secret","redirectURI":"https://gateway.test/auth/gemini/callback"},"consent":true}`
	f.request("POST", "/me/gemini/login", f.member, `{"name":"member","project":"team-project","consent":true}`, 503)
	f.request("POST", config, f.member, settings, 401)
	f.request("POST", config, f.admin, strings.Replace(settings, "true", "false", 1), 400)
	f.request("POST", config, f.admin, strings.Replace(settings, "https:", "http:", 1), 400)
	f.request("POST", config, f.admin, settings, 204)
	first := login("/admin/gemini/login", f.admin, "admin", "admin-project")
	shared := login("/me/gemini/login", f.member, "shared", "team-project")
	f.request("POST", config, f.admin, strings.Replace(settings, "test-secret", "rotated", 1), 204)
	var provider int
	if err := f.db.QueryRow(f.Context(), "SELECT id FROM providers WHERE protocol='gemini'").Scan(&provider); err != nil {
		f.Fatal(err)
	}
	f.create("models", fmt.Sprintf(`{"name":"oauth","team":%d,"provider":%d,"upstream":"gemini-flash"}`, f.team, provider))
	for _, w := range []*httptest.ResponseRecorder{f.request("GET", "/admin/state", f.admin, "", 200), f.request("GET", "/me", f.member, "", 200)} {
		if !strings.Contains(w.Body.String(), "team-project") || strings.Contains(w.Body.String(), "refresh-shared") || strings.Contains(w.Body.String(), "access-admin") {
			f.Fatal("wrong account summary")
		}
	}
	adminPath := "/admin/gemini/" + strconv.Itoa(first)
	sharedPath := "/admin/gemini/" + strconv.Itoa(shared)
	f.request("PATCH", adminPath, f.admin, `{"enabled":false}`, 204)
	f.request("POST", chat, f.key, body, 503)
	f.request("POST", "/v1/embeddings", f.key, body, 404)
	f.request("POST", sharedPath+"/approve", f.member, "", 401)
	f.request("POST", sharedPath+"/approve", f.admin, "", 204)
	f.request("POST", sharedPath+"/approve", f.admin, "", 404)
	// The same published model in another team cannot use the member's credentials.
	f.create("models", fmt.Sprintf(`{"name":"oauth","team":1,"provider":%d,"upstream":"gemini-flash"}`, provider))
	teamKey := f.key
	f.create("keys", `{"name":"other-team-oauth","account":1000,"daily":20}`)
	f.request("POST", chat, f.key, body, 503)
	f.key = teamKey
	if len(attempts) != 0 {
		f.Fatal("unapproved, disabled or cross-team account used")
	}
	f.request("PATCH", adminPath, f.admin, `{"enabled":true}`, 204)
	usage := func() [3]int {
		var counts [3]int
		if err := f.db.QueryRow(f.Context(), `SELECT k.used,t.used,m.used FROM api_keys k JOIN team t ON t.id=k.team_id
  JOIN models m ON m.team_id=t.id WHERE k.digest=$1 AND m.name='oauth'`, digest(f.key)).Scan(&counts[0], &counts[1], &counts[2]); err != nil {
			f.Fatal(err)
		}
		return counts
	}
	before := usage()
	w := f.request("POST", chat, f.key, `{"model":"oauth","messages":[],"stream":true}`, 200)
	if !w.Flushed || w.Body.String() != sse || strings.Join(attempts, ",") != "access-admin,access-shared,fresh" || refreshes != 1 {
		f.Fatal("switch/refresh/SSE failed")
	}
	after := usage()
	for i, n := range before {
		if after[i] != n+1 {
			f.Fatal("retry charged twice")
		}
	}
	f.request("POST", chat, f.key, body, 200)
	if refreshes != 1 || len(attempts) != 4 {
		f.Fatal("refresh not saved or pause ignored")
	}
	for _, stream := range []string{"false", "true"} {
		w = f.request("POST", "/v1/messages", f.key, `{"model":"oauth","max_tokens":9,"stream":`+stream+`,"messages":[{"role":"user","content":"hello"}]}`, 200)
		if s := w.Body.String(); !strings.Contains(s, `"text":"hi"`) || stream == "true" && !strings.Contains(s, "event: message_stop\n") {
			f.Fatal("wrong Messages answer")
		}
	}
	limited = true
	if f.request("POST", chat, f.key, body, 429).Header().Get("Retry-After") == "" {
		f.Fatal("no pause interval")
	}
	// Simulate cooldown expiry followed by revocation at the OAuth server.
	if _, err := f.db.Exec(f.Context(), "UPDATE gemini_accounts SET blocked_until=NULL WHERE id=$1", shared); err != nil {
		f.Fatal(err)
	}
	limited, revoked = false, true
	beforeRevoke := len(attempts)
	f.request("POST", chat, f.key, body, 429)
	f.request("POST", chat, f.key, body, 429)
	if len(attempts) != beforeRevoke+1 || refreshes != 2 {
		f.Fatal("revoked account retried or refresh skipped")
	}
	var kind string
	if err := f.db.QueryRow(f.Context(), "SELECT diagnostic->>'kind' FROM gemini_accounts WHERE id=$1", shared).Scan(&kind); err != nil || kind != "auth" {
		f.Fatal("missing OAuth refusal", kind, err)
	}
	f.request("DELETE", "/me/gemini/"+strconv.Itoa(first), f.member, "", 404)
	f.request("DELETE", "/me/gemini/"+strconv.Itoa(shared), f.member, "", 204)
	f.request("DELETE", adminPath, f.admin, "", 204)
	f.request("POST", chat, f.key, body, 503)
}

func TestGeminiCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	block, _ := aes.NewCipher(make([]byte, 32))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	called := false
	g := gateway{vault: vault, client: &http.Client{Transport: providerTransport(func(r *http.Request) *http.Response {
		called = true
		cancel()
		if r.Context().Err() == nil {
			t.Fatal("provider request lost cancellation")
		}
		return upstreamReply(200, "")
	})}}
	a := geminiAccount{name: "account", project: "test-project"}
	a.sealed = g.sealGoogle(googleTokens{"token", "refresh", time.Now().Add(time.Hour), GoogleOAuth{}}, a.name, a.project)
	resp, err := g.askGemini(ctx, a, 1, nil)
	if resp != nil {
		resp.Body.Close()
	}
	if !called || err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal("request did not reach provider", err)
	}
}
