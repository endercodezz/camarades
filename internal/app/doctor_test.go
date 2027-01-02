package app

import (
	"camarades/internal/adapter/postgres"
	"strings"
	"testing"
)

func testDoctor(t *testing.T, db *postgres.DB) {
	ctx := t.Context()
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		steps, err := Doctor(ctx, tx)
		if err != nil || (want == "" && len(steps) != 0) || !strings.Contains(strings.Join(steps, " "), want) {
			t.Fatalf("want %q, got %v, error %v", want, steps, err)
		}
	}
	check("administrator")
	// Explicit IDs keep the disposable database's sequences intact after rollback.
	exec(`
INSERT INTO team(id,name,daily) VALUES(90,'second',1);
INSERT INTO accounts(id,name,team_id,role,salt,password_hash,totp_secret) VALUES
 (90,'admin',1,'admin','','','\x01'),(91,'member',1,'user','','',NULL);
INSERT INTO providers(id,name,base,protocol,secret) VALUES(90,'test','https://example.com','openai','');
INSERT INTO models(id,name,team_id,provider) VALUES(90,'test',90,90);
INSERT INTO api_keys(id,name,digest,daily,account,team_id) VALUES(90,'key','',1,91,1)`)
	check("same team")
	exec("UPDATE models SET team_id=1")
	check("")
	for _, tc := range []struct{ sql, want string }{
		{"UPDATE accounts SET enabled=false WHERE id=90", "administrator"},
		{"UPDATE accounts SET totp_secret=NULL WHERE id=90", "two-factor"},
		{"UPDATE accounts SET enabled=false WHERE id=91", "personal"},
		{"UPDATE providers SET enabled=false", "API provider"},
		{"UPDATE models SET enabled=false", "Publish"},
		{"UPDATE api_keys SET enabled=false", "personal"},
		{"UPDATE api_keys SET restricted=true", "access"},
		{"UPDATE api_keys SET restricted=true; INSERT INTO key_models(key,model) VALUES(90,90)", ""},
		{`UPDATE api_keys SET restricted=true;
		  INSERT INTO key_models(key,model) VALUES(90,90);
		  UPDATE models SET used=daily WHERE id=90;
		  INSERT INTO models(id,name,team_id,provider) VALUES(91,'other',1,90)`, "quotas"},
		{"UPDATE api_keys SET used=daily", "quotas"},
		{"UPDATE models SET used=daily", "quotas"},
		{"UPDATE team SET used=daily", "quotas"},
		{"UPDATE team SET used=daily, day=current_date-1", ""},
		{"UPDATE api_keys SET used=daily, daily=NULL", ""},
		{"UPDATE team SET used=daily, daily=NULL", ""},
	} {
		exec("SAVEPOINT scenario")
		exec(tc.sql)
		check(tc.want)
		exec("ROLLBACK TO scenario")
	}
}
