package app

import (
	"camarades/internal/adapter/postgres"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAdminBoundary(t *testing.T) {
	h := New(nil, "admin", "master", "")
	for _, path := range []string{"/admin/state", "/admin/keys", "/", "/v1/models"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 401 && !(path == "/" && w.Code == 404) {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}
func TestProviderURL(t *testing.T) {
	for _, s := range []string{"http://a", "https://user@a", "https://a?key=x", "https://a/../b", "https://a#x", ""} {
		if validBase(s) {
			t.Errorf("accepted %s", s)
		}
	}
	if !validBase("https://example.com/v1") {
		t.Fatal("valid URL rejected")
	}
}

func TestStreaming(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	g := gateway{client: up.Client()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), "POST", up.URL, nil)
		g.relay(w, req)
	}))
	defer server.Close()
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b := make([]byte, 9)
	if _, err = io.ReadFull(resp.Body, b); err != nil || string(b) != "data: 1\n\n" {
		t.Fatal(err)
	}
	close(release)
	tail, err := io.ReadAll(resp.Body)
	if err != nil || string(tail) != "data: [DONE]\n\n" {
		t.Fatal(err)
	}
}

// Run only against an empty disposable PostgreSQL database.
func TestGateway(t *testing.T) {
	password := os.Getenv("CAMARADES_TEST_PASSWORD")
	if password == "" {
		t.Skip("no disposable database")
	}
	db, err := postgres.New(context.Background(), password)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer provider-secret" || r.Header.Get("Cookie") != "" || r.URL.Path != "/v1/chat/completions" {
			t.Error("credential or path isolation")
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer up.Close()
	// Trust only this ephemeral TLS certificate in the test process.
	h := newHandler(db, "admin", "master", "", up.Client())
	call := func(method, path, token, body string, status int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Cookie", "private")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("%s got %d want %d: %s", path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	create := func(kind, body string) string { return call("POST", "/admin/"+kind, "admin", body, 201) }
	create("providers", fmt.Sprintf(`{"name":"local","base":"%s/v1","protocol":"openai","secret":"provider-secret"}`, up.URL))
	create("models", `{"name":"demo","provider":1}`)
	create("accounts", `{"name":"dev","password":"test-only-example","role":"user"}`)
	create("teams", `{"name":"other","daily":99}`)
	create("models", `{"name":"isolated","team":2,"provider":1}`)
	call("POST", "/auth/login", "", `{"name":"dev","password":"wrong"}`, 401)
	var session struct{ Token string }
	if json.Unmarshal([]byte(call("POST", "/auth/login", "", `{"name":"dev","password":"test-only-example"}`, 200)), &session) != nil || session.Token == "" {
		t.Fatal("no session")
	}
	call("GET", "/admin/state", session.Token, "", 401)
	testChatGPT(t, db, h, session.Token)
	var k struct{ Key string }
	if err = json.Unmarshal([]byte(create("keys", `{"name":"dev","daily":20,"account":1}`)), &k); err != nil {
		t.Fatal(err)
	}
	call("GET", "/admin/state", k.Key, "", 401)
	for _, token := range []string{session.Token, k.Key} {
		call("POST", "/admin/models", token, `{"name":"unauthorized","provider":1}`, 401)
		call("PATCH", "/admin/models/1", token, `{"enabled":false}`, 401)
		call("DELETE", "/admin/models/1", token, "", 401)
	}
	for _, body := range []string{call("GET", "/v1/models", k.Key, "", 200), call("GET", "/me", session.Token, "", 200)} {
		if strings.Contains(body, "isolated") || !strings.Contains(body, "demo") || strings.Contains(body, k.Key) {
			t.Fatal("team data leaked")
		}
	}
	call("POST", "/v1/chat/completions", k.Key, `{"model":"isolated"}`, 404)
	call("POST", "/auth/logout", session.Token, "", 204)
	call("GET", "/me", session.Token, "", 401)
	call("PATCH", "/admin/team/1", "admin", `{"daily":5}`, 204)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"bad"}`, 404)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 200)
	g := gateway{db: db}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			_, err := g.reserve(context.Background(), 1, "demo", "/chat/completions")
			if err != nil && err != exhausted {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 429)
	state := call("GET", "/admin/state", "admin", "", 200)
	if strings.Contains(state, "provider-secret") || strings.Contains(state, k.Key) {
		t.Error("secret in response")
	}
	var usage struct {
		Team struct{ Used int }
		Keys []struct{ Used int }
	}
	if json.Unmarshal([]byte(state), &usage) != nil || usage.Team.Used != 5 || len(usage.Keys) != 1 || usage.Keys[0].Used != 5 {
		t.Fatal(state)
	}
	call("PATCH", "/admin/team/1", "admin", `{"daily":10}`, 204)
	call("PATCH", "/admin/models/1", "admin", `{"daily":5}`, 204)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 429)
	for i := 2; i <= 4; i++ {
		role := "user"
		if i == 4 {
			role = "admin"
		}
		create("accounts", fmt.Sprintf(`{"name":"dev%d","role":"%s","password":"test-only-example"}`, i, role))
		var other struct{ Key string }
		if json.Unmarshal([]byte(create("keys", fmt.Sprintf(`{"name":"dev%d","account":%d,"daily":30}`, i, i))), &other) != nil || other.Key == "" || other.Key == k.Key {
			t.Fatal("personal API key missing")
		}
		call("POST", "/v1/chat/completions", other.Key, `{"model":"demo"}`, 429)
	}
	login := func(name, password string) string {
		t.Helper()
		var result struct{ Token string }
		body := fmt.Sprintf(`{"name":%q,"password":%q}`, name, password)
		if json.Unmarshal([]byte(call("POST", "/auth/login", "", body, 200)), &result) != nil || result.Token == "" {
			t.Fatal("login failed")
		}
		return result.Token
	}
	const change = `{"currentPassword":"test-only-example","newPassword":"new-test-password"}`
	for _, token := range []string{"", "admin", k.Key} {
		call("POST", "/auth/password", token, change, 401)
	}
	unrelated := login("dev3", "test-only-example")
	for _, tc := range []struct{ name, path string }{{"dev2", "/me"}, {"dev4", "/admin/state"}} {
		first, second := login(tc.name, "test-only-example"), login(tc.name, "test-only-example")
		call("POST", "/auth/password", first, `{"account":3,"currentPassword":"test-only-example","newPassword":"new-test-password"}`, 400)
		call("POST", "/auth/password", first, `{"currentPassword":"wrong","newPassword":"new-test-password"}`, 401)
		for _, invalid := range []string{"short", "test-only-example", strings.Repeat("a", 1025)} {
			call("POST", "/auth/password", first, fmt.Sprintf(`{"currentPassword":"test-only-example","newPassword":%q}`, invalid), 400)
		}
		call("GET", tc.path, second, "", 200)
		call("POST", "/auth/password", first, change, 204)
		call("GET", tc.path, first, "", 401)
		call("GET", tc.path, second, "", 401)
		call("GET", "/me", unrelated, "", 200)
		call("POST", "/auth/login", "", fmt.Sprintf(`{"name":%q,"password":"test-only-example"}`, tc.name), 401)
		call("GET", tc.path, login(tc.name, "new-test-password"), "", 200)
	}
	manager := login("dev4", "new-test-password")
	summary := call("GET", "/admin/state", manager, "", 200)
	if strings.Contains(summary, "test-only-example") {
		t.Fatal("password returned")
	}
	call("PATCH", "/admin/accounts/4", "admin", `{"password":"replacement-example"}`, 204)
	call("GET", "/admin/state", manager, "", 401)
	call("PATCH", "/admin/accounts/1", "admin", `{"enabled":false}`, 204)
	call("GET", "/v1/models", k.Key, "", 401)
	call("PATCH", "/admin/keys/1", "admin", `{"enabled":false}`, 204)
	call("GET", "/v1/models", k.Key, "", 401)
}
