package anthropic

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"maps"
	"strings"
)

// foreign marks thinking blocks built from another provider's answer. They
// carry what that provider wants back with tool results (its reasoning, or a
// Gemini thought signature after the colon) and never reach a native Messages
// API, which would refuse the signature.
const foreign = "camarades"

// Style describes how one Chat Completions provider differs from the others.
type Style struct {
	// Reasoning replays earlier reasoning as reasoning_content.
	Reasoning bool
	// Signatures replays Gemini thought signatures with the tool calls.
	Signatures bool
	// Effort passes output_config.effort on as reasoning_effort.
	Effort bool
	// NoStreamUsage leaves out stream_options for providers that refuse it.
	NoStreamUsage bool
	// CompletionTokens names the limit max_completion_tokens.
	CompletionTokens bool
}

type content struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	Source    struct {
		Type  string `json:"type"`
		Media string `json:"media_type"`
		Data  string `json:"data"`
	} `json:"source"`
}

type turn struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// contents reads message content, which is a string or a list of blocks.
func contents(raw json.RawMessage) ([]content, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return []content{{Type: "text", Text: text}}, nil
	}
	var list []content
	if json.Unmarshal(raw, &list) != nil {
		return nil, unsupported
	}
	return list, nil
}

func contentText(raw json.RawMessage) (string, error) {
	list, err := contents(raw)
	if err != nil {
		return "", err
	}
	var text []string
	for _, c := range list {
		if c.Type != "text" {
			return "", unsupported
		}
		if c.Text != "" {
			text = append(text, c.Text)
		}
	}
	return strings.Join(text, "\n\n"), nil
}

// Normalize prepares a Messages API request for any provider. System turns
// inside the conversation need a beta header the gateway does not forward, so
// they join the common system prompt. Foreign thinking blocks are kept only
// when keepForeign is set.
func Normalize(payload map[string]json.RawMessage, keepForeign bool) (map[string]json.RawMessage, error) {
	var turns []turn
	if json.Unmarshal(payload["messages"], &turns) != nil {
		return nil, unsupported
	}
	var system []any
	kept := make([]turn, 0, len(turns))
	changed := false
	for _, t := range turns {
		if t.Role == "system" {
			text, err := contentText(t.Content)
			if err != nil {
				return nil, err
			}
			if text != "" {
				system = append(system, map[string]string{"type": "text", "text": text})
			}
			changed = true
			continue
		}
		if !keepForeign && t.Role == "assistant" && bytes.Contains(t.Content, []byte(foreign)) {
			var blocks []json.RawMessage
			if json.Unmarshal(t.Content, &blocks) == nil {
				own := make([]json.RawMessage, 0, len(blocks))
				for _, b := range blocks {
					var c content
					if json.Unmarshal(b, &c) != nil {
						return nil, unsupported
					}
					if c.Type != "thinking" || !isForeign(c.Signature) {
						own = append(own, b)
					}
				}
				if len(own) < len(blocks) {
					changed = true
					if len(own) == 0 {
						continue
					}
					t.Content, _ = json.Marshal(own)
				}
			}
		}
		kept = append(kept, t)
	}
	if !changed {
		return payload, nil
	}
	out := maps.Clone(payload)
	var err error
	if out["messages"], err = json.Marshal(kept); err != nil {
		return nil, err
	}
	if len(system) > 0 {
		var text string
		var before []any
		raw := payload["system"]
		switch {
		case len(raw) == 0 || string(raw) == "null":
		case json.Unmarshal(raw, &text) == nil:
			if text != "" {
				before = []any{map[string]string{"type": "text", "text": text}}
			}
		default:
			// Keep the client's blocks as they are, cache marks included.
			var blocks []json.RawMessage
			if json.Unmarshal(raw, &blocks) != nil {
				return nil, unsupported
			}
			for _, b := range blocks {
				before = append(before, b)
			}
		}
		if out["system"], err = json.Marshal(append(before, system...)); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func isForeign(signature string) bool {
	return signature == foreign || strings.HasPrefix(signature, foreign+":")
}

// ToChat converts a Messages API request to a Chat Completions request.
func ToChat(payload map[string]json.RawMessage, style Style) (map[string]json.RawMessage, error) {
	payload, err := Normalize(payload, true)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var req struct {
		Messages    []turn          `json:"messages"`
		System      json.RawMessage `json:"system"`
		MaxTokens   int             `json:"max_tokens"`
		Stream      bool            `json:"stream"`
		Stop        []string        `json:"stop_sequences"`
		Temperature *float64        `json:"temperature"`
		TopP        *float64        `json:"top_p"`
		Tools       []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			Schema      json.RawMessage `json:"input_schema"`
		} `json:"tools"`
		Choice *struct {
			Type     string `json:"type"`
			Name     string `json:"name"`
			Parallel bool   `json:"disable_parallel_tool_use"`
		} `json:"tool_choice"`
		Output struct {
			Effort string `json:"effort"`
			Format *struct {
				Type   string          `json:"type"`
				Schema json.RawMessage `json:"schema"`
			} `json:"format"`
		} `json:"output_config"`
	}
	if json.Unmarshal(raw, &req) != nil || len(req.Messages) == 0 || req.MaxTokens < 1 {
		return nil, unsupported
	}
	var messages []any
	system, err := contentText(req.System)
	if err != nil {
		return nil, err
	}
	if system != "" {
		messages = append(messages, map[string]any{"role": "system", "content": system})
	}
	for _, t := range req.Messages {
		list, err := contents(t.Content)
		if err != nil {
			return nil, err
		}
		var converted []any
		switch t.Role {
		case "user":
			converted, err = userTurn(list)
		case "assistant":
			converted, err = assistantTurn(list, style)
		default:
			err = unsupported
		}
		if err != nil {
			return nil, err
		}
		messages = append(messages, converted...)
	}
	limit := "max_tokens"
	if style.CompletionTokens {
		limit = "max_completion_tokens"
	}
	out := map[string]any{"model": payload["model"], "messages": messages, limit: req.MaxTokens, "stream": req.Stream}
	if req.Stream && !style.NoStreamUsage {
		out["stream_options"] = map[string]bool{"include_usage": true}
	}
	if len(req.Stop) > 0 {
		out["stop"] = req.Stop
	}
	if req.Temperature != nil {
		out["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		out["top_p"] = *req.TopP
	}
	if style.Effort && req.Output.Effort != "" {
		effort := req.Output.Effort
		if effort == "max" {
			effort = "xhigh"
		}
		out["reasoning_effort"] = effort
	}
	if f := req.Output.Format; f != nil {
		if f.Type != "json_schema" || len(f.Schema) == 0 {
			return nil, unsupported
		}
		out["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "answer", "schema": f.Schema, "strict": true}}
	}
	if len(req.Tools) > 0 {
		tools := make([]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			if t.Name == "" || len(t.Schema) == 0 {
				return nil, unsupported
			}
			function := map[string]any{"name": t.Name, "parameters": t.Schema}
			if t.Description != "" {
				function["description"] = t.Description
			}
			tools = append(tools, map[string]any{"type": "function", "function": function})
		}
		out["tools"] = tools
		if c := req.Choice; c != nil {
			switch c.Type {
			case "auto", "none":
				out["tool_choice"] = c.Type
			case "any":
				out["tool_choice"] = "required"
			case "tool":
				if c.Name == "" {
					return nil, unsupported
				}
				out["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": c.Name}}
			default:
				return nil, unsupported
			}
			if c.Parallel {
				out["parallel_tool_calls"] = false
			}
		}
	}
	if raw, err = json.Marshal(out); err != nil {
		return nil, err
	}
	var chat map[string]json.RawMessage
	err = json.Unmarshal(raw, &chat)
	return chat, err
}

// userTurn puts tool results first: they must follow the calls directly.
// A tool message holds only text, so images from results join the user message.
func userTurn(list []content) ([]any, error) {
	var out, parts []any
	add := func(c content) error {
		switch c.Type {
		case "text":
			if c.Text != "" {
				parts = append(parts, map[string]string{"type": "text", "text": c.Text})
			}
		case "image":
			if c.Source.Type != "base64" || c.Source.Media == "" || c.Source.Data == "" {
				return unsupported
			}
			parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:" + c.Source.Media + ";base64," + c.Source.Data}})
		default:
			return unsupported
		}
		return nil
	}
	for _, c := range list {
		if c.Type != "tool_result" {
			if err := add(c); err != nil {
				return nil, err
			}
			continue
		}
		result, err := contents(c.Content)
		if err != nil || c.ToolUseID == "" {
			return nil, unsupported
		}
		var text []string
		for _, r := range result {
			if r.Type == "text" {
				text = append(text, r.Text)
			} else if err := add(r); err != nil {
				return nil, err
			}
		}
		out = append(out, map[string]any{"role": "tool", "tool_call_id": c.ToolUseID, "content": strings.Join(text, "\n")})
	}
	if len(parts) == 1 {
		// Plain text stays a string: not every server accepts a list of parts.
		if text, ok := parts[0].(map[string]string); ok {
			return append(out, map[string]any{"role": "user", "content": text["text"]}), nil
		}
	}
	if len(parts) > 0 {
		out = append(out, map[string]any{"role": "user", "content": parts})
	}
	return out, nil
}

func assistantTurn(list []content, style Style) ([]any, error) {
	var text, thinking strings.Builder
	var calls []any
	signature := ""
	for _, c := range list {
		switch c.Type {
		case "text":
			text.WriteString(c.Text)
		case "thinking":
			thinking.WriteString(c.Thinking)
			if s, ok := strings.CutPrefix(c.Signature, foreign+":"); ok {
				signature = s
			}
		case "redacted_thinking":
		case "tool_use":
			if c.ID == "" || c.Name == "" {
				return nil, unsupported
			}
			input := string(c.Input)
			if input == "" || input == "null" {
				input = "{}"
			}
			call := map[string]any{"id": c.ID, "type": "function", "function": map[string]string{"name": c.Name, "arguments": input}}
			if style.Signatures && signature != "" {
				call["extra_content"] = map[string]any{"google": map[string]string{"thought_signature": signature}}
			}
			signature = ""
			calls = append(calls, call)
		default:
			return nil, unsupported
		}
	}
	if text.Len() == 0 && len(calls) == 0 {
		return nil, nil
	}
	message := map[string]any{"role": "assistant", "content": text.String()}
	if len(calls) > 0 {
		message["tool_calls"] = calls
		if text.Len() == 0 {
			message["content"] = nil
		}
	}
	if style.Reasoning && thinking.Len() > 0 {
		message["reasoning_content"] = thinking.String()
	}
	return []any{message}, nil
}

type chatCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	Extra struct {
		Google struct {
			Signature string `json:"thought_signature"`
		} `json:"google"`
	} `json:"extra_content"`
}

type chatDelta struct {
	Content   json.RawMessage `json:"content"`
	Refusal   string          `json:"refusal"`
	Reasoning string          `json:"reasoning_content"`
	// Some servers, OpenRouter among them, use this shorter name.
	ReasoningText string     `json:"reasoning"`
	ToolCalls     []chatCall `json:"tool_calls"`
}

// read splits a message or delta into text and reasoning. Mistral sends
// reasoning models' content as a list of parts.
func (d chatDelta) read() (text, thinking string) {
	thinking = d.Reasoning
	if thinking == "" {
		thinking = d.ReasoningText
	}
	if json.Unmarshal(d.Content, &text) != nil {
		var parts []struct {
			Type     string          `json:"type"`
			Text     string          `json:"text"`
			Thinking json.RawMessage `json:"thinking"`
		}
		_ = json.Unmarshal(d.Content, &parts)
		for _, p := range parts {
			text += p.Text
			var inner []struct {
				Text string `json:"text"`
			}
			if json.Unmarshal(p.Thinking, &inner) == nil {
				for _, i := range inner {
					thinking += i.Text
				}
			}
		}
	}
	return text + d.Refusal, thinking
}

type chatTokens struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Details    struct {
		Cached int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u chatTokens) messages() usage {
	return usage{Input: max(u.Prompt-u.Details.Cached, 0), Output: u.Completion, CacheRead: u.Details.Cached}
}

func stopReason(finish string, calls bool) string {
	switch {
	case finish == "length":
		return "max_tokens"
	case finish == "content_filter":
		return "refusal"
	case calls:
		return "tool_use"
	}
	return "end_turn"
}

func newID(prefix string) string {
	var b [12]byte
	rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func signed(signature string) string {
	if signature == "" {
		return foreign
	}
	return foreign + ":" + signature
}

// FromChat converts a chat.completion object to a Messages API response.
func FromChat(data []byte, model string) ([]byte, error) {
	var r struct {
		Choices []struct {
			Message chatDelta `json:"message"`
			Finish  string    `json:"finish_reason"`
		} `json:"choices"`
		Usage chatTokens `json:"usage"`
	}
	if json.Unmarshal(data, &r) != nil || len(r.Choices) == 0 {
		return nil, Failed
	}
	m := r.Choices[0].Message
	blocks := []any{}
	text, thinking := m.read()
	if thinking != "" {
		blocks = append(blocks, map[string]string{"type": "thinking", "thinking": thinking, "signature": foreign})
	}
	if text != "" {
		blocks = append(blocks, map[string]string{"type": "text", "text": text})
	}
	for _, c := range m.ToolCalls {
		input := map[string]json.RawMessage{}
		if c.Function.Name == "" || strings.TrimSpace(c.Function.Arguments) != "" && json.Unmarshal([]byte(c.Function.Arguments), &input) != nil {
			return nil, Failed
		}
		if s := c.Extra.Google.Signature; s != "" {
			blocks = append(blocks, map[string]string{"type": "thinking", "thinking": "", "signature": signed(s)})
		}
		if c.ID == "" {
			c.ID = newID("toolu_")
		}
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": c.ID, "name": c.Function.Name, "input": input})
	}
	return json.Marshal(map[string]any{
		"id": newID("msg_"), "type": "message", "role": "assistant", "model": model, "content": blocks,
		"stop_reason": stopReason(r.Choices[0].Finish, len(m.ToolCalls) > 0), "stop_sequence": nil, "usage": r.Usage.messages(),
	})
}

// Stream converts chat.completion.chunk events to Messages API events.
type Stream struct {
	model string
	emit  func(event string, data []byte) error

	started, ended bool
	finish         string
	tokens         chatTokens
	open           string // type of the open block, empty when none
	index          int    // index of the open or next block
	call           int    // provider's index of the open tool call
	callID         string
	seen           map[int]bool
}

func NewStream(model string, emit func(event string, data []byte) error) *Stream {
	return &Stream{model: model, emit: emit, seen: map[int]bool{}}
}

func (s *Stream) send(event string, fields map[string]any) error {
	fields["type"] = event
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	return s.emit(event, raw)
}

func (s *Stream) start() error {
	if s.started {
		return nil
	}
	s.started = true
	return s.send("message_start", map[string]any{"message": map[string]any{
		"id": newID("msg_"), "type": "message", "role": "assistant", "model": s.model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": usage{}}})
}

func (s *Stream) delta(fields map[string]string) error {
	return s.send("content_block_delta", map[string]any{"index": s.index, "delta": fields})
}

func (s *Stream) begin(kind string, block map[string]any) error {
	if err := s.close(foreign); err != nil {
		return err
	}
	s.open = kind
	block["type"] = kind
	return s.send("content_block_start", map[string]any{"index": s.index, "content_block": block})
}

func (s *Stream) close(signature string) error {
	if s.open == "" {
		return nil
	}
	if s.open == "thinking" {
		if err := s.delta(map[string]string{"type": "signature_delta", "signature": signature}); err != nil {
			return err
		}
	}
	err := s.send("content_block_stop", map[string]any{"index": s.index})
	s.open = ""
	s.index++
	return err
}

func (s *Stream) write(kind, field, delta, text string) error {
	if text == "" {
		return nil
	}
	if s.open != kind {
		block := map[string]any{field: ""}
		if kind == "thinking" {
			block["signature"] = ""
		}
		if err := s.begin(kind, block); err != nil {
			return err
		}
	}
	return s.delta(map[string]string{"type": delta, field: text})
}

func (s *Stream) tool(c chatCall) error {
	// Gemini may reuse index 0 for every call, so a new ID also starts a block.
	next := !s.seen[c.Index] || c.ID != "" && c.Function.Name != "" && c.Index == s.call && c.ID != s.callID
	if next {
		if c.Function.Name == "" {
			return Failed
		}
		if sig := c.Extra.Google.Signature; sig != "" {
			if err := s.begin("thinking", map[string]any{"thinking": "", "signature": ""}); err != nil {
				return err
			}
			if err := s.close(signed(sig)); err != nil {
				return err
			}
		}
		s.seen[c.Index] = true
		s.call, s.callID = c.Index, c.ID
		if s.callID == "" {
			s.callID = newID("toolu_")
		}
		if err := s.begin("tool_use", map[string]any{"id": s.callID, "name": c.Function.Name, "input": map[string]any{}}); err != nil {
			return err
		}
	}
	if c.Function.Arguments == "" {
		return nil
	}
	if s.open != "tool_use" || c.Index != s.call {
		// Arguments for a finished block cannot be delivered any more.
		return Failed
	}
	return s.delta(map[string]string{"type": "input_json_delta", "partial_json": c.Function.Arguments})
}

// Chunk takes the data of one Chat Completions event.
func (s *Stream) Chunk(data []byte) error {
	if s.ended {
		return nil
	}
	if string(data) == "[DONE]" {
		return s.Close()
	}
	var chunk struct {
		Error   json.RawMessage `json:"error"`
		Choices []struct {
			Delta  chatDelta `json:"delta"`
			Finish string    `json:"finish_reason"`
		} `json:"choices"`
		Usage *chatTokens `json:"usage"`
	}
	if json.Unmarshal(data, &chunk) != nil || len(chunk.Error) > 0 && string(chunk.Error) != "null" {
		return Failed
	}
	if err := s.start(); err != nil {
		return err
	}
	if chunk.Usage != nil {
		s.tokens = *chunk.Usage
	}
	if len(chunk.Choices) == 0 {
		return nil
	}
	c := chunk.Choices[0]
	text, thinking := c.Delta.read()
	if err := s.write("thinking", "thinking", "thinking_delta", thinking); err != nil {
		return err
	}
	if err := s.write("text", "text", "text_delta", text); err != nil {
		return err
	}
	for _, call := range c.Delta.ToolCalls {
		if err := s.tool(call); err != nil {
			return err
		}
	}
	if c.Finish != "" {
		s.finish = c.Finish
	}
	return nil
}

// Close ends the message. A stream cut off before its finish reason failed.
func (s *Stream) Close() error {
	if s.ended {
		return nil
	}
	if s.finish == "" {
		return Failed
	}
	s.ended = true
	if err := s.close(foreign); err != nil {
		return err
	}
	if err := s.send("message_delta", map[string]any{
		"delta": map[string]any{"stop_reason": stopReason(s.finish, len(s.seen) > 0), "stop_sequence": nil}, "usage": s.tokens.messages()}); err != nil {
		return err
	}
	return s.send("message_stop", map[string]any{})
}

// Read converts a whole Chat Completions event stream.
func (s *Stream) Read(r io.Reader) error {
	in := bufio.NewScanner(r)
	in.Buffer(nil, 1<<20)
	for in.Scan() {
		if data, ok := bytes.CutPrefix(in.Bytes(), []byte("data:")); ok {
			if err := s.Chunk(bytes.TrimSpace(data)); err != nil || s.ended {
				return err
			}
		}
	}
	if err := in.Err(); err != nil {
		return err
	}
	return s.Close()
}
