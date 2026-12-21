package app

import (
	"camarades/internal/adapter/postgres"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testAnthropicRoute(t *testing.T, db *postgres.DB, call func(method, path, token, body string, status int) string, admin string) {
	t.Helper()
	var last string
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		last = string(raw)
		if r.Header.Get("Anthropic-Beta") != "" {
			t.Error("beta header leaked")
		}
		if r.URL.Path != "/v1/messages" || r.Header.Get("X-Api-Key") != "anthropic-secret" || r.Header.Get("Anthropic-Version") == "" || r.Header.Get("Authorization") != "" {
			t.Error("unexpected upstream request ", r.URL.Path)
		}
		var body struct {
			Stream bool
			Model  string
		}
		_ = json.Unmarshal(raw, &body)
		if body.Model != "claude-upstream" {
			t.Error("upstream model not used: ", body.Model)
		}
		if !body.Stream {
			fmt.Fprint(w, `{"id":"msg_1","type":"message","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range []string{`{"type":"message_start","message":{"id":"msg_2","usage":{"input_tokens":3}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi"}}`,
			`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`, `{"type":"message_stop"}`} {
			fmt.Fprintf(w, "data: %s\n\n", e)
		}
	}))
	defer up.Close()
	var provider struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/providers", admin, fmt.Sprintf(`{"name":"Anthropic","protocol":"anthropic","base":"%s/v1","secret":"anthropic-secret","consent":true}`, up.URL), 201)), &provider)
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"claude","upstream":"claude-upstream","provider":%d}`, provider.ID), 201)
	var account struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, `{"name":"claude-user","role":"user"}`, 201)), &account)
	var key struct{ Key string }
	if json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"claude","daily":50,"account":%d}`, account.ID), 201)), &key) != nil || key.Key == "" {
		t.Fatal("no key")
	}
	// The gateway must decrypt the secret the admin API stored with the same master key.
	block, _ := aes.NewCipher(digest("master"))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	g := gateway{db: db, vault: vault, client: up.Client()}
	post := func(path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1"+path, strings.NewReader(body))
		r.Header.Set("Anthropic-Beta", "arbitrary")
		r.Header.Set("Authorization", "Bearer "+key.Key)
		w := httptest.NewRecorder()
		g.forward(w, r)
		return w
	}
	release, ok := g.reserveBody(bodyBudget - 1024)
	if !ok {
		t.Fatal("failed to fill budget")
	}
	if w := post("/chat/completions", `{"model":"claude","messages":[]}`); w.Code != 503 || !strings.Contains(w.Body.String(), "memory budget") {
		t.Fatal("missing response reservation", w.Code)
	}
	release()
	const messages = `"messages":[{"role":"system","content":"rules"},{"role":"user","content":"hi"}]`
	w := post("/chat/completions", `{"model":"claude","stream":true,"stream_options":{"include_usage":true},`+messages+`}`)
	if w.Code != 200 || w.Header().Get("Content-Type") != "text/event-stream" || !strings.Contains(w.Body.String(), `"object":"chat.completion.chunk"`) ||
		!strings.Contains(w.Body.String(), `"content":"Hi"`) || !strings.Contains(w.Body.String(), `"model":"claude"`) || !strings.HasSuffix(w.Body.String(), "data: [DONE]\n\n") {
		t.Fatalf("stream %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(last, `"system":"rules"`) || !strings.Contains(last, `"max_tokens":8192`) || strings.Contains(last, "stream_options") {
		t.Fatal("request not translated: ", last)
	}
	if w = post("/chat/completions", `{"model":"claude",`+messages+`}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"object":"chat.completion"`) || !strings.Contains(w.Body.String(), `"content":"Hi"`) {
		t.Fatalf("result %d: %s", w.Code, w.Body.String())
	}
	if w = post("/chat/completions", `{"model":"claude","messages":[{"role":"user","content":[{"type":"input_audio"}]}]}`); w.Code != 400 {
		t.Fatal("unsupported content accepted: ", w.Code)
	}
	if w = post("/messages", `{"model":"claude","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"type":"message"`) {
		t.Fatalf("native route broken %d: %s", w.Code, w.Body.String())
	}
	if w = post("/responses", `{"model":"claude","input":"hi"}`); w.Code != 404 {
		t.Fatal("responses route must stay unavailable: ", w.Code)
	}
	var used int
	if err := db.QueryRow(t.Context(), "SELECT used FROM models WHERE name='claude'").Scan(&used); err != nil || used != 3 {
		t.Fatal("quota: ", used, err)
	}
}
