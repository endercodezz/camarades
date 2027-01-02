package app

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// logWriter remembers the response status and short notes on why a request
// ended as it did. Notes come only from gateway code, never from bodies.
type logWriter struct {
	http.ResponseWriter
	status int
	notes  []string
	// logged is set once the quota reservation created the log row.
	logged bool
	// usage collects the tokens the provider reported for the answer.
	usage tokenUsage
	// tokenLimit is set when a token limit applies to this request.
	tokenLimit bool
}

func (l *logWriter) WriteHeader(code int) {
	if l.status == 0 {
		l.status = code
	}
	l.ResponseWriter.WriteHeader(code)
}

func (l *logWriter) Write(b []byte) (int, error) {
	if l.status == 0 {
		l.status = 200
	}
	return l.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach Flush on the real writer.
func (l *logWriter) Unwrap() http.ResponseWriter { return l.ResponseWriter }

// maxDetail bounds the stored reason in bytes.
const maxDetail = 500

func (l *logWriter) detail() string {
	s := strings.ToValidUTF8(strings.Join(l.notes, "; "), "")
	if len(s) > maxDetail {
		// Cut at a character boundary: PostgreSQL refuses broken UTF-8.
		n := maxDetail
		for !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n]
	}
	return s
}

// note records a reason for the request log when w belongs to a client request.
func note(w http.ResponseWriter, format string, args ...any) {
	if l, ok := w.(*logWriter); ok && len(l.notes) < 8 {
		l.notes = append(l.notes, fmt.Sprintf(format, args...))
	}
}

var errorCode = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

// providerError extracts only the error type or code from a provider error
// body. Messages may quote the request, so they are never kept.
func providerError(data []byte) string {
	var e struct {
		Type  string `json:"type"`
		Code  any    `json:"code"`
		Error struct {
			Type string `json:"type"`
			Code any    `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &e) != nil {
		return ""
	}
	// Mistral also returns a flat {type, code, message} error.
	code, kind := e.Error.Code, e.Error.Type
	if code == nil && kind == "" {
		code, kind = e.Code, e.Type
	}
	var parts []string
	for _, v := range []any{code, kind} {
		if s := fmt.Sprint(v); v != nil && s != "" && errorCode.MatchString(s) && !strings.EqualFold(s, "error") {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, " ")
}

// logRejected records a request refused before quotas were charged.
func (g *gateway) logRejected(id int, model, path string, l *logWriter, start time.Time) {
	if !g.logRate.allow(id, 10, time.Now()) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if _, err := g.db.Exec(ctx, "INSERT INTO requests(member,model,endpoint,status,ms,detail,charged) VALUES($1,$2,$3,$4,$5,NULLIF($6,''),false)",
		id, model, path, l.status, time.Since(start).Milliseconds(), l.detail()); err != nil {
		log.Print("could not log rejected request")
	}
}
