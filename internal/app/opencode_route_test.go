package app

import (
	"camarades/internal/adapter/postgres"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOpenCodeSession(t *testing.T) {
	r := httptest.NewRequest("POST", "/v1/responses", nil)
	a, b := sessionFor(r, 7), sessionFor(r, 7)
	if a != b || !strings.HasPrefix(a, "ses_") || a == sessionFor(r, 8) || !openCodeSession.MatchString(a) {
		t.Fatal("derived session not stable: ", a)
	}
	r.Header.Set("X-Opencode-Session", "ses_client")
	if sessionFor(r, 7) != "ses_client" {
		t.Fatal("client session ignored")
	}
	r.Header.Set("X-Opencode-Session", "bad value\n")
	if sessionFor(r, 7) != a {
		t.Fatal("invalid client session forwarded")
	}
	now := time.Unix(1000, 0)
	if openCodePause("", now) != now.Add(30*time.Minute) || openCodePause("5", now) != now.Add(time.Minute) || openCodePause("99999999", now) != now.Add(7*24*time.Hour) {
		t.Fatal("pause bounds")
	}
}

func testOpenCodeRoute(t *testing.T, db *postgres.DB, call func(method, path, token, body string, status int) string, admin string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	limited := map[string]bool{"Bearer first-key": true}
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization")+" "+r.URL.Path)
		stop := limited[r.Header.Get("Authorization")]
		mu.Unlock()
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "camarades/") || !strings.HasPrefix(r.Header.Get("X-Opencode-Session"), "ses_") || r.Header.Get("X-Api-Key") != "" {
			t.Error("unexpected OpenCode headers")
		}
		if stop {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			return
		}
		switch r.URL.Path {
		case "/go/openai/v1/chat/completions":
			fmt.Fprint(w, `{"object":"chat.completion","choices":[]}`)
		case "/go/openai/v1/responses":
			fmt.Fprint(w, `{"object":"response"}`)
		case "/go/anthropic/v1/messages":
			if r.Header.Get("Anthropic-Version") == "" {
				t.Error("no Anthropic-Version")
			}
			fmt.Fprint(w, `{"type":"message"}`)
		default:
			t.Error("unexpected path ", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	base := up.URL + "/go"
	var first, second struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/providers", admin, fmt.Sprintf(`{"name":"OpenCode A","protocol":"opencode","base":%q,"secret":"first-key","consent":true}`, base), 201)), &first)
	json.Unmarshal([]byte(call("POST", "/admin/providers", admin, fmt.Sprintf(`{"name":"OpenCode B","protocol":"opencode","base":%q,"secret":"second-key","consent":true}`, base), 201)), &second)
	// An account of another plan never stands in.
	call("POST", "/admin/providers", admin, fmt.Sprintf(`{"name":"OpenCode Zen","protocol":"opencode","base":%q,"secret":"zen-key","consent":true}`, up.URL+"/zen"), 201)
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"kimi","upstream":"kimi-k3","provider":%d}`, first.ID), 201)
	var account struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, `{"name":"opencode-user","role":"user"}`, 201)), &account)
	var key struct{ Key string }
	if json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"oc","daily":50,"account":%d}`, account.ID), 201)), &key) != nil || key.Key == "" {
		t.Fatal("no key")
	}
	block, _ := aes.NewCipher(digest("master"))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	g := gateway{db: db, vault: vault, client: up.Client()}
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key.Key)
		w := httptest.NewRecorder()
		g.forward(w, r)
		return w
	}
	// The first account is out of quota: the request moves to the second one.
	if w := post("/chat/completions", `{"model":"kimi","messages":[{"role":"user","content":"hi"}]}`); w.Code != 200 || !strings.Contains(w.Body.String(), "chat.completion") {
		t.Fatalf("chat %d: %s", w.Code, w.Body.String())
	}
	var paused bool
	if err := db.QueryRow(t.Context(), "SELECT blocked_until>now()+interval '9 minutes' FROM providers WHERE id=$1", first.ID).Scan(&paused); err != nil || !paused {
		t.Fatal("first account not paused", err)
	}
	if w := post("/responses", `{"model":"kimi","input":"hi"}`); w.Code != 200 || !strings.Contains(w.Body.String(), "response") {
		t.Fatalf("responses %d: %s", w.Code, w.Body.String())
	}
	if w := post("/messages", `{"model":"kimi","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`); w.Code != 200 || !strings.Contains(w.Body.String(), "message") {
		t.Fatalf("messages %d: %s", w.Code, w.Body.String())
	}
	mu.Lock()
	want := []string{"Bearer first-key /go/openai/v1/chat/completions", "Bearer second-key /go/openai/v1/chat/completions",
		"Bearer second-key /go/openai/v1/responses", "Bearer second-key /go/anthropic/v1/messages"}
	if strings.Join(seen, "|") != strings.Join(want, "|") {
		t.Fatal("route order: ", seen)
	}
	limited["Bearer second-key"] = true
	mu.Unlock()
	// Every account of the plan is paused now: the client learns when to retry.
	w := post("/responses", `{"model":"kimi","input":"hi"}`)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "All OpenCode accounts are paused") {
		t.Fatalf("paused %d: %s", w.Code, w.Body.String())
	}
	var used int
	if err := db.QueryRow(t.Context(), "SELECT used FROM models WHERE name='kimi'").Scan(&used); err != nil || used != 4 {
		t.Fatal("quota charged per request: ", used, err)
	}
	var detail string
	if err := db.QueryRow(t.Context(), "SELECT detail FROM requests WHERE model='kimi' ORDER BY id LIMIT 1").Scan(&detail); err != nil ||
		!strings.Contains(detail, "OpenCode OpenCode A: limit reached, switched") || strings.Contains(detail, "key") {
		t.Fatal("log detail: ", detail, err)
	}
}
