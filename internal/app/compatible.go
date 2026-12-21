package app

import "encoding/json"

// Keep provider-specific behavior local to the official endpoints. In
// particular, newer thinking models may need reasoning in tool-call history.
func prepareCompatible(base string, payload map[string]json.RawMessage) error {
	switch base {
	case "https://api.mistral.ai/v1", "https://generativelanguage.googleapis.com/v1beta/openai":
		delete(payload, "store")
	case "https://api.deepseek.com", "https://api.deepseek.com/v1":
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
