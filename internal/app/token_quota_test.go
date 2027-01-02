package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testTokenQuotas(t *testing.T, db *postgres.DB, call func(string, string, string, string, int) string, login func(string, string) string, admin string) {
	// Rows that existed before the migration, or were created without the new
	// setting, have no token limit.
	var limited int
	if err := db.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM team WHERE token_daily IS NOT NULL)+(SELECT count(*) FROM models WHERE token_daily IS NOT NULL)
 +(SELECT count(*) FROM api_keys WHERE token_daily IS NOT NULL)`).Scan(&limited); err != nil || limited != 0 {
		t.Fatal("token limits must be off by default: ", limited, err)
	}

	var calls atomic.Int32
	var mu sync.Mutex
	var reply, seen string
	status, hold := 200, chan struct{}(nil)
	set := func(code int, body string) { mu.Lock(); status, reply = code, body; mu.Unlock() }
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		seen = string(body)
		code, text, wait := status, reply, hold
		if r.Header.Get("Authorization") == "Bearer refused" {
			code, text = 429, `{"error":{"code":"limit"},"usage":{"prompt_tokens":1000,"completion_tokens":1000}}`
		}
		mu.Unlock()
		if wait != nil {
			<-wait
		}
		if eventReply(text) {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		w.WriteHeader(code)
		io.WriteString(w, text)
	}))
	defer up.Close()
	handler := newHandler(db, Options{Master: "master"}, false, up.Client())

	type created struct {
		ID            int
		Password, Key string
	}
	create := func(kind, body string) created {
		t.Helper()
		var item created
		if json.Unmarshal([]byte(call("POST", "/admin/"+kind, admin, body, 201)), &item) != nil || item.ID < 1 {
			t.Fatal("failed to create", kind)
		}
		return item
	}
	provider := func(name, protocol, secret string) int {
		return create("providers", fmt.Sprintf(`{"name":%q,"base":"%s/v1","protocol":%q,"secret":%q,"consent":true}`, name, up.URL, protocol, secret)).ID
	}
	open := provider("tokens-open", "openai", "good")
	anth := provider("tokens-anth", "anthropic", "good")
	refused := provider("tokens-refused", "openai", "refused")
	team := create("teams", `{"name":"tokens","daily":1000}`).ID
	account := create("accounts", fmt.Sprintf(`{"name":"tokens-user","team":%d}`, team))
	model := create("models", fmt.Sprintf(`{"name":"tok","team":%d,"provider":%d}`, team, open)).ID
	create("models", fmt.Sprintf(`{"name":"tok-claude","team":%d,"provider":%d}`, team, anth))
	key := create("keys", fmt.Sprintf(`{"name":"tok","account":%d,"daily":1000}`, account.ID))
	session := login("tokens-user", account.Password)

	post := func(path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key.Key)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: status %d, want %d: %s", path, w.Code, want, w.Body.String())
		}
		return w
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	clear := func() {
		t.Helper()
		exec("UPDATE team SET used=0,tokens=0,day=current_date WHERE id=$1", team)
		exec("UPDATE models SET used=0,tokens=0,day=current_date WHERE team_id=$1", team)
		exec("UPDATE api_keys SET used=0,tokens=0,day=current_date WHERE id=$1", key.ID)
	}
	// check compares key, team and all models of the team.
	check := func(name string, tokens, used int) {
		t.Helper()
		var got [6]int
		if err := db.QueryRow(t.Context(), `SELECT k.tokens,t.tokens,(SELECT sum(tokens) FROM models WHERE team_id=t.id),k.used,t.used,(SELECT sum(used) FROM models WHERE team_id=t.id)
 FROM api_keys k JOIN team t ON t.id=k.team_id WHERE k.id=$1`, key.ID).Scan(&got[0], &got[1], &got[2], &got[3], &got[4], &got[5]); err != nil {
			t.Fatal(err)
		}
		if got != [6]int{tokens, tokens, tokens, used, used, used} {
			t.Fatalf("%s: counters %v, want %d tokens and %d requests", name, got, tokens, used)
		}
	}
	logged := func() (tokens *int64, detail string) {
		t.Helper()
		if err := db.QueryRow(t.Context(), "SELECT tokens,coalesce(detail,'') FROM requests WHERE member=$1 ORDER BY id DESC LIMIT 1", key.ID).Scan(&tokens, &detail); err != nil {
			t.Fatal(err)
		}
		return
	}
	const chat = `{"model":"tok","messages":[{"role":"user","content":"hi"}]}`
	const chatStream = `{"model":"tok","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	const messages = `{"model":"%s","max_tokens":8,"messages":[{"role":"user","content":"hi"}]%s}`
	const usageEvent = "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":11,\"completion_tokens\":3,\"total_tokens\":14}}\n\n"
	const textEvent = "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n"
	claudeStream := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"usage\":{\"input_tokens\":5,\"cache_read_input_tokens\":4,\"cache_creation_input_tokens\":2,\"output_tokens\":1}}}\n\n" +
		"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":3}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	// Every route counts one answer once, also without a limit.
	for _, tc := range []struct{ name, path, body, reply string }{
		{"chat", "/chat/completions", chat, fixtureChat},
		{"chat stream", "/chat/completions", chatStream, textEvent + usageEvent + "data: [DONE]\n\n"},
		{"responses", "/responses", `{"model":"tok","input":"hi"}`, responseReply},
		{"responses stream", "/responses", `{"model":"tok","input":"hi","stream":true}`, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":" + responseReply + "}\n\n"},
		{"messages", "/messages", fmt.Sprintf(messages, "tok-claude", ""), fixtureMessage},
		{"messages stream", "/messages", fmt.Sprintf(messages, "tok-claude", `,"stream":true`), claudeStream},
		{"chat to Anthropic", "/chat/completions", strings.Replace(chat, `"tok"`, `"tok-claude"`, 1), fixtureMessage},
		{"chat stream to Anthropic", "/chat/completions", strings.Replace(chatStream, `"tok"`, `"tok-claude"`, 1), claudeStream},
		{"messages to OpenAI", "/messages", fmt.Sprintf(messages, "tok", ""), fixtureChat},
		{"messages stream to OpenAI", "/messages", fmt.Sprintf(messages, "tok", `,"stream":true`), textEvent + usageEvent + "data: [DONE]\n\n"},
	} {
		clear()
		set(200, tc.reply)
		post(tc.path, tc.body, 200)
		check(tc.name, 14, 1)
		if tokens, _ := logged(); tokens == nil || *tokens != 14 {
			t.Fatal(tc.name, ": tokens missing from the request log")
		}
	}
	// Without a token limit the provider request stays as the client sent it.
	set(200, textEvent+"data: [DONE]\n\n")
	post("/chat/completions", chatStream, 200)
	if strings.Contains(seen, "stream_options") {
		t.Fatal("request changed without a token limit")
	}
	if tokens, detail := logged(); tokens != nil || detail != "" {
		t.Fatal("missing usage must stay unknown: ", detail)
	}

	// Each level stops the next request before the provider, after the request
	// that crossed the limit finished.
	levels := []struct{ name, path, reason string }{
		{"team", fmt.Sprintf("/admin/team/%d", team), "Team daily token limit reached"},
		{"model", fmt.Sprintf("/admin/models/%d", model), "Model daily token limit reached"},
		{"key", fmt.Sprintf("/admin/keys/%d", key.ID), "Key daily token limit reached"},
	}
	for _, level := range levels {
		clear()
		set(200, fixtureChat)
		call("PATCH", level.path, admin, `{"tokenLimit":{"daily":20}}`, 204)
		post("/chat/completions", chat, 200)
		post("/chat/completions", chat, 200)
		before := calls.Load()
		w := post("/chat/completions", chat, 429)
		if calls.Load() != before || w.Header().Get("Retry-After") == "" || !strings.Contains(w.Body.String(), "Daily token quota reached") {
			t.Fatalf("%s: provider called or wrong answer: %s", level.name, w.Body.String())
		}
		if _, detail := logged(); detail != level.reason+"; Daily token quota reached" {
			t.Fatalf("%s: logged reason %q", level.name, detail)
		}
		check(level.name, 28, 2)
		// The next UTC day starts from zero.
		exec("UPDATE team SET day=current_date-1 WHERE id=$1", team)
		exec("UPDATE models SET day=current_date-1 WHERE team_id=$1", team)
		exec("UPDATE api_keys SET day=current_date-1 WHERE id=$1", key.ID)
		post("/chat/completions", chat, 200)
		var tokens, used int
		if err := db.QueryRow(t.Context(), "SELECT tokens,used FROM api_keys WHERE id=$1", key.ID).Scan(&tokens, &used); err != nil || tokens != 14 || used != 1 {
			t.Fatal(level.name, ": new day ", tokens, used, err)
		}
		// Removing the limit keeps the request limit.
		call("PATCH", level.path, admin, `{"tokenLimit":{"unlimited":true}}`, 204)
		exec("UPDATE api_keys SET tokens=1000000 WHERE id=$1", key.ID)
		post("/chat/completions", chat, 200)
	}
	for _, level := range levels {
		for _, body := range []string{`{}`, `{"daily":0}`, `{"daily":-1}`, `{"daily":5,"unlimited":true}`, `{"unlimited":false}`, `{"daily":1000000000000001}`} {
			call("PATCH", level.path, admin, `{"tokenLimit":`+body+`}`, 400)
		}
	}
	call("PATCH", fmt.Sprintf("/admin/providers/%d", open), admin, `{"tokenLimit":{"daily":5}}`, 400)
	call("PATCH", fmt.Sprintf("/admin/models/%d", model), session, `{"tokenLimit":{"daily":5}}`, 401)

	// With a limit the gateway asks for usage and hides the extra chunk.
	clear()
	call("PATCH", levels[2].path, admin, `{"tokenLimit":{"daily":100}}`, 204)
	set(200, textEvent+usageEvent+"data: [DONE]\n\n")
	if w := post("/chat/completions", chatStream, 200); w.Body.String() != textEvent+"data: [DONE]\n\n" || !strings.Contains(seen, `"stream_options":{"include_usage":true}`) {
		t.Fatalf("usage not requested or not hidden: %s", w.Body.String())
	}
	check("requested usage", 14, 1)
	set(200, textEvent+"data: [DONE]\n\n")
	post("/chat/completions", chatStream, 200)
	check("usage not reported", 14, 2)
	if tokens, detail := logged(); tokens != nil || detail != "Token usage not reported" {
		t.Fatal("missing usage not explained: ", detail)
	}

	// A refused attempt on another provider key costs nothing.
	clear()
	call("PATCH", fmt.Sprintf("/admin/models/%d", model), admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, open), 400)
	switched := create("models", fmt.Sprintf(`{"name":"tok-switch","team":%d,"provider":%d,"tokenLimit":{"daily":50}}`, team, refused)).ID
	call("PATCH", fmt.Sprintf("/admin/models/%d", switched), admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, open), 204)
	set(200, fixtureChat)
	before := calls.Load()
	post("/chat/completions", strings.Replace(chat, `"tok"`, `"tok-switch"`, 1), 200)
	if calls.Load() != before+2 {
		t.Fatal("backup key not used")
	}
	check("switched key", 14, 1)
	set(500, `{"error":{"code":"broken"},"usage":{"prompt_tokens":9}}`)
	post("/chat/completions", chat, 500)
	check("provider error", 14, 2)

	// Requests admitted together may all finish above the limit. No usage is
	// lost, and the next one is refused.
	clear()
	call("PATCH", levels[0].path, admin, `{"tokenLimit":{"daily":10}}`, 204)
	set(200, fixtureChat)
	gate := make(chan struct{})
	mu.Lock()
	hold = gate
	mu.Unlock()
	before = calls.Load()
	var wg sync.WaitGroup
	for range maxConcurrent {
		wg.Go(func() {
			r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(chat))
			r.Header.Set("Authorization", "Bearer "+key.Key)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Errorf("parallel request: %d %s", w.Code, w.Body.String())
			}
		})
	}
	for deadline := time.Now().Add(10 * time.Second); calls.Load() < before+maxConcurrent && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	mu.Lock()
	hold = nil
	mu.Unlock()
	close(gate)
	wg.Wait()
	check("parallel", 14*maxConcurrent, maxConcurrent)
	post("/chat/completions", chat, 429)

	// Reports: a member sees the same rows as before, an administrator all.
	type row struct {
		Name                                string
		TokenDaily, Tokens, TokensRemaining *int64
	}
	var me struct {
		Team         row
		Keys, Models []row
	}
	if json.Unmarshal([]byte(call("GET", "/me", session, "", 200)), &me) != nil || len(me.Keys) != 1 || len(me.Models) != 3 ||
		*me.Team.TokenDaily != 10 || *me.Team.Tokens != 112 || *me.Team.TokensRemaining != 0 ||
		*me.Keys[0].TokenDaily != 100 || *me.Keys[0].TokensRemaining != 0 || me.Models[0].TokenDaily != nil || me.Models[0].TokensRemaining != nil {
		t.Fatalf("token quotas in /me: %+v", me)
	}
	var state struct {
		Teams, Models, Keys []row
		Logs                []struct{ Tokens *int64 }
	}
	if json.Unmarshal([]byte(call("GET", "/admin/state", admin, "", 200)), &state) != nil || len(state.Logs) < 2 || state.Logs[0].Tokens != nil || state.Logs[1].Tokens == nil {
		t.Fatal("tokens missing from the administrator log")
	}
	for _, v := range state.Teams {
		if v.Name == "tokens" && (*v.TokenDaily != 10 || *v.Tokens != 112) {
			t.Fatalf("team in state: %+v", v)
		}
	}
	// A reset clears requests and tokens of one counter only.
	call("POST", fmt.Sprintf("/admin/team/%d/reset", team), admin, `{"confirm":true,"scope":"team"}`, 204)
	var teamTokens, keyTokens int
	if err := db.QueryRow(t.Context(), "SELECT t.tokens,k.tokens FROM team t JOIN api_keys k ON k.team_id=t.id WHERE k.id=$1", key.ID).Scan(&teamTokens, &keyTokens); err != nil || teamTokens != 0 || keyTokens != 112 {
		t.Fatal("reset: ", teamTokens, keyTokens, err)
	}

	// An answer that ends after midnight belongs to the new day.
	clear()
	g := gateway{db: db}
	charged, err := g.reserve(t.Context(), key.ID, "tok", "/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE team SET day=current_date-1,tokens=5 WHERE id=$1", team)
	exec("UPDATE models SET day=current_date-1,tokens=5 WHERE id=$1", model)
	exec("UPDATE api_keys SET day=current_date-1,tokens=5 WHERE id=$1", key.ID)
	if err := g.finish(t.Context(), charged, 200, time.Second, "", &tokenUsage{reported: true, Total: 7}); err != nil {
		t.Fatal(err)
	}
	check("midnight", 7, 0)
}
