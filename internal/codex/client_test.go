package codex

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	tokens := `"tokens":{"account_id":"sample","id_token":"test","refresh_token":"fixture","access_token":"sample"}`
	for _, raw := range []string{"null", "{}", `{"auth_mode":"apikey",` + tokens + "}", `{"OPENAI_API_KEY":"not-a-real-key",` + tokens + "}", strings.Repeat("a", MaxFile+1)} {
		if _, err := Normalize([]byte(raw)); err == nil {
			t.Error("accepted invalid cache")
		}
	}
	data, err := Normalize([]byte(`{"unrelated":"omit",` + tokens + "}"))
	if err != nil || bytes.Contains(data, []byte("omit")) {
		t.Fatal("failed to normalize")
	}
}
func TestDeviceLogin(t *testing.T) {
	const start = `{"id":2,"result":{"loginId":"local","userCode":"EXAMPLE","verificationUrl":"https://auth.openai.com/codex/device"}}` + "\n"
	const done = `{"method":"account/login/completed","params":{"loginId":"local","success":true}}`
	for _, tt := range []struct {
		stream          string
		prompt, success bool
	}{
		{start + done, true, true},
		{start + strings.Replace(done, "local", "different", 1), true, false},
		{start + strings.Replace(done, "true", "false", 1), true, false},
		{strings.Replace(start, "auth.openai.com", "example.org", 1) + done, false, false},
	} {
		var sent bytes.Buffer
		c := rpc{json.NewEncoder(&sent), bufio.NewScanner(strings.NewReader(tt.stream))}
		shown := false
		err := c.login(func(p Prompt) error { shown = p.Code == "EXAMPLE"; return nil })
		if shown != tt.prompt || (err == nil) != tt.success || !strings.Contains(sent.String(), "chatgptDeviceCode") {
			t.Fatal("unexpected login outcome")
		}
	}
}
