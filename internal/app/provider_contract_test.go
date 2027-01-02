package app

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	anthropicFixtureBase = "https://api.anthropic.com/v1"
	fixtureChat          = `{"id":"chat-1","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14,"prompt_tokens_details":{"cached_tokens":4}}}`
	fixtureMessage       = `{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"cache_read_input_tokens":4,"cache_creation_input_tokens":2,"output_tokens":3}}`
)

// Each profile uses the public hostname so compatible.go selects the real
// adapter. The script's transport connects only to the ephemeral TLS listener.
func testProviderContracts(t *testing.T, f providerFixture) {
	script, client := newProviderScript(t)
	f.T = t
	f.handler = newHandler(f.db, Options{Master: "master"}, true, client)
	for _, p := range []struct{ name, base, protocol, secret, id, path string }{
		{"wire-open", openAIBase, "openai", "open-secret", "wire-gpt", "/models"},
		{"wire-anth", anthropicFixtureBase, "anthropic", "anth-secret", "wire-claude", "/models?limit=1000"},
	} {
		id := f.create("providers", fmt.Sprintf(`{"name":%q,"base":%q,"protocol":%q,"secret":%q,"consent":true}`, p.name, p.base, p.protocol, p.secret))
		script.expect(providerStep{base: p.base, path: p.path, secret: p.secret, reply: fmt.Sprintf(`{"data":[{"id":%q}]}`, p.id)})
		list := f.request("POST", fmt.Sprintf("/admin/providers/%d/models", id), f.admin, "", 200)
		if !strings.Contains(list.Body.String(), p.id) {
			t.Fatalf("%s: missing discovery result", p.name)
		}
		f.create("models", fmt.Sprintf(`{"name":%q,"team":%d,"upstream":%q,"provider":%d}`, p.name, f.team, p.id, id))
	}
	list := f.request("GET", "/v1/models", f.key, "", 200).Body.String()
	if !strings.Contains(list, "wire-open") || !strings.Contains(list, "wire-anth") {
		t.Fatal("published models missing")
	}
	for _, tc := range nativeContracts {
		t.Run(tc.name, func(t *testing.T) {
			sub := f
			sub.T = t
			base, secret, alias, id := openAIBase, "open-secret", "wire-open", "wire-gpt"
			if strings.HasPrefix(tc.path, "/messages") {
				base, secret, alias, id = anthropicFixtureBase, "anth-secret", "wire-anth", "wire-claude"
			}
			body := `{"model":"` + alias + `",` + tc.input + `}`
			expected := `{"model":"` + id + `",` + tc.expected + `}`
			script.expect(providerStep{base: base, secret: secret, path: tc.path, want: expected, reply: tc.reply})
			w := sub.request("POST", "/v1"+tc.path, sub.key, body, 200)
			if eventReply(tc.reply) {
				if !w.Flushed || w.Header().Get("Content-Type") != "text/event-stream" || w.Body.String() != tc.reply {
					t.Errorf("%s: incomplete event stream", tc.path)
				}
			} else if diff := jsonDifference(tc.reply, w.Body.String()); diff != "" {
				t.Errorf("%s: client response at %s", tc.path, diff)
			}
			script.done()
		})
	}
	f.translatedContracts(script)
	f.historyContracts(script)
	f.failureContracts(script, client)
}

// Fragments share unchanged fields but spell out normalized fields separately.
const (
	chatFields = `"messages":[{"role":"system","content":"rules"},{"role":"user","content":[{"type":"text","text":"describe"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA==","detail":"low"}}]}],
 "stream":false,"stream_options":null,"temperature":0,"top_p":1,"stop":[],"frequency_penalty":0,"presence_penalty":0,"seed":1,"logprobs":true,"top_logprobs":1,"logit_bias":{},"reasoning_effort":"low","response_format":{"type":"json_object"},"tools":[{"type":"function","function":{"name":"lookup","parameters":{"type":"object"}}}],"tool_choice":"auto","parallel_tool_calls":false`
	responseFields = `"input":[{"role":"user","content":[{"type":"input_text","text":"hello"}]}],"instructions":"rules","stream":false,"stream_options":null,"max_output_tokens":25,"temperature":0,"top_p":1,"reasoning":{"effort":"low"},"text":{},"tools":[],"tool_choice":"auto","parallel_tool_calls":false,"truncation":"auto"`
	countFields    = `"messages":[{"role":"user","content":"question"}],"system":"rules","thinking":{"type":"disabled"},"tools":[{"name":"lookup","input_schema":{"type":"object"}}],"tool_choice":{"type":"auto"}`
	messageFields  = countFields + `,"max_tokens":32,"stream":false,"stop_sequences":[],"temperature":0,"top_k":1,"top_p":1,"output_config":{"effort":"low"},"cache_control":{"type":"ephemeral"}`
	embedFields    = `"input":["hello"],"encoding_format":"float","dimensions":2`
	responseReply  = `{"id":"resp_1","status":"completed","output":[],"usage":{"input_tokens":11,"input_tokens_details":{"cached_tokens":4},"output_tokens":3,"total_tokens":14}}`
)

var nativeContracts = []struct{ name, path, input, expected, reply string }{
	{"OpenAI/chat-stream", "/chat/completions", `"messages":[],"stream":true`, `"messages":[],"stream":true`,
		"data: " + `{"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}` + "\n\ndata: [DONE]\n\n"},
	{"OpenAI/responses-stream", "/responses", `"input":"hello","stream":true`, `"input":"hello","stream":true,"store":false`,
		"event: response.completed\ndata: " + `{"type":"response.completed","response":` + responseReply + "}\n\n"},
	{"Anthropic/messages-stream", "/messages", `"messages":[],"max_tokens":8,"stream":true`, `"messages":[],"max_tokens":8,"stream":true`,
		"event: message_delta\ndata: " + `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}` + "\n\nevent: message_stop\ndata: " + `{"type":"message_stop"}` + "\n\n"},
	{"OpenAI/chat", "/chat/completions", chatFields + `,"max_tokens":8,"store":true`, chatFields + `,"max_completion_tokens":8,"store":false`, fixtureChat},
	{"OpenAI/precedence", "/chat/completions", `"messages":[],"max_tokens":8,"max_completion_tokens":6`, `"messages":[],"max_completion_tokens":6`, fixtureChat},
	{"OpenAI/null", "/chat/completions", `"messages":[],"stop":null,"store":null,"tools":null`, `"messages":[],"stop":null,"store":false,"tools":null`, fixtureChat},
	{"OpenAI/responses", "/responses", responseFields + `,"store":true`, responseFields + `,"store":false`, responseReply},
	{"OpenAI/default-store", "/responses", `"input":""`, `"input":"","store":false`, responseReply},
	{"OpenAI/embeddings", "/embeddings", embedFields, embedFields, `{"data":[{"embedding":[0.25,0.75]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`},
	{"Anthropic/messages", "/messages", messageFields + `,"metadata":{"user_id":"private"},"context_management":{}`, messageFields, fixtureMessage},
	{"Anthropic/count", "/messages/count_tokens", countFields + `,"metadata":null`, countFields, `{"input_tokens":11}`},
}

// A new public field must be exercised by a fixture, even without PostgreSQL.
func TestProviderFieldCoverage(t *testing.T) {
	seen := map[string]map[string]json.RawMessage{}
	for _, tc := range nativeContracts {
		m := seen[tc.path]
		if m == nil {
			m = map[string]json.RawMessage{}
			seen[tc.path] = m
		}
		if json.Unmarshal([]byte("{"+tc.input+"}"), &m) != nil || !json.Valid([]byte("{"+tc.expected+"}")) || (!eventReply(tc.reply) && !json.Valid([]byte(tc.reply))) {
			t.Fatal(tc.name, "invalid contract")
		}
	}
	for path, names := range fields {
		for _, name := range names {
			if seen[path][name] == nil {
				t.Errorf("%s: missing fixture for %s", path, name)
			}
		}
	}
}

func (f *providerFixture) translatedContracts(s *providerScript) {
	s.expect(providerStep{base: anthropicFixtureBase, secret: "anth-secret", path: "/messages",
		want: `{"model":"wire-claude","max_tokens":8,"stream":false,"system":"rules","messages":[{"role":"user","content":[{"type":"text","text":"hello"}]}]}`, reply: fixtureMessage})
	w := f.request("POST", "/v1/chat/completions", f.key, `{"model":"wire-anth","max_tokens":8,"messages":[{"role":"system","content":"rules"},{"role":"user","content":"hello"}]}`, 200)
	var chat struct {
		Usage   json.RawMessage
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct{ Content string }
		}
	}
	if json.Unmarshal(w.Body.Bytes(), &chat) != nil || len(chat.Choices) != 1 || chat.Choices[0].Message.Content != "ok" || chat.Choices[0].Finish != "stop" {
		f.Fatal("Anthropic -> Chat: choices")
	}
	if diff := jsonDifference(`{"prompt_tokens":11,"completion_tokens":3,"total_tokens":14,"prompt_tokens_details":{"cached_tokens":4}}`, string(chat.Usage)); diff != "" {
		f.Fatal("Anthropic -> Chat: usage", diff)
	}
	s.expect(providerStep{base: openAIBase, secret: "open-secret", path: "/chat/completions", want: `{"model":"wire-gpt","messages":[{"role":"system","content":"rules"},{"role":"user","content":"hello"}],"max_completion_tokens":8,"stream":false}`, reply: fixtureChat})
	r := httptestMessages(f.key, `{"model":"wire-open","system":"rules","messages":[{"role":"user","content":"hello"}],"max_tokens":8}`)
	w = httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	var msg struct {
		Stop    string `json:"stop_reason"`
		Content []struct{ Text string }
		Usage   struct {
			Cached int `json:"cache_read_input_tokens"`
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		}
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &msg) != nil || msg.Stop != "end_turn" || len(msg.Content) != 1 || msg.Content[0].Text != "ok" || msg.Usage.Input != 7 || msg.Usage.Cached != 4 || msg.Usage.Output != 3 {
		f.Fatal("Chat -> Messages: stop_reason, content or usage")
	}
}

func httptestMessages(key, body string) *http.Request {
	r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
	r.Header.Set("X-Api-Key", key)
	r.Header.Set("Anthropic-Version", "2023-06-01")
	r.Header.Set("Anthropic-Beta", "private")
	r.Header.Set("Cookie", "private")
	return r
}
