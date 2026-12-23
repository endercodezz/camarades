package app

import (
	"camarades/internal/adapter/postgres"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func testConnect(t *testing.T, db *postgres.DB, call apiCall, admin string) {
	team := call.create(t, admin, "teams", `{"name":"clients","unlimited":true}`).ID
	person := call.create(t, admin, "accounts", fmt.Sprintf(`{"name":"clients","team":%d}`, team)).ID
	key := call.create(t, admin, "keys", fmt.Sprintf(`{"name":"clients","account":%d,"unlimited":true}`, person))
	const request = `{"client":"opencode","origin":"https://gw.example.com"}`
	call("POST", "/connect/codes", key.Key, request, 409)
	call.create(t, admin, "models", fmt.Sprintf(`{"name":"vendor/model-1","team":%d,"provider":1}`, team))
	call("POST", "/connect/codes", "sk-cm-bad", request, 401)
	call("POST", "/connect/codes", admin, request, 401)
	for _, bad := range []string{`{"client":"other","origin":"https://gw.example.com"}`, `{"client":"opencode","origin":"https://gw.example.com/x"}`, `{"client":"opencode","origin":"https://gw$(id)"}`, `{"client":"opencode","origin":"javascript:x"}`} {
		call("POST", "/connect/codes", key.Key, bad, 400)
	}
	code := func() string {
		t.Helper()
		var v struct {
			Code   string
			Models int
			Config struct {
				Provider map[string]struct {
					Options map[string]string
					Models  map[string]any
				}
			}
		}
		body := call("POST", "/connect/codes", key.Key, request, 201)
		if json.Unmarshal([]byte(body), &v) != nil || len(v.Code) < 26 || v.Models != 1 || v.Config.Provider["camarades"].Options["baseURL"] != "https://gw.example.com/v1" || v.Config.Provider["camarades"].Models["vendor/model-1"] == nil {
			t.Fatal("bad setup answer: ", body)
		}
		if strings.Contains(body, key.Key) {
			t.Fatal("key in the ready configuration")
		}
		return v.Code
	}
	first := code()
	lines := strings.Split(call("POST", "/connect/exchange", "", first, 200), "\n")
	if len(lines) != 4 || !strings.Contains(lines[2], `"format":"openrouter"`) || !json.Valid([]byte(lines[2])) || lines[0] != key.Key || !strings.Contains(lines[1], `"vendor/model-1"`) || !json.Valid([]byte(lines[1])) {
		t.Fatal("bad exchange answer")
	}
	// A code works once, and not after its key is disabled.
	call("POST", "/connect/exchange", "", first, 404)
	call("POST", "/connect/exchange", "", "", 404)
	second := code()
	call("PATCH", fmt.Sprintf("/admin/keys/%d", key.ID), admin, `{"enabled":false}`, 204)
	call("POST", "/connect/exchange", "", second, 401)
	var stored bool
	if err := db.QueryRow(t.Context(), "SELECT EXISTS(SELECT 1 FROM requests WHERE detail LIKE '%sk-cm-%')").Scan(&stored); err != nil || stored {
		t.Fatal("key in the log", err)
	}
	for _, name := range []string{"opencode.sh", "opencode.ps1"} {
		script := call("GET", "/connect/"+name, "", "", 200)
		if strings.ContainsFunc(script, func(r rune) bool { return r > 126 || r == '\r' }) {
			t.Fatal(name, " must be plain ASCII with LF")
		}
	}
	call("GET", "/connect/other.sh", "", "", 404)
	call("GET", "/connect/..%2fconnect.go", "", "", 404)
}

func TestSetupLinks(t *testing.T) {
	var l setupLinks
	now := time.Unix(1000, 0)
	code, _ := l.add(setupLink{key: "k", expires: now.Add(linkLife)}, now)
	if _, ok := l.take(code, now.Add(linkLife)); ok {
		t.Fatal("expired code accepted")
	}
	for range maxLinks {
		l.add(setupLink{expires: now.Add(linkLife)}, now)
	}
	if _, ok := l.add(setupLink{}, now); ok {
		t.Fatal("pending codes are not bounded")
	}
	if _, ok := l.add(setupLink{}, now.Add(linkLife)); !ok || len(l.pending) != 1 {
		t.Fatal("expired codes are kept")
	}
}

// TestSetupScripts runs both scripts against configurations people have. Each
// must add the provider, keep every other byte, and restore it on removal.
func TestSetupScripts(t *testing.T) {
	const key, block = "sk-cm-test", `{"name":"Camarades","models":{"a/b":{"name":"a/b"}}}`
	const block2 = `{"name":"Camarades","discovery":{"format":"openrouter"}}`
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code, _ := io.ReadAll(r.Body); r.URL.Path != "/connect/exchange" || string(code) != "CODE" {
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, key+"\n"+block+"\n"+block2+"\n")
	}))
	// The parallel subtests outlive this function body.
	t.Cleanup(gw.Close)
	type runner func(t *testing.T, home string, args ...string) (string, error)
	command := func(home, name string, args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), name, args...)
		cmd.Env = append(os.Environ(), "HOME="+filepath.ToSlash(home), "USERPROFILE="+home, "XDG_CONFIG_HOME=", "no_proxy=127.0.0.1")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	runners := map[string]runner{}
	if _, err := exec.LookPath("curl"); err == nil {
		if sh, err := exec.LookPath("sh"); err == nil {
			runners["sh"] = func(t *testing.T, home string, args ...string) (string, error) {
				return command(home, sh, append([]string{"connect/opencode.sh"}, args...)...)
			}
		}
	}
	for _, name := range []string{"powershell", "pwsh"} {
		if path, err := exec.LookPath(name); err == nil {
			runners[name] = func(t *testing.T, home string, args ...string) (string, error) {
				// The way the panel's command runs it.
				line := "& ([scriptblock]::Create((Get-Content -Raw connect/opencode.ps1))) " + strings.Join(args, " ")
				return command(home, path, "-NoProfile", "-NonInteractive", "-Command", line)
			}
		}
	}
	if len(runners) == 0 {
		t.Skip("no shell with curl")
	}
	entry := `"camarades": ` + block
	fresh := "{\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"provider\": {\n    " + entry + "\n  }\n}\n"
	// The section for OpenCode 2 goes to the top of the file.
	second := func(s, inner string) string {
		at := 1
		if i := strings.Index(s, "\n{\n"); i >= 0 {
			at = i + 2
		}
		return s[:at] + "\n  \"providers\": {" + inner + "\n  }," + s[at:]
	}
	for _, tc := range []struct{ name, file, before, after, removed string }{
		{"none", "opencode.json", "", fresh, "{\n  \"$schema\": \"https://opencode.ai/config.json\",\n  \"provider\": {\n  }\n}\n"},
		{"empty object", "opencode.json", "{}\n", "{\n  \"provider\": {\n    " + entry + "\n  }\n}\n", "{\n  \"provider\": {\n  }\n}\n"},
		{"comments", "opencode.jsonc", "// \"provider\": {\n{\n  /* { */ \"theme\": \"a\\\"}//\", // }\n  \"keybinds\": {\"provider\": {\"camarades\": 1}},\n}\n",
			"// \"provider\": {\n{\n  \"provider\": {\n    " + entry + "\n  },\n  /* { */ \"theme\": \"a\\\"}//\", // }\n  \"keybinds\": {\"provider\": {\"camarades\": 1}},\n}\n",
			"// \"provider\": {\n{\n  \"provider\": {\n  },\n  /* { */ \"theme\": \"a\\\"}//\", // }\n  \"keybinds\": {\"provider\": {\"camarades\": 1}},\n}\n"},
		{"other provider, CRLF, unicode", "opencode.json", "{\r\n  \"provider\": {\r\n    \"мой\": {\"options\": {\"apiKey\": \"x\"}}\r\n  },\r\n  \"a\": [1, {\"b\": null}]\r\n}\r\n",
			"{\r\n  \"provider\": {\n    " + entry + ",\r\n    \"мой\": {\"options\": {\"apiKey\": \"x\"}}\r\n  },\r\n  \"a\": [1, {\"b\": null}]\r\n}\r\n",
			"{\r\n  \"provider\": {\r\n    \"мой\": {\"options\": {\"apiKey\": \"x\"}}\r\n  },\r\n  \"a\": [1, {\"b\": null}]\r\n}\r\n"},
		{"outdated entry last", "opencode.json", "{\"provider\":{\"x\":{},\"camarades\":{\"models\":{\"old\":{}},\"z\":[{}]}},\"model\":\"camarades/a\"}\n",
			"{\"provider\":{\"x\":{},\"camarades\":" + block + "},\"model\":\"camarades/a\"}\n",
			"{\"provider\":{\"x\":{}},\"model\":\"camarades/a\"}\n"},
		{"legacy file", "config.json", "{\"provider\":{}}\n", "{\"provider\":{\n    " + entry + "\n  }}\n", "{\"provider\":{\n  }}\n"},
	} {
		for shell, run := range runners {
			t.Run(tc.name+"/"+shell, func(t *testing.T) {
				t.Parallel()
				home := t.TempDir()
				dir := filepath.Join(home, ".config", "opencode")
				file, secret := filepath.Join(dir, tc.file), filepath.Join(home, ".config", "camarades", "opencode.key")
				if tc.before != "" {
					os.MkdirAll(dir, 0o755)
					os.WriteFile(file, []byte(tc.before), 0o644)
				}
				normal := func(s string) string {
					if shell != "sh" {
						// PowerShell inserts the line ending the file already uses.
						return strings.ReplaceAll(s, "\r\n", "\n")
					}
					return s
				}
				expect := func(want string) {
					t.Helper()
					got, _ := os.ReadFile(file)
					if normal(string(got)) != normal(want) {
						t.Fatalf("got:\n%s\nwant:\n%s", got, want)
					}
				}
				for range 2 {
					if out, err := run(t, home, gw.URL, "CODE"); err != nil || strings.Contains(out, key) {
						t.Fatal(err, out)
					}
					expect(second(tc.after, "\n    \"camarades\": "+block2))
				}
				if got, _ := os.ReadFile(secret); string(got) != key {
					t.Fatalf("key file: %q", got)
				}
				if info, err := os.Stat(secret); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
					t.Fatal("key file permissions", err)
				}
				backups, _ := filepath.Glob(file + ".camarades-backup-*")
				if want := min(len(tc.before), 1); len(backups) != want {
					t.Fatal("backups: ", backups)
				} else if want == 1 {
					if saved, _ := os.ReadFile(backups[0]); string(saved) != tc.before {
						t.Fatal("backup differs from the original")
					}
				}
				if out, err := run(t, home, "remove"); err != nil {
					t.Fatal(err, out)
				}
				expect(second(tc.removed, ""))
				if _, err := os.Stat(secret); !os.IsNotExist(err) {
					t.Fatal("key file left")
				}
			})
		}
	}
	for shell, run := range runners {
		t.Run("both sections/"+shell, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			file := filepath.Join(home, ".config", "opencode", "opencode.json")
			os.MkdirAll(filepath.Dir(file), 0o755)
			os.WriteFile(file, []byte(`{"providers":{"x":{},"camarades":{"old":1}},"provider":{"y":{}}}`), 0o644)
			for _, step := range []struct {
				args []string
				want string
			}{
				{[]string{gw.URL, "CODE"}, `{"providers":{"x":{},"camarades":` + block2 + `},"provider":{` + "\n    " + entry + `,"y":{}}}`},
				{[]string{"remove"}, `{"providers":{"x":{}},"provider":{"y":{}}}`},
			} {
				out, err := run(t, home, step.args...)
				if got, _ := os.ReadFile(file); err != nil || strings.TrimSpace(string(got)) != step.want {
					t.Fatalf("%v %s\ngot:  %s\nwant: %s", err, out, got, step.want)
				}
			}
		})
		t.Run("refusals/"+shell, func(t *testing.T) {
			t.Parallel()
			for _, before := range []string{"{\"a\": 1", "[1]\n", "{\"provider\": 5}\n", "{\"providers\": []}\n", "{\"a\": \"x\n}\n", "{} {}\n", "{\"a\": [}]}\n"} {
				home := t.TempDir()
				file := filepath.Join(home, ".config", "opencode", "opencode.json")
				os.MkdirAll(filepath.Dir(file), 0o755)
				os.WriteFile(file, []byte(before), 0o644)
				out, err := run(t, home, gw.URL, "CODE")
				if got, _ := os.ReadFile(file); err == nil || string(got) != before || !strings.Contains(out, "Nothing was changed") {
					t.Fatalf("%q: %v %s", before, err, out)
				}
			}
			home := t.TempDir()
			out, err := run(t, home, gw.URL, "OLD")
			if left, _ := os.ReadDir(filepath.Join(home, ".config")); err == nil || len(left) != 0 || !strings.Contains(out, "expired") {
				t.Fatal("expired code: ", err, out)
			}
		})
	}
}
