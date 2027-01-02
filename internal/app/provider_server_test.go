package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// An ordered script is private to one test. There is no control API on either
// server. Each step checks the actual wire request before returning a response.
type providerStep struct {
	base, secret, path string
	want, reply        string
	status             int
	retry              string
	respond            func(http.ResponseWriter, *http.Request)
}

type providerScript struct {
	t       *testing.T
	mu      sync.Mutex
	pending []providerStep
}

func newProviderScript(t *testing.T) (*providerScript, *http.Client) {
	s := &providerScript{t: t}
	server := httptest.NewTLSServer(s)
	t.Cleanup(func() { server.Close(); s.done() })
	client := server.Client()
	tr := client.Transport.(*http.Transport)
	// Keep the actual Host and request path, but never resolve a provider name.
	tr.Proxy = nil
	tr.TLSClientConfig.ServerName = "example.com" // httptest certificate
	tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", server.Listener.Addr().String())
	}
	client.Timeout = 5 * time.Second
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return s, client
}

func (s *providerScript) expect(steps ...providerStep) {
	s.t.Helper()
	s.done()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pending = steps
}

func (s *providerScript) done() {
	s.t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.pending) > 0 {
		step := s.pending[0]
		s.t.Errorf("%s%s: missing %d provider calls", step.base, step.path, len(s.pending))
	}
}

func (s *providerScript) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if len(s.pending) == 0 {
		s.mu.Unlock()
		s.t.Error("unexpected provider attempt")
		w.WriteHeader(500)
		return
	}
	step := s.pending[0]
	s.pending = s.pending[1:]
	s.mu.Unlock()
	if field := step.mismatch(r); field != "" {
		s.t.Errorf("%s%s: provider request mismatch at %s", step.base, step.path, field)
		w.WriteHeader(400)
		return
	}
	if step.respond != nil {
		step.respond(w, r)
		return
	}
	if step.retry != "" {
		w.Header().Set("Retry-After", step.retry)
	}
	w.Header().Set("Content-Type", "application/json")
	if eventReply(step.reply) {
		w.Header().Set("Content-Type", "text/event-stream")
	}
	if step.status != 0 {
		w.WriteHeader(step.status)
	}
	io.WriteString(w, step.reply)
}

func eventReply(body string) bool {
	return strings.HasPrefix(body, "data:") || strings.HasPrefix(body, "event:")
}

func (step providerStep) mismatch(r *http.Request) string {
	if r.TLS == nil || "https://"+r.Host+r.RequestURI != step.base+step.path {
		return "URL"
	}
	method := "POST"
	if strings.HasPrefix(step.path, "/models") {
		method = "GET"
	}
	if r.Method != method {
		return "method"
	}
	auth, key, version := "Bearer "+step.secret, "", ""
	if step.base == anthropicFixtureBase {
		auth, key = "", step.secret
	}
	if step.base == anthropicFixtureBase || strings.HasPrefix(step.path, "/messages") {
		version = "2023-06-01"
	}
	for h, v := range map[string]string{"Authorization": auth, "X-Api-Key": key, "Anthropic-Version": version, "Cookie": "", "Anthropic-Beta": ""} {
		if r.Header.Get(h) != v || len(r.Header.Values(h)) > 1 {
			return h
		}
	}
	if method == "GET" {
		if r.Body != http.NoBody {
			return "GET body"
		}
		return ""
	}
	if r.Header.Get("Content-Type") != "application/json" {
		return "Content-Type"
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return "body"
	}
	return jsonDifference(step.want, string(raw))
}

// Report only field paths from the synthetic expectation, never body values.
func jsonDifference(want, got string) string {
	var a, b any
	if json.Unmarshal([]byte(want), &a) != nil {
		return "invalid fixture JSON"
	}
	if json.Unmarshal([]byte(got), &b) != nil {
		return "invalid JSON"
	}
	return firstDifference("$", a, b)
}

func firstDifference(path string, want, got any) string {
	switch x := want.(type) {
	case map[string]any:
		y, ok := got.(map[string]any)
		if !ok {
			return path
		}
		for k, v := range x {
			actual, found := y[k]
			if !found {
				return path + "." + k + " (missing)"
			}
			if diff := firstDifference(path+"."+k, v, actual); diff != "" {
				return diff
			}
		}
		if len(y) != len(x) {
			return path + " (extra field)"
		}
	case []any:
		y, ok := got.([]any)
		if !ok || len(x) != len(y) {
			return path
		}
		for i, v := range x {
			if diff := firstDifference(fmt.Sprintf("%s[%d]", path, i), v, y[i]); diff != "" {
				return diff
			}
		}
	default:
		if want != got {
			return path
		}
	}
	return ""
}

func TestProviderMismatch(t *testing.T) {
	const want = `{"messages":[{"content":"ok"}],"tools":null}`
	for _, tc := range []struct{ got, diff string }{
		{`{"tools":null,"messages":[{"content":"ok"}]}`, ""},
		{`{"messages":[{"content":"private"}],"tools":null}`, "$.messages[0].content"},
		{`{"messages":[{"content":"ok"}]}`, "$.tools (missing)"},
		{`{"messages":[{"content":"ok"}],"tools":[]}`, "$.tools"},
		{`{"messages":[{"content":"ok"}],"tools":null,"private":1}`, "$ (extra field)"},
	} {
		if diff := jsonDifference(want, tc.got); diff != tc.diff {
			t.Errorf("difference %q, want %q", diff, tc.diff)
		}
	}
}
