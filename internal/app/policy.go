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
			if !safeValue(d, 0) {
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
func safeValue(d *json.Decoder, depth int) bool {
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
			case "file_id", "file_ids", "file_url", "vector_store_ids", "previous_response_id", "container_id", "server_url", "url", "mcp_servers", "service_tier", "audio", "image_url":
				return false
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
				case "message", "text", "input_text", "output_text", "function", "function_call", "function_call_output", "custom", "tool_use", "tool_result", "auto", "none", "any", "tool", "json_schema", "json_object", "ephemeral", "thinking", "redacted_thinking", "enabled", "disabled", "adaptive", "reasoning", "summary_text", "refusal", "input_audio":
					continue
				}
				return false
			}
		}
		if !safeValue(d, depth+1) {
			return false
		}
	}
	_, err = d.Token()
	return err == nil
}
