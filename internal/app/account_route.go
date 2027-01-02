package app

import (
	"camarades/internal/anthropic"
	"camarades/internal/antigravity"
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"net/http"
)

// prepareAccount translates the request once, before account rotation.
func (g *gateway) prepareAccount(w http.ResponseWriter, r *http.Request, main keyRoute, team, id int, model, path string, payload map[string]json.RawMessage) func() int {
	protocol, provider, base := main.protocol, main.id, main.base
	messages := path == "/messages"
	var err error
	if main.upstream != "" {
		payload["model"], _ = json.Marshal(main.upstream)
	}
	if messages {
		switch protocol {
		case "opencode":
			payload, err = prepareMessages(base, payload)
		case "codex":
			payload, err = anthropic.ToChat(payload, anthropic.Style{Effort: true})
		case "gemini", "antigravity":
			fitOutput(protocol, base, payload)
			payload, err = anthropic.ToChat(payload, anthropic.Style{Signatures: true})
		}
		if err != nil {
			fail(w, 400, "Invalid request")
			return nil
		}
	}
	fitEffort(protocol, base, payload)
	strip := false
	if main.tokenLimit && path == "/chat/completions" && protocol != "codex" {
		// ChatGPT always reports usage and its stream is translated.
		strip = requestUsage(payload)
	}
	answer := func(resp *http.Response) int {
		meter(w, resp, strip)
		if messages {
			return g.answerMessages(w, r.Context(), resp, model)
		}
		return g.pass(r.Context(), w, resp)
	}
	switch protocol {
	case "gemini":
		body, err := geminiChat(payload)
		if err != nil {
			fail(w, 400, "Invalid Gemini model")
			return nil
		}
		return func() int {
			return g.relayGemini(w, r.Context(), team, googleCall{kind: protocol, label: "Gemini",
				ask: func(ctx context.Context, a geminiAccount) (*http.Response, error) {
					return g.askGemini(ctx, a, team, body)
				},
				answer: answer,
			})
		}
	case "antigravity":
		if adaptHistory(payload, history{dropReasoning: true}) != nil {
			fail(w, 400, "Invalid request")
			return nil
		}
		in, err := antigravity.FromChat(payload)
		if err != nil {
			fail(w, 400, "Invalid request")
			return nil
		}
		return func() int {
			return g.relayGemini(w, r.Context(), team, googleCall{kind: protocol, label: "Antigravity", model: in.Model,
				ask: func(ctx context.Context, a geminiAccount) (*http.Response, error) {
					return g.askAntigravity(ctx, a, team, in)
				},
				answer: func(resp *http.Response) int {
					if err := serveAntigravity(resp, in); err != nil {
						return failExchange(w, r.Context(), err)
					}
					return answer(resp)
				},
			})
		}
	case "codex":
		reply := codexReply{chat: path != "/responses", messages: messages, model: model, team: team}
		var body []byte
		if reply.chat {
			body, reply.ChatOptions, err = codex.ChatRequest(payload)
		} else {
			body, reply.Stream, err = codex.Prepare(payload)
		}
		if err != nil {
			fail(w, 400, "Invalid request")
			return nil
		}
		return func() int { return g.relayCodex(w, r, base, body, reply) }
	case "opencode":
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		body, err := json.Marshal(payload)
		if err != nil {
			fail(w, 400, "Invalid request")
			return nil
		}
		route := openCodeRoute{provider: provider, base: base, path: path, team: team, key: id, strip: strip}
		return func() int { return g.relayOpenCode(w, r, route, body) }
	}

	fail(w, 404, "Model unavailable for this endpoint")
	return nil
}
