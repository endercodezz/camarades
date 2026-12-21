package app

import (
	"camarades/internal/adapter/postgres"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderError(t *testing.T) {
	for body, want := range map[string]string{
		`{"type":"rate_limit_exceeded","code":429,"message":"private"}`:                                      "429 rate_limit_exceeded",
		`{"error":{"message":"secret prompt text","type":"invalid_request_error","code":"model_not_found"}}`: "model_not_found invalid_request_error",
		`{"type":"error","error":{"type":"overloaded_error","message":"x"}}`:                                 "overloaded_error",
		`{"error":{"code":429,"type":"rate limit with spaces"}}`:                                             "429",
		`not json`:                   "",
		`{"error":{"type":"error"}}`: "",
		`{"error":{"code":null}}`:    "",
	} {
		if got := providerError(strings.NewReader(body)); got != want {
			t.Errorf("%s: got %q want %q", body, got, want)
		}
	}
	if providerError(nil) != "" {
		t.Fatal("nil body")
	}
}

func TestLogWriter(t *testing.T) {
	rec := httptest.NewRecorder()
	l := &logWriter{ResponseWriter: rec}
	note(l, "Key daily limit reached")
	fail(l, 429, "Daily request quota reached")
	if l.status != 429 || l.detail() != "Key daily limit reached; Daily request quota reached" || rec.Code != 429 {
		t.Fatal(l.status, l.detail())
	}
	for range 20 {
		note(l, "%s", strings.Repeat("x", 100))
	}
	if len(l.notes) != 8 || len(l.detail()) > 500 {
		t.Fatal("notes not bounded")
	}
	// Notes outside a client request are ignored.
	note(httptest.NewRecorder(), "ignored")
	w := &logWriter{ResponseWriter: httptest.NewRecorder()}
	w.Write([]byte("ok"))
	if w.status != 200 {
		t.Fatal("implicit status")
	}
}

func testRequestLog(t *testing.T, db *postgres.DB) {
	t.Helper()
	has := func(where string, args ...any) {
		t.Helper()
		var n int
		if err := db.QueryRow(t.Context(), "SELECT count(*) FROM requests WHERE "+where, args...).Scan(&n); err != nil || n == 0 {
			t.Errorf("no log row where %s %v (%v)", where, args, err)
		}
	}
	has("status=404 AND NOT charged AND model='isolated' AND detail='Model unavailable for this endpoint'")
	has("status=429 AND (detail LIKE 'Model daily limit reached;%' OR detail LIKE 'Team daily limit reached;%')")
	has("detail LIKE '%ChatGPT one: limit reached, switched; via ChatGPT two%' AND status=200")
	has("status=400 AND endpoint='/chat/completions' AND detail='Invalid request'")
	has("status=400 AND NOT charged AND detail='Unsupported request field'")
	has("status=429 AND NOT charged AND detail='Too many concurrent requests for this key'")
	has("status=503 AND NOT charged AND detail='Provider response memory budget exhausted'")
	var leaked int
	if err := db.QueryRow(t.Context(), "SELECT count(*) FROM requests WHERE detail LIKE '%provider-secret%' OR detail LIKE '%sk-cm-%' OR detail LIKE '%rules%'").Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("secret or text in log detail")
	}
}
