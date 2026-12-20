package codex

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestSession(t *testing.T) {
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"exp":1900000000}`))
	token, account, expires, err := Session([]byte(`{"tokens":{"access_token":"a.` + claims + `.b","account_id":"team"}}`))
	if err != nil || token != "a."+claims+".b" || account != "team" || expires.Unix() != 1900000000 {
		t.Fatal("unexpected session")
	}
	if _, _, expires, err = Session([]byte(`{"tokens":{"access_token":"opaque","account_id":"team"}}`)); err != nil || !expires.IsZero() {
		t.Fatal("opaque token rejected")
	}
	if _, _, _, err = Session([]byte(`{}`)); err == nil {
		t.Fatal("accepted empty cache")
	}
}

func TestPrepare(t *testing.T) {
	for _, tt := range []struct {
		in     string
		stream bool
		want   []string
	}{
		{`{"model":"m","input":"hi","max_output_tokens":5}`, false, []string{`"role":"user"`, `"text":"hi"`, `"instructions":"You`}},
		{`{"model":"m","stream":true,"store":true,"instructions":"own","input":[{"role":"system","content":"rules"},{"type":"function_call_output","output":"x"}]}`, true, []string{`"role":"developer"`, `"instructions":"own"`, `"function_call_output"`}},
	} {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(tt.in), &payload); err != nil {
			t.Fatal(err)
		}
		body, stream, err := Prepare(payload)
		if err != nil || stream != tt.stream {
			t.Fatal(err, stream)
		}
		for _, s := range append(tt.want, `"stream":true`, `"store":false`) {
			if !strings.Contains(string(body), s) {
				t.Errorf("missing %s in %s", s, body)
			}
		}
		if strings.Contains(string(body), "max_output_tokens") || strings.Contains(string(body), `"system"`) {
			t.Errorf("unsupported field kept: %s", body)
		}
	}
	for _, in := range []string{`{}`, `{"input":5}`, `{"input":"a","stream":"yes"}`} {
		var payload map[string]json.RawMessage
		_ = json.Unmarshal([]byte(in), &payload)
		if _, _, err := Prepare(payload); err == nil {
			t.Error("accepted ", in)
		}
	}
}

func TestCollect(t *testing.T) {
	const item = `data: {"type":"response.output_item.done","item":{"id":"one"}}` + "\n\n"
	data, err := Collect(strings.NewReader("event: x\n" + item + `data: {"type":"response.completed","response":{"id":"r","output":[]}}` + "\n\n"))
	if err != nil || string(data) != `{"id":"r","output":[{"id":"one"}]}` {
		t.Fatal(string(data), err)
	}
	data, err = Collect(strings.NewReader(`data: {"type":"response.output_text.delta","delta":"He"}` + "\n" + `data: {"type":"response.output_text.delta","delta":"y"}` + "\n" + `data: {"type":"response.completed","response":{"output":[]}}`))
	if err != nil || !strings.Contains(string(data), `"text":"Hey"`) {
		t.Fatal("deltas not collected: ", string(data))
	}
	if _, err = Collect(strings.NewReader(item)); err == nil {
		t.Fatal("accepted truncated stream")
	}
}

func TestBlocked(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, tt := range []struct {
		body  string
		retry time.Duration
		want  time.Duration
	}{
		{`{"error":{"type":"usage_limit_reached","resets_at":1800003600}}`, 0, time.Hour},
		{`{"error":{"resets_in_seconds":120}}`, time.Second, 2 * time.Minute},
		{`{"error":{"resets_at":1}}`, 0, time.Minute},
		{`not json`, 30 * time.Second, 30 * time.Second},
		{`{"error":{"resets_at":9000000000}}`, 0, 32 * 24 * time.Hour},
	} {
		if got := Blocked([]byte(tt.body), tt.retry, now).Sub(now); got != tt.want {
			t.Errorf("%s: %s", tt.body, got)
		}
	}
}

func TestLongLine(t *testing.T) {
	line := strings.Repeat("x", maxEvent*2)
	r := strings.NewReader(line)
	if _, _, err := Peek(r); err == nil || r.Len() < maxEvent-1 {
		t.Fatal("unbounded peek")
	}
	if _, err := Collect(strings.NewReader(line)); err == nil {
		t.Fatal("oversized event accepted")
	}
}

func TestPeek(t *testing.T) {
	const created = "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{}}\n\n"
	ok := created + "data: {\"type\":\"response.output_text.delta\",\"delta\":\"a\"}\n\ndata: {\"type\":\"response.completed\"}\n\n"
	stream, failure, err := Peek(strings.NewReader(ok))
	if err != nil || failure != nil {
		t.Fatal(failure, err)
	}
	if all, _ := io.ReadAll(stream); string(all) != ok {
		t.Fatalf("stream not replayed intact: %q", all)
	}
	for _, tt := range []struct {
		stream string
		limit  bool
	}{
		{created + `data: {"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","resets_at":1800003600}}}` + "\n\n", true},
		{`data: {"type":"error","code":"usage_limit_reached","message":"x"}` + "\n\n", true},
		{`data: {"type":"error","error":{"type":"insufficient_quota"}}` + "\n\n", true},
		{`data: {"type":"response.failed","response":{"error":{"code":"server_error"}}}` + "\n\n", false},
	} {
		_, failure, err := Peek(strings.NewReader(tt.stream))
		if err != nil || failure == nil || LimitReached(failure) != tt.limit {
			t.Errorf("%s: %s", tt.stream, failure)
		}
	}
	_, failure, _ = Peek(strings.NewReader(created + `data: {"type":"response.failed","response":{"error":{"code":"rate_limit_exceeded","resets_at":1800003600}}}` + "\n\n"))
	if got := Blocked(failure, 0, time.Unix(1_800_000_000, 0)); got.Unix() != 1800003600 {
		t.Fatal("reset time lost: ", got)
	}
	if stream, failure, err = Peek(strings.NewReader(created)); err != nil || failure != nil {
		t.Fatal("short stream failed")
	}
	if all, _ := io.ReadAll(stream); string(all) != created {
		t.Fatal("short stream not replayed")
	}
}
