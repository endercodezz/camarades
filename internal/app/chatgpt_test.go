package app

import (
	"camarades/internal/adapter/postgres"
	"camarades/internal/codex"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testChatGPT(t *testing.T, db *postgres.DB, handler http.Handler, member, admin string) {
	t.Helper()
	const cache = `{"tokens":{"id_token":"example","refresh_token":"fake-refresh","access_token":"fake-access","account_id":"sample"}}`
	const payload = `{"name":"Work","consent":true,"auth":` + cache + `}`
	for _, path := range []string{"login", "import", "1/refresh"} {
		r := httptest.NewRequest("POST", "/admin/chatgpt/"+path, strings.NewReader(payload))
		r.Header.Set("Authorization", "Bearer "+member)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatal("member allowed to manage Codex")
		}
	}
	block, _ := aes.NewCipher(make([]byte, 32))
	vault, _ := cipher.NewGCMWithRandomNonce(block)
	g := gateway{db: db, vault: vault, codexSlot: make(chan struct{}, 1), refreshSlot: make(chan struct{}, 1)}
	reset := int64(1900000000)
	minutes := 300
	g.runCodex = func(ctx context.Context, raw []byte, show func(codex.Prompt) error) (codex.Result, error) {
		if !strings.Contains(string(raw), "fake-refresh") {
			t.Fatal("missing import data")
		}
		return codex.Result{Cache: raw, Limits: &codex.Limits{Primary: &codex.Window{Used: 36, Minutes: &minutes, Reset: &reset}}}, nil
	}
	w := httptest.NewRecorder()
	g.chatgpt(w, httptest.NewRequest("POST", "/admin/chatgpt/login", strings.NewReader(`{"name":"Work"}`)))
	if w.Code != 400 {
		t.Fatal("administrator bypassed consent")
	}
	w = httptest.NewRecorder()
	g.chatgpt(w, httptest.NewRequest("POST", "/admin/chatgpt/import", strings.NewReader(payload)))
	if !strings.Contains(w.Body.String(), `"id":1`) || strings.Contains(w.Body.String(), "fake-") {
		t.Fatal("import failed")
	}
	var sealed []byte
	if err := db.QueryRow(context.Background(), "SELECT sealed FROM chatgpt_accounts WHERE id=1").Scan(&sealed); err != nil || strings.Contains(string(sealed), "fake-") {
		t.Fatal("cache not encrypted")
	}
	r := httptest.NewRequest("POST", "/admin/chatgpt/1/refresh", nil)
	r.SetPathValue("id", "1")
	w = httptest.NewRecorder()
	g.chatgpt(w, r)
	if !strings.Contains(w.Body.String(), `"id":1`) {
		t.Fatal("refresh failed")
	}
	w = httptest.NewRecorder()
	g.state(w, httptest.NewRequest("GET", "/admin/state", nil))
	if strings.Contains(w.Body.String(), "fake-") || !strings.Contains(w.Body.String(), "usedPercent") || !strings.Contains(w.Body.String(), "1900000000") {
		t.Fatal("unsafe or missing admin status")
	}
	r = httptest.NewRequest("DELETE", "/admin/chatgpt/1", nil)
	r.Header.Set("Authorization", "Bearer "+admin)
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Code != 204 {
		t.Fatal("failed to disconnect")
	}
}
