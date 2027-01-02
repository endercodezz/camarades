package app

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"time"
)

// Replay the same assistant call and tool result after switching models.
func (f *providerFixture) historyContracts(s *providerScript) {
	const signature = `,"extra_content":{"google":{"thought_signature":"fixture-signature"}}`
	const reasoning = `,"reasoning_content":"thinking"`
	history := func(model, id, reason, extra string) string {
		return fmt.Sprintf(`{"model":%q,"messages":[{"role":"assistant"%s,"tool_calls":[{"id":%q,"type":"function","function":{"name":"lookup","arguments":"{}"}%s}]},{"role":"tool","tool_call_id":%q,"content":"ok"}]}`, model, reason, id, extra, id)
	}
	for _, tc := range []struct{ alias, id, base, secret, call, extra string }{
		{"Mistral", "mistral-small-latest", mistralBase, "fixture-key", "2ce6deda1", ""},
		{"DeepSeek", "deepseek-chat", deepSeekBase, "fixture-key", "call_123", ""},
		{"Reasoner", "deepseek-reasoner", deepSeekBase, "fixture-key", "call_123", ""},
		{"Gemini", "gemini-flash", geminiKeyBase, "fixture-key", "call_123", signature},
		{"Muse", "muse-spark-1.3", museBase, "fixture-key", "call_123", ""},
		{"wire-open", "wire-gpt", openAIBase, "open-secret", "call_123", ""},
	} {
		s.expect(providerStep{base: tc.base, secret: tc.secret, path: "/chat/completions", want: history(tc.id, tc.call, "", tc.extra), reply: fixtureChat})
		f.request("POST", "/v1/chat/completions", f.key, history(tc.alias, "call_123", reasoning, signature), 200)
	}
}

func (f *providerFixture) failureContracts(s *providerScript, client *http.Client) {
	const path = "/chat/completions"
	const body = `{"model":"wire-open","messages":[]}`
	main := providerStep{base: openAIBase, secret: "open-secret", path: path, want: `{"model":"wire-gpt","messages":[]}`}
	check := func(kind string, code int) {
		f.Helper()
		raw := f.request("GET", "/admin/state", f.admin, "", 200).Body.Bytes()
		var state struct {
			Providers []struct {
				Name       string
				Diagnostic connectionEvent
				Fault      *int
			}
		}
		if json.Unmarshal(raw, &state) != nil || strings.Contains(string(raw), "should-not-leak") || strings.Contains(string(raw), "open-secret") {
			f.Fatal("invalid or unsafe diagnostics")
		}
		for _, p := range state.Providers {
			if p.Name != "wire-open" {
				continue
			}
			e := p.Diagnostic
			if e.Kind != kind || e.HTTP != code || e.At.IsZero() || (p.Fault != nil) != (kind == "auth") {
				f.Fatalf("expected %s/%d, got %s/%d", kind, code, e.Kind, e.HTTP)
			}
			if code == 429 && (e.RetryAt == nil || e.RetryAt.Sub(e.At) != 73*time.Second) {
				f.Fatal("lost provider retry time")
			}
			return
		}
		f.Fatal("missing connection")
	}
	check("ok", 200)
	for _, code := range []int{400, 401, 403, 404, 429, 500, 503, 529} {
		step := main
		step.status = code
		step.reply = `{"error":{"message":"should-not-leak"}}`
		if code == 429 {
			step.retry = "73"
		}
		s.expect(step)
		w := f.request("POST", "/v1"+path, f.key, body, code)
		if w.Header().Get("Retry-After") != step.retry || strings.Contains(w.Body.String(), "should-not-leak") {
			f.Fatalf("OpenAI %s %d: Retry-After or error redaction", path, code)
		}
		switch code {
		case 401, 403:
			check("auth", code)
		case 429:
			check("limit", code)
		case 500, 503, 529:
			check("service", code)
		}
	}
	// Broken JSON in a translated response must fail before a success is sent.
	s.expect(providerStep{base: openAIBase, secret: "open-secret", path: path, want: `{"model":"wire-gpt","messages":[{"role":"user","content":"ping"}],"max_completion_tokens":8,"stream":false}`, reply: "{"})
	f.request("POST", "/v1/messages", f.key, `{"model":"wire-open","messages":[{"role":"user","content":"ping"}],"max_tokens":8}`, 502)
	slow := main
	slow.respond = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	s.expect(slow)
	timeout := client.Timeout
	client.Timeout = time.Second
	f.request("POST", "/v1"+path, f.key, body, 504)
	client.Timeout = timeout
	check("timeout", 0)
	recovered := main
	recovered.reply = fixtureChat
	s.expect(recovered)
	f.request("POST", "/v1"+path, f.key, body, 200)
	check("ok", 200)
	if strings.Contains(f.request("GET", "/me", f.member, "", 200).Body.String(), `"diagnostic"`) {
		f.Fatal("admin diagnostics exposed to member")
	}

	// Exercise both credentials on the same endpoint. An extra attempt or one
	// out of order fails the script, even if the client receives a valid answer.
	var model int
	if err := f.db.QueryRow(f.Context(), "SELECT id FROM models WHERE team_id=$1 AND name='wire-open'", f.team).Scan(&model); err != nil {
		f.Fatal(err)
	}
	backup := f.create("providers", `{"name":"wire-backup","base":"https://api.openai.com/v1","protocol":"openai","secret":"backup-secret","consent":true}`)
	f.request("PATCH", fmt.Sprintf("/admin/models/%d", model), f.admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d,"upstream":"backup-id"}]}`, backup), 204)
	f.streamContracts(s, main)
	f.cancelStream(s, main)
	usage := func() [3]int {
		var counts [3]int
		err := f.db.QueryRow(f.Context(), `SELECT k.used,t.used,m.used FROM api_keys k
 JOIN team t ON t.id=k.team_id JOIN models m ON m.team_id=t.id WHERE k.digest=$1 AND m.id=$2`,
			digest(f.key), model).Scan(&counts[0], &counts[1], &counts[2])
		if err != nil {
			f.Fatal(err)
		}
		return counts
	}
	before := usage()
	main.status, main.retry = 429, "120"
	next := providerStep{base: openAIBase, secret: "backup-secret", path: path, want: `{"model":"backup-id","messages":[]}`, reply: fixtureChat}
	s.expect(main, next, next)
	for range 2 {
		w := f.request("POST", "/v1"+path, f.key, body, 200)
		if diff := jsonDifference(fixtureChat, w.Body.String()); diff != "" {
			f.Fatal("backup response:", diff)
		}
	}
	s.done()
	if got := usage(); got != [3]int{before[0] + 2, before[1] + 2, before[2] + 2} {
		f.Fatal("three provider attempts for two client requests must charge each counter twice")
	}
	// Neither a scoped key nor another team can use this published alias.
	f.create("keys", fmt.Sprintf(`{"name":"wire-limited","daily":10,"account":%d,"models":[%d]}`, f.owner, model))
	f.request("POST", "/v1/messages", f.key, `{"model":"wire-anth","messages":[]}`, 404)
	f.create("keys", `{"name":"wire-other-team","daily":10,"account":1000}`)
	f.request("POST", "/v1"+path, f.key, body, 404)
}

// The provider deliberately waits for cancellation before returning. The
// client can only reach cancel if both TLS connections flush the first event.
func (f *providerFixture) cancelStream(s *providerScript, step providerStep) {
	const event = "data: {\"choices\":[]}\n\n"
	stopped := make(chan struct{})
	step.want = `{"model":"wire-gpt","messages":[],"stream":true}`
	step.respond = func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, event)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		close(stopped)
	}
	s.expect(step)
	server := httptest.NewTLSServer(f.handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(f.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", server.URL+"/v1/chat/completions", strings.NewReader(`{"model":"wire-open","messages":[],"stream":true}`))
	if err != nil {
		f.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+f.key)
	req.Header.Set("Content-Type", "application/json")
	client := server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		f.Fatal("OpenAI SSE: first event did not arrive", err)
	}
	defer resp.Body.Close()
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || line != "data: {\"choices\":[]}\n" || resp.StatusCode != 200 {
		f.Fatal("OpenAI SSE: first event")
	}
	if blank, err := reader.ReadString('\n'); err != nil || blank != "\n" {
		f.Fatal("OpenAI SSE: missing event boundary")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		f.Fatal("OpenAI SSE: client cancellation did not reach provider")
	}
}

// A deliberately short body ends the stream with unexpected EOF. If the
// gateway ever starts a second attempt, the server has no matching step.
func (f *providerFixture) streamContracts(s *providerScript, step providerStep) {
	const event = "data: {\"choices\":[]}\n\n"
	const body = `{"model":"wire-open","messages":[],"stream":true}`
	step.want = `{"model":"wire-gpt","messages":[],"stream":true}`
	for _, prefix := range []string{"", event} {
		step.respond = func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Content-Length", "999")
			w.WriteHeader(200)
			w.(http.Flusher).Flush()
			io.WriteString(w, prefix)
		}
		s.expect(step)
		w := f.request("POST", "/v1/chat/completions", f.key, body, 200)
		if w.Body.String() != prefix || w.Flushed != (prefix != "") {
			f.Fatal("truncated SSE: changed prefix or flush")
		}
		var status int
		if err := f.db.QueryRow(f.Context(), "SELECT status FROM requests WHERE model='wire-open' ORDER BY id DESC LIMIT 1").Scan(&status); err != nil || status != 502 {
			f.Fatal("truncated SSE: audit status", status, err)
		}
	}
}
