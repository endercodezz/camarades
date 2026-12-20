package codex

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func chatPayload(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var p map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChatRequest(t *testing.T) {
	body, opts, err := ChatRequest(chatPayload(t, `{"model":"m","stream":true,"stream_options":{"include_usage":true},
 "max_tokens":10,"temperature":0.2,"reasoning_effort":"high","parallel_tool_calls":false,
 "tool_choice":{"type":"function","function":{"name":"read"}},
 "tools":[{"type":"function","function":{"name":"read","description":"Read a file","parameters":{"type":"object"}}}],
 "response_format":{"type":"json_schema","json_schema":{"name":"out","schema":{"type":"object"},"strict":true}},
 "messages":[{"role":"system","content":"one"},{"role":"developer","content":[{"type":"text","text":"two"}]},
  {"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,AA","detail":"low"}}]},
  {"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read","arguments":"{\"p\":1}"}}]},
  {"role":"tool","tool_call_id":"call_1","content":"file"},
  {"role":"system","content":"late"},
  {"role":"assistant","content":"done"}]}`))
	if err != nil || !opts.Stream || !opts.Usage {
		t.Fatal(err, opts)
	}
	var got struct {
		Model             string
		Instructions      string
		Stream, Store     bool
		Input             []map[string]any
		Tools             []map[string]any
		ToolChoice        map[string]string `json:"tool_choice"`
		ParallelToolCalls bool              `json:"parallel_tool_calls"`
		Reasoning         map[string]string
		Text              struct{ Format map[string]any }
	}
	if err = json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.Model != "m" || got.Instructions != "one\n\ntwo" || !got.Stream || got.Store || got.ParallelToolCalls || got.Reasoning["effort"] != "high" ||
		got.ToolChoice["name"] != "read" || got.Tools[0]["name"] != "read" || got.Tools[0]["description"] != "Read a file" || got.Text.Format["name"] != "out" {
		t.Fatalf("unexpected request: %s", body)
	}
	kinds := []string{}
	for _, item := range got.Input {
		kinds = append(kinds, item["type"].(string)+":"+func() string { r, _ := item["role"].(string); return r }())
	}
	if strings.Join(kinds, ",") != "message:user,function_call:,function_call_output:,message:developer,message:assistant" {
		t.Fatal(kinds)
	}
	for _, s := range []string{`"input_image"`, `"detail":"low"`, `"call_id":"call_1"`, `"output":"file"`, `"output_text"`} {
		if !strings.Contains(string(body), s) {
			t.Error("missing ", s)
		}
	}
	for _, s := range []string{"max_tokens", "temperature", "messages", `"system"`} {
		if strings.Contains(string(body), s) {
			t.Error("kept ", s)
		}
	}
	for _, bad := range []string{`{"model":"m"}`, `{"messages":[{"role":"user","content":5}]}`, `{"messages":[{"role":"function","content":"x"}]}`,
		`{"messages":[{"role":"user","content":[{"type":"input_audio"}]}]}`, `{"messages":[{"role":"tool","content":"x"}]}`,
		`{"messages":[{"role":"user","content":"x"}],"tools":[{"type":"web"}]}`} {
		if _, _, err := ChatRequest(chatPayload(t, bad)); err == nil {
			t.Error("accepted ", bad)
		}
	}
	if body, opts, err = ChatRequest(chatPayload(t, `{"model":"m","messages":[{"role":"user","content":"hi"}]}`)); err != nil || opts.Stream || !strings.Contains(string(body), `"instructions":"You`) {
		t.Fatal("plain request: ", string(body), err)
	}
}

const codexEvents = `event: response.created
data: {"type":"response.created","response":{"id":"resp_42"}}

data: {"type":"response.reasoning_summary_text.delta","delta":"think"}

data: {"type":"response.output_text.delta","delta":"Hel"}

data: {"type":"response.output_text.delta","delta":"lo"}

data: {"type":"response.output_item.done","item":{"type":"function_call","call_id":"c1","name":"read","arguments":"{}"}}

data: {"type":"response.completed","response":{"id":"resp_42","status":"completed","output":[],"usage":{"input_tokens":5,"output_tokens":3,"total_tokens":8,"input_tokens_details":{"cached_tokens":2}}}}

`

func TestChatStream(t *testing.T) {
	var events []string
	err := ChatStream(strings.NewReader(codexEvents), "alias", true, func(b []byte) error { events = append(events, string(b)); return nil })
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(events, "\n")
	for _, s := range []string{`"id":"chatcmpl-42"`, `"model":"alias"`, `"role":"assistant"`, `"reasoning_content":"think"`, `"content":"Hel"`,
		`"tool_calls":[{"function":{"arguments":"{}","name":"read"},"id":"c1","index":0,"type":"function"}]`, `"finish_reason":"tool_calls"`, `"choices":[]`, `"prompt_tokens":5`, `"cached_tokens":2`} {
		if !strings.Contains(all, s) {
			t.Errorf("missing %s in\n%s", s, all)
		}
	}
	if events[len(events)-1] != "[DONE]" || strings.Count(all, `"role"`) != 1 {
		t.Fatal(all)
	}
	for _, chunk := range events[:len(events)-1] {
		var c struct{ ID, Object string }
		if json.Unmarshal([]byte(chunk), &c) != nil || c.ID != "chatcmpl-42" || c.Object != "chat.completion.chunk" {
			t.Fatal("bad chunk ", chunk)
		}
	}
	events = nil
	_ = ChatStream(strings.NewReader("data: {\"type\":\"response.output_text.delta\",\"delta\":\"a\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"b\"}\n\n"), "m", false, func(b []byte) error { events = append(events, string(b)); return nil })
	var ids []string
	for _, e := range events {
		var c struct{ ID string }
		_ = json.Unmarshal([]byte(e), &c)
		ids = append(ids, c.ID)
	}
	if len(ids) != 3 || ids[0] != ids[2] || ids[0] == "" {
		t.Fatal("chunk IDs must be stable: ", ids)
	}
	for _, stream := range []string{"data: {\"type\":\"response.output_text.delta\",\"delta\":\"a\"}\n\n", "data: {\"type\":\"response.failed\",\"response\":{}}\n\n"} {
		if err := ChatStream(strings.NewReader(stream), "m", false, func([]byte) error { return nil }); err == nil {
			t.Error("accepted ", stream)
		}
	}
	stop := errors.New("stop")
	if err := ChatStream(strings.NewReader(codexEvents), "m", false, func([]byte) error { return stop }); !errors.Is(err, stop) {
		t.Fatal("write error lost")
	}
	events = nil
	_ = ChatStream(strings.NewReader(`data: {"type":"response.incomplete","response":{"incomplete_details":{"reason":"max_output_tokens"}}}`+"\n\n"), "m", false, func(b []byte) error { events = append(events, string(b)); return nil })
	if !strings.Contains(strings.Join(events, ""), `"finish_reason":"length"`) {
		t.Fatal(events)
	}
}

func TestChatResult(t *testing.T) {
	data, err := ChatResult([]byte(`{"id":"resp_1","status":"completed","output":[{"type":"reasoning","summary":[{"text":"why"}]},
 {"type":"message","content":[{"type":"output_text","text":"Hi"}]},{"type":"function_call","call_id":"c","name":"f","arguments":"{}"}],
 "usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}}`), "alias")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{`"object":"chat.completion"`, `"id":"chatcmpl-1"`, `"model":"alias"`, `"content":"Hi"`, `"reasoning_content":"why"`, `"finish_reason":"tool_calls"`, `"total_tokens":3`} {
		if !strings.Contains(string(data), s) {
			t.Errorf("missing %s in %s", s, data)
		}
	}
	if data, _ = ChatResult([]byte(`{"output":[]}`), "m"); !strings.Contains(string(data), `"content":null`) || !strings.Contains(string(data), `"finish_reason":"stop"`) {
		t.Fatal(string(data))
	}
	if _, err = ChatResult([]byte(`{"status":"failed"}`), "m"); err == nil {
		t.Fatal("accepted failed response")
	}
}
