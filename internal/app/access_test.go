package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

type accessSummary struct {
	ID, Sessions int
	TwoFactor    bool
	BlockedUntil *time.Time
}

func accountAccess(t *testing.T, body string, id int) accessSummary {
	t.Helper()
	var state struct{ Accounts []accessSummary }
	if err := json.Unmarshal([]byte(body), &state); err != nil {
		t.Fatal(err)
	}
	for _, a := range state.Accounts {
		if a.ID == id {
			return a
		}
	}
	t.Fatal("account missing from snapshot")
	return accessSummary{}
}

func testAccountAccess(t *testing.T, db *postgres.DB, call func(string, string, string, string, int) string, login func() string, manager, key string) {
	first, second := login(), login()
	for _, token := range []string{"", key, first} {
		call("POST", "/admin/accounts/1/unlock", token, "", 401)
		call("DELETE", "/admin/accounts/1/sessions", token, "", 401)
	}
	for _, token := range []string{"", key, "not-a-session"} {
		call("POST", "/auth/logout-others", token, "", 401)
	}
	call("DELETE", "/admin/accounts/99999/sessions", manager, "", 404)
	call("POST", "/admin/accounts/invalid/unlock", manager, "", 400)
	if _, err := db.Exec(t.Context(), `INSERT INTO sessions(account,digest,expires) VALUES(1,$1,now()-interval '1 hour')`, digest("cm-session-expired")); err != nil {
		t.Fatal(err)
	}
	call("POST", "/auth/logout-others", "cm-session-expired", "", 401)
	if _, err := db.Exec(t.Context(), "UPDATE accounts SET failures=4,blocked_until=now()+interval '5 minutes' WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	state := call("GET", "/admin/state", manager, "", 200)
	a := accountAccess(t, state, 1)
	if a.Sessions != 2 || a.BlockedUntil == nil || a.TwoFactor || strings.Contains(state, first) || strings.Contains(state, second) {
		t.Fatal("incorrect account status or session disclosure")
	}
	call("POST", "/admin/accounts/1/unlock", manager, "", 204)
	var cleared bool
	if err := db.QueryRow(t.Context(), "SELECT failures=0 AND blocked_until IS NULL FROM accounts WHERE id=1").Scan(&cleared); err != nil || !cleared {
		t.Fatal("lockout not cleared", err)
	}
	call("POST", "/auth/logout-others", first, "", 204)
	call("GET", "/me", first, "", 200)
	call("GET", "/me", second, "", 401)
	call("POST", "/auth/logout-others", second, "", 401)
	call("POST", "/auth/logout-others", manager, "", 204)
	call("GET", "/me", first, "", 200)
	third := login()
	call("DELETE", "/admin/accounts/1/sessions", manager, "", 204)
	call("GET", "/me", first, "", 401)
	call("GET", "/me", third, "", 401)
	call("GET", "/v1/models", key, "", 200)
	if accountAccess(t, call("GET", "/admin/state", manager, "", 200), 1).Sessions != 0 {
		t.Fatal("session count did not reset")
	}
	call("GET", "/me", login(), "", 200)
}

// Two administrators disabled at once never leave the gateway without one.
// The handler is called directly: the race is in the update, not in sign-in.
func testLastAdmin(t *testing.T, db *postgres.DB) {
	g := &gateway{db: db}
	disable := func(id int) int {
		req := httptest.NewRequest("PATCH", fmt.Sprintf("/admin/accounts/%d", id), strings.NewReader(`{"enabled":false}`))
		req.SetPathValue("kind", "accounts")
		req.SetPathValue("id", strconv.Itoa(id))
		w := httptest.NewRecorder()
		g.update(w, req)
		return w.Code
	}
	var other int
	if err := db.QueryRow(t.Context(), "SELECT id FROM accounts WHERE name='other-admin'").Scan(&other); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, id := range []int{4, other} {
		go func() {
			<-start
			results <- disable(id)
		}()
	}
	close(start)
	counts := map[int]int{}
	for range 2 {
		counts[<-results]++
	}
	var active int
	err := db.QueryRow(t.Context(), "SELECT count(*) FROM accounts WHERE role='admin' AND enabled").Scan(&active)
	if err != nil || active != 1 || counts[204] != 1 || counts[409] != 1 {
		t.Fatalf("concurrent disable: %v, active %d, error %v", counts, active, err)
	}
}
