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

func TestPauseUntil(t *testing.T) {
	now := time.Unix(1000, 0)
	if pauseUntil("", now) != now.Add(30*time.Minute) || pauseUntil("5", now) != now.Add(time.Minute) || pauseUntil("99999999", now) != now.Add(7*24*time.Hour) {
		t.Fatal("pause bounds")
	}
}

func testKeyFailover(t *testing.T, db *postgres.DB, call func(method, path, token, body string, status int) string, admin string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	limited := map[string]bool{"a": true, "solo": true}
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer key-")
		if k := r.Header.Get("X-Api-Key"); k != "" {
			who = strings.TrimPrefix(k, "key-")
		}
		var body struct{ Model string }
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		seen = append(seen, who+" "+r.URL.Path+" "+body.Model)
		stop := limited[who]
		mu.Unlock()
		if stop {
			w.Header().Set("Retry-After", "600")
			w.WriteHeader(429)
			fmt.Fprint(w, `{"error":{"type":"rate_limit"}}`)
			return
		}
		if r.URL.Path == "/c/v1/messages" {
			fmt.Fprint(w, `{"id":"msg_1","type":"message","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`)
			return
		}
		fmt.Fprintf(w, `{"object":"chat.completion","model":%q,"choices":[]}`, body.Model)
	}))
	defer up.Close()
	provider := func(name, protocol string) int {
		var p struct{ ID int }
		json.Unmarshal([]byte(call("POST", "/admin/providers", admin, fmt.Sprintf(`{"name":"Key %s","protocol":%q,"base":"%s/%s/v1","secret":"key-%s","consent":true}`, name, protocol, up.URL, name, name), 201)), &p)
		return p.ID
	}
	a, b, c, solo := provider("a", "openai"), provider("b", "openai"), provider("c", "anthropic"), provider("solo", "openai")
	var model struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"multi","provider":%d}`, a), 201)), &model)
	var soloModel struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"solo","provider":%d}`, solo), 201)), &soloModel)
	path := fmt.Sprintf("/admin/models/%d", model.ID)
	// The main provider, duplicates, unknown providers and bad IDs are refused.
	call("PATCH", path, admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, a), 400)
	call("PATCH", path, admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d},{"provider":%d}]}`, b, b), 400)
	call("PATCH", path, admin, `{"fallbacks":[{"provider":99999}]}`, 400)
	call("PATCH", path, admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d,"upstream":"bad id"}]}`, b), 400)
	call("PATCH", "/admin/models/99999", admin, `{"fallbacks":[]}`, 404)
	call("PATCH", path, admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d,"upstream":"b-model"},{"provider":%d,"upstream":"claude-x"}]}`, b, c), 204)
	var count int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM model_fallbacks WHERE model=$1", model.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal("fallbacks not stored", count, err)
	}
	var account struct{ ID int }
	json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, `{"name":"failover-user","role":"user"}`, 201)), &account)
	var key struct{ Key string }
	if json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"failover","daily":50,"account":%d}`, account.ID), 201)), &key) != nil || key.Key == "" {
		t.Fatal("no key")
	}
	block, _ := aes.NewCipher(digest("master"))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	g := gateway{db: db, vault: vault, client: up.Client()}
	post := func(model string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
		r.Header.Set("Authorization", "Bearer "+key.Key)
		w := httptest.NewRecorder()
		g.forward(w, r)
		return w
	}
	// Key a is out of quota: the same model answers through key b.
	if w := post("multi"); w.Code != 200 || !strings.Contains(w.Body.String(), `"model":"b-model"`) {
		t.Fatalf("switch %d: %s", w.Code, w.Body.String())
	}
	var paused bool
	if err := db.QueryRow(t.Context(), "SELECT blocked_until>now()+interval '9 minutes' FROM providers WHERE id=$1", a).Scan(&paused); err != nil || !paused {
		t.Fatal("key a not paused", err)
	}
	// While a is paused it is not asked again.
	mu.Lock()
	seen = nil
	limited["b"] = true
	mu.Unlock()
	if w := post("multi"); w.Code != 200 || !strings.Contains(w.Body.String(), `"object":"chat.completion"`) || !strings.Contains(w.Body.String(), `"content":"Hi"`) {
		t.Fatalf("anthropic backup %d: %s", w.Code, w.Body.String())
	}
	mu.Lock()
	if strings.Join(seen, "|") != "b /b/v1/chat/completions b-model|c /c/v1/messages claude-x" {
		t.Fatal("route order: ", seen)
	}
	limited["c"] = true
	mu.Unlock()
	// The last key passes its own error and is paused too.
	if w := post("multi"); w.Code != 429 || !strings.Contains(w.Body.String(), "Provider rejected request") {
		t.Fatalf("last key %d: %s", w.Code, w.Body.String())
	}
	// Every key is paused now: refused before quotas, with a retry time.
	w := post("multi")
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "All provider keys are paused") {
		t.Fatalf("all paused %d: %s", w.Code, w.Body.String())
	}
	var used int
	if err := db.QueryRow(t.Context(), "SELECT used FROM models WHERE name='multi'").Scan(&used); err != nil || used != 3 {
		t.Fatal("quota charged once per accepted request: ", used, err)
	}
	var detail string
	if err := db.QueryRow(t.Context(), "SELECT detail FROM requests WHERE model='multi' ORDER BY id LIMIT 1").Scan(&detail); err != nil ||
		!strings.Contains(detail, "Provider key Key a: limit reached, switched") || !strings.Contains(detail, "via provider key Key b") {
		t.Fatal("log detail: ", detail, err)
	}
	// A model with a single key keeps the old behaviour: no pause, the error passes.
	if w := post("solo"); w.Code != 429 || !strings.Contains(w.Body.String(), "Provider rejected request") {
		t.Fatalf("solo %d: %s", w.Code, w.Body.String())
	}
	if err := db.QueryRow(t.Context(), "SELECT blocked_until IS NOT NULL FROM providers WHERE id=$1", solo).Scan(&paused); err != nil || paused {
		t.Fatal("single key paused", err)
	}
	// Removing a backup provider drops it from the chain.
	call("DELETE", fmt.Sprintf("/admin/providers/%d", c), admin, "", 204)
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM model_fallbacks WHERE model=$1", model.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("cascade", count, err)
	}
	call("PATCH", path, admin, `{"fallbacks":[]}`, 204)
	call("DELETE", path, admin, "", 204)
	call("DELETE", fmt.Sprintf("/admin/models/%d", soloModel.ID), admin, "", 204)
	for _, id := range []int{a, b, solo} {
		call("DELETE", fmt.Sprintf("/admin/providers/%d", id), admin, "", 204)
	}
}

// Each key of a chain gets the format its provider understands.
func TestPrepareMessages(t *testing.T) {
	var payload map[string]json.RawMessage
	json.Unmarshal([]byte(`{"model":"m","max_tokens":5,"top_k":2,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`), &payload)
	for _, tc := range []struct {
		protocol, base, target string
		topK, thinking         bool
	}{
		{"anthropic", "https://api.anthropic.com/v1", "/messages", true, true},
		{"openai", museBase, "/messages", false, false},
		{"openai", openAIBase, "/chat/completions", false, false},
	} {
		k := keyRoute{protocol: tc.protocol, base: tc.base}
		a, err := k.prepare(payload, "/messages")
		body := string(a.body)
		if err != nil || a.target != tc.target || a.messages != (tc.target != "/messages") || strings.Contains(body, "top_k") != tc.topK ||
			strings.Contains(body, "thinking") != tc.thinking || strings.Contains(body, "max_completion_tokens") != (tc.base == openAIBase) {
			t.Errorf("%s: %s %s %v", tc.base, a.target, body, err)
		}
	}
	if payload["top_k"] == nil {
		t.Error("client payload changed")
	}
}

func TestKeyRoutes(t *testing.T) {
	listed := []keyRoute{
		{id: 1, protocol: "openai", live: false},
		{id: 2, protocol: "openai", live: true, paused: true, wait: 90},
		{id: 3, protocol: "anthropic", live: true, paused: true, wait: 40},
		{id: 4, protocol: "anthropic", live: true},
		{id: 5, protocol: "opencode", live: true},
	}
	for _, tc := range []struct {
		path string
		ids  []int
		wait int64
	}{
		{"/chat/completions", []int{2, 3, 4}, 40},
		{"/responses", []int{2}, 90},
		{"/embeddings", []int{2}, 90},
		{"/messages", []int{2, 3, 4}, 40},
		{"/messages/count_tokens", []int{3, 4}, 40},
	} {
		routes, wait := keyRoutes(listed, tc.path)
		var ids []int
		for _, k := range routes {
			ids = append(ids, k.id)
		}
		if fmt.Sprint(ids) != fmt.Sprint(tc.ids) || wait != tc.wait {
			t.Errorf("%s: routes %v wait %d, want %v wait %d", tc.path, ids, wait, tc.ids, tc.wait)
		}
	}
}
