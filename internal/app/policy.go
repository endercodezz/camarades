package app

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

var fields = map[string][]string{
	"/chat/completions":      strings.Fields("messages stream stream_options max_tokens max_completion_tokens temperature top_p stop frequency_penalty presence_penalty seed logprobs top_logprobs logit_bias reasoning_effort response_format tools tool_choice parallel_tool_calls store"),
	"/responses":             strings.Fields("input instructions stream stream_options max_output_tokens temperature top_p reasoning text tools tool_choice parallel_tool_calls store truncation"),
	"/messages":              strings.Fields("messages system max_tokens stream stop_sequences temperature top_k top_p thinking output_config tools tool_choice cache_control"),
	"/messages/count_tokens": strings.Fields("messages system thinking tools tool_choice"),
	"/embeddings":            strings.Fields("input encoding_format dimensions"),
}

// Use static reasons only. Even a field name can contain sensitive data.
func restrict(path string, payload map[string]json.RawMessage) string {
	if strings.HasPrefix(path, "/messages") {
		// Claude Code always sends these. They identify the user or need a beta
		// header, so the provider never sees them.
		delete(payload, "metadata")
		delete(payload, "context_management")
	}
	for k, v := range payload {
		if k == "model" {
			continue
		}
		if !slices.Contains(fields[path], k) {
			return "Unsupported request field"
		}
		if k == "tools" {
			var tools []struct {
				Type string
				Name string
			}
			if json.Unmarshal(v, &tools) != nil {
				return "Invalid tools"
			}
			for _, tool := range tools {
				if strings.HasPrefix(path, "/messages") {
					if tool.Name == "" || (tool.Type != "" && tool.Type != "custom") {
						return "Only client tools allowed"
					}
				} else if tool.Type != "function" {
					return "Only function tools allowed"
				}
			}
		}
		if len(v) > 0 && (v[0] == '[' || v[0] == '{') {
			d := json.NewDecoder(bytes.NewReader(v))
			d.UseNumber()
			if !safeValue(d, 0, path == "/responses" && k == "input") {
				return "Unsupported content or provider reference"
			}
		}
	}
	if path == "/responses" || path == "/chat/completions" && payload["store"] != nil {
		payload["store"] = json.RawMessage("false")
	}
	return ""
}

// Inspect every nested key, including duplicates. JSON schemas and function
// arguments are data, not provider resource selectors.
func safeValue(d *json.Decoder, depth int, rejectID bool) bool {
	if depth > 40 {
		return false
	}
	token, err := d.Token()
	if err != nil {
		return false
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return true
	}
	for d.More() {
		if delim == '{' {
			key, err := d.Token()
			if err != nil {
				return false
			}
			switch strings.ToLower(key.(string)) {
			case "id":
				if rejectID {
					return false
				}
			case "file_id", "file_ids", "file_url", "vector_store_ids", "previous_response_id", "container_id", "server_url", "url", "mcp_servers", "service_tier", "audio":
				return false
			case "image_url":
				if !inlineImage(d) {
					return false
				}
				continue
			case "input":
				// Arguments of a tool_use block. In /responses items the same key
				// is not free-form data, so it is inspected there.
				if rejectID {
					break
				}
				fallthrough
			case "parameters", "input_schema", "schema", "arguments":
				var raw json.RawMessage
				if d.Decode(&raw) != nil {
					return false
				}
				continue
			case "type":
				var kind string
				if d.Decode(&kind) != nil {
					return false
				}
				switch kind {
				case "message", "text", "input_text", "output_text", "function", "function_call", "function_call_output", "custom", "tool_use", "tool_result", "auto", "none", "any", "tool", "json_schema", "json_object", "ephemeral", "thinking", "redacted_thinking", "enabled", "disabled", "adaptive", "reasoning", "summary_text", "refusal", "input_audio", "image_url", "input_image", "image", "base64":
					continue
				}
				return false
			}
		}
		if !safeValue(d, depth+1, rejectID) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}

// Chat uses an object, Responses uses a string. Check every occurrence of
// the URL to prevent a duplicate key from smuggling a remote fetch.
func inlineImage(d *json.Decoder) bool {
	token, err := d.Token()
	if err != nil {
		return false
	}
	if url, ok := token.(string); ok {
		return strings.HasPrefix(url, "data:image/")
	}
	if token != json.Delim('{') {
		return false
	}
	seen := false
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return false
		}
		var value string
		if d.Decode(&value) != nil {
			return false
		}
		switch key {
		case "url":
			if seen || !strings.HasPrefix(value, "data:image/") {
				return false
			}
			seen = true
		case "detail":
		default:
			return false
		}
	}
	_, err = d.Token()
	return err == nil && seen
}
