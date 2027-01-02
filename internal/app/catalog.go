package app

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
)

// The catalog holds public facts about models: clients need the context size to
// compact a conversation in time and must know which models read images. It is a
// snapshot, so the gateway makes no extra requests. See ops/update_catalog.mjs.
//
//go:embed catalog.json
var catalogData []byte

type modelSpec struct {
	context, input, output int
	image, reasoning       bool
	tools                  bool
	// replay is set when the provider wants reasoning_content back.
	replay bool
	// other is set for models that do not chat: embeddings, images, speech.
	other bool
	// efforts are the reasoning levels the model accepts, when it has any.
	efforts []string
}

func (m *modelSpec) UnmarshalJSON(data []byte) error {
	var flags, efforts string
	if err := json.Unmarshal(data, &[]any{&m.context, &m.input, &m.output, &flags, &efforts}); err != nil {
		return err
	}
	m.image, m.reasoning = strings.Contains(flags, "i"), strings.Contains(flags, "r")
	m.tools, m.replay = strings.Contains(flags, "t"), strings.Contains(flags, "c")
	m.other = strings.Contains(flags, "n")
	m.efforts = strings.Fields(efforts)
	return nil
}

var catalog = func() (c map[string]map[string]modelSpec) {
	if err := json.Unmarshal(catalogData, &c); err != nil {
		panic(err)
	}
	return c
}()

// catalogOf names the catalog section of a provider, empty when unknown.
func catalogOf(protocol, base string) string {
	switch protocol {
	case "codex":
		return "openai"
	case "gemini", "antigravity":
		return "google"
	case "anthropic":
		return "anthropic"
	case "opencode":
		if strings.HasSuffix(base, "/go") {
			return "opencode-go"
		}
		return "opencode"
	}
	return map[string]string{museBase: "meta", mistralBase: "mistral", geminiKeyBase: "google", openAIBase: "openai",
		deepSeekBase: "deepseek", deepSeekBaseV1: "deepseek", "https://openrouter.ai/api/v1": "openrouter"}[base]
}

// ChatGPT subscriptions serve a smaller window than the API does.
const codexContext, codexInput = 400000, 272000

// Antigravity names a model together with its reasoning level.
var effortSuffix = regexp.MustCompile(`-(low|medium|high|thinking)$`)

// describe finds what is known about a provider's model.
func describe(protocol, base, id string) (modelSpec, bool) {
	short := id[strings.LastIndex(id, "/")+1:]
	plain := short
	if protocol == "antigravity" {
		plain = effortSuffix.ReplaceAllString(short, "")
	}
	for _, section := range []string{catalogOf(protocol, base), "anthropic", "openai", "google", "deepseek", "mistral", "meta", "openrouter"} {
		for _, name := range []string{id, short, plain} {
			if m, ok := catalog[section][name]; ok {
				if protocol == "codex" && m.context > codexContext {
					m.context, m.input = codexContext, codexInput
				}
				return m, true
			}
		}
	}
	return modelSpec{}, false
}

var otherModel = regexp.MustCompile(`(?i)embed|whisper|tts|image|audio|realtime|moderation|dall-e|sora|video|voice|transcribe|ocr|rerank|imagen|veo-|lyria|aqa|^sam-|-live-|deep-research|instruct|davinci|babbage`)

// seesImages reports image support. Every model of these services that the
// catalog does not know yet reads images; for others the client decides.
func seesImages(protocol string, m modelSpec, known bool) bool {
	return known && m.image || !known && (protocol == "anthropic" || protocol == "codex" || protocol == "gemini" || protocol == "antigravity")
}

// fitEffort removes a reasoning level the model does not have. Clients pick
// levels on their own, for example "none" for titles, and providers refuse them.
// OpenRouter fits the level itself.
func fitEffort(protocol, base string, payload map[string]json.RawMessage) {
	var id, effort string
	if json.Unmarshal(payload["reasoning_effort"], &effort) != nil || json.Unmarshal(payload["model"], &id) != nil || catalogOf(protocol, base) == "openrouter" {
		return
	}
	m, _ := describe(protocol, base, id)
	if (len(m.efforts) > 0 || protocol == "anthropic") && !slices.Contains(m.efforts, effort) {
		delete(payload, "reasoning_effort")
	}
}

// fitOutput lowers max_tokens to what the model can write. Messages clients must
// send a number and pick one for Claude; other providers may refuse a larger one.
func fitOutput(protocol, base string, payload map[string]json.RawMessage) {
	var id string
	var limit int
	if json.Unmarshal(payload["max_tokens"], &limit) != nil || json.Unmarshal(payload["model"], &id) != nil {
		return
	}
	if m, ok := describe(protocol, base, id); ok && m.output > 0 && limit > m.output {
		payload["max_tokens"], _ = json.Marshal(m.output)
	}
}

// chats guesses whether a model answers chat requests.
func chats(protocol, base, id string) bool {
	if m, ok := describe(protocol, base, id); ok {
		return !m.other
	}
	return !otherModel.MatchString(id)
}
