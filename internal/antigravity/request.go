// Package antigravity translates Chat Completions to and from the Gemini
// requests that Google Antigravity subscriptions accept.
package antigravity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

var invalid = errors.New("invalid request")

// Request is a translated conversation. Names restores the tool names that had
// to be shortened for Google.
type Request struct {
	Model  string
	Stream bool
	Usage  bool
	Names  map[string]string
	inner  map[string]any
}

// Body adds the project of the account that serves the request.
func (r *Request) Body(project string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"model": r.Model, "project": project, "request": r.inner,
		"requestType": "agent", "requestId": "agent-" + rand.Text(), "userAgent": "antigravity",
	})
}

// Skip is the value Google documents for calls its model did not sign.
const skip = "skip_thought_signature_validator"

type part map[string]any

type turn struct {
	Role  string `json:"role"`
	Parts []part `json:"parts"`
}

type toolCall struct {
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

// FromChat translates a Chat Completions request.
func FromChat(payload map[string]json.RawMessage) (*Request, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	var in struct {
		Model    string
		Stream   bool
		Options  struct{ Include_usage bool } `json:"stream_options"`
		Messages []struct {
			Role    string
			Content json.RawMessage
			Calls   []toolCall `json:"tool_calls"`
			CallID  string     `json:"tool_call_id"`
		}
		Tools []struct {
			Type     string
			Function struct {
				Name, Description string
				Parameters        map[string]any
			}
		}
		Choice        json.RawMessage `json:"tool_choice"`
		Temperature   *float64
		TopP          *float64 `json:"top_p"`
		TopK          *int     `json:"top_k"`
		MaxTokens     *int     `json:"max_tokens"`
		MaxCompletion *int     `json:"max_completion_tokens"`
		Effort        string   `json:"reasoning_effort"`
		Stop          json.RawMessage
		Format        struct {
			Type   string
			Schema struct{ Schema map[string]any } `json:"json_schema"`
		} `json:"response_format"`
	}
	if json.Unmarshal(raw, &in) != nil || in.Model == "" || len(in.Messages) == 0 {
		return nil, invalid
	}
	claude := strings.Contains(in.Model, "claude")
	out := &Request{Model: in.Model, Stream: in.Stream, Usage: in.Options.Include_usage, Names: map[string]string{}}
	var system []part
	var turns []turn
	add := func(role string, parts []part) {
		if len(parts) == 0 {
			return
		}
		// Google wants the results of parallel calls in one turn.
		if n := len(turns); n > 0 && turns[n-1].Role == role {
			turns[n-1].Parts = append(turns[n-1].Parts, parts...)
			return
		}
		turns = append(turns, turn{role, parts})
	}
	calls := map[string]string{}
	for _, m := range in.Messages {
		parts, err := contentParts(m.Content)
		if err != nil {
			return nil, err
		}
		switch m.Role {
		case "system", "developer":
			if len(turns) == 0 {
				system = append(system, parts...)
			} else {
				add("user", parts)
			}
		case "user":
			add("user", parts)
		case "assistant":
			for i, c := range m.Calls {
				args := map[string]any{}
				if c.Function.Arguments != "" && json.Unmarshal([]byte(c.Function.Arguments), &args) != nil {
					return nil, invalid
				}
				name := out.name(c.Function.Name)
				calls[c.ID] = name
				p := part{"functionCall": map[string]any{"id": c.ID, "name": name, "args": args}}
				// Claude does not understand signatures made by Gemini.
				if s := c.Extra.Google.Signature; s != "" && !claude {
					p["thoughtSignature"] = s
				} else if i == 0 || claude {
					p["thoughtSignature"] = skip
				}
				parts = append(parts, p)
			}
			add("model", parts)
		case "tool":
			name := calls[m.CallID]
			if name == "" {
				return nil, invalid
			}
			var text strings.Builder
			var media []part
			for _, p := range parts {
				if s, ok := p["text"].(string); ok {
					text.WriteString(s)
				} else {
					media = append(media, p)
				}
			}
			add("user", append([]part{{"functionResponse": map[string]any{"id": m.CallID, "name": name,
				"response": map[string]any{"result": text.String()}}}}, media...))
		default:
			return nil, invalid
		}
	}
	if len(turns) == 0 {
		// Some clients send only instructions.
		turns, system = []turn{{"user", system}}, nil
	}
	if len(turns[0].Parts) == 0 {
		return nil, invalid
	}
	out.inner = map[string]any{"contents": turns}
	if len(system) > 0 {
		out.inner["systemInstruction"] = turn{"user", system}
	}

	config := map[string]any{}
	if in.Temperature != nil {
		config["temperature"] = *in.Temperature
	}
	if in.TopP != nil {
		config["topP"] = *in.TopP
	}
	if in.TopK != nil {
		config["topK"] = *in.TopK
	}
	limit := in.MaxCompletion
	if limit == nil {
		limit = in.MaxTokens
	}
	// The subscription API refuses an output limit for Gemini models.
	if limit != nil && claude {
		config["maxOutputTokens"] = *limit
	}
	if t := thinking(in.Model, in.Effort, limit); t != nil {
		config["thinkingConfig"] = t
	}
	if len(in.Stop) > 0 && string(in.Stop) != "null" {
		var one string
		var many []string
		if json.Unmarshal(in.Stop, &one) == nil {
			many = []string{one}
		} else if json.Unmarshal(in.Stop, &many) != nil {
			return nil, invalid
		}
		config["stopSequences"] = many
	}
	if in.Format.Type == "json_object" || in.Format.Type == "json_schema" {
		config["responseMimeType"] = "application/json"
		if in.Format.Schema.Schema != nil {
			config["responseSchema"] = schema(in.Format.Schema.Schema)
		}
	}
	if len(config) > 0 {
		out.inner["generationConfig"] = config
	}

	var tools []map[string]any
	for _, t := range in.Tools {
		if t.Type != "function" || t.Function.Name == "" {
			continue
		}
		params := t.Function.Parameters
		if params == nil {
			params = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, map[string]any{"name": out.name(t.Function.Name), "description": t.Function.Description, "parameters": schema(params)})
	}
	if len(tools) > 0 {
		out.inner["tools"] = []any{map[string]any{"functionDeclarations": tools}}
		if mode := out.choice(in.Choice); mode != nil {
			out.inner["toolConfig"] = map[string]any{"functionCallingConfig": mode}
		}
	}
	return out, nil
}

func contentParts(raw json.RawMessage) ([]part, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		if text == "" {
			return nil, nil
		}
		return []part{{"text": text}}, nil
	}
	var blocks []struct {
		Type, Text string
		Image      struct{ URL string } `json:"image_url"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return nil, invalid
	}
	var parts []part
	for _, b := range blocks {
		switch b.Type {
		case "text":
			if b.Text != "" {
				parts = append(parts, part{"text": b.Text})
			}
		case "image_url":
			// Only embedded images: the gateway never fetches addresses.
			kind, data, ok := strings.Cut(strings.TrimPrefix(b.Image.URL, "data:"), ";base64,")
			if !ok || !strings.HasPrefix(b.Image.URL, "data:image/") {
				return nil, invalid
			}
			parts = append(parts, part{"inlineData": map[string]string{"mimeType": kind, "data": data}})
		default:
			return nil, invalid
		}
	}
	return parts, nil
}

var toolName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.:-]{0,63}$`)
var unsafeName = regexp.MustCompile(`[^a-zA-Z0-9_.:-]`)

func (r *Request) name(name string) string {
	if toolName.MatchString(name) {
		return name
	}
	sum := sha256.Sum256([]byte(name))
	safe := unsafeName.ReplaceAllString(name, "_")
	safe = "_" + safe[:min(len(safe), 50)] + "_" + hex.EncodeToString(sum[:4])
	r.Names[safe] = name
	return safe
}

func (r *Request) choice(raw json.RawMessage) map[string]any {
	var mode string
	var one struct{ Function struct{ Name string } }
	if json.Unmarshal(raw, &mode) == nil {
		switch mode {
		case "none":
			return map[string]any{"mode": "NONE"}
		case "required":
			return map[string]any{"mode": "ANY"}
		}
	} else if json.Unmarshal(raw, &one) == nil && one.Function.Name != "" {
		return map[string]any{"mode": "ANY", "allowedFunctionNames": []string{r.name(one.Function.Name)}}
	}
	return nil
}

// thinking maps an effort to a level for Gemini 3 and to a budget for others.
func thinking(model, effort string, limit *int) map[string]any {
	budget, ok := map[string]int{"none": 0, "minimal": 1024, "low": 1024, "medium": 8192, "high": 24576, "xhigh": 24576, "max": 24576}[effort]
	if !ok {
		return nil
	}
	if strings.HasPrefix(model, "gemini-") && !strings.HasPrefix(model, "gemini-2") {
		switch effort {
		case "none", "minimal":
			effort = "low"
		case "xhigh", "max":
			effort = "high"
		}
		return map[string]any{"thinkingLevel": effort, "includeThoughts": true}
	}
	if strings.Contains(model, "claude") {
		// Claude wants room for the answer after at least 1024 tokens of thought.
		if limit != nil {
			budget = min(budget, *limit-1)
		}
		if budget < 1024 {
			return nil
		}
	}
	return map[string]any{"thinkingBudget": budget, "includeThoughts": budget > 0}
}
