package antigravity

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"time"
)

// MaxEvent bounds one server-sent event.
const MaxEvent = 8 << 20

type usage struct {
	Prompt     int `json:"prompt_tokens"`
	Completion int `json:"completion_tokens"`
	Total      int `json:"total_tokens"`
	Cached     struct {
		Tokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	Details struct {
		Reasoning int `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
}

type delta struct {
	Role      string `json:"role,omitempty"`
	Content   string `json:"content,omitempty"`
	Reasoning string `json:"reasoning_content,omitempty"`
	Calls     []any  `json:"tool_calls,omitempty"`
}

type decoder struct {
	req     *Request
	lines   *bufio.Scanner
	calls   int
	finish  string
	usage   *usage
	started bool
}

func (r *Request) decoder(body io.Reader) *decoder {
	s := bufio.NewScanner(body)
	s.Buffer(make([]byte, 64<<10), MaxEvent)
	return &decoder{req: r, lines: s}
}

// next returns the deltas of one event, then io.EOF. An answer cut off before
// its finish reason is an error, not a short answer.
func (d *decoder) next() ([]delta, error) {
	for d.lines.Scan() {
		data, ok := bytes.CutPrefix(d.lines.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var event struct {
			Error    json.RawMessage
			Response struct {
				Feedback   struct{ BlockReason string } `json:"promptFeedback"`
				Candidates []struct {
					FinishReason string
					Content      struct {
						Parts []struct {
							Text      string
							Thought   bool
							Signature string `json:"thoughtSignature"`
							Call      *struct {
								ID, Name string
								Args     json.RawMessage
							} `json:"functionCall"`
						}
					}
				}
				Usage *struct {
					Prompt     int `json:"promptTokenCount"`
					Candidates int `json:"candidatesTokenCount"`
					Thoughts   int `json:"thoughtsTokenCount"`
					Total      int `json:"totalTokenCount"`
					Cached     int `json:"cachedContentTokenCount"`
				} `json:"usageMetadata"`
			}
		}
		if err := json.Unmarshal(data, &event); err != nil {
			return nil, err
		}
		if len(event.Error) > 0 {
			return nil, errors.New("provider stream failed")
		}
		r := event.Response
		if u := r.Usage; u != nil {
			d.usage = &usage{Prompt: u.Prompt, Completion: u.Candidates + u.Thoughts, Total: max(u.Total, u.Prompt+u.Candidates+u.Thoughts)}
			d.usage.Cached.Tokens, d.usage.Details.Reasoning = u.Cached, u.Thoughts
		}
		if r.Feedback.BlockReason != "" {
			d.finish = "content_filter"
		}
		if len(r.Candidates) == 0 {
			continue
		}
		var list []delta
		c := r.Candidates[0]
		for _, p := range c.Content.Parts {
			switch {
			case p.Call != nil:
				name := p.Call.Name
				if original, ok := d.req.Names[name]; ok {
					name = original
				}
				id, args := p.Call.ID, string(p.Call.Args)
				if id == "" {
					id = "call_" + rand.Text()
				}
				if args == "" || args == "null" {
					args = "{}"
				}
				call := map[string]any{"index": d.calls, "id": id, "type": "function", "function": map[string]string{"name": name, "arguments": args}}
				if p.Signature != "" {
					call["extra_content"] = map[string]any{"google": map[string]string{"thought_signature": p.Signature}}
				}
				d.calls++
				list = append(list, delta{Calls: []any{call}})
			case p.Text == "":
			case p.Thought:
				list = append(list, delta{Reasoning: p.Text})
			default:
				list = append(list, delta{Content: p.Text})
			}
		}
		switch c.FinishReason {
		case "":
		case "MAX_TOKENS":
			d.finish = "length"
		case "STOP":
			d.finish = "stop"
		case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
			d.finish = "content_filter"
		default:
			return nil, errors.New("provider could not finish the answer")
		}
		if len(list) > 0 {
			return list, nil
		}
	}
	if err := d.lines.Err(); err != nil {
		return nil, err
	}
	if d.finish == "" {
		return nil, io.ErrUnexpectedEOF
	}
	if d.calls > 0 && d.finish == "stop" {
		d.finish = "tool_calls"
	}
	return nil, io.EOF
}

type stream struct {
	*decoder
	body    io.Closer
	id      string
	created int64
	pending bytes.Buffer
	err     error
}

// ToChatStream turns the provider's events into Chat Completions events as they
// are read, so nothing waits for the end of the answer.
func (r *Request) ToChatStream(body io.ReadCloser) io.ReadCloser {
	return &stream{decoder: r.decoder(body), body: body, id: "chatcmpl-" + rand.Text(), created: time.Now().Unix()}
}

func (s *stream) Close() error { return s.body.Close() }

func (s *stream) Read(p []byte) (int, error) {
	for s.pending.Len() == 0 {
		if s.err != nil {
			return 0, s.err
		}
		list, err := s.next()
		for _, d := range list {
			if !s.started {
				d.Role, s.started = "assistant", true
			}
			s.event([]any{map[string]any{"index": 0, "delta": d, "finish_reason": nil}}, nil)
		}
		if err == io.EOF {
			s.event([]any{map[string]any{"index": 0, "delta": delta{}, "finish_reason": s.finish}}, nil)
			if s.req.Usage && s.usage != nil {
				s.event([]any{}, s.usage)
			}
			s.pending.WriteString("data: [DONE]\n\n")
		}
		s.err = err
	}
	return s.pending.Read(p)
}

func (s *stream) event(choices []any, u *usage) {
	chunk := map[string]any{"id": s.id, "object": "chat.completion.chunk", "created": s.created, "model": s.req.Model, "choices": choices}
	if u != nil {
		chunk["usage"] = u
	}
	data, _ := json.Marshal(chunk)
	s.pending.WriteString("data: ")
	s.pending.Write(data)
	s.pending.WriteString("\n\n")
}

// ToChat collects the events into one Chat Completions answer.
func (r *Request) ToChat(body io.Reader, limit int64) ([]byte, error) {
	counted := &io.LimitedReader{R: body, N: limit + 1}
	d := r.decoder(counted)
	var text, thought bytes.Buffer
	var calls []any
	for {
		list, err := d.next()
		if counted.N <= 0 {
			return nil, bufio.ErrTooLong
		}
		for _, x := range list {
			text.WriteString(x.Content)
			thought.WriteString(x.Reasoning)
			for _, c := range x.Calls {
				delete(c.(map[string]any), "index")
				calls = append(calls, c)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	message := map[string]any{"role": "assistant", "content": text.String()}
	if thought.Len() > 0 {
		message["reasoning_content"] = thought.String()
	}
	if len(calls) > 0 {
		message["tool_calls"] = calls
		if text.Len() == 0 {
			message["content"] = nil
		}
	}
	out := map[string]any{"id": "chatcmpl-" + rand.Text(), "object": "chat.completion", "created": time.Now().Unix(), "model": r.Model,
		"choices": []any{map[string]any{"index": 0, "message": message, "finish_reason": d.finish}}}
	if d.usage != nil {
		out["usage"] = d.usage
	}
	return json.Marshal(out)
}
