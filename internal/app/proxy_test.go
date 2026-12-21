package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestQuotaRetryAfter(t *testing.T) {
	for timestamp, want := range map[string]string{
		"2026-01-01T00:00:00Z":      "86400",
		"2026-01-01T23:59:59.999Z":  "1",
		"2026-01-02T02:00:00+03:00": "3600",
	} {
		now, err := time.Parse(time.RFC3339, timestamp)
		if err != nil || quotaRetryAfter(now) != want {
			t.Errorf("%s: expected %s", timestamp, want)
		}
	}
}

func TestProviderHeaders(t *testing.T) {
	g := gateway{}
	w := httptest.NewRecorder()
	g.pass(t.Context(), w, &http.Response{Body: http.NoBody, StatusCode: 429, Header: http.Header{"Retry-After": {"17"}}})
	if w.Header().Get("Retry-After") != "17" {
		t.Error("provider retry interval lost")
	}
	w = httptest.NewRecorder()
	g.pass(t.Context(), w, &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream-extra"}}, Body: io.NopCloser(strings.NewReader("{}"))})
	if w.Flushed || w.Header().Get("Content-Type") != "application/json" {
		t.Error("non-SSE response treated as stream")
	}
}

type failingTransport struct{ err error }

func (f failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, f.err
}

func TestExchangeFailures(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{context.Canceled, 499},
		{context.DeadlineExceeded, 504},
		{errors.New("private transport detail"), 502},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		if tc.want == 499 {
			cancel()
		}
		g := gateway{client: &http.Client{Transport: failingTransport{tc.err}}}
		w := httptest.NewRecorder()
		req, _ := http.NewRequestWithContext(ctx, "POST", "https://example.com", nil)
		_, err := g.client.Do(req)
		if got := failExchange(w, ctx, err); got != tc.want || strings.Contains(w.Body.String(), tc.err.Error()) {
			t.Errorf("before headers: got %d, want %d or leaked error", got, tc.want)
		}
		if tc.want == 499 {
			if w.Body.Len() != 0 || len(w.Header()) != 0 {
				t.Error("wrote response to canceled client")
			}
		} else if w.Code != tc.want {
			t.Errorf("HTTP status %d, want %d", w.Code, tc.want)
		}
		w = httptest.NewRecorder()
		body := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(tc.err))
		got := g.pass(ctx, w, &http.Response{StatusCode: 200, Body: io.NopCloser(body)})
		cancel()
		if got != tc.want || w.Code != 200 || w.Body.String() != "partial" {
			t.Errorf("after headers: got %d, HTTP %d, want %d and intact partial response", got, w.Code, tc.want)
		}
	}
}

func TestBodyBudget(t *testing.T) {
	var g gateway
	for range bodyBudget / maxBody {
		release, ok := g.reserveBody(-1)
		if !ok {
			t.Fatal("chunked upload rejected too early")
		}
		defer release()
	}
	if _, ok := g.reserveBody(1); ok {
		t.Fatal("budget exceeded")
	}
	if g.bodyBytes.Load() != bodyBudget {
		t.Fatal("failed admission leaked budget")
	}
}
