package app

import (
	"bufio"
	"camarades/internal/anthropic"
	"camarades/internal/codex"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"strings"
)

// failExchange reports a failed provider call; a departed client gets nothing.
func failExchange(w http.ResponseWriter, ctx context.Context, err error) int {
	status := exchangeStatus(ctx, err)
	switch status {
	case http.StatusGatewayTimeout:
		fail(w, status, "Provider timed out")
	case http.StatusBadGateway:
		if errors.Is(err, errPrivateProvider) {
			note(w, "Provider address in an internal network")
			fail(w, status, "Provider unavailable")
		} else if errors.Is(err, bufio.ErrTooLong) {
			fail(w, status, "Provider response or event too large")
		} else {
			fail(w, status, "Provider unavailable")
		}
	}
	return status
}

func exchangeStatus(ctx context.Context, err error) int {
	if errors.Is(ctx.Err(), context.Canceled) {
		return 499
	}
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// contextWindow tells clients that the conversation no longer fits the model.
// Coding agents recognize this wording and compact their history.
const contextWindow = "prompt is too long: context_length_exceeded"

// contextExceeded recognizes the ways providers report a full context window.
// Only the fact is used: the text itself may quote the request.
func contextExceeded(body []byte) bool {
	s := strings.ToLower(string(body))
	for _, sign := range []string{"context_length_exceeded", "prompt is too long", "maximum context length", "exceeds the maximum number of tokens", "exceeds the context window"} {
		if strings.Contains(s, sign) {
			return true
		}
	}
	return false
}

func failContext(w http.ResponseWriter) int {
	note(w, "%s", contextWindow)
	send(w, 400, map[string]any{"error": map[string]string{"message": contextWindow, "type": "invalid_request_error", "code": "context_length_exceeded"}})
	return 400
}

func (g *gateway) pass(ctx context.Context, w http.ResponseWriter, resp *http.Response) int {
	if resp.StatusCode >= 300 {
		code := resp.StatusCode
		if code < 400 {
			code = 502
		}
		if retry := resp.Header.Get("Retry-After"); retry != "" {
			w.Header().Set("Retry-After", retry)
		}
		reason, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		note(w, "Provider HTTP %d %s", resp.StatusCode, providerError(reason))
		if contextExceeded(reason) {
			return failContext(w)
		}
		fail(w, code, "Provider rejected request")
		return code
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	stream := err == nil && mediaType == "text/event-stream"
	w.Header().Set("Content-Type", "application/json")
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Accel-Buffering", "no")
	}
	w.WriteHeader(resp.StatusCode)
	buf := make([]byte, 32768)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return 499
			}
			if stream && http.NewResponseController(w).Flush() != nil {
				return 499
			}
		}
		if err == io.EOF {
			return resp.StatusCode
		}
		if err != nil {
			return exchangeStatus(ctx, err)
		}
	}
}

// answerAnthropicChat returns a Messages API answer in the Chat Completions shape.
func (g *gateway) answerAnthropicChat(w http.ResponseWriter, ctx context.Context, resp *http.Response, opts anthropic.Options, model string) int {
	if resp.StatusCode >= 300 {
		return g.pass(ctx, w, resp)
	}
	if opts.Stream {
		return g.streamChat(ctx, w, func(emit func([]byte) error) error {
			return anthropic.ChatStream(resp.Body, model, opts.Usage, emit)
		})
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, codex.MaxResponse+1))
	if len(data) > codex.MaxResponse {
		err = bufio.ErrTooLong
	}
	if err == nil {
		data, err = anthropic.ChatResult(data, model)
	}
	if err != nil {
		return failExchange(w, ctx, err)
	}
	send(w, 200, json.RawMessage(data))
	return 200
}

// answerMessages returns a Chat Completions answer in the Messages API shape.
func (g *gateway) answerMessages(w http.ResponseWriter, ctx context.Context, resp *http.Response, model string) int {
	if resp.StatusCode >= 300 {
		return g.pass(ctx, w, resp)
	}
	if kind, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err == nil && kind == "text/event-stream" {
		return g.streamMessages(ctx, w, model, func(s *anthropic.Stream) error { return s.Read(resp.Body) })
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, codex.MaxResponse+1))
	if len(data) > codex.MaxResponse {
		err = bufio.ErrTooLong
	}
	if err == nil {
		data, err = anthropic.FromChat(data, model)
	}
	if err != nil {
		return failExchange(w, ctx, err)
	}
	send(w, 200, json.RawMessage(data))
	return 200
}

// streamMessages sends the Messages API events convert produces.
func (g *gateway) streamMessages(ctx context.Context, w http.ResponseWriter, model string, convert func(*anthropic.Stream) error) int {
	return g.stream(ctx, w, func(message string) string {
		return `event: error` + "\n" + `data: {"type":"error","error":{"type":"api_error","message":"` + message + `"}}`
	}, func(emit func(string) error) error {
		return convert(anthropic.NewStream(model, func(event string, data []byte) error {
			return emit("event: " + event + "\ndata: " + string(data))
		}))
	})
}
