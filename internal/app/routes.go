package app

import (
	"context"
)

// keyRoute is one provider key that can answer for a model. Position 0 is the
// model's main provider; backups follow in the order the administrator chose.
type keyRoute struct {
	id             int
	name, protocol string
	base, upstream string
	sealed         []byte
	live, paused   bool
	wait           int64
	// faulty is set while the panel shows a refused credential for this key.
	faulty bool
	// balance spreads personal keys over the provider keys of the model.
	balance bool
	// tokenLimit is set when the key, its team or the model limits tokens.
	tokenLimit bool
}

// keyProtocol identifies providers using model_fallbacks. ChatGPT,
// Gemini and OpenCode rotate their own accounts instead.
func keyProtocol(protocol string) bool { return protocol == "openai" || protocol == "anthropic" }

func (k *keyRoute) account() upstream {
	return upstream{table: "providers", id: k.id, label: "Provider key " + k.name, secret: k.sealed}
}

// modelRoutes finds a model the key may use with one query and lists its
// providers in order. The main provider (position 0) is always listed, so its
// protocol decides the route even when it is switched off; live says whether
// it may serve. Backups are listed only when live.
func (g *gateway) modelRoutes(ctx context.Context, key int, model string) (team int, routes []keyRoute, err error) {
	rows, err := g.db.Query(ctx, `SELECT m.team_id,m.balance,coalesce(k.token_daily,t.token_daily,m.token_daily) IS NOT NULL,p.id,p.name,p.protocol,p.base,p.secret,coalesce(r.upstream,''),
 l.model IS NOT NULL,p.fault IS NOT NULL,coalesce(p.blocked_until>now(),false),coalesce(ceil(extract(epoch FROM p.blocked_until-now()))::bigint,0)
 FROM api_keys k JOIN team t ON t.id=k.team_id JOIN models m ON m.team_id=k.team_id JOIN model_routes r ON r.model=m.id JOIN providers p ON p.id=r.provider
 LEFT JOIN live_routes l ON l.model=r.model AND l.provider=r.provider
 WHERE k.id=$2 AND m.name=$1 AND m.enabled AND key_allows(k,m.id)
 AND (r.position=0 OR (l.model IS NOT NULL AND p.protocol IN ('openai','anthropic')))
 ORDER BY r.position`, model, key)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var k keyRoute
		if err := rows.Scan(&team, &k.balance, &k.tokenLimit, &k.id, &k.name, &k.protocol, &k.base, &k.sealed, &k.upstream, &k.live, &k.faulty, &k.paused, &k.wait); err != nil {
			return 0, nil, err
		}
		routes = append(routes, k)
	}
	return team, routes, rows.Err()
}

// keyRoutes keeps the live provider keys that serve path, in order, and the
// shortest wait among the paused ones.
func keyRoutes(all []keyRoute, path string) ([]keyRoute, int64) {
	var routes []keyRoute
	var wait int64
	for _, k := range all {
		if !k.live || !keyProtocol(k.protocol) {
			continue
		}
		// Chat works everywhere through translation, the other routes only natively.
		if path == "/messages/count_tokens" && !k.nativeMessages() || k.protocol == "anthropic" && (path == "/responses" || path == "/embeddings") {
			continue
		}
		if k.paused && (wait == 0 || k.wait < wait) {
			wait = k.wait
		}
		routes = append(routes, k)
	}
	return routes, wait
}

type routePlan struct {
	routes      []keyRoute
	backups     bool // includes paused keys, which still affect last-key error handling
	wait        int64
	needsBuffer bool
}

// planRoutes distinguishes an unsupported endpoint from a supported one with
// all keys paused. Account providers handle their own rotation during relay.
func planRoutes(listed []keyRoute, path string, key int) (routePlan, bool) {
	if len(listed) == 0 {
		return routePlan{}, false
	}
	main := listed[0]
	if !keyProtocol(main.protocol) {
		if !main.live {
			return routePlan{}, false
		}
		plan := routePlan{routes: listed[:1]}
		switch main.protocol {
		case "codex":
			plan.needsBuffer = true
			return plan, path == "/responses" || path == "/chat/completions" || path == "/messages"
		case "gemini":
			plan.needsBuffer = path == "/messages"
			return plan, path == "/chat/completions" || path == "/messages"
		case "opencode":
			_, ok := openCodePaths[path]
			return plan, ok
		default:
			return routePlan{}, false
		}
	}

	all, wait := keyRoutes(listed, path)
	plan := routePlan{routes: all[:0], wait: wait, backups: len(all) > 1}
	for _, k := range all {
		if k.paused {
			continue
		}
		if (k.protocol == "anthropic" && path == "/chat/completions") || (path == "/messages" && !k.nativeMessages()) {
			plan.needsBuffer = true
		}
		plan.routes = append(plan.routes, k)
	}
	if routes := plan.routes; len(routes) > 1 && routes[0].balance {
		// Keep a personal key on the same provider for prompt caching.
		n := key % len(routes)
		plan.routes = append(routes[n:len(routes):len(routes)], routes[:n]...)
	}
	return plan, len(all) > 0
}
