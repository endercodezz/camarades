package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"testing"
)

func testTeamLimits(t *testing.T, db *postgres.DB, call func(string, string, string, string, int) string, login func(string, string) string, admin string) {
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
	team := create("teams", `{"name":"limits","daily":12}`).ID
	account := create("accounts", fmt.Sprintf(`{"name":"limits-user","team":%d}`, team))
	model := create("models", fmt.Sprintf(`{"name":"limits-model","team":%d,"provider":1,"daily":20}`, team)).ID
	issue := func(limit string) string {
		return fmt.Sprintf(`{"name":"test","account":%d,"team":%d,%s}`, account.ID, team, limit)
	}
	key := create("keys", issue(`"useDefault":true`))
	path := fmt.Sprintf("/admin/team/%d", team)
	modelPath := fmt.Sprintf("/admin/models/%d", model)
	keyPath := fmt.Sprintf("/admin/keys/%d", key.ID)
	resetTeam := `{"confirm":true,"scope":"team"}`
	resetKey := fmt.Sprintf(`{"confirm":true,"scope":"key","id":%d}`, key.ID)
	resetModel := fmt.Sprintf(`{"confirm":true,"scope":"model","id":%d}`, model)
	member := login("limits-user", account.Password)
	for _, token := range []string{"", member, key.Key} {
		call("PATCH", path, token, `{"name":"changed"}`, 401)
		call("POST", path+"/reset", token, resetTeam, 401)
	}
	for _, body := range []string{`{"name":" "}`, `{"name":"bad","defaultKeyLimit":{"daily":0}}`, `{"defaultKeyLimit":{}}`, `{"defaultKeyLimit":{"daily":1,"unlimited":true}}`, `{"daily":-1}`} {
		call("PATCH", path, admin, body, 400)
	}
	call("PATCH", path, admin, `{"name":"Camarades"}`, 409)
	call("PATCH", "/admin/team/99999", admin, `{"name":"missing"}`, 404)
	call("POST", "/admin/keys", admin, issue(`"daily":1,"useDefault":true`), 400)
	call("POST", "/admin/keys", admin, fmt.Sprintf(`{"name":"wrong","account":%d,"team":1,"useDefault":true}`, account.ID), 400)
	call("PATCH", path, admin, `{"name":" New name ","unlimited":true,"defaultKeyLimit":{"daily":9}}`, 204)
	var state struct {
		Teams []struct {
			ID                     int
			Name                   string
			Daily, DefaultKeyDaily *int
		}
	}
	if json.Unmarshal([]byte(call("GET", "/admin/state", admin, "", 200)), &state) != nil {
		t.Fatal("invalid snapshot")
	}
	found := false
	for _, row := range state.Teams {
		if row.ID == team {
			found = row.Name == "New name" && row.Daily == nil && row.DefaultKeyDaily != nil && *row.DefaultKeyDaily == 9
		}
	}
	if !found {
		t.Fatal("missing team settings")
	}
	create("keys", issue(`"useDefault":true`))
	call("PATCH", path, admin, `{"defaultKeyLimit":{"unlimited":true}}`, 204)
	create("keys", issue(`"useDefault":true`))
	create("keys", issue(`"daily":7`))
	var me struct{ Keys []struct{ Daily *int } }
	if json.Unmarshal([]byte(call("GET", "/me", member, "", 200)), &me) != nil || len(me.Keys) != 4 {
		t.Fatal("missing keys")
	}
	for i, want := range []int{100, 9, 0, 7} {
		daily := me.Keys[i].Daily
		if (daily == nil) != (want == 0) || daily != nil && *daily != want {
			t.Errorf("wrong limit on key %d", i)
		}
	}

	g := gateway{db: db}
	charged, err := g.reserve(t.Context(), key.ID, "limits-model", "/chat/completions")
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range []string{keyPath, modelPath} {
		call("PATCH", item, admin, `{"team":1,"daily":8}`, 404)
		call("PATCH", item, admin, fmt.Sprintf(`{"team":%d,"daily":3}`, team), 204)
	}
	for _, body := range []string{resetKey, resetModel} {
		call("POST", "/admin/team/1/reset", admin, body, 404)
	}
	for _, body := range []string{`{"scope":"team"}`, `{"confirm":false,"scope":"team"}`, `{"confirm":true}`, `{"confirm":true,"scope":"model"}`, `{"confirm":true,"scope":"team","id":1}`} {
		call("POST", path+"/reset", admin, body, 400)
	}
	check := func(teamUsed, modelUsed, keyUsed int) {
		t.Helper()
		var ok bool
		err := db.QueryRow(t.Context(), `SELECT t.used=$5 AND m.used=$6 AND k.used=$7 AND t.daily IS NULL
 AND t.default_key_daily IS NULL AND m.daily=3 AND k.daily=3 AND EXISTS(SELECT FROM requests WHERE id=$4)
 FROM team t JOIN models m ON m.team_id=t.id JOIN api_keys k ON k.team_id=t.id
 WHERE t.id=$1 AND m.id=$2 AND k.id=$3`, team, model, key.ID, charged.event, teamUsed, modelUsed, keyUsed).Scan(&ok)
		if err != nil || !ok {
			t.Fatal("unexpected usage, settings or history", err)
		}
	}
	check(1, 1, 1)
	call("POST", path+"/reset", admin, resetTeam, 204)
	check(0, 1, 1)
	call("POST", path+"/reset", admin, resetModel, 204)
	check(0, 0, 1)
	call("POST", path+"/reset", admin, resetKey, 204)
	check(0, 0, 0)
	if _, err := g.reserve(t.Context(), key.ID, "limits-model", "/chat/completions"); err != nil {
		t.Fatal(err)
	}
	check(1, 1, 1)
}
