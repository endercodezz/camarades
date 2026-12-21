// Package codex runs the official Codex app-server in an isolated temporary home.
// Only account operations are supported. No shell, threads or tool calls.
package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const MaxFile = 64 << 10

var Invalid = errors.New("invalid Codex ChatGPT file")
var unavailable = errors.New("Codex sign-in unavailable")

type Credentials struct {
	Mode   string  `json:"auth_mode"`
	APIKey *string `json:"OPENAI_API_KEY"`
	Tokens struct {
		ID      string `json:"id_token"`
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
		Account string `json:"account_id"`
	} `json:"tokens"`
	LastRefresh *time.Time `json:"last_refresh,omitempty"`
}

// Normalize limits imports to ChatGPT credentials, dropping unrelated file fields.
func Normalize(raw []byte) ([]byte, error) {
	var c Credentials
	if len(raw) > MaxFile || json.Unmarshal(raw, &c) != nil || (c.Mode != "" && c.Mode != "chatgpt") || c.APIKey != nil || c.Tokens.Account == "" || c.Tokens.Access == "" || c.Tokens.Refresh == "" || c.Tokens.ID == "" {
		return nil, Invalid
	}
	c.Mode = "chatgpt"
	return json.Marshal(c)
}

type Prompt struct {
	URL     string `json:"verificationUrl"`
	Code    string `json:"userCode"`
	LoginID string `json:"loginId"`
}
type Window struct {
	Used    int    `json:"usedPercent"`
	Minutes *int   `json:"windowDurationMins"`
	Reset   *int64 `json:"resetsAt"`
}
type Limits struct {
	Primary   *Window `json:"primary"`
	Secondary *Window `json:"secondary"`
}
type Result struct {
	Cache  []byte
	Limits *Limits
}

type rpc struct {
	input  *json.Encoder
	output *bufio.Scanner
}
type envelope struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params struct {
		LoginID string
		Success bool
	} `json:"params"`
	Result json.RawMessage `json:"result"`
}

func (c *rpc) call(id int, method string, params any, result any) error {
	if c.input.Encode(map[string]any{"id": id, "method": method, "params": params}) != nil {
		return unavailable
	}
	for c.output.Scan() {
		var msg envelope
		if json.Unmarshal(c.output.Bytes(), &msg) != nil {
			return unavailable
		}
		if msg.ID != id {
			continue
		}
		if len(msg.Result) == 0 || json.Unmarshal(msg.Result, result) != nil {
			return unavailable
		}
		return nil
	}
	return unavailable
}

func (c *rpc) login(show func(Prompt) error) error {
	var p Prompt
	if err := c.call(2, "account/login/start", map[string]string{"type": "chatgptDeviceCode"}, &p); err != nil {
		return err
	}
	if p.URL != "https://auth.openai.com/codex/device" || p.LoginID == "" || p.Code == "" || len(p.Code) > 64 {
		return unavailable
	}
	if err := show(p); err != nil {
		return err
	}
	for c.output.Scan() {
		var msg envelope
		if json.Unmarshal(c.output.Bytes(), &msg) != nil {
			return unavailable
		}
		if msg.Method != "account/login/completed" || msg.Params.LoginID != p.LoginID {
			continue
		}
		if msg.Params.Success {
			return nil
		}
		return unavailable
	}
	return unavailable
}

// Clean removes homes left by a CLI run the previous process could not finish.
// Call it before serving: a running login keeps its credentials in such a home.
func Clean() {
	left, _ := filepath.Glob(filepath.Join(os.TempDir(), homePrefix+"*"))
	for _, home := range left {
		_ = os.RemoveAll(home)
	}
}

const homePrefix = "camarades-codex-"

// Run starts a device login when raw is nil, otherwise it checks an existing cache.
func Run(ctx context.Context, raw []byte, show func(Prompt) error) (Result, error) {
	return run(ctx, raw, show, false)
}

// Renew rotates the tokens of an existing cache.
func Renew(ctx context.Context, raw []byte) (Result, error) {
	if raw == nil {
		return Result{}, Invalid
	}
	return run(ctx, raw, nil, true)
}

func run(ctx context.Context, raw []byte, show func(Prompt) error, renew bool) (Result, error) {
	var result Result
	home, err := os.MkdirTemp("", homePrefix+"*")
	if err != nil {
		return result, unavailable
	}
	defer os.RemoveAll(home)
	path := filepath.Join(home, "auth.json")
	if raw != nil {
		safe, err := Normalize(raw)
		if err != nil {
			return result, err
		}
		if os.WriteFile(path, safe, 0600) != nil {
			return result, unavailable
		}
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0600); err != nil {
		return result, unavailable
	}
	cmd := exec.CommandContext(ctx, "codex", "app-server", "--listen", "stdio://")
	cmd.Dir = home
	cmd.Env = []string{"CODEX_HOME=" + home, "HOME=" + home, "TMPDIR=" + home, "TEMP=" + home, "TMP=" + home, "USERPROFILE=" + home, "PATH=" + os.Getenv("PATH")}
	in, err := cmd.StdinPipe()
	if err != nil {
		return result, unavailable
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return result, unavailable
	}
	if cmd.Start() != nil {
		return result, unavailable
	}
	defer func() { in.Close(); _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	c := rpc{json.NewEncoder(in), bufio.NewScanner(out)}
	c.output.Buffer(nil, 1<<20)
	init := map[string]any{"clientInfo": map[string]string{"name": "camarades", "version": "1.0.0"}}
	if c.call(1, "initialize", init, new(json.RawMessage)) != nil || c.input.Encode(map[string]string{"method": "initialized"}) != nil {
		return result, unavailable
	}
	if raw == nil {
		if show == nil || c.login(show) != nil {
			return result, unavailable
		}
	}
	var info struct{ Account *struct{ Type string } }
	if c.call(3, "account/read", map[string]bool{"refreshToken": renew}, &info) != nil || info.Account == nil || info.Account.Type != "chatgpt" {
		return result, Invalid
	}
	var usage struct{ RateLimits *Limits }
	if c.call(4, "account/rateLimits/read", nil, &usage) == nil {
		result.Limits = usage.RateLimits
	}
	f, err := os.Open(path)
	if err != nil {
		return result, unavailable
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxFile+1))
	if err != nil {
		return result, unavailable
	}
	result.Cache, err = Normalize(data)
	return result, err
}
