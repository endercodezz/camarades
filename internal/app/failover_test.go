package app

import (
	"camarades/internal/adapter/postgres"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"io"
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
	usage := func() [3]int {
		t.Helper()
		var used [3]int
		err := db.QueryRow(t.Context(), `SELECT k.used,t.used,m.used FROM api_keys k
 JOIN team t ON t.id=k.team_id JOIN models m ON m.team_id=t.id
 WHERE k.account=$1 AND m.id=$2`, account.ID, model.ID).Scan(&used[0], &used[1], &used[2])
		if err != nil {
			t.Fatal(err)
		}
		return used
	}
	before := usage()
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
	if got := usage(); got != [3]int{before[0] + 3, before[1] + 3, before[2] + 3} {
		t.Fatalf("expected three charges per counter (key, team, model): %v -> %v", before, got)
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

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestKeyStreamStopsAfterFirstEvent(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{{"disconnect", 499}, {"truncated", 502}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := httptest.NewRequestWithContext(ctx, "POST", "/", nil)
			w := httptest.NewRecorder()
			const event = "data: {}\n\n"
			calls := 0
			g := keyGateway(nil, &http.Client{Transport: providerTransport(func(req *http.Request) *http.Response {
				calls++
				resp := upstreamReply(200, event)
				resp.Body = io.NopCloser(io.MultiReader(strings.NewReader(event), readFunc(func([]byte) (int, error) {
					if !w.Flushed || w.Body.String() != event {
						t.Fatal("first event was not flushed before the next read")
					}
					if tc.want == 499 {
						cancel()
						if req.Context().Err() != context.Canceled {
							t.Fatal("provider request lost cancellation")
						}
					}
					return 0, io.ErrUnexpectedEOF
				})))
				return resp
			})})
			k := keyRoute{protocol: "openai", base: "https://example.com"}
			k.sealed = g.vault.Seal(nil, nil, []byte("test"), providerContext(k.protocol, k.base))
			got := g.relayKeys(&logWriter{ResponseWriter: w}, r, []keyRoute{k, k}, attempt{target: "/chat/completions"},
				func(keyRoute) (attempt, error) {
					t.Fatal("retried a started response")
					return attempt{}, nil
				}, "m", true)
			if got != tc.want || calls != 1 || w.Code != 200 || w.Body.String() != event {
				t.Fatalf("status %d, attempts %d, client %d %q", got, calls, w.Code, w.Body.String())
			}
		})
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

func TestPlanRoutes(t *testing.T) {
	listed := []keyRoute{
		{id: 1, protocol: "openai", live: true, paused: true, wait: 17, balance: true},
		{id: 2, protocol: "openai", live: true, balance: true},
		{id: 3, protocol: "anthropic", live: true, balance: true},
	}
	plan, ok := planRoutes(listed, "/chat/completions", 1)
	if !ok || !plan.needsBuffer || !plan.backups || len(plan.routes) != 2 || plan.routes[0].id != 3 || plan.routes[1].id != 2 {
		t.Fatal("balance must rotate only the active keys")
	}
	plan, ok = planRoutes(listed, "/responses", 1)
	if !ok || plan.needsBuffer || !plan.backups || len(plan.routes) != 1 || plan.routes[0].id != 2 {
		t.Fatal("paused backup must still count for cooldown handling")
	}
	plan, ok = planRoutes(listed[:1], "/responses", 1)
	if !ok || len(plan.routes) != 0 || plan.wait != 17 {
		t.Fatal("paused endpoint must retain its retry interval")
	}
	for _, tc := range []struct {
		protocol, path    string
		supported, buffer bool
	}{
		{"codex", "/responses", true, true},
		{"codex", "/embeddings", false, false},
		{"gemini", "/messages", true, true},
		{"gemini", "/chat/completions", true, false},
		{"gemini", "/responses", false, false},
		{"opencode", "/chat/completions", true, false},
	} {
		plan, ok := planRoutes([]keyRoute{{protocol: tc.protocol, live: true}}, tc.path, 1)
		if ok != tc.supported || ok && plan.needsBuffer != tc.buffer {
			t.Errorf("%s %s: supported=%t buffer=%t", tc.protocol, tc.path, ok, plan.needsBuffer)
		}
	}
}
