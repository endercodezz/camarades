package app

import (
	"camarades/internal/adapter/postgres"
	"camarades/internal/codex"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testCodexRoute(t *testing.T, db *postgres.DB, call func(method, path, token, body string, status int) string, admin string) {
	t.Helper()
	ctx := context.Background()
	var seen []string
	mode := map[string]int{}
	var last string
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		raw, _ := io.ReadAll(r.Body)
		last = string(raw)
		seen = append(seen, token)
		if r.URL.Path != "/responses" || r.Header.Get("ChatGPT-Account-Id") != "workspace" || r.Header.Get("Cookie") != "" {
			t.Error("unexpected upstream request")
		}
		if mode[token] == 299 {
			fmt.Fprintf(w, "data: {\"type\":\"response.created\",\"response\":{}}\n\ndata: {\"type\":\"response.failed\",\"response\":{\"error\":{\"code\":\"rate_limit_exceeded\",\"resets_at\":%d}}}\n\n", time.Now().Add(time.Hour).Unix())
			return
		}
		if status := mode[token]; status != 0 {
			w.WriteHeader(status)
			fmt.Fprintf(w, `{"error":{"type":"usage_limit_reached","resets_at":%d}}`, time.Now().Add(time.Hour).Unix())
			return
		}
		fmt.Fprint(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n")
		fmt.Fprint(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"done\",\"output\":[]}}\n\n")
	}))
	defer up.Close()
	block, _ := aes.NewCipher(make([]byte, 32))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	cache := func(token string) []byte {
		return []byte(`{"tokens":{"id_token":"i","refresh_token":"r","access_token":"` + token + `","account_id":"workspace"}}`)
	}
	renewed := 0
	g := gateway{db: db, vault: vault, client: up.Client(), refreshSlot: make(chan struct{}, 1)}
	g.renewCodex = func(context.Context, []byte) (codex.Result, error) {
		renewed++
		return codex.Result{Cache: cache("fresh")}, nil
	}
	ids := map[string]int{}
	for _, name := range []string{"one", "two"} {
		var id int
		if err := db.QueryRow(ctx, "INSERT INTO chatgpt_accounts(name,sealed) VALUES($1,$2) RETURNING id", name, vault.Seal(nil, nil, cache(name), []byte("codex:"+name))).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[name] = id
	}
	// testChatGPT connected an account earlier, so the provider must exist.
	var provider int
	if err := db.QueryRow(ctx, "UPDATE providers SET base=$1 WHERE protocol='codex' RETURNING id", up.URL).Scan(&provider); err != nil {
		t.Fatal("missing Codex provider: ", err)
	}
	var account struct{ ID int }
	if json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, `{"name":"router","role":"user"}`, 201)), &account) != nil {
		t.Fatal("no account")
	}
	var key struct{ Key string }
	if json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"router","daily":50,"account":%d}`, account.ID), 201)), &key) != nil {
		t.Fatal("no key")
	}
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"chat","provider":%d}`, provider), 201)
	call("POST", "/v1/chat/completions", key.Key, `{"model":"chat","input":"hi"}`, 400)
	if list := call("GET", "/v1/models", key.Key, "", 200); !strings.Contains(list, `"responses"`) || !strings.Contains(list, `"chat/completions"`) {
		t.Fatal("missing model endpoints: ", list)
	}
	ask := func(status int, stream bool, tokens ...string) *httptest.ResponseRecorder {
		t.Helper()
		seen = nil
		r := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(`{"model":"chat","input":"hi","stream":%t}`, stream)))
		r.Header.Set("Authorization", "Bearer "+key.Key)
		r.Header.Set("Cookie", "private")
		w := httptest.NewRecorder()
		g.forward(w, r)
		if w.Code != status || strings.Join(seen, ",") != strings.Join(tokens, ",") {
			t.Fatalf("got %d via %v, want %d via %v: %s", w.Code, seen, status, tokens, w.Body.String())
		}
		return w
	}
	if w := ask(200, false, "one"); !strings.HasPrefix(w.Body.String(), `{"id":"done"`) {
		t.Fatal("response not collected: ", w.Body.String())
	}
	if w := ask(200, true, "one"); w.Header().Get("Content-Type") != "text/event-stream" || !strings.HasPrefix(w.Body.String(), "data: ") {
		t.Fatal("stream not relayed")
	}
	chat := func(stream bool) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":"chat","stream":%t,"stream_options":{"include_usage":true},"messages":[{"role":"system","content":"rules"},{"role":"user","content":"hi"}]}`, stream)))
		r.Header.Set("Authorization", "Bearer "+key.Key)
		w := httptest.NewRecorder()
		g.forward(w, r)
		if w.Code != 200 || !strings.Contains(last, `"instructions":"rules"`) || strings.Contains(last, `"messages"`) {
			t.Fatalf("chat failed %d: %s; upstream %s", w.Code, w.Body.String(), last)
		}
		return w.Body.String()
	}
	if body := chat(true); !strings.Contains(body, `"object":"chat.completion.chunk"`) || !strings.Contains(body, `"content":"hi"`) || !strings.HasSuffix(body, "data: [DONE]\n\n") {
		t.Fatal("chat stream: ", body)
	}
	if body := chat(false); !strings.Contains(body, `"object":"chat.completion"`) || !strings.Contains(body, `"content":"hi"`) {
		t.Fatal("chat result: ", body)
	}
	for _, stream := range []bool{true, false} {
		r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(fmt.Sprintf(`{"model":"chat","max_tokens":9,"stream":%t,"system":"rules","output_config":{"effort":"high"},"messages":[{"role":"user","content":"hi"}]}`, stream)))
		r.Header.Set("X-Api-Key", key.Key)
		w := httptest.NewRecorder()
		g.forward(w, r)
		want := `"text":"hi"`
		if stream {
			want = "event: message_stop\n"
		}
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), `"text":"hi"`) || !strings.Contains(last, `"instructions":"rules"`) || !strings.Contains(last, `"effort":"high"`) {
			t.Fatalf("messages %d: %s; upstream %s", w.Code, w.Body.String(), last)
		}
	}
	mode["one"] = 500
	ask(500, true, "one")
	// A limit reported inside the stream must switch accounts without a visible error.
	mode["one"] = 299
	if w := ask(200, true, "one", "two"); strings.Contains(w.Body.String(), "failed") || !strings.Contains(w.Body.String(), "hi") {
		t.Fatal("stream failure leaked: ", w.Body.String())
	}
	ask(200, true, "two")
	state := call("GET", "/admin/state", admin, "", 200)
	var snapshot struct {
		ChatGPT []struct {
			ID     int
			Paused *time.Time
		}
	}
	if json.Unmarshal([]byte(state), &snapshot) != nil || len(snapshot.ChatGPT) != 2 || snapshot.ChatGPT[0].Paused == nil || snapshot.ChatGPT[1].Paused != nil {
		t.Fatal("pause not reported")
	}
	mode["two"] = 401
	ask(200, true, "two", "fresh")
	if renewed != 1 {
		t.Fatal("token not renewed once")
	}
	mode["fresh"] = 429
	if w := ask(429, true, "fresh"); w.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
	var used int
	if err := db.QueryRow(ctx, "SELECT used FROM models WHERE name='chat'").Scan(&used); err != nil || used != 11 {
		t.Fatal("each request must cost one unit: ", used, err)
	}
	for _, id := range ids {
		call("PATCH", fmt.Sprintf("/admin/chatgpt/%d", id), key.Key, `{"enabled":false}`, 401)
		call("PATCH", fmt.Sprintf("/admin/chatgpt/%d", id), admin, `{"enabled":false}`, 204)
	}
	ask(503, true)
}
