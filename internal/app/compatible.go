package app

import (
	"camarades/internal/anthropic"
	"encoding/json"
)

const (
	museBase       = "https://api.meta.ai/v1"
	mistralBase    = "https://api.mistral.ai/v1"
	geminiKeyBase  = "https://generativelanguage.googleapis.com/v1beta/openai"
	openAIBase     = "https://api.openai.com/v1"
	deepSeekBase   = "https://api.deepseek.com"
	deepSeekBaseV1 = deepSeekBase + "/v1"
)

// nativeMessages reports whether a provider key answers the Anthropic Messages
// API itself. Every other key gets the request as Chat Completions.
func (k *keyRoute) nativeMessages() bool { return k.protocol == "anthropic" || k.base == museBase }

// chatStyle names what a provider needs when a Messages request is translated.
func chatStyle(base string) anthropic.Style {
	switch base {
	case mistralBase:
		return anthropic.Style{NoStreamUsage: true}
	case geminiKeyBase:
		return anthropic.Style{Signatures: true}
	case openAIBase:
		return anthropic.Style{CompletionTokens: true}
	case deepSeekBase, deepSeekBaseV1:
		return anthropic.Style{Reasoning: true}
	}
	return anthropic.Style{}
}

// prepareMessages adapts a request for a native Messages API.
func prepareMessages(base string, payload map[string]json.RawMessage) (map[string]json.RawMessage, error) {
	out, err := anthropic.Normalize(payload, false)
	if err != nil || base != museBase {
		return out, err
	}
	// Meta refuses both, and neither changes what the client can expect:
	// its models always reason and have no top_k sampling.
	delete(out, "top_k")
	var thinking struct{ Type string }
	if json.Unmarshal(out["thinking"], &thinking) == nil && thinking.Type == "disabled" {
		delete(out, "thinking")
	}
	return out, nil
}

// Keep provider-specific behavior local to the official endpoints. In
// particular, newer thinking models may need reasoning in tool-call history.
func prepareCompatible(base string, payload map[string]json.RawMessage) error {
	switch base {
	case mistralBase, geminiKeyBase:
		delete(payload, "store")
	case deepSeekBase, deepSeekBaseV1:
		delete(payload, "store")
		var model string
		if err := json.Unmarshal(payload["model"], &model); err != nil {
			return err
		}
		if model != "deepseek-chat" && model != "deepseek-reasoner" {
			return nil
		}
		var history []map[string]json.RawMessage
		if err := json.Unmarshal(payload["messages"], &history); err != nil {
			return err
		}
		for _, message := range history {
			delete(message, "reasoning_content")
		}
		data, err := json.Marshal(history)
		payload["messages"] = data
		return err
	}
	return nil
}
