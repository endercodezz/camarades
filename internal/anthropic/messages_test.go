package anthropic

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func object(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func toChat(t *testing.T, body string, style Style) string {
	t.Helper()
	out, err := ToChat(object(t, body), style)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}

const agentRequest = `{"model":"m","max_tokens":50,"stream":true,"temperature":0.5,"top_k":3,"stop_sequences":["END"],
"system":[{"type":"text","text":"rules","cache_control":{"type":"ephemeral"}}],
"thinking":{"type":"adaptive"},"output_config":{"effort":"max"},
"tools":[{"name":"read","description":"Reads","input_schema":{"type":"object"}}],"tool_choice":{"type":"any","disable_parallel_tool_use":true},
"messages":[{"role":"user","content":"hi"},{"role":"system","content":"extra"},
{"role":"assistant","content":[{"type":"thinking","thinking":"plan","signature":"camarades:SIG"},{"type":"text","text":"ok"},{"type":"tool_use","id":"t1","name":"read","input":{"a":1}},{"type":"tool_use","id":"t2","name":"read","input":{}}]},
{"role":"user","content":[{"type":"text","text":"look"},{"type":"tool_result","tool_use_id":"t1","content":[{"type":"text","text":"one"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUJD"}}]},{"type":"tool_result","tool_use_id":"t2","content":"two"}]}]}`

func TestToChat(t *testing.T) {
	got := toChat(t, agentRequest, Style{})
	for _, want := range []string{
		`{"content":"rules\n\nextra","role":"system"},{"content":"hi","role":"user"}`,
		`"tool_calls":[{"function":{"arguments":"{\"a\":1}","name":"read"},"id":"t1","type":"function"}`,
		`{"content":"one","role":"tool","tool_call_id":"t1"},{"content":"two","role":"tool","tool_call_id":"t2"},{"content":[{"text":"look","type":"text"},{"image_url":{"url":"data:image/png;base64,QUJD"},"type":"image_url"}],"role":"user"}`,
		`"max_tokens":50`, `"stop":["END"]`, `"tool_choice":"required"`, `"parallel_tool_calls":false`, `"stream_options":{"include_usage":true}`, `"parameters":{"type":"object"}`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	for _, leak := range []string{"plan", "SIG", "top_k", "cache_control", "effort", `"thinking"`} {
		if strings.Contains(got, leak) {
			t.Errorf("%s leaked: %s", leak, got)
		}
	}
	got = toChat(t, agentRequest, Style{Reasoning: true, Signatures: true, Effort: true, NoStreamUsage: true, CompletionTokens: true})
	for _, want := range []string{`"reasoning_content":"plan"`, `"extra_content":{"google":{"thought_signature":"SIG"}}`, `"reasoning_effort":"xhigh"`, `"max_completion_tokens":50`} {
		if strings.Count(got, want) != 1 {
			t.Errorf("want one %s in %s", want, got)
		}
	}
	if strings.Contains(got, "stream_options") {
		t.Error("stream_options kept")
	}
	for _, bad := range []string{`{"messages":[]}`, `{"max_tokens":5,"messages":[{"role":"tool","content":"x"}]}`,
		`{"max_tokens":5,"messages":[{"role":"user","content":[{"type":"image","source":{"type":"url"}}]}]}`, `{"messages":[{"role":"user","content":"hi"}]}`} {
		if _, err := ToChat(object(t, bad), Style{}); err == nil {
			t.Error("accepted ", bad)
		}
	}
}

func TestNormalize(t *testing.T) {
	out, err := Normalize(object(t, agentRequest), false)
	if err != nil {
		t.Fatal(err)
	}
	if s := string(out["messages"]); strings.Contains(s, "camarades") || strings.Contains(s, `"role":"system"`) || !strings.Contains(s, `"tool_use"`) {
		t.Error("messages not cleaned: ", s)
	}
	if s := string(out["system"]); !strings.Contains(s, `"cache_control":{"type":"ephemeral"}`) || !strings.HasSuffix(s, `{"text":"extra","type":"text"}]`) {
		t.Error("system: ", s)
	}
	// A provider's own thinking and its signature stay untouched.
	own := `[{"role":"assistant","content":[{"type":"thinking","thinking":"about camarades","signature":"real"}]}]`
	if out, err = Normalize(object(t, `{"messages":`+own+`}`), false); err != nil || string(out["messages"]) != own {
		t.Error("own thinking changed: ", string(out["messages"]), err)
	}
}

func TestFromChat(t *testing.T) {
	raw, err := FromChat([]byte(`{"choices":[{"message":{"content":"Hi","reasoning_content":"why","tool_calls":[{"id":"c1","function":{"name":"read","arguments":"{\"a\":1}"},"extra_content":{"google":{"thought_signature":"SIG"}}}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"prompt_tokens_details":{"cached_tokens":4}}}`), "m")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"content":[{"signature":"camarades","thinking":"why","type":"thinking"},{"text":"Hi","type":"text"},{"signature":"camarades:SIG","thinking":"","type":"thinking"},{"id":"c1","input":{"a":1},"name":"read","type":"tool_use"}]`,
		`"stop_reason":"tool_use"`, `"input_tokens":6,"output_tokens":2,"cache_read_input_tokens":4`, `"model":"m"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing %s in %s", want, raw)
		}
	}
	for _, bad := range []string{`{}`, `{"choices":[{"message":{"tool_calls":[{"id":"c","function":{"name":"x","arguments":"{"}}]}}]}`} {
		if _, err := FromChat([]byte(bad), "m"); err == nil {
			t.Error("accepted ", bad)
		}
	}
}

func messageEvents(t *testing.T, want error, chunks ...string) string {
	t.Helper()
	var out strings.Builder
	s := NewStream("m", func(event string, data []byte) error {
		out.WriteString(event + " " + string(data) + "\n")
		return nil
	})
	if err := s.Read(strings.NewReader("data: " + strings.Join(chunks, "\n\ndata: ") + "\n\n")); !errors.Is(err, want) {
		t.Fatalf("got %v, want %v: %s", err, want, out.String())
	}
	return out.String()
}

func TestStream(t *testing.T) {
	got := messageEvents(t, nil, `{"choices":[{"delta":{"role":"assistant","content":""}}]}`,
		`{"choices":[{"delta":{"reasoning_content":"why"}}]}`,
		`{"choices":[{"delta":{"content":"He"}}]}`, `{"choices":[{"delta":{"content":"llo"}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"read","arguments":""}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"a\":"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}]}`,
		// Gemini style: a complete call under the same index, with a signature.
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c2","function":{"name":"list","arguments":"{}"},"extra_content":{"google":{"thought_signature":"SIG"}}}]},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":7,"completion_tokens":3}}`, `[DONE]`)
	var order []string
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		_, data, _ := strings.Cut(line, " ")
		var e struct {
			Type  string
			Index int
			Block struct{ Type string } `json:"content_block"`
			Delta struct{ Type string }
		}
		if json.Unmarshal([]byte(data), &e) != nil {
			t.Fatal("bad event: ", line)
		}
		order = append(order, strings.TrimSpace(strings.TrimPrefix(e.Type, "content_block_")+" "+e.Block.Type+e.Delta.Type))
	}
	if s := strings.Join(order, "|"); s != "message_start|start thinking|delta thinking_delta|delta signature_delta|stop|start text|delta text_delta|delta text_delta|stop|"+
		"start tool_use|delta input_json_delta|delta input_json_delta|stop|start thinking|delta signature_delta|stop|start tool_use|delta input_json_delta|stop|message_delta|message_stop" {
		t.Fatal("event order: ", s)
	}
	for _, want := range []string{`"signature":"camarades:SIG"`, `"stop_reason":"tool_use"`, `"input_tokens":7,"output_tokens":3`, `"index":4`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
		}
	}
	const text = `{"choices":[{"delta":{"content":"a"}}]}`
	if got = messageEvents(t, nil, text, `{"choices":[{"delta":{},"finish_reason":"length"}]}`); !strings.Contains(got, `"stop_reason":"max_tokens"`) {
		t.Error("no [DONE]: ", got)
	}
	if got = messageEvents(t, Failed, text); strings.Contains(got, "message_stop") {
		t.Error("cut stream looks complete")
	}
	messageEvents(t, Failed, text, `{"error":{"message":"x"}}`)
	if got = messageEvents(t, nil, `{"choices":[{"delta":{"content":[{"type":"thinking","thinking":[{"type":"text","text":"hm"}]},{"type":"text","text":"yes"}]},"finish_reason":"stop"}]}`); !strings.Contains(got, `"thinking":"hm"`) || !strings.Contains(got, `"text":"yes"`) {
		t.Error("content parts: ", got)
	}
}
