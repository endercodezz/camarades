package codex

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

const MaxResponse = 2 << 20
const maxEvent = 1 << 20

// Session returns the bearer token, workspace ID and token expiry of a stored
// cache. Expiry is zero when the token does not carry one.
func Session(raw []byte) (token, account string, expires time.Time, err error) {
	var c Credentials
	if json.Unmarshal(raw, &c) != nil || c.Tokens.Access == "" || c.Tokens.Account == "" {
		return "", "", expires, Invalid
	}
	if parts := strings.Split(c.Tokens.Access, "."); len(parts) == 3 {
		var claims struct{ Exp int64 }
		if data, e := base64.RawURLEncoding.DecodeString(parts[1]); e == nil && json.Unmarshal(data, &claims) == nil && claims.Exp > 0 {
			expires = time.Unix(claims.Exp, 0)
		}
	}
	return c.Tokens.Access, c.Tokens.Account, expires, nil
}

// Prepare adapts a Responses API envelope to the Codex backend, which is
// stateless, always streams and takes system text only as instructions or
// developer messages. It reports whether the client itself asked for a stream.
func Prepare(payload map[string]json.RawMessage) (body []byte, stream bool, err error) {
	out := make(map[string]json.RawMessage, len(payload)+3)
	for k, v := range payload {
		out[k] = v
	}
	if v, ok := payload["stream"]; ok && json.Unmarshal(v, &stream) != nil {
		return nil, false, errors.New("invalid stream")
	}
	// The backend rejects these optional parameters.
	for _, k := range []string{"max_output_tokens", "temperature", "top_p"} {
		delete(out, k)
	}
	out["stream"], out["store"] = json.RawMessage("true"), json.RawMessage("false")
	var instructions string
	if json.Unmarshal(payload["instructions"], &instructions) != nil || instructions == "" {
		out["instructions"] = json.RawMessage(`"You are a helpful assistant."`)
	}
	var text string
	var items []json.RawMessage
	if json.Unmarshal(payload["input"], &text) == nil {
		out["input"], err = json.Marshal([]any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": text}}}})
	} else if json.Unmarshal(payload["input"], &items) == nil {
		for i, item := range items {
			var fields map[string]json.RawMessage
			var role string
			if json.Unmarshal(item, &fields) != nil || json.Unmarshal(fields["role"], &role) != nil || role != "system" {
				continue
			}
			fields["role"] = json.RawMessage(`"developer"`)
			if items[i], err = json.Marshal(fields); err != nil {
				return nil, false, err
			}
		}
		out["input"], err = json.Marshal(items)
	} else {
		return nil, false, errors.New("invalid input")
	}
	if err != nil {
		return nil, false, err
	}
	body, err = json.Marshal(out)
	return body, stream, err
}

// Collect reads a whole event stream and returns the final response object.
func Collect(r io.Reader) ([]byte, error) {
	limited := &io.LimitedReader{R: r, N: MaxResponse + 1}
	in := bufio.NewScanner(limited)
	in.Buffer(nil, maxEvent)
	var items []json.RawMessage
	var text strings.Builder
	for in.Scan() {
		if limited.N == 0 {
			return nil, bufio.ErrTooLong
		}
		data, ok := bytes.CutPrefix(in.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var event struct {
			Type     string
			Item     json.RawMessage
			Response map[string]json.RawMessage
		}
		if json.Unmarshal(data, &event) != nil {
			continue
		}
		switch event.Type {
		case "response.output_text.delta":
			var delta struct{ Delta string }
			_ = json.Unmarshal(data, &delta)
			text.WriteString(delta.Delta)
		case "response.output_item.done":
			items = append(items, event.Item)
		case "response.completed", "response.incomplete", "response.failed":
			if event.Response == nil {
				return nil, unavailable
			}
			// The final event may omit items that were already streamed.
			var output []json.RawMessage
			_ = json.Unmarshal(event.Response["output"], &output)
			if len(items) == 0 && text.Len() > 0 {
				// Some streams carry text only as deltas.
				item, _ := json.Marshal(map[string]any{"type": "message", "role": "assistant", "content": []any{map[string]string{"type": "output_text", "text": text.String()}}})
				items = append(items, item)
			}
			if len(output) == 0 && len(items) > 0 {
				event.Response["output"], _ = json.Marshal(items)
			}
			return json.Marshal(event.Response)
		}
	}
	if limited.N == 0 {
		return nil, bufio.ErrTooLong
	}
	if err := in.Err(); err != nil {
		return nil, err
	}
	return nil, unavailable
}

// Blocked tells how long to skip an account after HTTP 429.
func Blocked(body []byte, retryAfter time.Duration, now time.Time) time.Time {
	var e struct {
		Error struct {
			At int64 `json:"resets_at"`
			In int64 `json:"resets_in_seconds"`
		}
	}
	_ = json.Unmarshal(body, &e)
	until := now.Add(time.Minute)
	if e.Error.At > now.Unix() {
		until = time.Unix(e.Error.At, 0)
	} else if e.Error.In > 0 && e.Error.In < 1<<31 {
		until = now.Add(time.Duration(e.Error.In) * time.Second)
	} else if retryAfter > 0 {
		until = now.Add(retryAfter)
	}
	// Never trust a reset beyond the longest known window.
	if limit := now.Add(32 * 24 * time.Hour); until.After(limit) {
		until = limit
	}
	return until
}

// Peek reads the start of an event stream until the first event that is not
// bookkeeping. It returns a reader that replays the whole stream, including
// what was read ahead, and the error object when the stream failed before
// producing anything.
func Peek(r io.Reader) (stream io.Reader, failure []byte, err error) {
	limited := &io.LimitedReader{R: r, N: maxEvent + 1}
	in := bufio.NewReader(limited)
	var buf bytes.Buffer
	replay := func() io.Reader { return io.MultiReader(&buf, in, r) }
	for buf.Len() < maxEvent {
		line, err := in.ReadBytes('\n')
		if buf.Len()+len(line) > maxEvent {
			return nil, nil, bufio.ErrTooLong
		}
		buf.Write(line)
		if data, ok := bytes.CutPrefix(bytes.TrimSpace(line), []byte("data:")); ok {
			var event struct {
				Type     string
				Error    json.RawMessage
				Code     string
				Message  string
				Response struct{ Error json.RawMessage }
			}
			if json.Unmarshal(data, &event) == nil && event.Type != "response.created" && event.Type != "response.in_progress" {
				switch event.Type {
				case "response.failed":
					failure, _ = json.Marshal(map[string]json.RawMessage{"error": event.Response.Error})
				case "error":
					failure = event.Error
					if len(failure) == 0 {
						failure, _ = json.Marshal(map[string]string{"code": event.Code, "message": event.Message})
					}
					failure, _ = json.Marshal(map[string]json.RawMessage{"error": failure})
				}
				return replay(), failure, nil
			}
		}
		if err == io.EOF {
			return replay(), nil, nil
		}
		if err != nil {
			return replay(), nil, err
		}
	}
	return replay(), nil, nil
}

// LimitReached tells whether a failure means this account is out of quota.
func LimitReached(failure []byte) bool {
	var e struct {
		Error struct{ Code, Type string }
	}
	if json.Unmarshal(failure, &e) != nil {
		return false
	}
	kind := strings.ToLower(e.Error.Code + " " + e.Error.Type)
	return strings.Contains(kind, "rate_limit") || strings.Contains(kind, "usage_limit") || strings.Contains(kind, "quota")
}
