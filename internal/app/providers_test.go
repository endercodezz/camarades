package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Exercise the real URLs and request shapes without any external traffic.
type providerTransport func(*http.Request) *http.Response

func (f providerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r), nil
}

func upstreamReply(status int, body string) *http.Response {
	h := make(http.Header)
	if strings.HasPrefix(body, "data:") {
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

type providerFixture struct {
	*testing.T
	db                 *postgres.DB
	handler            http.Handler
	admin, member, key string
	team, owner        int
}

func (f *providerFixture) request(method, path, token, body string, status int, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	f.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != status {
		f.Fatalf("%s %s: got %d, want %d", method, r.URL.Path, w.Code, status)
	}
	return w
}

func (f *providerFixture) create(kind, body string) int {
	f.Helper()
	w := f.request("POST", "/admin/"+kind, f.admin, body, 201)
	var result struct {
		ID            int
		Key, Password string
	}
	if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.ID == 0 {
		f.Fatal("invalid resource")
	}
	if result.Key != "" {
		f.key = result.Key
	}
	if result.Password != "" {
		var account struct{ Name string }
		_ = json.Unmarshal([]byte(body), &account)
		w = f.request("POST", "/auth/login", "", fmt.Sprintf(`{"name":%q,"password":%q}`, account.Name, result.Password), 200)
		var session struct{ Token string }
		if json.Unmarshal(w.Body.Bytes(), &session) != nil || session.Token == "" {
			f.Fatal("member sign-in failed")
		}
		f.member = session.Token
	}
	return result.ID
}

func testProviders(t *testing.T, db *postgres.DB, admin string) {
	f := providerFixture{T: t, db: db, admin: admin}
	var upstream providerTransport
	client := &http.Client{Transport: providerTransport(func(r *http.Request) *http.Response {
		if r.URL.Scheme != "https" || (r.URL.RawQuery != "" && r.URL.String() != antigravityBase+"/v1internal:streamGenerateContent?alt=sse") || r.Header.Get("Cookie") != "" {
			t.Fatal("unsafe provider request")
		}
		return upstream(r)
	})}
	o := Options{Master: "master"}
	f.handler = newHandler(db, o, true, client)
	f.team = f.create("teams", `{"name":"provider-team","daily":200}`)
	f.owner = f.create("accounts", fmt.Sprintf(`{"name":"provider-member","team":%d}`, f.team))
	f.create("keys", fmt.Sprintf(`{"name":"provider-key","account":%d,"daily":200}`, f.owner))

	for _, tc := range []struct {
		name, base, model, embedding string
	}{
		{"Mistral", "https://api.mistral.ai/v1", "mistral-small-latest", "mistral-embed"},
		{"DeepSeek", "https://api.deepseek.com", "deepseek-chat", ""},
		{"Reasoner", "https://api.deepseek.com", "deepseek-reasoner", ""},
		{"Muse", "https://api.meta.ai/v1", "muse-spark-1.3", ""},
		{"Gemini", "https://generativelanguage.googleapis.com/v1beta/openai", "gemini-flash", "gemini-embedding-001"},
	} {
		const deepReply = `{"reasoning_content":"private","content":"answer"}`
		const tools = `[{"id":"abc123xyz","type":"function","function":{"name":"weather","arguments":"{}"}}]`
		const toolReply = `{"tool_calls":` + tools + `}`
		message := deepReply
		if tc.name == "Mistral" {
			message = toolReply
		}
		if tc.name == "Gemini" || tc.name == "Muse" {
			message = `{"content":"answer"}`
		}
		reply := `{"choices":[{"message":` + message + `}],"usage":{"total_tokens":12}}`
		stream := "data: " + `{"choices":[{"delta":` + message + `,"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"
		code, claude := 200, false
		upstream = func(r *http.Request) *http.Response {
			if r.Header.Get("Authorization") != "Bearer fixture-key" {
				t.Fatal("wrong API key")
			}
			switch r.URL.String() {
			case tc.base + "/models":
				return upstreamReply(200, `{"data":[{"id":"`+tc.model+`"}]}`)
			case tc.base + "/embeddings":
				var input struct{ Model, Input string }
				if json.NewDecoder(r.Body).Decode(&input) != nil || input.Model != tc.embedding || input.Input != "hello" {
					t.Fatal("wrong embedding payload")
				}
				return upstreamReply(200, `{"data":[{"embedding":[0.25]}]}`)
			case tc.base + "/messages":
				b, _ := io.ReadAll(r.Body)
				if tc.name != "Muse" || r.Header.Get("Anthropic-Version") == "" || strings.Contains(string(b), "metadata") || strings.Contains(string(b), "top_k") ||
					strings.Contains(string(b), `"role":"system"`) || !strings.Contains(string(b), `"model":"muse-spark-1.3"`) {
					t.Fatal("wrong native Messages request")
				}
				return upstreamReply(200, `{"type":"message","content":[{"type":"text","text":"answer"}]}`)
			case tc.base + "/chat/completions":
				b, _ := io.ReadAll(r.Body)
				if claude {
					if tc.name == "Muse" || strings.Contains(string(b), "metadata") || !strings.Contains(string(b), `{"content":"rules","role":"system"}`) {
						t.Fatal("wrong translated request")
					}
					if strings.Contains(string(b), `"stream":true`) {
						if strings.Contains(string(b), "stream_options") == (tc.name == "Mistral") {
							t.Fatal("wrong stream options")
						}
						return upstreamReply(200, stream)
					}
					return upstreamReply(200, reply)
				}
				var input struct {
					Model  string
					Stream bool
					Tools  []json.RawMessage
				}
				if json.Unmarshal(b, &input) != nil || input.Model != tc.model {
					t.Fatal("incorrect upstream payload")
				}
				// Meta honors store, so the gateway's refusal must reach it. The others never see the field.
				if tc.name == "Muse" && !strings.Contains(string(b), `"store":false`) || tc.name != "Muse" && strings.Contains(string(b), "store") {
					t.Fatal("wrong store field")
				}
				if strings.HasPrefix(tc.model, "deepseek-") && strings.Contains(string(b), "reasoning_content") {
					t.Fatal("reasoning replayed")
				}
				if tc.name == "Mistral" && len(input.Tools) != 1 {
					t.Fatal("lost Mistral tools")
				}
				if code != 200 {
					return upstreamReply(code, `{"code":1001,"type":"auth_or_limit","message":"private prompt"}`)
				}
				if input.Stream {
					return upstreamReply(200, stream)
				}
				return upstreamReply(200, reply)
			default:
				t.Fatal("wrong provider endpoint")
				return nil
			}
		}
		provider := f.create("providers", fmt.Sprintf(`{"name":%q,"base":%q,"protocol":"openai","secret":"fixture-key","consent":true}`, tc.name, tc.base))
		models := f.request("POST", fmt.Sprintf("/admin/providers/%d/models", provider), admin, "", 200)
		if !strings.Contains(models.Body.String(), tc.model) {
			t.Fatal("missing model")
		}
		f.create("models", fmt.Sprintf(`{"name":%q,"team":%d,"upstream":%q,"provider":%d}`, tc.name, f.team, tc.model, provider))
		for _, sse := range []bool{false, true} {
			extra := ""
			if tc.name == "Mistral" {
				extra = `,"tools":[{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}]`
			}
			history := `{"role":"user","content":"hello"}`
			if strings.HasPrefix(tc.model, "deepseek-") {
				history = `{"role":"assistant","content":"old","reasoning_content":"private"},` + history
			}
			body := fmt.Sprintf(`{"model":%q,"messages":[%s],"stream":%t,"store":true%s}`, tc.name, history, sse, extra)
			w := f.request("POST", "/v1/chat/completions", f.key, body, 200)
			if sse && (!w.Flushed || w.Body.String() != stream) || !sse && w.Body.String() != reply {
				t.Fatalf("%s: incomplete response", tc.name)
			}
			if !sse && tc.name == "Mistral" {
				for _, code = range []int{401, 429} {
					f.request("POST", "/v1/chat/completions", f.key, body, code)
					var detail string
					if err := db.QueryRow(t.Context(), "SELECT detail FROM requests WHERE model='Mistral' AND status=$1 ORDER BY id DESC LIMIT 1", code).Scan(&detail); err != nil || !strings.Contains(detail, fmt.Sprintf("HTTP %d 1001 auth_or_limit", code)) || strings.Contains(detail, "private") {
						t.Fatal("unsafe or missing Mistral error", err)
					}
				}
				code = 200
			}
		}
		// The same key serves Anthropic clients such as Claude Code.
		claude = true
		for _, sse := range []bool{false, true} {
			w := f.request("POST", "/v1/messages", f.key, fmt.Sprintf(`{"model":%q,"max_tokens":9,"top_k":1,"stream":%t,"metadata":{"user_id":"private"},"context_management":{"edits":[]},
 "messages":[{"role":"user","content":"hello"},{"role":"system","content":"rules"}]}`, tc.name, sse), 200)
			want := `"text":"answer"`
			if tc.name == "Mistral" {
				want = `"name":"weather"`
			}
			if s := w.Body.String(); !strings.Contains(s, want) || sse && tc.name != "Muse" && (!w.Flushed || !strings.Contains(s, "event: message_stop\n")) {
				t.Fatalf("%s: wrong Messages answer", tc.name)
			}
		}
		if tc.name != "Muse" {
			f.request("POST", "/v1/messages/count_tokens", f.key, fmt.Sprintf(`{"model":%q,"messages":[]}`, tc.name), 404)
		}
		if tc.embedding != "" {
			embedding := tc.name + "-embedding"
			f.create("models", fmt.Sprintf(`{"name":%q,"provider":%d,"team":%d,"upstream":%q}`, embedding, provider, f.team, tc.embedding))
			w := f.request("POST", "/v1/embeddings", f.key, fmt.Sprintf(`{"model":%q,"input":"hello"}`, embedding), 200)
			if !strings.Contains(w.Body.String(), "0.25") {
				t.Fatal("missing embedding")
			}
		}
	}
	f.request("POST", "/v1/fim/completions", f.key, "{}", 404)
	f.request("POST", "/me/providers/check", f.member, `{"base":"https://api.mistral.ai/v1","secret":"fixture-key"}`, 400)
	f.testGemini(&upstream)
	f.testAntigravity(&upstream)
	t.Run("HTTPS contracts", func(t *testing.T) { testProviderContracts(t, f) })
}
