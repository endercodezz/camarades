package antigravity

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
)

func translate(t *testing.T, body string) (*Request, string) {
	t.Helper()
	var payload map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &payload); err != nil {
		t.Fatal(err)
	}
	r, err := FromChat(payload)
	if err != nil {
		t.Fatal(err)
	}
	out, err := r.Body("my-project")
	if err != nil {
		t.Fatal(err)
	}
	return r, string(out)
}

func TestRequest(t *testing.T) {
	const talk = `"messages":[{"role":"system","content":"rules"},{"role":"user","content":[{"type":"text","text":"look"},{"type":"image_url","image_url":{"url":"data:image/png;base64,QUJD"}}]},
 {"role":"assistant","content":null,"tool_calls":[{"id":"a","type":"function","function":{"name":"read file","arguments":"{\"p\":1}"},"extra_content":{"google":{"thought_signature":"SIGNED"}}},{"id":"b","type":"function","function":{"name":"list","arguments":""}}]},
 {"role":"tool","tool_call_id":"a","content":"one"},{"role":"tool","tool_call_id":"b","content":"two"}],
 "tools":[{"type":"function","function":{"name":"read file","parameters":{"$defs":{"P":{"type":["integer","null"],"minimum":1}},"type":"object","additionalProperties":false,"properties":{"p":{"$ref":"#/$defs/P"},"mode":{"anyOf":[{"type":"null"},{"type":"object","properties":{"k":{"enum":["x","y"]}},"required":["k"]}]}},"required":["p","gone"]}}},{"type":"function","function":{"name":"list"}}],
 "tool_choice":"required","reasoning_effort":"high","max_tokens":5000`
	r, s := translate(t, `{"model":"gemini-3-pro",`+talk+`}`)
	for _, want := range []string{
		`"project":"my-project"`, `"systemInstruction":{"role":"user","parts":[{"text":"rules"}]}`,
		`"inlineData":{"data":"QUJD","mimeType":"image/png"}`, `"thoughtSignature":"SIGNED"`, `"thinkingLevel":"high"`, `"mode":"ANY"`,
		`"nullable":true,"type":"integer"`, `"enum":["x","y"]`, `"nullable":true,"properties":{"k":`, `"required":["k"]`, `"required":["p"]`, `"result":"one"`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %s in %s", want, s)
		}
	}
	for _, bad := range []string{"additionalProperties", "$defs", "minimum", "maxOutputTokens", "read file", skip} {
		if strings.Contains(s, bad) {
			t.Fatalf("unexpected %s in %s", bad, s)
		}
	}
	if len(r.Names) != 1 || strings.Count(s, `"role":"user"`) != 3 {
		t.Fatal("tool names or parallel results lost", s)
	}
	_, s = translate(t, `{"model":"claude-opus-4-6-thinking",`+talk+`}`)
	if strings.Contains(s, "SIGNED") || strings.Count(s, skip) != 2 || !strings.Contains(s, `"maxOutputTokens":5000`) || !strings.Contains(s, `"thinkingBudget":4999`) {
		t.Fatal("wrong Claude request", s)
	}
	for _, bad := range []string{
		`{"model":"m","messages":[]}`, `{"model":"m","messages":[{"role":"tool","tool_call_id":"x","content":"y"}]}`,
		`{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://internal/x.png"}}]}]}`,
	} {
		var payload map[string]json.RawMessage
		_ = json.Unmarshal([]byte(bad), &payload)
		if _, err := FromChat(payload); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestRecursiveSchema(t *testing.T) {
	var in map[string]any
	_ = json.Unmarshal([]byte(`{"$defs":{"N":{"type":"object","properties":{"next":{"$ref":"#/$defs/N"}}}},"$ref":"#/$defs/N"}`), &in)
	if out := schema(in); out["type"] != "object" {
		t.Fatal(out)
	}
}

const answer = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"hmm","thought":true}]}}]}}

data: {"response":{"candidates":[{"content":{"parts":[{"text":"hi"},{"functionCall":{"name":"list","args":{"a":1}},"thoughtSignature":"S"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2,"thoughtsTokenCount":3,"totalTokenCount":10}}}

`

func TestAnswer(t *testing.T) {
	r := &Request{Model: "gemini-3-pro", Usage: true}
	data, err := io.ReadAll(r.ToChatStream(io.NopCloser(strings.NewReader(answer))))
	s := string(data)
	if err != nil || !strings.HasSuffix(s, "data: [DONE]\n\n") {
		t.Fatal(s, err)
	}
	whole, err := r.ToChat(strings.NewReader(answer), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{s, string(whole)} {
		for _, want := range []string{`"reasoning_content":"hmm"`, `"content":"hi"`, `"arguments":"{\"a\":1}"`, `"thought_signature":"S"`, `"finish_reason":"tool_calls"`, `"prompt_tokens":5,"completion_tokens":5,"total_tokens":10`} {
			if !strings.Contains(out, want) {
				t.Fatalf("missing %s in %s", want, out)
			}
		}
	}
	// A cut off or failed answer must not look complete.
	cut := strings.Replace(answer, `,"finishReason":"STOP"`, "", 1)
	if data, err = io.ReadAll(r.ToChatStream(io.NopCloser(strings.NewReader(cut)))); err == nil || strings.Contains(string(data), "[DONE]") {
		t.Fatal("truncated stream accepted")
	}
	if _, err = r.ToChat(strings.NewReader(cut), 1<<20); err == nil {
		t.Fatal("truncated answer accepted")
	}
	if _, err = r.ToChat(strings.NewReader(answer), 20); !errors.Is(err, bufio.ErrTooLong) {
		t.Fatal("limit ignored", err)
	}
}
