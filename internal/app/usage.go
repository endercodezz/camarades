package app

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
)

// tokenUsage is what a provider reported for one answer. Streams repeat or
// update their numbers, so each field keeps its maximum and is never summed.
type tokenUsage struct {
	reported bool
	// Chat Completions and embeddings. Cached tokens are part of Prompt.
	Prompt     int64 `json:"prompt_tokens"`
	Completion int64 `json:"completion_tokens"`
	// Responses and Messages. Only Messages counts cached input separately.
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Total      int64 `json:"total_tokens"`
}

// maxReported bounds a single number, so a broken provider cannot overflow a counter.
const maxReported = 1 << 40

func (u *tokenUsage) add(raw []byte) {
	var v tokenUsage
	if json.Unmarshal(raw, &v) != nil {
		return
	}
	u.reported = true
	for _, f := range []struct {
		to   *int64
		from int64
	}{
		{&u.Prompt, v.Prompt}, {&u.Completion, v.Completion}, {&u.Input, v.Input}, {&u.CacheWrite, v.CacheWrite},
		{&u.CacheRead, v.CacheRead}, {&u.Output, v.Output}, {&u.Total, v.Total},
	} {
		*f.to = max(*f.to, min(f.from, maxReported))
	}
}

// tokens returns input and output together, cached input included at full
// weight. A larger reported total wins: Gemini counts reasoning only there.
func (u *tokenUsage) tokens() int64 {
	return max(u.Prompt+u.Completion, u.Input+u.CacheWrite+u.CacheRead+u.Output, u.Total)
}

// usageScanner finds the usage object in an answer without keeping the answer:
// at the top level, or inside "response" (Responses API) and "message"
// (Messages API) events. Names inside generated text or tool arguments do not
// match, because strings and deeper levels are skipped.
type usageScanner struct {
	usage *tokenUsage
	// mode is set by the first byte: a JSON document or server-sent events.
	mode scanMode
	// prefix counts matched bytes of "data:" in the current line, -1 skips it.
	prefix   int
	depth    int
	inString bool
	escaped  bool
	name     []byte // the last short string, possibly an object key
	parent   bool   // the current second level belongs to response or message
	capture  []byte // the usage value being read
	level    int    // depth at which the captured value started, 0 while idle
}

type scanMode byte

const (
	scanUnknown scanMode = iota
	scanJSON
	scanEvents
)

// maxUsage bounds the captured object. Real ones take a few hundred bytes.
const maxUsage = 16 << 10

const dataPrefix = "data:"

func (s *usageScanner) feed(p []byte) {
	for _, c := range p {
		if s.mode == scanUnknown {
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
				continue
			}
			s.mode = scanEvents
			if c == '{' {
				s.mode = scanJSON
			}
		}
		if s.mode == scanJSON {
			s.next(c)
			continue
		}
		switch {
		case c == '\n':
			s.resetLine()
		case s.prefix == len(dataPrefix):
			s.next(c)
		case s.prefix >= 0 && c == dataPrefix[s.prefix]:
			s.prefix++
		default:
			s.prefix = -1
		}
	}
}

func (s *usageScanner) resetLine() {
	*s = usageScanner{usage: s.usage, mode: s.mode, name: s.name[:0], capture: s.capture[:0]}
}

func (s *usageScanner) next(c byte) {
	if s.level > 0 {
		blank := c == ' ' || c == '\t' || c == '\r' || c == '\n'
		switch {
		case s.depth == s.level && !s.inString && (c == ',' || c == '}'):
			s.usage.add(s.capture)
			s.level = 0
		case len(s.capture) == 0 && blank:
		case len(s.capture) == 0 && c != '{' || len(s.capture) == maxUsage:
			// null, as OpenAI sends before the last chunk, or something unexpected.
			s.level = 0
		default:
			s.capture = append(s.capture, c)
		}
	}
	if s.inString {
		switch {
		case s.escaped:
			s.escaped = false
		case c == '\\':
			s.escaped = true
		case c == '"':
			s.inString = false
			return
		}
		if len(s.name) < 16 {
			s.name = append(s.name, c)
		}
		return
	}
	switch c {
	case '"':
		s.inString = true
		s.name = s.name[:0]
	case '{', '[':
		s.depth++
	case '}', ']':
		s.depth--
	case ':':
		// A colon outside strings always follows an object key.
		name := string(s.name)
		if s.depth == 1 {
			s.parent = name == "response" || name == "message"
		}
		if s.level == 0 && name == "usage" && (s.depth == 1 || s.depth == 2 && s.parent) {
			s.level, s.capture = s.depth, s.capture[:0]
		}
	}
}

// meteredBody reads the provider answer for the client and its usage for the
// quotas. Bytes pass unchanged unless strip is set.
type meteredBody struct {
	io.ReadCloser
	scan usageScanner
	// strip removes the usage chunk the gateway asked for and the client did not.
	strip bool
	chunk []byte // read buffer
	line  []byte // an unfinished line
	out   []byte // ready for the client
	long  bool   // the current line is too long to be a usage chunk
	blank bool   // drop the empty line after a removed event
	err   error
}

func (m *meteredBody) Read(p []byte) (int, error) {
	if !m.strip {
		n, err := m.ReadCloser.Read(p)
		m.scan.feed(p[:n])
		return n, err
	}
	for len(m.out) == 0 {
		if m.err != nil {
			return 0, m.err
		}
		if m.chunk == nil {
			m.chunk = make([]byte, 32<<10)
		}
		var n int
		n, m.err = m.ReadCloser.Read(m.chunk)
		m.scan.feed(m.chunk[:n])
		m.out = m.out[:0]
		m.filter(m.chunk[:n])
		if m.err != nil {
			m.out = append(m.out, m.line...)
			m.line = nil
		}
	}
	n := copy(p, m.out)
	m.out = m.out[n:]
	return n, nil
}

// maxUsageLine is far above a usage chunk. Longer lines pass without waiting.
const maxUsageLine = 64 << 10

func (m *meteredBody) filter(p []byte) {
	if m.scan.mode == scanJSON {
		// An error or a provider that ignored "stream" answers with plain JSON.
		m.out = append(append(m.out, m.line...), p...)
		m.line = m.line[:0]
		return
	}
	for len(p) > 0 {
		end := bytes.IndexByte(p, '\n') + 1
		part := p
		if end > 0 {
			part = p[:end]
		}
		p = p[len(part):]
		if m.long {
			m.out = append(m.out, part...)
		} else if m.line = append(m.line, part...); end > 0 || len(m.line) > maxUsageLine {
			empty := len(bytes.TrimSpace(m.line)) == 0
			switch {
			case end > 0 && m.blank && empty:
			case end > 0 && usageChunk(m.line):
				m.blank = true
				m.line = m.line[:0]
				continue
			default:
				m.out = append(m.out, m.line...)
			}
			m.line = m.line[:0]
			m.blank = false
		}
		m.long = end == 0 && (m.long || len(m.line) == 0)
	}
}

// usageChunk recognizes the extra last chunk of stream_options.include_usage.
func usageChunk(line []byte) bool {
	data, ok := bytes.CutPrefix(line, []byte(dataPrefix))
	if !ok || !bytes.Contains(data, []byte(`"usage"`)) {
		return false
	}
	var v struct {
		Choices []json.RawMessage
		Usage   *struct{}
	}
	return json.Unmarshal(data, &v) == nil && v.Choices != nil && len(v.Choices) == 0 && v.Usage != nil
}

// meter starts counting a successful answer. Refused attempts on other keys or
// accounts never reach it, so a request is charged for one answer only.
func meter(w http.ResponseWriter, resp *http.Response, strip bool) {
	l, ok := w.(*logWriter)
	if !ok || resp.StatusCode >= 300 {
		return
	}
	resp.Body = &meteredBody{ReadCloser: resp.Body, scan: usageScanner{usage: &l.usage}, strip: strip}
}

// requestUsage asks a Chat Completions stream to report usage. It returns true
// when the client did not ask itself, so the extra chunk must be removed.
func requestUsage(payload map[string]json.RawMessage) bool {
	var stream bool
	if json.Unmarshal(payload["stream"], &stream) != nil || !stream {
		return false
	}
	var options map[string]json.RawMessage
	if raw, ok := payload["stream_options"]; ok && json.Unmarshal(raw, &options) != nil {
		return false // let the provider refuse it
	}
	var include bool
	if json.Unmarshal(options["include_usage"], &include) == nil && include {
		return false
	}
	if options == nil {
		options = map[string]json.RawMessage{}
	}
	options["include_usage"] = json.RawMessage("true")
	payload["stream_options"], _ = json.Marshal(options)
	return true
}
