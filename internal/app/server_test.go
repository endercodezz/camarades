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
	var k struct{ Key string }
	if err = json.Unmarshal([]byte(create("keys", `{"name":"dev","daily":20}`)), &k); err != nil {
		t.Fatal(err)
	}
	call("GET", "/admin/state", k.Key, "", 401)
	call("GET", "/v1/models", k.Key, "", 200)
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
	call("PATCH", "/admin/keys/1", "admin", `{"enabled":false}`, 204)
	call("GET", "/v1/models", k.Key, "", 401)
}
