package app

import (
	"bytes"
	"camarades/internal/anthropic"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net"
	"net/http"
	"strings"
	"time"
)

// attempt is a request prepared for one provider key.
type attempt struct {
	body      []byte
	target    string
	translate bool
	opts      anthropic.Options
	// messages is set when a Messages request was turned into Chat Completions.
	messages bool
	// strip removes the usage chunk requested only for the token quotas.
	strip bool
}

// prepare builds the provider request for one route from the client payload.
func (k *keyRoute) prepare(payload map[string]json.RawMessage, path string) (a attempt, err error) {
	p := maps.Clone(payload)
	if k.upstream != "" {
		p["model"], _ = json.Marshal(k.upstream)
	}
	fitEffort(k.protocol, k.base, p)
	a.target = path
	if strings.HasPrefix(path, "/messages") {
		if k.nativeMessages() {
			p, err = prepareMessages(k.base, p)
		} else {
			a.messages, a.target = true, "/chat/completions"
			fitOutput(k.protocol, k.base, p)
			p, err = anthropic.ToChat(p, chatStyle(k.base))
		}
		if err != nil {
			return a, err
		}
	}
	if k.protocol == "openai" && a.target == "/chat/completions" {
		if k.tokenLimit && !a.messages {
			a.strip = requestUsage(p)
		}
		if err := prepareCompatible(k.base, p); err != nil {
			return a, err
		}
	}
	// Anthropic models also answer Chat Completions clients through translation.
	if a.translate = k.protocol == "anthropic" && path == "/chat/completions"; a.translate {
		a.target = "/messages"
		a.body, a.opts, err = anthropic.ChatRequest(p)
	} else {
		// Re-encode the envelope so duplicate keys cannot select another upstream model.
		a.body, err = json.Marshal(p)
	}
	return a, err
}

func (g *gateway) prepareKeys(w http.ResponseWriter, r *http.Request, plan routePlan, model, path string, payload map[string]json.RawMessage) func() int {
	// Reject invalid conversions before charging quota. Prepare backups lazily.
	first, err := plan.routes[0].prepare(payload, path)
	if err != nil {
		fail(w, 400, "Invalid request")
		return nil
	}
	return func() int {
		return g.relayKeys(w, r, plan.routes, first, func(k keyRoute) (attempt, error) { return k.prepare(payload, path) }, model, plan.backups)
	}
}

// unsent reports whether the connection was never established, so the provider
// cannot have run the request.
func unsent(err error) bool {
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

// relayKeys tries the routes in order, before anything reached the client. It
// moves on when a key is out of quota or refused (429, 401, 402, 403) and when
// the provider certainly did not run the request: no connection, 503 or 529.
// Any other failure is final, because repeating it could run the request twice.
func (g *gateway) relayKeys(w http.ResponseWriter, r *http.Request, routes []keyRoute, next attempt, prepare func(keyRoute) (attempt, error), model string, backups bool) int {
	for i, k := range routes {
		last := i == len(routes)-1
		if i > 0 {
			// Drop the previous body first: one prepared copy per request.
			next = attempt{}
			var err error
			if next, err = prepare(k); err != nil {
				if !last {
					note(w, "Provider key %s: request not supported, skipped", k.name)
					continue
				}
				fail(w, 400, "Invalid request")
				return 400
			}
		}
		token, err := g.vault.Open(nil, nil, k.sealed, providerContext(k.protocol, k.base))
		if err != nil {
			if !last {
				note(w, "Provider key %s: key unavailable, skipped", k.name)
				continue
			}
			fail(w, 503, "Provider credentials unavailable")
			return 503
		}
		req, err := http.NewRequestWithContext(r.Context(), "POST", k.base+next.target, bytes.NewReader(next.body))
		if err != nil {
			fail(w, 500, "Invalid provider URL")
			return 500
		}
		req.Header.Set("Content-Type", "application/json")
		if k.protocol == "anthropic" {
			req.Header.Set("X-Api-Key", string(token))
			req.Header.Set("Anthropic-Version", "2023-06-01")
		} else {
			req.Header.Set("Authorization", "Bearer "+string(token))
			if strings.HasPrefix(next.target, "/messages") {
				req.Header.Set("Anthropic-Version", "2023-06-01")
			}
		}
		resp, err := g.client.Do(req)
		if err != nil {
			if !last && unsent(err) && r.Context().Err() == nil {
				note(w, "Provider key %s: no connection, switched", k.name)
				g.pause(k.account(), time.Now().Add(time.Minute))
				continue
			}
			return failExchange(w, r.Context(), err)
		}
		g.trackFault(k, resp.StatusCode)
		if !last {
			limit := func() time.Time { return pauseUntil(resp.Header.Get("Retry-After"), time.Now()) }
			if g.setAside(w, k.account(), resp, limit) {
				continue
			}
			if resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == 529 {
				resp.Body.Close()
				note(w, "Provider key %s: HTTP %d, skipped", k.name, resp.StatusCode)
				g.pause(k.account(), time.Now().Add(time.Minute))
				continue
			}
		} else if backups {
			// The last key passes its own error on, and rests like the others.
			switch resp.StatusCode {
			case 429:
				g.pause(k.account(), pauseUntil(resp.Header.Get("Retry-After"), time.Now()))
			case 401, 402, 403:
				g.pause(k.account(), time.Now().Add(refusedPause))
			}
		}
		defer resp.Body.Close()
		if i > 0 {
			note(w, "via provider key %s", k.name)
		}
		meter(w, resp, next.strip)
		if next.translate {
			return g.answerAnthropicChat(w, r.Context(), resp, next.opts, model)
		}
		if next.messages {
			return g.answerMessages(w, r.Context(), resp, model)
		}
		return g.pass(r.Context(), w, resp)
	}
	// Unreachable: the last route always answers.
	fail(w, 502, "Provider unavailable")
	return 502
}

// trackFault remembers a refused credential for the panel and forgets it after
// the first accepted request. Healthy keys cost no extra write.
func (g *gateway) trackFault(k keyRoute, status int) {
	refused := status == 401 || status == 402 || status == 403
	if !refused && (!k.faulty || status >= 300) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	query := "UPDATE providers SET fault=NULL,faulted=NULL WHERE id=$1 AND secret=$2 AND $3::int>0"
	if refused {
		query = "UPDATE providers SET fault=$3,faulted=now() WHERE id=$1 AND secret=$2"
	}
	if _, err := g.db.Exec(ctx, query, k.id, k.sealed, status); err != nil {
		log.Print("could not update provider state ", k.id)
	}
}
