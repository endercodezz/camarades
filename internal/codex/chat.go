package codex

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

// ChatOptions describes how a Chat Completions client wants the answer.
type ChatOptions struct {
	Stream bool
	Usage  bool
}

var unsupported = errors.New("unsupported chat request")

type chatRequest struct {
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
	Tools []struct {
		Type     string `json:"type"`
		Function struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Parameters  json.RawMessage `json:"parameters"`
			Strict      *bool           `json:"strict"`
		} `json:"function"`
	} `json:"tools"`
	ToolChoice        json.RawMessage `json:"tool_choice"`
	ParallelToolCalls *bool           `json:"parallel_tool_calls"`
	ReasoningEffort   string          `json:"reasoning_effort"`
	ResponseFormat    *struct {
		Type       string `json:"type"`
		JSONSchema *struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"schema"`
			Strict      *bool           `json:"strict"`
		} `json:"json_schema"`
	} `json:"response_format"`
}

type chatPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	Refusal  string          `json:"refusal"`
	ImageURL json.RawMessage `json:"image_url"`
}

// parts converts message content to Responses content parts.
func parts(raw json.RawMessage, assistant bool) ([]any, error) {
	textType := "input_text"
	if assistant {
		textType = "output_text"
	}
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil, nil
		}
		return []any{map[string]string{"type": textType, "text": text}}, nil
	}
	var list []chatPart
	if json.Unmarshal(raw, &list) != nil {
		return nil, unsupported
	}
	var out []any
	for _, p := range list {
		switch {
		case p.Type == "text":
			out = append(out, map[string]string{"type": textType, "text": p.Text})
		case p.Type == "refusal" && assistant:
			out = append(out, map[string]string{"type": textType, "text": p.Refusal})
		case p.Type == "image_url" && !assistant:
			var image struct{ URL, Detail string }
			if json.Unmarshal(p.ImageURL, &image.URL) != nil && json.Unmarshal(p.ImageURL, &image) != nil || image.URL == "" {
				return nil, unsupported
			}
			part := map[string]string{"type": "input_image", "image_url": image.URL}
			if image.Detail != "" {
				part["detail"] = image.Detail
			}
			out = append(out, part)
		default:
			return nil, unsupported
		}
	}
	return out, nil
}

// plain joins text content for instructions and tool results.
func plain(raw json.RawMessage) (string, error) {
	list, err := parts(raw, false)
	if err != nil {
		return "", err
	}
	var text []string
	for _, p := range list {
		part, ok := p.(map[string]string)
		if !ok || part["type"] != "input_text" {
			return "", unsupported
		}
		text = append(text, part["text"])
	}
	return strings.Join(text, "\n"), nil
}

// ChatRequest converts a Chat Completions request to the Codex backend format.
func ChatRequest(payload map[string]json.RawMessage) ([]byte, ChatOptions, error) {
	var opts ChatOptions
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, opts, err
	}
	var req chatRequest
	if err = json.Unmarshal(raw, &req); err != nil || len(req.Messages) == 0 {
		return nil, opts, unsupported
	}
	opts.Stream = req.Stream
	opts.Usage = req.StreamOptions != nil && req.StreamOptions.IncludeUsage
	var instructions []string
	input := []any{}
	for _, m := range req.Messages {
		switch m.Role {
		case "system", "developer":
			text, err := plain(m.Content)
			if err != nil {
				return nil, opts, err
			}
			// Leading system text becomes instructions; later text keeps its place.
			if len(input) == 0 {
				instructions = append(instructions, text)
			} else {
				input = append(input, map[string]any{"type": "message", "role": "developer", "content": []any{map[string]string{"type": "input_text", "text": text}}})
			}
		case "user":
			content, err := parts(m.Content, false)
			if err != nil || len(content) == 0 {
				return nil, opts, unsupported
			}
			input = append(input, map[string]any{"type": "message", "role": "user", "content": content})
		case "assistant":
			content, err := parts(m.Content, true)
			if err != nil {
				return nil, opts, err
			}
			if len(content) > 0 {
				input = append(input, map[string]any{"type": "message", "role": "assistant", "content": content})
			}
			for _, call := range m.ToolCalls {
				if call.ID == "" || call.Function.Name == "" {
					return nil, opts, unsupported
				}
				input = append(input, map[string]string{"type": "function_call", "call_id": call.ID, "name": call.Function.Name, "arguments": call.Function.Arguments})
			}
		case "tool":
			text, err := plain(m.Content)
			if err != nil || m.ToolCallID == "" {
				return nil, opts, unsupported
			}
			input = append(input, map[string]string{"type": "function_call_output", "call_id": m.ToolCallID, "output": text})
		default:
			return nil, opts, unsupported
		}
	}
	out := map[string]any{"model": payload["model"], "input": input, "stream": opts.Stream}
	if text := strings.TrimSpace(strings.Join(instructions, "\n\n")); text != "" {
		out["instructions"] = text
	}
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			if t.Type != "function" || t.Function.Name == "" {
				return nil, opts, unsupported
			}
			tool := map[string]any{"type": "function", "name": t.Function.Name, "parameters": json.RawMessage(`{"type":"object","properties":{}}`)}
			if len(t.Function.Parameters) > 0 && string(t.Function.Parameters) != "null" {
				tool["parameters"] = t.Function.Parameters
			}
			if t.Function.Description != "" {
				tool["description"] = t.Function.Description
			}
			if t.Function.Strict != nil {
				tool["strict"] = *t.Function.Strict
			}
			tools = append(tools, tool)
		}
		out["tools"] = tools
	}
	if len(req.ToolChoice) > 0 && string(req.ToolChoice) != "null" {
		var mode string
		var named struct {
			Function struct{ Name string } `json:"function"`
		}
		if json.Unmarshal(req.ToolChoice, &mode) == nil {
			out["tool_choice"] = mode
		} else if json.Unmarshal(req.ToolChoice, &named) == nil && named.Function.Name != "" {
			out["tool_choice"] = map[string]string{"type": "function", "name": named.Function.Name}
		} else {
			return nil, opts, unsupported
		}
	}
	if req.ParallelToolCalls != nil {
		out["parallel_tool_calls"] = *req.ParallelToolCalls
	}
	if req.ReasoningEffort != "" {
		out["reasoning"] = map[string]string{"effort": req.ReasoningEffort}
	}
	if f := req.ResponseFormat; f != nil {
		switch {
		case f.Type == "json_object":
			out["text"] = map[string]any{"format": map[string]string{"type": "json_object"}}
		case f.Type == "json_schema" && f.JSONSchema != nil && f.JSONSchema.Name != "":
			format := map[string]any{"type": "json_schema", "name": f.JSONSchema.Name, "schema": f.JSONSchema.Schema}
			if f.JSONSchema.Description != "" {
				format["description"] = f.JSONSchema.Description
			}
			if f.JSONSchema.Strict != nil {
				format["strict"] = *f.JSONSchema.Strict
			}
			out["text"] = map[string]any{"format": format}
		case f.Type != "text":
			return nil, opts, unsupported
		}
	}
	var envelope map[string]json.RawMessage
	if raw, err = json.Marshal(out); err != nil || json.Unmarshal(raw, &envelope) != nil {
		return nil, opts, unsupported
	}
	body, _, err := Prepare(envelope)
	return body, opts, err
}

type outputItem struct {
	Type    string `json:"type"`
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Args    string `json:"arguments"`
	Content []struct {
		Type    string `json:"type"`
		Text    string `json:"text"`
		Refusal string `json:"refusal"`
	} `json:"content"`
	Summary []struct {
		Text string `json:"text"`
	} `json:"summary"`
}

type finalResponse struct {
	ID         string          `json:"id"`
	Status     string          `json:"status"`
	Output     []outputItem    `json:"output"`
	Usage      json.RawMessage `json:"usage"`
	Incomplete *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
}

func (r finalResponse) finish(calls bool) string {
	switch {
	case calls:
		return "tool_calls"
	case r.Incomplete != nil && r.Incomplete.Reason == "max_output_tokens":
		return "length"
	case r.Incomplete != nil && r.Incomplete.Reason == "content_filter":
		return "content_filter"
	}
	return "stop"
}

func chatUsage(raw json.RawMessage) any {
	var u struct {
		Input  int `json:"input_tokens"`
		Output int `json:"output_tokens"`
		Total  int `json:"total_tokens"`
		InputD struct {
			Cached int `json:"cached_tokens"`
		} `json:"input_tokens_details"`
		OutputD struct {
			Reasoning int `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	return map[string]any{
		"prompt_tokens": u.Input, "completion_tokens": u.Output, "total_tokens": u.Total,
		"prompt_tokens_details":     map[string]int{"cached_tokens": u.InputD.Cached},
		"completion_tokens_details": map[string]int{"reasoning_tokens": u.OutputD.Reasoning},
	}
}

func chatID(id string) string {
	if id == "" {
		var b [12]byte
		rand.Read(b[:])
		id = hex.EncodeToString(b[:])
	}
	return "chatcmpl-" + strings.TrimPrefix(id, "resp_")
}

// ChatResult converts a final Responses object to a chat.completion object.
func ChatResult(data []byte, model string) ([]byte, error) {
	var r finalResponse
	if json.Unmarshal(data, &r) != nil {
		return nil, unavailable
	}
	if r.Status == "failed" {
		return nil, unavailable
	}
	message := map[string]any{"role": "assistant", "content": nil}
	var text, reasoning strings.Builder
	var calls []any
	for _, item := range r.Output {
		switch item.Type {
		case "message":
			for _, c := range item.Content {
				text.WriteString(c.Text + c.Refusal)
			}
		case "reasoning":
			for _, s := range item.Summary {
				reasoning.WriteString(s.Text)
			}
		case "function_call":
			calls = append(calls, map[string]any{"id": item.CallID, "type": "function", "function": map[string]string{"name": item.Name, "arguments": item.Args}})
		}
	}
	if text.Len() > 0 {
		message["content"] = text.String()
	}
	if reasoning.Len() > 0 {
		message["reasoning_content"] = reasoning.String()
	}
	if len(calls) > 0 {
		message["tool_calls"] = calls
	}
	return json.Marshal(map[string]any{
		"id": chatID(r.ID), "object": "chat.completion", "created": time.Now().Unix(), "model": model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": r.finish(len(calls) > 0)}},
		"usage":   chatUsage(r.Usage),
	})
}

// ChatStream converts the Codex event stream to chat.completion.chunk events.
// It returns nil only after the stream ended normally and [DONE] was emitted.
func ChatStream(r io.Reader, model string, usage bool, emit func([]byte) error) error {
	in := bufio.NewScanner(r)
	in.Buffer(nil, maxResponse)
	id, created, started, calls := "", time.Now().Unix(), false, 0
	chunk := func(delta map[string]any, finish any) error {
		if !started {
			started = true
			if id == "" {
				id = chatID("")
			}
			if delta["role"] == nil {
				if err := chunkOf(id, model, created, map[string]any{"role": "assistant", "content": ""}, nil, emit); err != nil {
					return err
				}
			}
		}
		return chunkOf(id, model, created, delta, finish, emit)
	}
	for in.Scan() {
		data, ok := bytes.CutPrefix(in.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var event struct {
			Type     string          `json:"type"`
			Delta    string          `json:"delta"`
			Item     outputItem      `json:"item"`
			Response json.RawMessage `json:"response"`
		}
		if json.Unmarshal(data, &event) != nil {
			continue
		}
		var err error
		switch event.Type {
		case "response.created":
			var r finalResponse
			if json.Unmarshal(event.Response, &r) == nil && id == "" {
				id = chatID(r.ID)
			}
		case "response.output_text.delta", "response.refusal.delta":
			err = chunk(map[string]any{"content": event.Delta}, nil)
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			err = chunk(map[string]any{"reasoning_content": event.Delta}, nil)
		case "response.output_item.done":
			if event.Item.Type == "function_call" {
				call := map[string]any{"index": calls, "id": event.Item.CallID, "type": "function", "function": map[string]string{"name": event.Item.Name, "arguments": event.Item.Args}}
				calls++
				err = chunk(map[string]any{"tool_calls": []any{call}}, nil)
			}
		case "response.completed", "response.incomplete":
			var r finalResponse
			if json.Unmarshal(event.Response, &r) != nil {
				return unavailable
			}
			if err = chunk(map[string]any{}, r.finish(calls > 0)); err != nil {
				return err
			}
			if usage {
				raw, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": model, "choices": []any{}, "usage": chatUsage(r.Usage)})
				if err = emit(raw); err != nil {
					return err
				}
			}
			return emit([]byte("[DONE]"))
		case "response.failed", "error":
			return unavailable
		}
		if err != nil {
			return err
		}
	}
	if err := in.Err(); err != nil {
		return err
	}
	return unavailable
}

func chunkOf(id, model string, created int64, delta map[string]any, finish any, emit func([]byte) error) error {
	raw, err := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": model,
		"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
	if err != nil {
		return err
	}
	return emit(raw)
}
