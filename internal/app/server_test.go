package app

import (
	"camarades/internal/adapter/postgres"
	"context"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// totpCode is the code an authenticator app shows for a base32 secret.
func totpCode(secret string, at time.Time) (string, error) {
	key, err := base32.StdEncoding.DecodeString(secret)
	return hotp(key, uint64(at.Unix()/30)), err
}

// Test values of RFC 4226, appendix D.
func TestHOTP(t *testing.T) {
	for i, want := range strings.Fields("755224 287082 359152 969429 338314 254676 287922 162583 399871 520489") {
		if got := hotp([]byte("12345678901234567890"), uint64(i)); got != want {
			t.Errorf("counter %d: %s, want %s", i, got, want)
		}
	}
}

func TestTOTPURI(t *testing.T) {
	got := totpURI("И +/:?#", "TEST")
	if got != "otpauth://totp/Camarades:%D0%98%20%2B%2F%3A%3F%23?secret=TEST&issuer=Camarades&algorithm=SHA1&digits=6&period=30" {
		t.Fatal("incorrect label escaping or TOTP settings")
	}
}

func TestAdminBoundary(t *testing.T) {
	h := New(nil, Options{Master: "master"})
	for _, path := range []string{"/admin/state", "/admin/keys", "/", "/v1/models"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 401 && !(path == "/" && w.Code == 404) {
			t.Errorf("%s: %d", path, w.Code)
		}
		for _, header := range []string{"Content-Security-Policy", "Referrer-Policy", "Permissions-Policy", "X-Content-Type-Options"} {
			if w.Header().Get(header) == "" {
				t.Errorf("%s: missing %s", path, header)
			}
		}
	}
}
func TestProviderURL(t *testing.T) {
	for _, s := range []string{"http://a", "https://user@a", "https://a?key=x", "https://a/../b", "https://a#x", ""} {
		if validBase(s) {
			t.Errorf("accepted %s", s)
		}
	}
	if !validBase("https://example.com/v1") {
		t.Fatal("valid URL rejected")
	}
}

func TestStreaming(t *testing.T) {
	release := make(chan struct{})
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "Text/Event-Stream; charset=utf-8")
		fmt.Fprint(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer up.Close()
	g := gateway{client: up.Client()}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequestWithContext(r.Context(), "POST", up.URL, nil)
		resp, err := g.client.Do(req)
		if err != nil {
			failExchange(w, r.Context(), err)
			return
		}
		defer resp.Body.Close()
		g.pass(r.Context(), w, resp)
	}))
	defer server.Close()
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("X-Accel-Buffering") != "no" {
		t.Error("missing SSE headers")
	}
	b := make([]byte, 9)
	if _, err = io.ReadFull(resp.Body, b); err != nil || string(b) != "data: 1\n\n" {
		t.Fatal(err)
	}
	close(release)
	tail, err := io.ReadAll(resp.Body)
	if err != nil || string(tail) != "data: [DONE]\n\n" {
		t.Fatal(err)
	}
}

// Run only against an empty disposable PostgreSQL database.
func TestGateway(t *testing.T) {
	password := os.Getenv("CAMARADES_TEST_PASSWORD")
	if password == "" {
		t.Skip("no disposable database")
	}
	db, err := postgres.New(context.Background(), password)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	t.Run("doctor", func(t *testing.T) { testDoctor(t, db) })
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer provider-secret" || r.Header.Get("Cookie") != "" || r.Header.Get("Anthropic-Beta") != "" {
			t.Error("credential or path isolation")
		}
		switch r.URL.Path {
		case "/v1/models":
			if r.Method != "GET" {
				t.Error("expected model lookup")
			}
			fmt.Fprint(w, `{"data":[{"id":"offered"}]}`)
		case "/v1/embeddings":
			fmt.Fprint(w, `{"data":[{"embedding":[0.5]}]}`)
		case "/v1/chat/completions":
			var body struct{ Stream bool }
			if json.NewDecoder(r.Body).Decode(&body) != nil {
				t.Error("invalid chat request")
			}
			if body.Stream {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: {}\n\ndata: [DONE]\n\n")
				return
			}
			fmt.Fprint(w, `{"ok":true}`)
		default:
			t.Error("unexpected provider path")
		}
	}))
	defer up.Close()
	// Trust only this ephemeral TLS certificate in the test process.
	// Legacy flows below sign in administrators without a second factor.
	h := newHandler(db, Options{Master: "master"}, false, up.Client())
	handler := h
	call := func(method, path, token, body string, status int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Cookie", "private")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code == 429 && strings.Contains(w.Body.String(), "Daily request quota reached") && w.Header().Get("Retry-After") == "" {
			t.Error("missing quota reset interval")
		}
		if w.Code != status {
			t.Errorf("%s got %d want %d: %s", path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	// Administrator calls use a real session. Its high ID keeps the numbered test accounts in place.
	rootPassword, err := LocalAdmin(t.Context(), db, "root", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(t.Context(), "UPDATE accounts SET id=1000 WHERE name='root'; SELECT setval('accounts_id_seq', 1, false)"); err != nil {
		t.Fatal(err)
	}
	var rootSession struct{ Token string }
	if json.Unmarshal([]byte(call("POST", "/auth/login", "", fmt.Sprintf(`{"name":"root","password":%q}`, rootPassword), 200)), &rootSession) != nil || rootSession.Token == "" {
		t.Fatal("administrator login failed")
	}
	root := rootSession.Token
	create := func(kind, body string) string { return call("POST", "/admin/"+kind, root, body, 201) }
	call("POST", "/admin/providers", root, fmt.Sprintf(`{"name":"local","base":"%s/v1","protocol":"openai","secret":"provider-secret"}`, up.URL), 400)
	create("providers", fmt.Sprintf(`{"name":"local","base":"%s/v1","protocol":"openai","secret":"provider-secret","consent":true}`, up.URL))
	create("models", `{"name":"demo","provider":1}`)
	passwords := map[string]string{}
	addAccount := func(name, role string) {
		var res struct{ Password string }
		if json.Unmarshal([]byte(create("accounts", fmt.Sprintf(`{"name":%q,"role":%q}`, name, role))), &res) != nil || len(res.Password) < 20 {
			t.Fatal("missing random password")
		}
		passwords[name] = res.Password
	}
	addAccount("dev", "user")
	create("teams", `{"name":"other","daily":99}`)
	create("models", `{"name":"isolated","team":2,"provider":1}`)
	for range 5 {
		r := httptest.NewRequest("POST", "/auth/login", strings.NewReader(`{"name":"dev","password":"wrong"}`))
		r.RemoteAddr = "203.0.113.2:4567"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("wrong password status", w.Code)
		}
	}
	var session struct{ Token string }
	if json.Unmarshal([]byte(call("POST", "/auth/login", "", fmt.Sprintf(`{"name":"dev","password":%q}`, passwords["dev"]), 200)), &session) != nil || session.Token == "" {
		t.Fatal("no session")
	}
	call("GET", "/admin/state", session.Token, "", 401)
	testChatGPT(t, db, h, session.Token, root)
	var k struct{ Key string }
	if err = json.Unmarshal([]byte(create("keys", `{"name":"dev","daily":20,"account":1}`)), &k); err != nil {
		t.Fatal(err)
	}
	call("GET", "/admin/state", k.Key, "", 401)
	for _, token := range []string{session.Token, k.Key} {
		call("POST", "/admin/models", token, `{"name":"unauthorized","provider":1}`, 401)
		call("PATCH", "/admin/models/1", token, `{"enabled":false}`, 401)
		call("DELETE", "/admin/models/1", token, "", 401)
	}
	for _, body := range []string{call("GET", "/v1/models", k.Key, "", 200), call("GET", "/me", session.Token, "", 200)} {
		if strings.Contains(body, "isolated") || !strings.Contains(body, "demo") || strings.Contains(body, k.Key) {
			t.Fatal("team data leaked")
		}
	}
	call("POST", "/v1/chat/completions", k.Key, `{"model":"isolated"}`, 404)
	type balance struct{ Remaining int }
	checkRemaining := func(team, key, model int) {
		t.Helper()
		var me struct {
			Team         balance
			Keys, Models []balance
		}
		body := call("GET", "/me", session.Token, "", 200)
		if json.Unmarshal([]byte(body), &me) != nil || len(me.Keys) != 1 || len(me.Models) != 1 ||
			me.Team.Remaining != team || me.Keys[0].Remaining != key || me.Models[0].Remaining != model {
			t.Fatalf("unexpected remaining quotas: %+v", me)
		}
	}
	if _, err := db.Exec(t.Context(), `UPDATE team SET used=2 WHERE id=1;
UPDATE api_keys SET used=daily+1 WHERE id=1;
UPDATE models SET used=3 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	checkRemaining(998, 0, 997)
	if _, err := db.Exec(t.Context(), `UPDATE team SET day=current_date-1 WHERE id=1;
UPDATE api_keys SET day=current_date-1 WHERE id=1;
UPDATE models SET day=current_date-1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	checkRemaining(1000, 20, 1000)
	call("POST", "/auth/logout", session.Token, "", 204)
	call("GET", "/me", session.Token, "", 401)
	call("PATCH", "/admin/team/1", root, `{"daily":5}`, 204)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"bad"}`, 404)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 200)
	g := gateway{db: db}
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			_, err := g.reserve(context.Background(), 1, "demo", "/chat/completions")
			if err != nil && !errors.Is(err, exhausted) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 429)
	state := call("GET", "/admin/state", root, "", 200)
	if strings.Contains(state, "provider-secret") || strings.Contains(state, k.Key) {
		t.Error("secret in response")
	}
	if !strings.Contains(state, `"release":{"current":"`) {
		t.Error("release status missing from state")
	}
	var usage struct {
		Team struct{ Used int }
		Keys []struct{ Used int }
		Logs []struct {
			ID      string
			Charged bool
		}
	}
	if json.Unmarshal([]byte(state), &usage) != nil || usage.Team.Used != 5 || len(usage.Keys) != 1 || usage.Keys[0].Used != 5 {
		t.Fatal("unexpected usage")
	}
	seen := make(map[string]bool)
	charged := 0
	for _, entry := range usage.Logs {
		if entry.ID == "" || seen[entry.ID] {
			t.Fatal("missing or duplicate log ID")
		}
		seen[entry.ID] = true
		if entry.Charged {
			charged++
		}
	}
	// Refused requests are logged too but never charged.
	if charged != usage.Team.Used || len(seen) == charged {
		t.Fatal("incomplete request log")
	}
	call("PATCH", "/admin/team/1", root, `{"daily":10}`, 204)
	call("PATCH", "/admin/models/1", root, `{"daily":5}`, 204)
	call("POST", "/v1/chat/completions", k.Key, `{"model":"demo"}`, 429)
	for i := 2; i <= 4; i++ {
		// root already used the one-time bootstrap, so dev4 is an ordinary administrator.
		role := "user"
		if i == 4 {
			role = "admin"
		}
		addAccount(fmt.Sprintf("dev%d", i), role)
		var other struct{ Key string }
		if json.Unmarshal([]byte(create("keys", fmt.Sprintf(`{"name":"dev%d","account":%d,"daily":30}`, i, i))), &other) != nil || other.Key == "" || other.Key == k.Key {
			t.Fatal("personal API key missing")
		}
		if i == 2 {
			testConcurrency(t, h, k.Key, other.Key)
		}
		call("POST", "/v1/chat/completions", other.Key, `{"model":"demo"}`, 429)
	}
	login := func(name, password string) string {
		t.Helper()
		var result struct{ Token string }
		body := fmt.Sprintf(`{"name":%q,"password":%q}`, name, password)
		if json.Unmarshal([]byte(call("POST", "/auth/login", "", body, 200)), &result) != nil || result.Token == "" {
			t.Fatal("login failed")
		}
		return result.Token
	}
	change := func(name, next string) string {
		return fmt.Sprintf(`{"currentPassword":%q,"newPassword":%q}`, passwords[name], next)
	}
	for _, token := range []string{"", "not-a-session", k.Key} {
		call("POST", "/auth/password", token, change("dev", "new-test-password"), 401)
	}
	unrelated := login("dev3", passwords["dev3"])
	for _, tc := range []struct{ name, path string }{{"dev2", "/me"}, {"dev4", "/admin/state"}} {
		first, second := login(tc.name, passwords[tc.name]), login(tc.name, passwords[tc.name])
		call("POST", "/auth/password", first, `{"account":3,"currentPassword":"test-only-example","newPassword":"new-test-password"}`, 400)
		call("POST", "/auth/password", first, `{"currentPassword":"wrong","newPassword":"new-test-password"}`, 401)
		for _, invalid := range []string{"short", passwords[tc.name], strings.Repeat("a", 1025)} {
			call("POST", "/auth/password", first, change(tc.name, invalid), 400)
		}
		call("GET", tc.path, second, "", 200)
		call("POST", "/auth/password", first, change(tc.name, "new-test-password"), 204)
		call("GET", tc.path, first, "", 401)
		call("GET", tc.path, second, "", 401)
		call("GET", "/me", unrelated, "", 200)
		call("POST", "/auth/login", "", fmt.Sprintf(`{"name":%q,"password":%q}`, tc.name, passwords[tc.name]), 401)
		call("GET", tc.path, login(tc.name, "new-test-password"), "", 200)
	}
	call("POST", "/auth/register", "", "{}", 404)
	call("POST", "/admin/accounts", root, `{"name":"dev"}`, 409)
	call("POST", "/admin/accounts", root, `{"name":"other","password":"chosen-password"}`, 400)
	call("GET", "/v1/models", unrelated, "", 401)
	call("POST", "/auth/totp/setup", k.Key, "", 401)
	second := login("dev3", passwords["dev3"])
	var setup struct {
		Secret, URI  string
		PendingUntil time.Time
	}
	if json.Unmarshal([]byte(call("POST", "/auth/totp/setup", unrelated, "", 200)), &setup) != nil || setup.Secret == "" {
		t.Fatal("setup failed")
	}
	if setup.URI != totpURI("dev3", setup.Secret) || time.Until(setup.PendingUntil) < 9*time.Minute || time.Until(setup.PendingUntil) > 10*time.Minute+time.Second {
		t.Fatal("incorrect provisioning URI or deadline")
	}
	body := func(code string) string { return fmt.Sprintf(`{"password":%q,"code":%q}`, passwords["dev3"], code) }
	call("POST", "/auth/totp/enable", second, body("invalid"), 409)
	call("POST", "/auth/totp/enable", unrelated, body("invalid"), 401)
	gen := func(at time.Time) string {
		code, err := totpCode(setup.Secret, at)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	code := gen(time.Now())
	var recovery struct{ Codes []string }
	if json.Unmarshal([]byte(call("POST", "/auth/totp/enable", unrelated, body(code), 200)), &recovery) != nil || len(recovery.Codes) != 8 {
		t.Fatal("missing backup codes")
	}
	call("GET", "/me", second, "", 401)
	if !accountAccess(t, call("GET", "/admin/state", root, "", 200), 3).TwoFactor {
		t.Fatal("enabled second factor missing from account status")
	}
	sign := func(c string, status int) { call("POST", "/auth/login", "", `{"name":"dev3",`+body(c)[1:], status) }
	for _, secret := range []string{setup.Secret, recovery.Codes[0], passwords["dev3"], "password_hash", "totp_secret", "salt"} {
		if strings.Contains(call("GET", "/admin/state", root, "", 200), secret) {
			t.Fatal("sensitive field in snapshot")
		}
	}
	sign("", 401)
	sign(code, 401)
	fresh := gen(time.Now().Add(30 * time.Second))
	sign(fresh, 200)
	sign(fresh, 401)
	sign(recovery.Codes[0], 200)
	sign(recovery.Codes[0], 401)
	call("POST", "/auth/totp/disable", unrelated, `{"password":"wrong","code":"`+recovery.Codes[1]+`"}`, 401)
	call("POST", "/auth/totp/disable", unrelated, body("invalid"), 401)
	call("POST", "/auth/totp/disable", unrelated, body(recovery.Codes[1]), 200)
	login("dev3", passwords["dev3"])
	manager := login("dev4", "new-test-password")
	summary := call("GET", "/admin/state", manager, "", 200)
	if strings.Contains(summary, passwords["dev"]) {
		t.Fatal("password returned")
	}
	call("PATCH", "/admin/accounts/4", root, `{"password":"replacement-example"}`, 204)
	call("GET", "/admin/state", manager, "", 401)
	if _, err := LocalAdmin(t.Context(), db, "dev3", true); err == nil {
		t.Fatal("promoted user")
	}
	if _, err := LocalAdmin(t.Context(), db, "another", false); err == nil {
		t.Fatal("second bootstrap")
	}
	old := login("dev4", "replacement-example")
	restored, err := LocalAdmin(t.Context(), db, "dev4", true)
	if err != nil {
		t.Fatal(err)
	}
	call("GET", "/admin/state", old, "", 401)
	manager = login("dev4", restored)
	// From here on the recovered administrator is the only active one.
	call("PATCH", "/admin/accounts/1000", manager, `{"enabled":false}`, 204)
	root = manager
	call("PATCH", "/admin/accounts/4", manager, `{"enabled":false}`, 409)
	call("GET", "/admin/state", manager, "", 200)
	testAccountAccess(t, db, call, func() string { return login("dev", passwords["dev"]) }, manager, k.Key)
	call("PATCH", "/admin/accounts/1", root, `{"enabled":false}`, 204)
	call("POST", "/admin/accounts/1/unlock", manager, "", 204)
	call("GET", "/v1/models", k.Key, "", 401)
	call("PATCH", "/admin/keys/1", root, `{"enabled":false}`, 204)
	call("GET", "/v1/models", k.Key, "", 401)
	call("PATCH", "/admin/team/1", root, `{"daily":100}`, 204)
	testCodexRoute(t, db, call, root)
	testAnthropicRoute(t, db, call, root)
	testOpenCodeRoute(t, db, call, root)
	testKeyFailover(t, db, call, root)
	testRequestLog(t, db)
	if _, err := db.Exec(t.Context(), `INSERT INTO requests(member,model,endpoint,started) VALUES(1,'old','/responses',now()-interval '31 days');
 INSERT INTO sessions(account,digest,expires) VALUES(1,'old',now()-interval '1 hour')`); err != nil {
		t.Fatal(err)
	}
	cleanupBatch(t.Context(), db)
	var clean bool
	if err := db.QueryRow(t.Context(), `SELECT NOT EXISTS(SELECT FROM sessions WHERE expires<=now()) AND NOT EXISTS(SELECT FROM requests WHERE model='old') AND EXISTS(SELECT FROM requests WHERE model='demo')`).Scan(&clean); err != nil || !clean {
		t.Fatal("retention", err)
	}
	testTeamMembers(t, db, call, login, root)
	testUnlimited(t, db, call, login, root)
	t.Run("model access", func(t *testing.T) { testModelAccess(t, db, call, login, root) })
	t.Run("client setup", func(t *testing.T) { testConnect(t, db, call, root) })
	t.Run("team isolation", func(t *testing.T) { testTeamIsolation(t, db, call, login, root) })
	t.Run("team limits", func(t *testing.T) { testTeamLimits(t, db, call, login, root) })
	t.Run("token quotas", func(t *testing.T) { testTokenQuotas(t, db, call, login, root) })
	addAccount("other-admin", "admin")
	t.Run("last admin", func(t *testing.T) { testLastAdmin(t, db) })
	// Either dev4 or other-admin survives the race, so continue as root again.
	if _, err := db.Exec(t.Context(), "UPDATE accounts SET enabled=true WHERE name='root'"); err != nil {
		t.Fatal(err)
	}
	root = login("root", rootPassword)

	// The production handler opens the panel to an administrator session only after 2FA.
	addAccount("guarded", "admin")
	handler = newHandler(db, Options{Master: "master"}, true, up.Client())
	guarded := login("guarded", passwords["guarded"])
	if !strings.Contains(call("GET", "/admin/state", guarded, "", 403), "Two-factor authentication required") {
		t.Error("missing 2FA requirement message")
	}
	call("GET", "/admin/state", login("dev2", "new-test-password"), "", 401)
	var factor struct{ Secret, URI string }
	if json.Unmarshal([]byte(call("POST", "/auth/totp/setup", guarded, "", 200)), &factor) != nil || factor.Secret == "" {
		t.Fatal("setup failed")
	}
	if factor.URI != totpURI("guarded", factor.Secret) {
		t.Fatal("wrong administrator setup label")
	}
	enable, err := totpCode(factor.Secret, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	call("POST", "/auth/totp/enable", guarded, fmt.Sprintf(`{"password":%q,"code":%q}`, passwords["guarded"], enable), 200)
	call("GET", "/admin/state", guarded, "", 200)
	// Offers need the live 2FA session that testSessionIdle expires.
	testOffers(t, call, login, up.URL, guarded)
	t.Run("publishing all models", func(t *testing.T) { testPublish(t, db, guarded) })
	t.Run("provider presets and Google OAuth", func(t *testing.T) { testProviders(t, db, guarded) })
	testSessionIdle(t, db, call, guarded)
}

// Members offer provider keys; only approved offers route requests.
func testOffers(t *testing.T, call func(method, path, token, body string, status int) string, login func(name, password string) string, upstream, admin string) {
	t.Helper()
	var account struct {
		ID       int
		Password string
	}
	if json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, `{"name":"sharer"}`, 201)), &account) != nil || account.ID == 0 {
		t.Fatal("account not created")
	}
	var key struct{ Key string }
	if json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"sharer","account":%d,"daily":30}`, account.ID), 201)), &key) != nil || key.Key == "" {
		t.Fatal("key not issued")
	}
	member := login("sharer", account.Password)
	check := fmt.Sprintf(`{"base":"%s/v1/","secret":"provider-secret","consent":true}`, upstream)
	call("POST", "/admin/providers/check", member, check, 401)
	call("POST", "/me/providers/check", admin, check, 401)
	for path, session := range map[string]string{"/me/providers/check": member, "/admin/providers/check": admin, "/admin/providers/1/models": admin} {
		want := `["offered"]`
		if strings.HasSuffix(path, "/models") {
			want = `[{"id":"offered","chat":true}]`
		}
		if strings.TrimSpace(call("POST", path, session, check, 200)) != want {
			t.Error("unexpected model list")
		}
	}
	offer := func(name, model string, consent bool) string {
		return fmt.Sprintf(`{"name":%q,"base":"%s/v1","protocol":"openai","secret":"provider-secret","models":[%q],"consent":%t}`, name, upstream, model, consent)
	}
	call("POST", "/me/providers", member, offer("shared", "offered", false), 400)
	call("POST", "/me/providers", admin, offer("shared", "offered", true), 401)
	call("POST", "/me/chatgpt/import", member, `{"name":"mine","auth":{}}`, 400)
	var created struct{ ID int }
	if json.Unmarshal([]byte(call("POST", "/me/providers", member, offer("shared", "offered", true), 201)), &created) != nil || created.ID == 0 {
		t.Fatal("offer not created")
	}
	if !strings.Contains(call("GET", "/me", member, "", 200), "pending") {
		t.Error("pending offer missing from profile")
	}
	chat := func(status int) { call("POST", "/v1/chat/completions", key.Key, `{"model":"offered"}`, status) }
	chat(404)
	call("POST", fmt.Sprintf("/admin/providers/%d/approve", created.ID), admin, "", 204)
	call("POST", fmt.Sprintf("/admin/providers/%d/approve", created.ID), admin, "", 404)
	call("POST", fmt.Sprintf("/admin/providers/%d/models", created.ID), admin, "", 404)
	if !strings.Contains(call("POST", "/v1/chat/completions", key.Key, `{"model":"offered","messages":[]}`, 200), "ok") {
		t.Error("missing chat response")
	}
	if !strings.Contains(call("POST", "/v1/chat/completions", key.Key, `{"model":"offered","messages":[],"stream":true}`, 200), "data: [DONE]") {
		t.Error("incomplete SSE")
	}
	if !strings.Contains(call("POST", "/v1/embeddings", key.Key, `{"model":"offered","input":"test"}`, 200), "0.5") {
		t.Error("missing embedding")
	}
	call("DELETE", fmt.Sprintf("/me/providers/%d", created.ID), member, "", 204)
	call("DELETE", fmt.Sprintf("/me/providers/%d", created.ID), member, "", 404)
	chat(404)
	var rejected, again struct{ ID int }
	_ = json.Unmarshal([]byte(call("POST", "/me/providers", member, offer("rejected", "reused", true), 201)), &rejected)
	call("POST", fmt.Sprintf("/admin/providers/%d/reject", rejected.ID), admin, "", 204)
	_ = json.Unmarshal([]byte(call("POST", "/me/providers", member, offer("again", "reused", true), 201)), &again)
	call("DELETE", fmt.Sprintf("/me/providers/%d", rejected.ID), member, "", 204)
	call("DELETE", fmt.Sprintf("/me/providers/%d", again.ID), member, "", 204)
	for i := range maxProviderOffers {
		call("POST", "/me/providers", member, offer(fmt.Sprintf("extra-%d", i), fmt.Sprintf("extra-%d", i), true), 201)
	}
	call("POST", "/me/providers", member, offer("too-many", "too-many", true), 409)
}

// Sessions slide with activity, expire when idle and never pass 12 hours.
func testSessionIdle(t *testing.T, db *postgres.DB, call func(method, path, token, body string, status int) string, token string) {
	t.Helper()
	remaining := func() time.Duration {
		t.Helper()
		var left float64
		if err := db.QueryRow(t.Context(), "SELECT extract(epoch FROM expires-now()) FROM sessions WHERE digest=$1", digest(token)).Scan(&left); err != nil {
			t.Fatal(err)
		}
		return time.Duration(left * float64(time.Second))
	}
	set := func(sql string) {
		t.Helper()
		if _, err := db.Exec(t.Context(), sql, digest(token)); err != nil {
			t.Fatal(err)
		}
	}
	if left := remaining(); left > 31*time.Minute || left < 25*time.Minute {
		t.Fatalf("administrator idle deadline %v", left)
	}
	set("UPDATE sessions SET expires=now()+interval '2 minutes' WHERE digest=$1")
	call("GET", "/admin/state", token, "", 200)
	if left := remaining(); left < 25*time.Minute {
		t.Fatalf("activity did not extend the session: %v", left)
	}
	set("UPDATE sessions SET created=now()-interval '11 hours 50 minutes', expires=now()+interval '2 minutes' WHERE digest=$1")
	call("GET", "/admin/state", token, "", 200)
	if left := remaining(); left > 11*time.Minute || left < 8*time.Minute {
		t.Fatalf("session extended past 12 hours: %v", left)
	}
	set("UPDATE sessions SET expires=now()-interval '1 second' WHERE digest=$1")
	call("GET", "/admin/state", token, "", 401)
}
