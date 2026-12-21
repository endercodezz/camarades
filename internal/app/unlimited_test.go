package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// testUnlimited checks that an unlimited team or key still counts usage and
// that the remaining quotas of a request keep applying.
func testUnlimited(t *testing.T, db *postgres.DB, call func(string, string, string, string, int) string, login func(string, string) string, admin string) {
	t.Helper()
	call("POST", "/admin/teams", admin, `{"name":"no limit"}`, 400)
	call("POST", "/admin/teams", admin, `{"name":"no limit","daily":5,"unlimited":true}`, 400)
	call("PATCH", "/admin/accounts/1", admin, `{"unlimited":true}`, 400)
	call("PATCH", "/admin/team/1", admin, `{"daily":5,"unlimited":true}`, 400)
	var team, account, key struct {
		ID       int
		Password string
	}
	if json.Unmarshal([]byte(call("POST", "/admin/teams", admin, `{"name":"open","unlimited":true}`, 201)), &team) != nil ||
		json.Unmarshal([]byte(call("POST", "/admin/accounts", admin, fmt.Sprintf(`{"name":"open","team":%d}`, team.ID), 201)), &account) != nil ||
		json.Unmarshal([]byte(call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"open","account":%d,"unlimited":true}`, account.ID), 201)), &key) != nil {
		t.Fatal("setup failed")
	}
	call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"open2","account":%d}`, account.ID), 400)
	call("POST", "/admin/models", admin, fmt.Sprintf(`{"name":"open-model","provider":1,"team":%d,"daily":1000}`, team.ID), 201)
	g := gateway{db: db}
	used := 0
	reserve := func(n int, want error) {
		t.Helper()
		for range n {
			_, err := g.reserve(t.Context(), key.ID, "open-model", "/chat/completions")
			if want == nil && err != nil || want != nil && !errors.Is(err, want) {
				t.Fatalf("want %v, got %v", want, err)
			}
			if err == nil {
				used++
			}
		}
	}
	check := func(teamDaily, keyDaily string) {
		t.Helper()
		var ok bool
		if err := db.QueryRow(t.Context(), `SELECT t.used=$3 AND k.used=$3 AND coalesce(t.daily::text,'null')=$4 AND coalesce(k.daily::text,'null')=$5
 FROM team t JOIN api_keys k ON k.team_id=t.id WHERE t.id=$1 AND k.id=$2`, team.ID, key.ID, used, teamDaily, keyDaily).Scan(&ok); err != nil || !ok {
			t.Fatalf("usage or limits differ from %d, team %s, key %s: %v", used, teamDaily, keyDaily, err)
		}
	}
	// Both unlimited: requests pass and are still counted.
	reserve(3, nil)
	check("null", "null")
	session := login("open", account.Password)
	var me struct {
		Team struct{ Daily, Remaining *int }
		Keys []struct{ Daily, Remaining *int }
	}
	if json.Unmarshal([]byte(call("GET", "/me", session, "", 200)), &me) != nil || me.Team.Daily != nil || me.Team.Remaining != nil ||
		len(me.Keys) != 1 || me.Keys[0].Daily != nil || me.Keys[0].Remaining != nil {
		t.Fatalf("unlimited quotas not reported: %+v", me)
	}
	// Unlimited key in a limited team stops at the team limit.
	call("PATCH", fmt.Sprintf("/admin/team/%d", team.ID), admin, fmt.Sprintf(`{"daily":%d}`, used+1), 204)
	reserve(1, nil)
	reserve(1, quota("Team daily limit reached"))
	check(fmt.Sprint(used), "null")
	// Limited key in an unlimited team stops at the key limit.
	call("PATCH", fmt.Sprintf("/admin/team/%d", team.ID), admin, `{"unlimited":true}`, 204)
	call("PATCH", fmt.Sprintf("/admin/keys/%d", key.ID), admin, fmt.Sprintf(`{"daily":%d}`, used+2), 204)
	reserve(2, nil)
	reserve(1, quota("Key daily limit reached"))
	check("null", fmt.Sprint(used))
	call("PATCH", fmt.Sprintf("/admin/keys/%d", key.ID), admin, `{"unlimited":true}`, 204)
	reserve(1, nil)
	check("null", "null")
	if !strings.Contains(call("GET", "/admin/state", admin, "", 200), `"name":"open","daily":null`) {
		t.Fatal("admin state does not report the unlimited team")
	}
}
