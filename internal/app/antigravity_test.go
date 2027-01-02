package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestRetryDelay(t *testing.T) {
	const body = `{"error":{"code":429,"details":[{"@type":"x"},{"@type":"type.googleapis.com/google.rpc.RetryInfo","retryDelay":"90.5s"}]}}`
	if retryDelay([]byte(body)) != 91 || retryDelay([]byte("["+body+"]")) != 91 || retryDelay([]byte(`{}`)) != 0 {
		t.Fatal("wrong delay")
	}
}

func (f *providerFixture) testAntigravity(upstream *providerTransport) {
	const chat = "/v1/chat/completions"
	const answer = "data: {\"response\":{\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":3,\"candidatesTokenCount\":2}}}\n\n"
	var verifier string
	var attempts []string
	calls, limited := 0, ""
	*upstream = func(r *http.Request) *http.Response {
		calls++
		b, _ := io.ReadAll(r.Body)
		switch r.URL.String() {
		case "https://oauth2.googleapis.com/token":
			form, _ := url.ParseQuery(string(b))
			if form.Get("client_id") != antigravityClientID || form.Get("client_secret") != antigravityClientSecret {
				f.Fatal("wrong OAuth client")
			}
			switch {
			case form.Get("code") == "code-1" && len(form.Get("code_verifier")) > 40 && form.Get("redirect_uri") == antigravityRedirect:
				verifier = form.Get("code_verifier")
				return upstreamReply(200, `{"access_token":"agy-admin","refresh_token":"agy-refresh-admin","expires_in":3600}`)
			case form.Get("refresh_token") == "agy-refresh-member":
				return upstreamReply(200, `{"access_token":"agy-member","expires_in":3600}`)
			}
			return upstreamReply(400, `{"error":"private"}`)
		case antigravityLoad:
			return upstreamReply(200, `{"allowedTiers":[{"id":"standard-tier","isDefault":true}]}`)
		case antigravityBase + "/v1internal:onboardUser":
			if !strings.Contains(string(b), "standard-tier") {
				f.Fatal("wrong tier")
			}
			return upstreamReply(200, `{"done":true,"response":{"cloudaicompanionProject":{"id":"agy-project-1"}}}`)
		case antigravityBase + "/v1internal:fetchAvailableModels":
			return upstreamReply(200, `{"models":{"gemini-3-pro":{},"claude-sonnet-4-6":{}}}`)
		case antigravityBase + "/v1internal:streamGenerateContent?alt=sse":
			token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			attempts = append(attempts, token)
			if !strings.HasPrefix(r.Header.Get("User-Agent"), "antigravity/") || !strings.Contains(string(b), `"project":"agy-project-`) {
				f.Fatal("wrong request")
			}
			if limited != "" && strings.Contains(string(b), limited) && token == "agy-admin" {
				return upstreamReply(429, `{"error":{"message":"private","details":[{"retryDelay":"7200s"}]}}`)
			}
			return upstreamReply(200, answer)
		}
		f.Fatal("unexpected request")
		return nil
	}

	f.request("POST", "/admin/antigravity/login", f.member, `{"consent":true}`, 401)
	f.request("POST", "/me/antigravity/login", f.admin, `{"consent":true}`, 401)
	f.request("POST", "/admin/antigravity/login", f.admin, `{"consent":false}`, 400)
	f.request("POST", "/me/antigravity/import", f.member, `{"name":"m","auth":{"refresh_token":"agy-refresh-member"}}`, 400)
	f.request("POST", "/me/antigravity/import", f.member, `{"name":"m","consent":true,"auth":{}}`, 400)
	var link struct{ URL, Ticket string }
	w := f.request("POST", "/admin/antigravity/login", f.admin, `{"consent":true}`, 200)
	if json.Unmarshal(w.Body.Bytes(), &link) != nil || strings.Contains(link.URL, antigravityClientSecret) {
		f.Fatal("unsafe sign-in link")
	}
	u, _ := url.Parse(link.URL)
	finish := func(state string) string {
		return fmt.Sprintf(`{"name":"agy admin","consent":true,"ticket":%q,"callback":"%s?code=code-1&state=%s"}`, link.Ticket, antigravityRedirect, state)
	}
	f.request("POST", "/admin/antigravity/import", f.admin, finish("other"), 400)
	// Another session cannot finish this sign-in.
	f.request("POST", "/me/antigravity/import", f.member, finish(u.Query().Get("state")), 400)
	if calls != 0 {
		f.Fatal("Google contacted before the checks")
	}
	f.request("POST", "/admin/antigravity/import", f.admin, finish(u.Query().Get("state")), 201)
	if verifier == "" || strings.Contains(link.Ticket, verifier) {
		f.Fatal("verifier exposed")
	}
	f.request("POST", "/me/antigravity/import", f.member, `{"name":"bad","consent":true,"auth":{"refresh_token":"unknown"}}`, 502)
	w = f.request("POST", "/me/antigravity/import", f.member, `{"name":"agy member","consent":true,"auth":{"type":"antigravity","refresh_token":"agy-refresh-member","project_id":"agy-project-2"}}`, 201)
	var shared struct{ ID int }
	_ = json.Unmarshal(w.Body.Bytes(), &shared)
	for path, token := range map[string]string{"/admin/state": f.admin, "/me": f.member} {
		if s := f.request("GET", path, token, "", 200).Body.String(); !strings.Contains(s, "agy-project-2") || strings.Contains(s, "agy-refresh") {
			f.Fatal("wrong account summary")
		}
	}
	var leaked bool
	if err := f.db.QueryRow(f.Context(), "SELECT bool_or(position('agy-refresh'::bytea IN sealed)>0) FROM gemini_accounts").Scan(&leaked); err != nil || leaked {
		f.Fatal("credentials not encrypted", err)
	}

	var provider int
	if err := f.db.QueryRow(f.Context(), "SELECT id FROM providers WHERE protocol='antigravity'").Scan(&provider); err != nil {
		f.Fatal(err)
	}
	if s := f.request("POST", fmt.Sprintf("/admin/providers/%d/models", provider), f.admin, "", 200).Body.String(); !strings.Contains(s, "gemini-3-pro") || !strings.Contains(s, "claude-sonnet-4-6") {
		f.Fatal("missing models")
	}
	for _, m := range []string{"gemini-3-pro", "claude-sonnet-4-6"} {
		f.create("models", fmt.Sprintf(`{"name":"agy-%s","team":%d,"provider":%d,"upstream":%q}`, m, f.team, provider, m))
	}
	ask := func(path, model string, stream bool, status int) string {
		f.Helper()
		w := f.request("POST", path, f.key, fmt.Sprintf(`{"model":"agy-%s","max_tokens":9,"stream":%t,"messages":[{"role":"user","content":"hello"}]}`, model, stream), status)
		if status == 200 && stream != w.Flushed {
			f.Fatal("wrong streaming")
		}
		if status == 429 && w.Header().Get("Retry-After") == "" {
			f.Fatal("no pause interval")
		}
		return w.Body.String()
	}
	for _, stream := range []bool{false, true} {
		if s := ask(chat, "gemini-3-pro", stream, 200); !strings.Contains(s, `"content":"hi"`) || stream && !strings.HasSuffix(s, "data: [DONE]\n\n") {
			f.Fatal("wrong chat answer", s)
		}
		if s := ask("/v1/messages", "gemini-3-pro", stream, 200); !strings.Contains(s, `"text":"hi"`) || stream && !strings.Contains(s, "event: message_stop\n") {
			f.Fatal("wrong Messages answer", s)
		}
	}
	f.request("POST", "/v1/embeddings", f.key, `{"model":"agy-gemini-3-pro","input":"x"}`, 404)
	// One model ran out: nobody else may serve until the member is approved.
	limited = "gemini-3-pro"
	ask(chat, "gemini-3-pro", false, 429)
	if strings.Contains(strings.Join(attempts, ","), "agy-member") {
		f.Fatal("unapproved account used")
	}
	before := len(attempts)
	ask(chat, "gemini-3-pro", false, 429)
	if len(attempts) != before {
		f.Fatal("paused model asked again")
	}
	ask(chat, "claude-sonnet-4-6", false, 200)
	f.request("POST", "/admin/gemini/"+strconv.Itoa(shared.ID)+"/approve", f.admin, "", 204)
	ask(chat, "gemini-3-pro", false, 200)
	if last := attempts[len(attempts)-1]; last != "agy-member" {
		f.Fatal("did not switch", last)
	}
	f.request("DELETE", "/me/gemini/"+strconv.Itoa(shared.ID), f.member, "", 204)
	ask(chat, "gemini-3-pro", false, 429)
}
