// Package anthropic translates the Chat Completions API to the Anthropic
// Messages API and back, so one OpenAI-compatible client reaches every model.
package anthropic

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// DefaultMaxTokens applies when the client sets no limit; the API requires one.
const DefaultMaxTokens = 8192

// Options describes how the client wants the answer.
type Options struct {
	Stream bool
	Usage  bool
}

var (
	unsupported = errors.New("unsupported chat request")
	// Failed means the provider ended the stream with an error or cut it short.
	Failed = errors.New("provider stream failed")
)

type request struct {
	Model    json.RawMessage `json:"model"`
	Messages []struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		ToolCalls []struct {
			ID       string `json:"id"`
			Function struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function"`
		} `json:"tool_calls"`
		ToolCallID string `json:"tool_call_id"`
	} `json:"messages"`
	Stream        bool `json:"stream"`
	StreamOptions *struct {
		IncludeUsage bool `json:"include_usage"`
	} `json:"stream_options"`
	MaxTokens           *int            `json:"max_tokens"`
	MaxCompletionTokens *int            `json:"max_completion_tokens"`
	Temperature         *float64        `json:"temperature"`
	Effort              string          `json:"reasoning_effort"`
	TopP                *float64        `json:"top_p"`
	Stop                json.RawMessage `json:"stop"`
	Tools               []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
		} `json:"function"`
	} `json:"tools"`
	ToolChoice        json.RawMessage `json:"tool_choice"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls"`
	ResponseFormat    *struct {
		Type string `json:"type"`
	} `json:"response_format"`
}

type part struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Refusal  string          `json:"refusal"`
	ImageURL json.RawMessage `json:"image_url"`
}

type message struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

func image(raw json.RawMessage) (any, error) {
	var url string
	if json.Unmarshal(raw, &url) != nil {
		var v struct{ URL string }
		if json.Unmarshal(raw, &v) != nil {
			return nil, unsupported
		}
		url = v.URL
	}
	if rest, ok := strings.CutPrefix(url, "data:"); ok {
		media, data, ok := strings.Cut(rest, ";base64,")
		if !ok || media == "" || data == "" {
			return nil, unsupported
		}
		return map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": media, "data": data}}, nil
	}
	if strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://") {
		return map[string]any{"type": "image", "source": map[string]string{"type": "url", "url": url}}, nil
	}
	return nil, unsupported
}

// blocks converts message content. Empty text is dropped because the API rejects it.
func blocks(raw json.RawMessage, assistant bool) ([]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil, nil
		}
		return []any{map[string]string{"type": "text", "text": text}}, nil
	}
	var list []part
	if json.Unmarshal(raw, &list) != nil {
		return nil, unsupported
	}
	var out []any
	for _, p := range list {
		switch {
		case p.Type == "text" || (assistant && p.Type == "refusal"):
			if s := p.Text + p.Refusal; s != "" {
				out = append(out, map[string]string{"type": "text", "text": s})
			}
		case p.Type == "image_url" && !assistant:
			b, err := image(p.ImageURL)
			if err != nil {
				return nil, err
			}
			out = append(out, b)
		default:
			return nil, unsupported
		}
	}
	return out, nil
}

// cached marks the end of a prefix worth keeping between requests.
func cached(block any) any {
	out := map[string]any{"cache_control": map[string]string{"type": "ephemeral"}}
	switch b := block.(type) {
	case map[string]string:
		for k, v := range b {
			out[k] = v
		}
	case map[string]any:
		for k, v := range b {
			out[k] = v
		}
	default:
		return block
	}
	return out
}

func plain(raw json.RawMessage) (string, error) {
	list, err := blocks(raw, false)
	if err != nil {
		return "", err
	}
	var text []string
	for _, b := range list {
		t, ok := b.(map[string]string)
		if !ok {
			return "", unsupported
		}
		text = append(text, t["text"])
	}
	return strings.Join(text, "\n"), nil
}

// ChatRequest converts a Chat Completions request to a Messages API request.
func ChatRequest(payload map[string]json.RawMessage) ([]byte, Options, error) {
	var opts Options
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, opts, err
	}
	var req request
	if json.Unmarshal(raw, &req) != nil || len(req.Messages) == 0 {
		return nil, opts, unsupported
	}
	opts.Stream = req.Stream
	opts.Usage = req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	var system []string
	var messages []message
	// Consecutive turns of one role are merged; tool results travel as user turns.
	add := func(role string, content ...any) {
		if len(content) == 0 {
			return
		}
		if n := len(messages); n > 0 && messages[n-1].Role == role {
			messages[n-1].Content = append(messages[n-1].Content, content...)
			return
		}
		messages = append(messages, message{role, content})
	}
	for _, m := range req.Messages {
		switch m.Role {
		case "system", "developer":
			text, err := plain(m.Content)
			if err != nil {
				return nil, opts, err
			}
			if text != "" {
				system = append(system, text)
			}
		case "user":
			content, err := blocks(m.Content, false)
			if err != nil || len(content) == 0 {
				return nil, opts, unsupported
			}
			add("user", content...)
		case "assistant":
			content, err := blocks(m.Content, true)
			if err != nil {
				return nil, opts, err
			}
			for _, call := range m.ToolCalls {
				input := json.RawMessage(call.Function.Arguments)
				if strings.TrimSpace(call.Function.Arguments) == "" {
					input = json.RawMessage("{}")
				}
				var object map[string]json.RawMessage
				if call.ID == "" || call.Function.Name == "" || json.Unmarshal(input, &object) != nil {
					return nil, opts, unsupported
				}
				content = append(content, map[string]any{"type": "tool_use", "id": call.ID, "name": call.Function.Name, "input": input})
			}
			add("assistant", content...)
		case "tool":
			text, err := plain(m.Content)
			if err != nil || m.ToolCallID == "" {
				return nil, opts, unsupported
			}
			add("user", map[string]string{"type": "tool_result", "tool_use_id": m.ToolCallID, "content": text})
		default:
			return nil, opts, unsupported
		}
	}
	if len(messages) == 0 {
		return nil, opts, unsupported
	}
	limit := DefaultMaxTokens
	if req.MaxTokens != nil {
		limit = *req.MaxTokens
	}
	if req.MaxCompletionTokens != nil {
		limit = *req.MaxCompletionTokens
	}
	if limit < 1 {
		return nil, opts, unsupported
	}
	out := map[string]any{"model": req.Model, "messages": messages, "max_tokens": limit, "stream": opts.Stream}
	if len(system) > 0 {
		out["system"] = strings.Join(system, "\n\n")
	}
	if req.Temperature != nil {
		out["temperature"] = min(*req.Temperature, 1)
	}
	// The gateway keeps the level only for models that have it.
	if req.Effort != "" {
		out["output_config"] = map[string]string{"effort": req.Effort}
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if len(req.Stop) > 0 && string(req.Stop) != "null" {
		var one string
		var many []string
		if json.Unmarshal(req.Stop, &one) == nil {
			many = []string{one}
		} else if json.Unmarshal(req.Stop, &many) != nil {
			return nil, opts, unsupported
		}
		out["stop_sequences"] = many
	}
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			if t.Type != "function" || t.Function.Name == "" {
				return nil, opts, unsupported
			}
			schema := t.Function.Parameters
			if len(schema) == 0 || string(schema) == "null" {
				schema = json.RawMessage(`{"type":"object","properties":{}}`)
			}
			tool := map[string]any{"name": t.Function.Name, "input_schema": schema}
			if t.Function.Description != "" {
				tool["description"] = t.Function.Description
			}
			tools = append(tools, tool)
		}
		out["tools"] = tools
		// Agents resend the whole conversation on every step. Anthropic caches a
		// prefix only on request, so mark the rules with the tools and the last turn.
		if text, ok := out["system"].(string); ok {
			out["system"] = []any{cached(map[string]string{"type": "text", "text": text})}
		}
		last := messages[len(messages)-1].Content
		last[len(last)-1] = cached(last[len(last)-1])
	}
	var choice map[string]any
	if len(req.ToolChoice) > 0 && string(req.ToolChoice) != "null" {
		var mode string
		var named struct {
			Function struct{ Name string } `json:"function"`
		}
		switch {
		case json.Unmarshal(req.ToolChoice, &mode) == nil:
			kinds := map[string]string{"auto": "auto", "none": "none", "required": "any"}
			if kinds[mode] == "" {
				return nil, opts, unsupported
			}
			choice = map[string]any{"type": kinds[mode]}
		case json.Unmarshal(req.ToolChoice, &named) == nil && named.Function.Name != "":
			choice = map[string]any{"type": "tool", "name": named.Function.Name}
		default:
			return nil, opts, unsupported
		}
	}
	if req.ParallelToolCalls != nil && !*req.ParallelToolCalls && len(req.Tools) > 0 {
		if choice == nil {
			choice = map[string]any{"type": "auto"}
		}
		if choice["type"] != "none" {
			choice["disable_parallel_tool_use"] = true
		}
	}
	if choice != nil {
		out["tool_choice"] = choice
	}
	if f := req.ResponseFormat; f != nil && f.Type != "text" {
		return nil, opts, unsupported
	}
	body, err := json.Marshal(out)
	return body, opts, err
}

type usage struct {
	Input       int `json:"input_tokens"`
	Output      int `json:"output_tokens"`
	CacheRead   int `json:"cache_read_input_tokens"`
	CacheCreate int `json:"cache_creation_input_tokens"`
}

func (u usage) chat() any {
	prompt := u.Input + u.CacheRead + u.CacheCreate
	return map[string]any{
		"prompt_tokens": prompt, "completion_tokens": u.Output, "total_tokens": prompt + u.Output,
		"prompt_tokens_details": map[string]int{"cached_tokens": u.CacheRead},
	}
}

func finish(reason string) string {
	switch reason {
	case "max_tokens":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	}
	return "stop"
}

func chatID(id string) string {
	if id == "" {
		var b [12]byte
		rand.Read(b[:])
		id = hex.EncodeToString(b[:])
	}
	return "chatcmpl-" + strings.TrimPrefix(id, "msg_")
}

type block struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Thinking string          `json:"thinking"`
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Input    json.RawMessage `json:"input"`
}

// ChatResult converts a Messages API response to a chat.completion object.
func ChatResult(data []byte, model string) ([]byte, error) {
	var r struct {
		ID         string  `json:"id"`
		Content    []block `json:"content"`
		StopReason string  `json:"stop_reason"`
		Usage      usage   `json:"usage"`
	}
	if json.Unmarshal(data, &r) != nil {
		return nil, Failed
	}
	message := map[string]any{"role": "assistant", "content": nil}
	var text, thinking strings.Builder
	var calls []any
	for _, b := range r.Content {
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "thinking":
			thinking.WriteString(b.Thinking)
		case "tool_use":
			args := string(b.Input)
			if args == "" || args == "null" {
				args = "{}"
			}
			calls = append(calls, map[string]any{"id": b.ID, "type": "function", "function": map[string]string{"name": b.Name, "arguments": args}})
		}
	}
	if text.Len() > 0 {
		message["content"] = text.String()
	}
	if thinking.Len() > 0 {
		message["reasoning_content"] = thinking.String()
	}
	if len(calls) > 0 {
		message["tool_calls"] = calls
	}
	return json.Marshal(map[string]any{
		"id": chatID(r.ID), "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": finish(r.StopReason)}},
		"usage":   r.Usage.chat(),
	})
}

// ChatStream converts a Messages API event stream to chat.completion.chunk
// events. It returns nil only after the stream ended and [DONE] was emitted.
func ChatStream(r io.Reader, model string, withUsage bool, emit func([]byte) error) error {
	in := bufio.NewScanner(r)
	in.Buffer(nil, 1<<20)
	var (
		id, stop string
		created  = time.Now().Unix()
		started  bool
		total    usage
		tools    = map[int]int{}
	)
	chunk := func(delta map[string]any, reason any) error {
		if id == "" {
			id = chatID("")
		}
		if !started {
			started = true
			if err := emitChunk(emit, id, model, created, map[string]any{"role": "assistant", "content": ""}, nil); err != nil {
				return err
			}
		}
		return emitChunk(emit, id, model, created, delta, reason)
	}
	for in.Scan() {
		data, ok := bytes.CutPrefix(in.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var event struct {
			Type    string `json:"type"`
			Index   int    `json:"index"`
			Message struct {
				ID    string `json:"id"`
				Usage usage  `json:"usage"`
			} `json:"message"`
			Block block `json:"content_block"`
			Delta struct {
				Type        string `json:"type"`
				Text        string `json:"text"`
				Thinking    string `json:"thinking"`
				PartialJSON string `json:"partial_json"`
				StopReason  string `json:"stop_reason"`
			} `json:"delta"`
			Usage *usage `json:"usage"`
		}
		if json.Unmarshal(data, &event) != nil {
			continue
		}
		var err error
		switch event.Type {
		case "message_start":
			if id == "" {
				id = chatID(event.Message.ID)
			}
			total = event.Message.Usage
		case "content_block_start":
			if event.Block.Type == "tool_use" {
				n := len(tools)
				tools[event.Index] = n
				err = chunk(map[string]any{"tool_calls": []any{map[string]any{"index": n, "id": event.Block.ID, "type": "function", "function": map[string]string{"name": event.Block.Name, "arguments": ""}}}}, nil)
			}
		case "content_block_delta":
			switch event.Delta.Type {
			case "text_delta":
				err = chunk(map[string]any{"content": event.Delta.Text}, nil)
			case "thinking_delta":
				err = chunk(map[string]any{"reasoning_content": event.Delta.Thinking}, nil)
			case "input_json_delta":
				if n, ok := tools[event.Index]; ok && event.Delta.PartialJSON != "" {
					err = chunk(map[string]any{"tool_calls": []any{map[string]any{"index": n, "function": map[string]string{"arguments": event.Delta.PartialJSON}}}}, nil)
				}
			}
		case "message_delta":
			if event.Delta.StopReason != "" {
				stop = event.Delta.StopReason
			}
			if event.Usage != nil {
				// Output tokens are cumulative; input tokens may be restated.
				total.Output = event.Usage.Output
				if event.Usage.Input > 0 {
					total.Input = event.Usage.Input
				}
			}
		case "message_stop":
			if err = chunk(map[string]any{}, finish(stop)); err != nil {
				return err
			}
			if withUsage {
				raw, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": model, "choices": []any{}, "usage": total.chat()})
				if err = emit(raw); err != nil {
					return err
				}
			}
			return emit([]byte("[DONE]"))
		case "error":
			return Failed
		}
		if err != nil {
			return err
		}
	}
	if err := in.Err(); err != nil {
		return err
	}
	return Failed
}

func emitChunk(emit func([]byte) error, id, model string, created int64, delta map[string]any, reason any) error {
	raw, err := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": reason}}})
	if err != nil {
		return err
	}
	return emit(raw)
}
