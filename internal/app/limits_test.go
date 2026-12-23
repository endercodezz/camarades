package app

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"
)

// A bearer value that is not an administrator session never opens /admin.
func TestNoStaticAdminToken(t *testing.T) {
	h := New(nil, Options{Master: "master"})
	r := httptest.NewRequest("GET", "/admin/state", nil)
	r.Header.Set("Authorization", "Bearer admin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("POST", "/auth/login", nil)
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("X-Forwarded-For", "192.0.2.100, 203.0.113.8")
	r.Header.Set("X-Real-IP", "203.0.113.9")
	trusted := netip.MustParsePrefix("192.0.2.1/32")
	if clientIP(r, netip.Prefix{}) != "192.0.2.1" || clientIP(r, trusted) != "203.0.113.8" {
		t.Fatal("untrusted hop")
	}
	r.Header.Del("X-Forwarded-For")
	if clientIP(r, trusted) != "203.0.113.9" {
		t.Fatal("real IP")
	}
}

func TestLoginIsolation(t *testing.T) {
	g := gateway{}
	r := httptest.NewRequest("POST", "/auth/login", nil)
	blocked := false
	for range 61 {
		w := httptest.NewRecorder()
		g.login(w, r)
		if w.Code == 429 {
			blocked = true
			break
		}
		if w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	if !blocked {
		t.Fatal("login rate not enforced")
	}
	for range cap(anonymous.slots) {
		anonymous.slots <- struct{}{}
	}
	defer func() {
		for range cap(anonymous.slots) {
			<-anonymous.slots
		}
	}()
	if passwordHash(t.Context(), httptest.NewRecorder(), "password", make([]byte, 16)) == nil {
		t.Fatal("authenticated operation starved")
	}
}

func TestHashQueue(t *testing.T) {
	pool := &hashPool{slots: make(chan struct{}, 1), queue: 1}
	pool.slots <- struct{}{}
	// A queued caller gets the slot once it frees up instead of an immediate 429.
	go func() { time.Sleep(100 * time.Millisecond); <-pool.slots }()
	done := make(chan []byte)
	go func() { done <- hashWith(t.Context(), pool, httptest.NewRecorder(), "password", make([]byte, 16)) }()
	for pool.waiting.Load() != 1 {
		time.Sleep(time.Millisecond)
	}
	// The queue holds one waiter, so the next caller is refused at once.
	w := httptest.NewRecorder()
	if hashWith(t.Context(), pool, w, "password", make([]byte, 16)) != nil || w.Code != 429 {
		t.Fatal("full queue accepted a caller")
	}
	if <-done == nil {
		t.Fatal("queued caller refused")
	}
	if pool.waiting.Load() != 0 || len(pool.slots) != 0 {
		t.Fatal("slot or queue leaked")
	}
}

func TestRejectionWindow(t *testing.T) {
	var l windows[int]
	now := time.Unix(60, 0)
	if !l.allow(1, 1, now) || l.allow(1, 1, now) || !l.allow(2, 1, now) || !l.allow(1, 1, now.Add(time.Minute)) {
		t.Fatal("incorrect per-key limit")
	}
}

func TestRequestPolicy(t *testing.T) {
	for _, s := range []string{
		`{"service_tier":"priority"}`, `{"mcp_servers":[]}`, `{"previous_response_id":"r"}`,
		`{"input":[{"id":"stored"}]}`,
		`{"input":[{"type":"input_image","image_url":"https://example.com"}]}`,
		`{"input":[{"image_url":{"url":"https://example.com","url":"data:image/png;base64,AA=="}}]}`,
		`{"input":[{"type":"item_reference","id":"a"}]}`,
		`{"input":[{"content":[{"file_id":"x"}]}]}`,
		`{"tools":[{"type":"web_search","type":"function"}]}`,
		`{"tools":[{"type":"code_interpreter"}]}`,
		`{"tools":[{"type":"mcp"}]}`,
	} {
		var payload map[string]json.RawMessage
		if json.Unmarshal([]byte(s), &payload) != nil || restrict("/responses", payload) == "" {
			t.Error(s)
		}
	}
	for _, raw := range []string{`{}`, `{"input":[{"type":"input_image","image_url":"data:image/png;base64,AA=="}]}`, `{"store":true,"tools":[{"type":"function","name":"local","parameters":{"type":"object"}}]}`} {
		var payload map[string]json.RawMessage
		if json.Unmarshal([]byte(raw), &payload) != nil || restrict("/responses", payload) != "" || string(payload["store"]) != "false" {
			t.Error(raw)
		}
	}
}

func TestToolArguments(t *testing.T) {
	check := func(content string) string {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(`{"messages":[{"role":"assistant","content":[`+content+`]}]}`), &payload); err != nil {
			t.Fatal(err)
		}
		return restrict("/messages", payload)
	}
	// Arguments are data: WebFetch takes a url, search tools a type.
	if reason := check(`{"type":"tool_use","id":"a","name":"WebFetch","input":{"url":"https://example.com","type":"go","file_id":"x","audio":{"id":1}}}`); reason != "" {
		t.Error(reason)
	}
	for _, s := range []string{
		`{"type":"image","source":{"type":"url","url":"https://example.com"}}`,
		`{"type":"tool_use","id":"a","name":"x","input":{},"url":"https://example.com"}`,
		`{"type":"tool_result","tool_use_id":"a","content":[{"type":"image","source":{"type":"file","file_id":"x"}}]}`,
	} {
		if check(s) == "" {
			t.Error(s)
		}
	}
}

func TestFitOutput(t *testing.T) {
	for _, tc := range []struct{ base, model, limit, want string }{
		{openAIBase, "gpt-4o", "32000", "16384"},
		{openAIBase, "gpt-4o", "1000", "1000"},
		{openAIBase, "unknown-model", "32000", "32000"},
	} {
		k := keyRoute{}
		k.protocol, k.base, k.upstream = "openai", tc.base, tc.model
		a, err := k.prepare(map[string]json.RawMessage{"model": json.RawMessage(`"m"`), "max_tokens": json.RawMessage(tc.limit),
			"messages": json.RawMessage(`[{"role":"user","content":"hi"}]`)}, "/messages")
		if err != nil || !strings.Contains(string(a.body), `"max_completion_tokens":`+tc.want+`,`) {
			t.Error(tc, err, string(a.body))
		}
	}
}

func TestLargeEvent(t *testing.T) {
	w := &logWriter{ResponseWriter: httptest.NewRecorder()}
	g := gateway{}
	status := g.streamChat(t.Context(), w, func(func([]byte) error) error { return bufio.ErrTooLong })
	if status != 502 || w.status != 502 || !strings.Contains(w.detail(), "too large") {
		t.Fatal(status, w.detail())
	}
}

type heldBody struct {
	ready chan struct{}
	done  chan struct{}
}

func (b heldBody) Read([]byte) (int, error) { close(b.ready); <-b.done; return 0, io.EOF }

func testConcurrency(t *testing.T, h http.Handler, first, second string) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	defer wg.Wait()
	defer close(done)
	for range maxConcurrent {
		body := heldBody{make(chan struct{}), done}
		r := httptest.NewRequest("POST", "/v1/responses", body)
		r.Header.Set("Authorization", "Bearer "+first)
		wg.Go(func() { h.ServeHTTP(httptest.NewRecorder(), r) })
		select {
		case <-body.ready:
		case <-time.After(5 * time.Second):
			t.Fatal("request did not reach body")
		}
	}
	for _, tc := range []struct {
		path, key string
		status    int
	}{{"/v1/models", first, 429}, {"/v1/models", second, 200}, {"/healthz", "", 204}} {
		r := httptest.NewRequest("GET", tc.path, nil)
		r.Header.Set("Authorization", "Bearer "+tc.key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Errorf("%s: %d", tc.path, w.Code)
		}
	}
}
