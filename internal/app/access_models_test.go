package app

import (
	"camarades/internal/adapter/postgres"
	"crypto/aes"
	"crypto/cipher"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type apiCall func(method, path, token, body string, status int) string

// made decodes the answer to a create request.
type made struct {
	ID            int
	Key, Password string
}

func (call apiCall) create(t *testing.T, admin, kind, body string) made {
	t.Helper()
	var v made
	if json.Unmarshal([]byte(call("POST", "/admin/"+kind, admin, body, 201)), &v) != nil || v.ID == 0 {
		t.Fatal("no ", kind)
	}
	return v
}

// keyGateway shares the vault of the handler under test but reaches upstream.
func keyGateway(db *postgres.DB, client *http.Client) *gateway {
	block, _ := aes.NewCipher(digest("master"))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	return &gateway{db: db, vault: vault, client: client}
}

func chatThrough(g *gateway, key, model string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	g.forward(w, r)
	return w
}

// testModelAccess covers per-key model lists, unlimited models, balancing, key
// replacement, refused keys and unreachable providers.
func testModelAccess(t *testing.T, db *postgres.DB, call apiCall, login func(string, string) string, admin string) {
	var mu sync.Mutex
	var seen []string
	status := map[string]int{}
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		seen = append(seen, who)
		code := status[who]
		mu.Unlock()
		if code == 499 {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":"context_length_exceeded","message":"private 9000 tokens"}}`)
			return
		}
		if code != 0 {
			w.WriteHeader(code)
			return
		}
		io.WriteString(w, `{"object":"chat.completion","choices":[]}`)
	}))
	defer up.Close()
	provider := func(name, base string) int {
		return call.create(t, admin, "providers", fmt.Sprintf(`{"name":%q,"protocol":"openai","base":%q,"secret":%q,"consent":true}`, name, base, name)).ID
	}
	first, second := provider("first", up.URL+"/v1"), provider("second", up.URL+"/v1")
	team := call.create(t, admin, "teams", `{"name":"access","unlimited":true}`).ID
	person := call.create(t, admin, "accounts", fmt.Sprintf(`{"name":"access","team":%d}`, team))
	model := func(name string, id int, extra string) int {
		return call.create(t, admin, "models", fmt.Sprintf(`{"name":%q,"team":%d,"provider":%d%s}`, name, team, id, extra)).ID
	}
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"both","team":%d,"provider":%d,"daily":5,"unlimited":true}`, team, first), 400)
	open, closed := model("open", first, `,"unlimited":true`), model("closed", first, "")
	call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"bad","account":%d,"unlimited":true,"models":[1]}`, person.ID), 400)
	key := call.create(t, admin, "keys", fmt.Sprintf(`{"name":"one model","account":%d,"unlimited":true,"models":[%d]}`, person.ID, open))
	g := keyGateway(db, up.Client())
	want := func(model string, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := chatThrough(g, key.Key, model)
		if w.Code != code {
			t.Fatalf("%s: got %d want %d: %s", model, w.Code, code, w.Body.String())
		}
		return w
	}
	want("open", 200)
	want("closed", 404)
	if list := call("GET", "/v1/models", key.Key, "", 200); !strings.Contains(list, `"open"`) || strings.Contains(list, `"closed"`) {
		t.Fatal("model list ignores the key limit: ", list)
	}
	session := login("access", person.Password)
	if me := call("GET", "/me", session, "", 200); strings.Contains(me, `"closed"`) || !strings.Contains(me, `"models" : ["open"]`) && !strings.Contains(me, `"models":["open"]`) {
		t.Fatal("member view ignores the key limit: ", me)
	}
	var me struct {
		Models []struct{ Daily, Remaining *int }
	}
	if json.Unmarshal([]byte(call("GET", "/me", session, "", 200)), &me) != nil || len(me.Models) != 1 || me.Models[0].Daily != nil || me.Models[0].Remaining != nil {
		t.Fatalf("unlimited model not reported: %+v", me)
	}
	keyPath := fmt.Sprintf("/admin/keys/%d", key.ID)
	call("PATCH", keyPath, admin, `{"models":[1]}`, 400)
	call("PATCH", keyPath, admin, `{"models":[]}`, 400)
	call("PATCH", keyPath, admin, fmt.Sprintf(`{"models":[%d],"daily":5}`, open), 400)
	call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"empty","account":%d,"unlimited":true,"models":[]}`, person.ID), 400)
	call("PATCH", "/admin/keys/99999", admin, `{"models":[1]}`, 404)
	call("PATCH", keyPath, admin, fmt.Sprintf(`{"models":[%d,%d]}`, open, closed), 204)
	want("closed", 200)
	// Deleting the last listed model leaves the key without models, not open.
	extra := model("extra", first, "")
	call("PATCH", keyPath, admin, fmt.Sprintf(`{"models":[%d]}`, extra), 204)
	call("DELETE", fmt.Sprintf("/admin/models/%d", extra), admin, "", 204)
	want("open", 404)
	call("PATCH", keyPath, admin, `{"allModels":true}`, 204)
	want("open", 200)
	// A model limit can be set and lifted.
	call("PATCH", fmt.Sprintf("/admin/models/%d", open), admin, `{"daily":1}`, 204)
	want("open", 429)
	call("PATCH", fmt.Sprintf("/admin/models/%d", open), admin, `{"unlimited":true}`, 204)

	// Balancing: a key always starts at the same provider key, and different
	// keys start at different ones.
	call("PATCH", fmt.Sprintf("/admin/models/%d", open), admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, second), 204)
	call("PATCH", fmt.Sprintf("/admin/models/%d", open), admin, `{"balance":true}`, 204)
	other := call.create(t, admin, "keys", fmt.Sprintf(`{"name":"second key","account":%d,"unlimited":true}`, person.ID))
	take := func() string {
		mu.Lock()
		defer mu.Unlock()
		s := strings.Join(seen, " ")
		seen = nil
		return s
	}
	take()
	want("open", 200)
	want("open", 200)
	mine := take()
	chatThrough(g, other.Key, "open")
	theirs := take()
	if pair := []string{"first", "second"}; mine != pair[key.ID%2]+" "+pair[key.ID%2] || theirs != pair[other.ID%2] || key.ID%2 == other.ID%2 {
		t.Fatalf("balance: %q, %q", mine, theirs)
	}
	call("PATCH", fmt.Sprintf("/admin/models/%d", open), admin, `{"balance":false}`, 204)

	// An overloaded or unreachable provider key hands the request to the backup.
	reset := func() {
		t.Helper()
		if _, err := db.Exec(t.Context(), "UPDATE providers SET blocked_until=NULL WHERE id=ANY($1)", []int{first, second}); err != nil {
			t.Fatal(err)
		}
		take()
	}
	status["first"] = 503
	want("open", 200)
	if got := take(); got != "first second" {
		t.Fatal("503: ", got)
	}
	reset()
	// Any other failure may have run the request already, so it is final.
	status["first"] = 500
	want("open", 500)
	if got := take(); got != "first" {
		t.Fatal("500: ", got)
	}
	gone := httptest.NewTLSServer(http.NotFoundHandler())
	dead := provider("dead", gone.URL+"/v1")
	gone.Close()
	call("DELETE", fmt.Sprintf("/admin/models/%d", closed), admin, "", 204)
	closed = model("closed", dead, "")
	call("PATCH", fmt.Sprintf("/admin/models/%d", closed), admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, second), 204)
	want("closed", 200)
	if got := take(); got != "second" {
		t.Fatal("no connection: ", got)
	}
	var kind string
	if err := db.QueryRow(t.Context(), "SELECT diagnostic->>'kind' FROM providers WHERE id=$1", dead).Scan(&kind); err != nil || kind != "network" {
		t.Fatal("failed primary was hidden by backup success", kind, err)
	}
	// A too long conversation is recognizable, but provider text stays private.
	status["first"] = 499
	if body := want("open", 400).Body.String(); !strings.Contains(body, "context_length_exceeded") || strings.Contains(body, "9000") {
		t.Fatal("context overflow: ", body)
	}

	// A refused key is visible to the administrator until it is replaced.
	status["first"] = 401
	want("open", 200)
	fault := func() (code *int, paused bool) {
		t.Helper()
		if err := db.QueryRow(t.Context(), "SELECT fault,coalesce(blocked_until>now(),false) FROM providers WHERE id=$1", first).Scan(&code, &paused); err != nil {
			t.Fatal(err)
		}
		return code, paused
	}
	if code, paused := fault(); code == nil || *code != 401 || !paused {
		t.Fatal("refused key not marked")
	}
	path := fmt.Sprintf("/admin/providers/%d", first)
	call("PATCH", path, admin, `{"secret":"renewed"}`, 400)
	call("PATCH", "/admin/providers/99999", admin, `{"secret":"renewed","consent":true}`, 404)
	call("PATCH", path, session, `{"secret":"renewed","consent":true}`, 401)
	if body := call("PATCH", path, admin, `{"secret":"renewed","consent":true}`, 204); body != "" {
		t.Fatal("replacement answered with a body")
	}
	if code, paused := fault(); code != nil || paused {
		t.Fatal("replacement keeps the old state")
	}
	if err := db.QueryRow(t.Context(), "SELECT coalesce(diagnostic->>'kind','') FROM providers WHERE id=$1", first).Scan(&kind); err != nil || kind != "" {
		t.Fatal("new key inherited the previous diagnostic", kind, err)
	}
	take()
	want("open", 200)
	if got := take(); got != "renewed" {
		t.Fatal("old key used: ", got)
	}
	if strings.Contains(call("GET", "/admin/state", admin, "", 200), "renewed") {
		t.Fatal("secret in state")
	}
	// Enabling an account ends its pause.
	if _, err := db.Exec(t.Context(), "UPDATE providers SET blocked_until=now()+interval '1 hour' WHERE id=$1", first); err != nil {
		t.Fatal(err)
	}
	call("PATCH", path, admin, `{"enabled":true}`, 204)
	if _, paused := fault(); paused {
		t.Fatal("pause not lifted")
	}
}

// testTeamIsolation moves a member to another team: resources the member shared
// must stop serving the old team at once, as main route and as backup.
func testTeamIsolation(t *testing.T, db *postgres.DB, call apiCall, login func(string, string) string, admin string) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"object":"chat.completion","choices":[]}`)
	}))
	defer up.Close()
	old := call.create(t, admin, "teams", `{"name":"left","unlimited":true}`).ID
	next := call.create(t, admin, "teams", `{"name":"joined","unlimited":true}`).ID
	owner := call.create(t, admin, "accounts", fmt.Sprintf(`{"name":"wanderer","team":%d}`, old))
	stay := call.create(t, admin, "accounts", fmt.Sprintf(`{"name":"stayer","team":%d}`, old))
	key := call.create(t, admin, "keys", fmt.Sprintf(`{"name":"stayer","account":%d,"unlimited":true}`, stay.ID)).Key
	session := login("wanderer", owner.Password)
	var offer made
	json.Unmarshal([]byte(call("POST", "/me/providers", session, fmt.Sprintf(`{"name":"wanderer key","protocol":"openai","base":"%s/v1","secret":"mine","models":["owned"],"consent":true}`, up.URL), 201)), &offer)
	call("POST", fmt.Sprintf("/admin/providers/%d/approve", offer.ID), admin, "", 204)
	// The key was offered to the member's team only.
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"foreign","team":%d,"provider":%d}`, next, offer.ID), 409)
	shared := call.create(t, admin, "providers", fmt.Sprintf(`{"name":"common","protocol":"openai","base":"%s/v1","secret":"shared","consent":true}`, up.URL)).ID
	backed := call.create(t, admin, "models", fmt.Sprintf(`{"name":"backed","team":%d,"provider":%d}`, old, shared)).ID
	call("PATCH", fmt.Sprintf("/admin/models/%d", backed), admin, fmt.Sprintf(`{"fallbacks":[{"provider":%d}]}`, offer.ID), 204)
	if _, err := db.Exec(t.Context(), "INSERT INTO chatgpt_accounts(name,sealed,owner,team_id,status,consented) VALUES('mover gpt','x',$1,$2,'approved',now())", owner.ID, old); err != nil {
		t.Fatal(err)
	}
	g := keyGateway(db, up.Client())
	live := func() (accounts, routes int) {
		t.Helper()
		if err := db.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM live_chatgpt WHERE owner=$1),(SELECT count(*) FROM live_routes WHERE provider=$2)", owner.ID, offer.ID).Scan(&accounts, &routes); err != nil {
			t.Fatal(err)
		}
		return
	}
	if w := chatThrough(g, key, "owned"); w.Code != 200 {
		t.Fatal("before the move: ", w.Code)
	}
	if a, r := live(); a != 1 || r != 2 {
		t.Fatal("resources not live: ", a, r)
	}
	// The owner may renew the key without a new approval; a stranger may not.
	path := fmt.Sprintf("/me/providers/%d", offer.ID)
	call("PATCH", path, login("stayer", stay.Password), `{"secret":"stolen","consent":true}`, 404)
	call("PATCH", path, session, `{"secret":"mine-2","consent":true}`, 204)

	call("PATCH", fmt.Sprintf("/admin/accounts/%d", owner.ID), admin, fmt.Sprintf(`{"team":%d}`, next), 204)
	if a, r := live(); a != 0 || r != 0 {
		t.Fatal("old team keeps the resources: ", a, r)
	}
	if w := chatThrough(g, key, "owned"); w.Code != 404 {
		t.Fatal("old team still served: ", w.Code)
	}
	if list := call("GET", "/v1/models", key, "", 200); strings.Contains(list, `"owned"`) || !strings.Contains(list, "backed") {
		t.Fatal("model list: ", list)
	}
	if state := call("GET", "/admin/state", admin, "", 200); !strings.Contains(strings.ReplaceAll(state, " ", ""), `"moved":true`) {
		t.Fatal("administrator is not told about the move")
	}
	call("PATCH", fmt.Sprintf("/admin/accounts/%d", owner.ID), admin, fmt.Sprintf(`{"team":%d}`, old), 204)
	if a, r := live(); a != 1 || r != 2 {
		t.Fatal("resources did not return: ", a, r)
	}
}

func TestWindowOverflow(t *testing.T) {
	var l windows[int]
	now := time.Unix(1000, 0)
	for i := range maxSources {
		l.allow(i, 1, now)
	}
	allowed := 0
	for i := range 2 * overflowBudget {
		if l.allow(maxSources+i, 1, now) {
			allowed++
		}
	}
	if allowed != overflowBudget || len(l.counts) != maxSources {
		t.Fatal("overflow budget: ", allowed, len(l.counts))
	}
	if !l.allow(maxSources, 1, now.Add(time.Minute)) {
		t.Fatal("budget not renewed")
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for value, want := range map[string]time.Duration{"": 0, "x": 0, "-5": 0, "90": 90 * time.Second, now.Add(time.Hour).Format(http.TimeFormat): time.Hour, now.Add(-time.Hour).Format(http.TimeFormat): 0} {
		if got, ok := retryAfter(value, now); got != want || ok != (want > 0) {
			t.Errorf("%q: %v, want %v", value, got, want)
		}
	}
}

// Bodies of provider keys that are never reached must not be built.
func TestLazyBodies(t *testing.T) {
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "{}") }))
	defer up.Close()
	g := keyGateway(nil, up.Client())
	seal := func(id int) keyRoute {
		return keyRoute{id: id, name: "k", protocol: "openai", base: up.URL, sealed: g.vault.Seal(nil, nil, []byte("s"), providerContext("openai", up.URL))}
	}
	built := 0
	status := g.relayKeys(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), []keyRoute{seal(1), seal(2), seal(3)},
		attempt{body: []byte("{}"), target: "/x"}, func(keyRoute) (attempt, error) { built++; return attempt{}, nil }, "m", true)
	if status != 200 || built != 0 {
		t.Fatal("status ", status, ", extra bodies ", built)
	}
}
