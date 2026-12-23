package app

import (
	"camarades/internal/anthropic"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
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
	case geminiKeyBase:
		return anthropic.Style{Signatures: true}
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
	var model string
	if err := json.Unmarshal(payload["model"], &model); err != nil {
		return err
	}
	switch base {
	case mistralBase:
		// Mistral knows only max_tokens and always reports usage at the end.
		delete(payload, "store")
		delete(payload, "stream_options")
		rename(payload, "max_completion_tokens", "max_tokens")
		return adaptHistory(payload, history{dropReasoning: true, dropExtra: true, shortIDs: true})
	case geminiKeyBase:
		delete(payload, "store")
		return adaptHistory(payload, history{dropReasoning: true, signed: signsCalls(model)})
	case openAIBase:
		// Reasoning models refuse the older name, every chat model takes this one.
		rename(payload, "max_tokens", "max_completion_tokens")
		return adaptHistory(payload, history{dropReasoning: true, dropExtra: true})
	case museBase:
		return adaptHistory(payload, history{dropReasoning: true, dropExtra: true})
	case deepSeekBase, deepSeekBaseV1:
		delete(payload, "store")
		rename(payload, "max_completion_tokens", "max_tokens")
		legacy := model == "deepseek-chat" || model == "deepseek-reasoner"
		return adaptHistory(payload, history{dropReasoning: legacy, fillReasoning: !legacy, dropExtra: true})
	}
	return nil
}

func rename(payload map[string]json.RawMessage, from, to string) {
	if v, ok := payload[from]; ok {
		if _, set := payload[to]; !set {
			payload[to] = v
		}
		delete(payload, from)
	}
}

// history says how a conversation must change for a provider. Clients switch
// models in the middle of it, so it holds fields only the previous one knew.
type history struct {
	dropReasoning bool
	// fillReasoning adds an empty field to tool calls made by another model:
	// DeepSeek wants it there. OpenCode sends the same.
	fillReasoning bool
	// dropExtra removes extra_content, where Gemini keeps thought signatures.
	dropExtra bool
	// shortIDs rewrites tool call IDs to nine letters and digits for Mistral.
	shortIDs bool
	// signed marks calls without a signature, made by another model.
	signed bool
}

var shortID = regexp.MustCompile(`^[a-zA-Z0-9]{9}$`)

func mistralID(id string) string {
	if shortID.MatchString(id) {
		return id
	}
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:])[:9]
}

// signsCalls reports whether a Gemini model refuses calls without a signature.
func signsCalls(model string) bool {
	model = model[strings.LastIndex(model, "/")+1:]
	return !strings.HasPrefix(model, "gemini-1") && !strings.HasPrefix(model, "gemini-2")
}

// unsigned is the value Google documents for calls its model did not make.
var unsigned = json.RawMessage(`{"google":{"thought_signature":"skip_thought_signature_validator"}}`)

func adaptHistory(payload map[string]json.RawMessage, h history) error {
	var messages []map[string]json.RawMessage
	if err := json.Unmarshal(payload["messages"], &messages); err != nil {
		return err
	}
	changed := false
	drop := func(m map[string]json.RawMessage, key string) {
		if _, ok := m[key]; ok {
			delete(m, key)
			changed = true
		}
	}
	for _, m := range messages {
		if h.dropReasoning {
			drop(m, "reasoning_content")
		}
		var id string
		if h.shortIDs && json.Unmarshal(m["tool_call_id"], &id) == nil && id != mistralID(id) {
			m["tool_call_id"], _ = json.Marshal(mistralID(id))
			changed = true
		}
		var calls []map[string]json.RawMessage
		if json.Unmarshal(m["tool_calls"], &calls) != nil || len(calls) == 0 {
			continue
		}
		if _, ok := m["reasoning_content"]; h.fillReasoning && !ok {
			m["reasoning_content"] = json.RawMessage(`""`)
			changed = true
		}
		before := changed
		changed = false
		for i, call := range calls {
			if h.dropExtra {
				drop(call, "extra_content")
			}
			if h.shortIDs && json.Unmarshal(call["id"], &id) == nil && id != mistralID(id) {
				call["id"], _ = json.Marshal(mistralID(id))
				changed = true
			}
			// Only the first of parallel calls carries a signature.
			if h.signed && i == 0 && call["extra_content"] == nil {
				call["extra_content"] = unsigned
				changed = true
			}
		}
		if changed {
			m["tool_calls"], _ = json.Marshal(calls)
		}
		changed = changed || before
	}
	if !changed {
		return nil
	}
	data, err := json.Marshal(messages)
	payload["messages"] = data
	return err
}
