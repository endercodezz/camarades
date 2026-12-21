package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiscovery(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   int
		result string
	}{
		{200, `{"data":[{"id":"org/model"},{"id":"a"},{"id":"a"},{"id":"bad id"},{"id":"test-key"}],"extra":"private"}`, 200, `["a","org/model"]`},
		{200, `{"data":[]}`, 200, "[]"},
		{200, `{"error":"private"}`, 502, "Invalid model list"},
		{401, "private", 502, "401"},
		{404, "private", 502, "404"},
		{500, "private", 502, "Provider unavailable"},
	} {
		t.Run(tc.result, func(t *testing.T) {
			up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/custom/v1/models" || r.Header.Get("Authorization") != "Bearer test-key" || r.Header.Get("Cookie") != "" || r.Header.Get("Anthropic-Beta") != "" {
					t.Error("wrong discovery request")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer up.Close()
			g := gateway{client: up.Client()}
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", "/", strings.NewReader(fmt.Sprintf(`{"base":"%s/custom/v1/","secret":"test-key","consent":true}`, up.URL)))
			r.Header.Set("Cookie", "private")
			r.Header.Set("Anthropic-Beta", "private")
			g.checkProvider(w, r)
			body := w.Body.String()
			if w.Code != tc.want || !strings.Contains(body, tc.result) || strings.Contains(body, "private") || strings.Contains(body, "test-key") {
				t.Error("unexpected discovery response")
			}
		})
	}
}
func TestDiscoveryTimeout(t *testing.T) {
	g := gateway{client: &http.Client{Transport: failingTransport{context.DeadlineExceeded}}}
	w := httptest.NewRecorder()
	g.discover(w, httptest.NewRequest("POST", "/", nil), "https://example.org/v1", "test-key")
	if w.Code != 504 || !strings.Contains(w.Body.String(), "Provider timed out") {
		t.Error("missing timeout message")
	}
}
