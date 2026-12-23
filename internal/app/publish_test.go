package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func testPublish(t *testing.T, db *postgres.DB, admin string) {
	client := &http.Client{Transport: providerTransport(func(r *http.Request) *http.Response {
		auth := r.Header.Get("Authorization")
		switch r.URL.String() {
		case "https://api.anthropic.com/v1/models?limit=1000":
			if r.Header.Get("X-Api-Key") != "fixture-key" || r.Header.Get("Anthropic-Version") == "" || auth != "" {
				t.Fatal("wrong Anthropic request")
			}
			return upstreamReply(200, `{"data":[{"id":"claude-sonnet-4-6"},{"id":"claude-next"}]}`)
		case "https://opencode.ai/inference/go/openai/v1/models":
			return upstreamReply(200, `{"data":[{"id":"unknown-coder"}]}`)
		case "https://generativelanguage.googleapis.com/v1beta/openai/models":
			return upstreamReply(200, `{"data":[{"id":"models/gemini-2.5-pro"},{"id":"models/gemini-embedding-001"},{"id":"models/new-tts"}]}`)
		}
		if r.Method == "GET" && r.URL.Path == "/backend-api/codex/models" && r.URL.Query().Get("client_version") != "" && auth == "Bearer fixture-access" {
			return upstreamReply(200, `{"models":[{"slug":"gpt-5.5","visibility":"list"},{"slug":"internal","visibility":"hide"}]}`)
		}
		t.Fatal("wrong discovery request: ", r.URL.Path)
		return nil
	})}
	f := providerFixture{T: t, db: db, admin: admin, handler: newHandler(db, Options{Master: "master"}, true, client)}
	f.team = f.create("teams", `{"name":"publish-team","unlimited":true}`)
	other := f.create("teams", `{"name":"publish-other","unlimited":true}`)
	f.owner = f.create("accounts", fmt.Sprintf(`{"name":"publish-member","team":%d}`, f.team))
	f.create("keys", fmt.Sprintf(`{"name":"publish-key","account":%d,"unlimited":true}`, f.owner))
	add := func(name, protocol, base string) int {
		return f.create("providers", fmt.Sprintf(`{"name":%q,"base":%q,"protocol":%q,"secret":"fixture-key","consent":true}`, name, base, protocol))
	}
	list := func(id int) string {
		t.Helper()
		return strings.TrimSpace(f.request("POST", fmt.Sprintf("/admin/providers/%d/models", id), admin, "", 200).Body.String())
	}
	claude := add("publish-claude", "anthropic", "https://api.anthropic.com/v1")
	gemini := add("publish-gemini", "openai", geminiKeyBase)
	zen := add("publish-go", "opencode", "https://opencode.ai/inference/go")
	for id, want := range map[int]string{
		claude: `[{"id":"claude-next","chat":true},{"id":"claude-sonnet-4-6","chat":true}]`,
		gemini: `[{"id":"gemini-2.5-pro","chat":true},{"id":"gemini-embedding-001","chat":false},{"id":"new-tts","chat":false}]`,
		zen:    `[{"id":"unknown-coder","chat":true}]`,
	} {
		if got := list(id); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	}

	publish := func(id, team int, extra string, status int) string {
		t.Helper()
		return f.request("POST", fmt.Sprintf("/admin/providers/%d/publish", id), admin, fmt.Sprintf(`{"team":%d,%s}`, team, extra), status).Body.String()
	}
	if got := publish(claude, f.team, `"models":["claude-sonnet-4-6","claude-next","claude-next"],"daily":7`, 201); !strings.Contains(got, `"added":2`) {
		t.Fatal(got)
	}
	// A second run adds only what is new and keeps the limits already set.
	if got := publish(claude, f.team, `"models":["claude-sonnet-4-6","claude-new"],"unlimited":true`, 201); !strings.Contains(got, `"added":1`) {
		t.Fatal(got)
	}
	publish(claude, other, `"models":["claude-sonnet-4-6"],"unlimited":true`, 201)
	publish(gemini, f.team, `"models":["gemini-2.5-pro","gemini-embedding-001"],"unlimited":true`, 201)
	publish(zen, f.team, `"models":["unknown-coder"],"unlimited":true`, 201)
	var limits string
	if err := db.QueryRow(t.Context(), "SELECT string_agg(name||'='||coalesce(daily::text,'-'),' ' ORDER BY name) FROM models WHERE provider=$1 AND team_id=$2", claude, f.team).Scan(&limits); err != nil || limits != "claude-new=- claude-next=7 claude-sonnet-4-6=7" {
		t.Fatal(limits, err)
	}
	publish(claude, f.team, `"models":["claude-sonnet-4-6"]`, 400)
	publish(claude, f.team, `"models":[],"daily":1`, 400)
	publish(claude, f.team, `"models":["bad id"],"daily":1`, 400)
	publish(claude, 999999, `"models":["x"],"daily":1`, 409)
	publish(999999, f.team, `"models":["x"],"daily":1`, 409)
	// A key a member offered stays inside that member's team.
	if _, err := db.Exec(t.Context(), "UPDATE providers SET owner=$1 WHERE id=$2", f.owner, zen); err != nil {
		t.Fatal(err)
	}
	publish(zen, other, `"models":["x"],"daily":1`, 409)
	f.request("POST", fmt.Sprintf("/admin/providers/%d/models", zen), admin, "", 404)
	f.request("POST", fmt.Sprintf("/admin/providers/%d/publish", claude), f.key, `{}`, 401)

	var models struct{ Data []publicModel }
	w := f.request("GET", "/v1/models", f.key, "", 200)
	if err := json.Unmarshal(w.Body.Bytes(), &models); err != nil || len(models.Data) != 6 {
		t.Fatal("wrong model list: ", w.Body.String())
	}
	byID := map[string]publicModel{}
	for _, m := range models.Data {
		byID[m.ID] = m
	}
	known, fresh, embedding, unknown := byID["claude-sonnet-4-6"], byID["claude-next"], byID["gemini-embedding-001"], byID["unknown-coder"]
	if known.Context < 200000 || known.Output == 0 || known.Endpoint != "messages" || !slices.Contains(known.Architecture.Input, "image") || !slices.Contains(known.Parameters, "tools") {
		t.Fatalf("missing facts: %+v", known)
	}
	if fresh.Context != 0 || !slices.Contains(fresh.Architecture.Input, "image") || slices.Contains(embedding.Architecture.Output, "text") || unknown.Architecture != nil || unknown.Parameters != nil {
		t.Fatal("wrong facts: ", w.Body.String())
	}

	// ChatGPT models come from a connected account.
	var codex int
	if err := db.QueryRow(t.Context(), "SELECT id FROM providers WHERE protocol='codex'").Scan(&codex); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "UPDATE chatgpt_accounts SET enabled=false"); err != nil {
		t.Fatal(err)
	}
	f.request("POST", fmt.Sprintf("/admin/providers/%d/models", codex), admin, "", 503)
}

func TestCatalog(t *testing.T) {
	for _, tc := range []struct {
		protocol, base, id string
		known, chat        bool
	}{
		{"openai", openAIBase, "gpt-5.5", true, true},
		{"openai", openAIBase, "gpt-image-1", false, false},
		{"openai", "https://openrouter.ai/api/v1", "deepseek/deepseek-chat-v9", false, true},
		{"openai", "https://example.com/v1", "vendor/gpt-5.5", true, true},
		{"openai", "https://example.com/v1", "my-embedding", false, false},
		{"gemini", "", "gemini-2.5-pro", true, true},
	} {
		m, known := describe(tc.protocol, tc.base, tc.id)
		if known != tc.known || chats(tc.protocol, tc.base, tc.id) != tc.chat || known && tc.chat && (m.context == 0 || m.output == 0) {
			t.Errorf("%s: %+v", tc.id, m)
		}
	}
	if m, _ := describe("codex", "", "gpt-5.5"); m.context != codexContext || m.input != codexInput {
		t.Errorf("subscription window: %+v", m)
	}
}

func TestFitEffort(t *testing.T) {
	for _, tc := range []struct{ protocol, base, model, effort, want string }{
		{"openai", openAIBase, "gpt-5.5", "none", "none"},
		{"openai", museBase, "muse-spark-1.3", "none", ""},
		{"openai", mistralBase, "mistral-medium-2604", "low", ""},
		{"openai", "https://openrouter.ai/api/v1", "stepfun/step-5", "none", "none"},
		{"openai", "https://example.com/v1", "house-model", "none", "none"},
		{"anthropic", "", "claude-opus-5-6", "max", "max"},
		{"anthropic", "", "claude-opus-5-6", "none", ""},
		{"anthropic", "", "claude-unknown", "low", ""},
	} {
		payload := map[string]json.RawMessage{}
		payload["model"], _ = json.Marshal(tc.model)
		payload["reasoning_effort"], _ = json.Marshal(tc.effort)
		fitEffort(tc.protocol, tc.base, payload)
		var got string
		_ = json.Unmarshal(payload["reasoning_effort"], &got)
		if got != tc.want {
			t.Errorf("%s %s: got %q", tc.model, tc.effort, got)
		}
	}
}

// A conversation started with one provider continues with another.
func TestAdaptHistory(t *testing.T) {
	const messages = `[{"role":"user","content":"a <b>"},
 {"role":"assistant","reasoning_content":"why","tool_calls":[{"id":"call_very-long","type":"function","extra_content":{"google":{"thought_signature":"s"}}},{"id":"abc123xyz","type":"function"}]},
 {"role":"tool","tool_call_id":"call_very-long","content":"ok"},
 {"role":"assistant","tool_calls":[{"id":"plain-call","type":"function"}]}]`
	id := mistralID("call_very-long")
	if !shortID.MatchString(id) || id != mistralID("call_very-long") || mistralID("abc123xyz") != "abc123xyz" {
		t.Fatal("wrong short ID ", id)
	}
	for _, tc := range []struct {
		name, base, model string
		has, not          []string
	}{
		{"mistral", mistralBase, "mistral-small-latest", []string{`"id":"` + id + `"`, `"tool_call_id":"` + id + `"`, `"abc123xyz"`, `"max_tokens":9`}, []string{"why", "thought_signature", "call_very-long", "stream_options", "max_completion_tokens"}},
		{"openai", openAIBase, "gpt-5.5", []string{"call_very-long", `"max_completion_tokens":9`, "stream_options"}, []string{"why", "extra_content", `"max_tokens"`}},
		{"gemini 3", geminiKeyBase, "gemini-3-pro", []string{`"thought_signature":"s"`, "skip_thought_signature_validator"}, []string{"why"}},
		{"gemini 2", geminiKeyBase, "models/gemini-2.5-pro", []string{`"thought_signature":"s"`}, []string{"why", "skip_thought"}},
		{"deepseek", deepSeekBase, "deepseek-flash", []string{"why", "call_very-long", `"max_tokens":9`, `"reasoning_content":""`}, []string{"extra_content"}},
		{"other", "https://example.com/v1", "x", []string{"why", "extra_content", `"max_tokens":9`}, nil},
	} {
		payload := map[string]json.RawMessage{"messages": json.RawMessage(messages), "max_tokens": json.RawMessage("9"), "stream_options": json.RawMessage(`{"include_usage":true}`)}
		payload["model"], _ = json.Marshal(tc.model)
		if err := prepareCompatible(tc.base, payload); err != nil {
			t.Fatal(tc.name, err)
		}
		b, _ := json.Marshal(payload)
		for _, s := range tc.has {
			if !strings.Contains(string(b), s) {
				t.Errorf("%s: no %s in %s", tc.name, s, b)
			}
		}
		for _, s := range tc.not {
			if strings.Contains(string(b), s) {
				t.Errorf("%s: %s left in %s", tc.name, s, b)
			}
		}
		if strings.Count(string(b), "skip_thought") > 1 {
			t.Errorf("%s: parallel calls signed", tc.name)
		}
	}
}
