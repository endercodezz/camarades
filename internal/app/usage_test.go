package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestTokenUsage(t *testing.T) {
	long := strings.Repeat("x", 100<<10)
	for _, tc := range []struct {
		name, body string
		tokens     int64
		missing    bool
	}{
		{name: "chat", body: fixtureChat, tokens: 14},
		{name: "embeddings", body: `{"data":[{"embedding":[0.5]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`, tokens: 7},
		{name: "responses", body: responseReply, tokens: 14},
		// Anthropic reports cached input apart from input_tokens: 5+4+2+3.
		{name: "messages", body: fixtureMessage, tokens: 14},
		{name: "reasoning only in total", body: `{"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":40}}`, tokens: 40},
		{name: "pretty JSON", body: "\n{\n \"id\": \"1\",\n \"usage\":\n {\n \"prompt_tokens\": 2,\n \"completion_tokens\": 3\n }\n}\n", tokens: 5},
		{name: "chat stream", tokens: 14, body: "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}],\"usage\":null}\n\n" +
			"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":3,\"total_tokens\":14}}\n\ndata: [DONE]\n\n"},
		// Some providers repeat growing numbers in every chunk.
		{name: "cumulative stream", tokens: 14, body: "data: {\"choices\":[{}],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":1}}\r\n\r\n" +
			"data: {\"choices\":[{}],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":3}}\r\n\r\n"},
		{name: "responses stream", tokens: 14, body: "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"r\",\"usage\":null}}\n\n" +
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"output\":[{\"text\":\"" + long + "\"}],\"usage\":{\"input_tokens\":11,\"input_tokens_details\":{\"cached_tokens\":4},\"output_tokens\":3,\"total_tokens\":14}}}\n\n"},
		{name: "messages stream", tokens: 61, body: "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"usage\":{\"input_tokens\":5,\"cache_read_input_tokens\":4,\"cache_creation_input_tokens\":2,\"output_tokens\":1}}}\n\n" +
			"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{},\"usage\":{\"output_tokens\":50}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"},
		// A client that leaves early still pays for the input Anthropic announced.
		{name: "cancelled messages stream", tokens: 6, body: "event: message_start\ndata: {\"message\":{\"usage\":{\"input_tokens\":5,\"output_tokens\":1}}}\n\nevent: content_block_delta\ndata: {\"del"},
		{name: "names in generated text", missing: true, body: `{"choices":[{"message":{"content":"\"usage\":{\"prompt_tokens\":99}","usage":{"prompt_tokens":99}}}],"data":{"usage":{"prompt_tokens":99}},"note":"usage"}`},
		{name: "not reported", missing: true, body: "data: {\"choices\":[{\"delta\":{}}]}\n\ndata: [DONE]\n\n"},
		{name: "unexpected shape", missing: true, body: `{"usage":"many","other":{"usage":[1]}}`},
		{name: "negative and huge", tokens: maxReported, body: `{"usage":{"prompt_tokens":-5,"completion_tokens":9000000000000000000}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for name, source := range map[string]io.Reader{"whole": strings.NewReader(tc.body), "by byte": iotest.OneByteReader(strings.NewReader(tc.body))} {
				w := &logWriter{ResponseWriter: httptest.NewRecorder()}
				resp := &http.Response{StatusCode: 200, Body: io.NopCloser(source)}
				meter(w, resp, false)
				got, err := io.ReadAll(resp.Body)
				if err != nil || string(got) != tc.body {
					t.Fatal(name, "body changed", err)
				}
				if w.usage.reported == tc.missing || w.usage.tokens() != tc.tokens {
					t.Errorf("%s: %d tokens, reported %t", name, w.usage.tokens(), w.usage.reported)
				}
			}
		})
	}
}

func TestStripUsage(t *testing.T) {
	const first = "data: {\"choices\":[{\"delta\":{\"content\":\"\\\"usage\\\"\"}}],\"usage\":null}\n\n"
	const extra = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3}}\n\n"
	const done = "data: [DONE]\n\n"
	long := "data: {\"choices\":[{\"delta\":{\"content\":\"" + strings.Repeat("y", 3*maxUsageLine) + "\"}}]}\n\n"
	merged := "data: {\"choices\":[{\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":2,\"completion_tokens\":3}}\n\n"
	for name, tc := range map[string]struct{ in, out string }{
		"extra chunk":         {first + extra + done, first + done},
		"extra chunk, CRLF":   {strings.ReplaceAll(first+extra+done, "\n", "\r\n"), strings.ReplaceAll(first+done, "\n", "\r\n")},
		"long line":           {long + extra + long + done, long + long + done},
		"usage in last chunk": {first + merged + done, first + merged + done},
		"plain JSON":          {fixtureChat, fixtureChat},
		"cut off":             {first + `data: {"cho`, first + `data: {"cho`},
	} {
		for _, oneByte := range []bool{false, true} {
			var source io.Reader = strings.NewReader(tc.in)
			if oneByte {
				source = iotest.OneByteReader(source)
			}
			w := &logWriter{ResponseWriter: httptest.NewRecorder()}
			resp := &http.Response{StatusCode: 200, Body: io.NopCloser(source)}
			meter(w, resp, true)
			got, err := io.ReadAll(resp.Body)
			if err != nil || string(got) != tc.out {
				t.Errorf("%s: unexpected stream of %d bytes, want %d: %v", name, len(got), len(tc.out), err)
			}
			if w.usage.reported == (name == "cut off") {
				t.Errorf("%s: usage reported %t", name, w.usage.reported)
			}
		}
	}
}

func TestRequestUsage(t *testing.T) {
	for _, tc := range []struct {
		in, options string
		strip       bool
	}{
		{`{}`, ``, false},
		{`{"stream":false}`, ``, false},
		{`{"stream":true}`, `{"include_usage":true}`, true},
		{`{"stream":true,"stream_options":null}`, `{"include_usage":true}`, true},
		{`{"stream":true,"stream_options":{"include_usage":false,"x":1}}`, `{"include_usage":true,"x":1}`, true},
		{`{"stream":true,"stream_options":{"include_usage":true}}`, `{"include_usage":true}`, false},
		{`{"stream":true,"stream_options":5}`, `5`, false},
	} {
		var payload map[string]json.RawMessage
		if json.Unmarshal([]byte(tc.in), &payload) != nil {
			t.Fatal(tc.in)
		}
		if strip := requestUsage(payload); strip != tc.strip || string(payload["stream_options"]) != tc.options {
			t.Errorf("%s: strip %t, options %s", tc.in, strip, payload["stream_options"])
		}
	}
}
