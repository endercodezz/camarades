package anthropic

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func payload(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var p map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChatRequest(t *testing.T) {
	body, opts, err := ChatRequest(payload(t, `{"model":"claude","stream":true,"stream_options":{"include_usage":true},
 "max_tokens":100,"max_completion_tokens":200,"temperature":1.5,"top_p":0.9,"stop":"END","parallel_tool_calls":false,
 "tools":[{"type":"function","function":{"name":"read","description":"Read a file","parameters":{"type":"object","properties":{"p":{"type":"string"}}}}},
  {"type":"function","function":{"name":"list"}}],
 "tool_choice":"required",
 "messages":[{"role":"system","content":"one"},{"role":"user","content":[{"type":"text","text":"look"},
  {"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}},{"type":"image_url","image_url":"https://example.com/a.png"}]},
  {"role":"assistant","content":"","tool_calls":[{"id":"t1","type":"function","function":{"name":"read","arguments":"{\"p\":\"a\"}"}},
   {"id":"t2","type":"function","function":{"name":"list","arguments":""}}]},
  {"role":"tool","tool_call_id":"t1","content":"A"},{"role":"tool","tool_call_id":"t2","content":[{"type":"text","text":"B"}]},
  {"role":"developer","content":"two"},{"role":"user","content":"next"}]}`))
	if err != nil || !opts.Stream || !opts.Usage {
		t.Fatal(err, opts)
	}
	var got struct {
		Model         string
		System        []map[string]any
		MaxTokens     int `json:"max_tokens"`
		Temperature   float64
		TopP          float64  `json:"top_p"`
		StopSequences []string `json:"stop_sequences"`
		Stream        bool
		ToolChoice    map[string]any `json:"tool_choice"`
		Tools         []map[string]any
		Messages      []struct {
			Role    string
			Content []map[string]any
		}
	}
	if err = json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "claude" || len(got.System) != 1 || got.System[0]["text"] != "one\n\ntwo" || got.System[0]["cache_control"] == nil || got.MaxTokens != 200 || got.Temperature != 1 || got.TopP != 0.9 ||
		strings.Join(got.StopSequences, ",") != "END" || !got.Stream || got.ToolChoice["type"] != "any" || got.ToolChoice["disable_parallel_tool_use"] != true ||
		got.Tools[0]["description"] != "Read a file" || got.Tools[1]["input_schema"] == nil {
		t.Fatalf("unexpected request: %s", body)
	}
	// Only the end of the conversation is marked: Anthropic allows four marks.
	marks := 0
	for _, m := range got.Messages {
		for _, c := range m.Content {
			if c["cache_control"] != nil {
				marks++
			}
		}
	}
	if end := got.Messages[len(got.Messages)-1].Content; marks != 1 || end[len(end)-1]["cache_control"] == nil {
		t.Fatalf("cache marks: %s", body)
	}
	var shape []string
	for _, m := range got.Messages {
		var types []string
		for _, c := range m.Content {
			types = append(types, c["type"].(string))
		}
		shape = append(shape, m.Role+":"+strings.Join(types, "+"))
	}
	// Tool results merge with the next user text into one user turn.
	if strings.Join(shape, " ") != "user:text+image+image assistant:tool_use+tool_use user:tool_result+tool_result+text" {
		t.Fatal(shape)
	}
	for _, s := range []string{`"media_type":"image/png"`, `"data":"AAAA"`, `"url":"https://example.com/a.png"`, `"input":{"p":"a"}`, `"input":{}`, `"content":"B","tool_use_id":"t2","type":"tool_result"`} {
		if !strings.Contains(string(body), s) {
			t.Error("missing ", s)
		}
	}
	if strings.Contains(string(body), `"role":"system"`) || strings.Contains(string(body), "stream_options") || strings.Contains(string(body), `"text":""`) {
		t.Errorf("leaked OpenAI fields: %s", body)
	}
	body, opts, err = ChatRequest(payload(t, `{"model":"m","messages":[{"role":"user","content":"hi"}],"tool_choice":{"type":"function","function":{"name":"x"}}}`))
	if err != nil || opts.Stream || !strings.Contains(string(body), `"max_tokens":8192`) || !strings.Contains(string(body), `"tool_choice":{"name":"x","type":"tool"}`) {
		t.Fatal("defaults: ", string(body), err)
	}
	for _, bad := range []string{`{"model":"m"}`, `{"messages":[{"role":"system","content":"only"}]}`, `{"messages":[{"role":"user","content":""}]}`,
		`{"messages":[{"role":"user","content":[{"type":"input_audio"}]}]}`, `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":"ftp://x"}]}]}`,
		`{"messages":[{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"f","arguments":"not json"}}]}]}`,
		`{"messages":[{"role":"tool","content":"x"}]}`, `{"messages":[{"role":"user","content":"x"}],"response_format":{"type":"json_object"}}`,
		`{"messages":[{"role":"user","content":"x"}],"tool_choice":"sometimes"}`, `{"messages":[{"role":"user","content":"x"}],"max_tokens":0}`} {
		if _, _, err := ChatRequest(payload(t, bad)); err == nil {
			t.Error("accepted ", bad)
		}
	}
}

const events = `event: message_start
data: {"type":"message_start","message":{"id":"msg_7","usage":{"input_tokens":10,"cache_read_input_tokens":4,"output_tokens":1}}}

event: ping
data: {"type":"ping"}

data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}

data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"hmm"}}

data: {"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}

data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Hi"}}

data: {"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"read","input":{}}}

data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"p\":"}}

data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"\"a\"}"}}

data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}

data: {"type":"message_stop"}

`

func TestChatStream(t *testing.T) {
	var out []string
	if err := ChatStream(strings.NewReader(events), "alias", true, func(b []byte) error { out = append(out, string(b)); return nil }); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(out, "\n")
	for _, s := range []string{`"id":"chatcmpl-7"`, `"model":"alias"`, `"role":"assistant"`, `"reasoning_content":"hmm"`, `"content":"Hi"`,
		`{"function":{"arguments":"","name":"read"},"id":"toolu_1","index":0,"type":"function"}`, `{"function":{"arguments":"{\"p\":"},"index":0}`,
		`"finish_reason":"tool_calls"`, `"choices":[]`, `"prompt_tokens":14`, `"completion_tokens":9`, `"cached_tokens":4`} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %s in\n%s", s, all)
		}
	}
	if out[len(out)-1] != "[DONE]" || strings.Count(all, `"role"`) != 1 {
		t.Fatal(all)
	}
	for _, c := range out[:len(out)-1] {
		var v struct{ ID, Object string }
		if json.Unmarshal([]byte(c), &v) != nil || v.ID != "chatcmpl-7" || v.Object != "chat.completion.chunk" {
			t.Fatal("bad chunk ", c)
		}
	}
	for _, bad := range []string{`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"a"}}` + "\n",
		`data: {"type":"error","error":{"type":"overloaded_error"}}` + "\n"} {
		if err := ChatStream(strings.NewReader(bad), "m", false, func([]byte) error { return nil }); !errors.Is(err, Failed) {
			t.Error("accepted ", bad)
		}
	}
	stop := errors.New("stop")
	if err := ChatStream(strings.NewReader(events), "m", false, func([]byte) error { return stop }); !errors.Is(err, stop) {
		t.Fatal("write error lost")
	}
}

func TestChatResult(t *testing.T) {
	data, err := ChatResult([]byte(`{"id":"msg_1","content":[{"type":"thinking","thinking":"why"},{"type":"text","text":"Hi"},
 {"type":"tool_use","id":"t","name":"f","input":{"a":1}}],"stop_reason":"tool_use","usage":{"input_tokens":3,"output_tokens":2}}`), "alias")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"object":"chat.completion"`, `"id":"chatcmpl-1"`, `"model":"alias"`, `"content":"Hi"`, `"reasoning_content":"why"`,
		`"arguments":"{\"a\":1}"`, `"finish_reason":"tool_calls"`, `"total_tokens":5`} {
		if !strings.Contains(string(data), s) {
			t.Errorf("missing %s in %s", s, data)
		}
	}
	if data, _ = ChatResult([]byte(`{"content":[],"stop_reason":"max_tokens"}`), "m"); !strings.Contains(string(data), `"finish_reason":"length"`) || !strings.Contains(string(data), `"content":null`) {
		t.Fatal(string(data))
	}
	if _, err = ChatResult([]byte(`not json`), "m"); err == nil {
		t.Fatal("accepted garbage")
	}
}
