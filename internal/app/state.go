package app

import (
	"encoding/json"
	"net/http"
	"time"
)

const snapshot = `SELECT json_build_object(
 'gemini',ARRAY(SELECT json_build_object('id',id,'name',name,'kind',kind,'project',project,'diagnostic',diagnostic,'live',EXISTS(SELECT 1 FROM live_gemini l WHERE l.id=gemini_accounts.id),'enabled',enabled,'paused',CASE WHEN blocked_until>now() THEN blocked_until END,'status',status,'owner',(SELECT name FROM accounts WHERE id=gemini_accounts.owner),'moved',EXISTS(SELECT 1 FROM accounts a WHERE a.id=gemini_accounts.owner AND a.team_id<>gemini_accounts.team_id),'team',team_id,'consented',consented) FROM gemini_accounts ORDER BY status='pending' DESC, id),
 'chatgpt',ARRAY(SELECT json_build_object('id',id,'name',name,'limits',limits,'diagnostic',diagnostic,'live',EXISTS(SELECT 1 FROM live_chatgpt l WHERE l.id=chatgpt_accounts.id),'checked',checked,'enabled',enabled,'paused',CASE WHEN blocked_until>now() THEN blocked_until END,'status',status,'owner',(SELECT name FROM accounts WHERE id=chatgpt_accounts.owner),'moved',EXISTS(SELECT 1 FROM accounts a WHERE a.id=chatgpt_accounts.owner AND a.team_id<>chatgpt_accounts.team_id),'team',team_id,'consented',consented) FROM chatgpt_accounts ORDER BY status='pending' DESC, id),
 'team', (SELECT json_build_object('name',name,'daily',daily,'used',CASE WHEN day=current_date THEN used ELSE 0 END,'tokenDaily',token_daily,'tokens',CASE WHEN day=current_date THEN tokens ELSE 0 END) FROM team WHERE id=1),
 'teams', ARRAY(SELECT json_build_object('id',id,'name',name,'daily',daily,'used',CASE WHEN day=current_date THEN used ELSE 0 END,'tokenDaily',token_daily,'tokens',CASE WHEN day=current_date THEN tokens ELSE 0 END,'defaultKeyDaily',default_key_daily) FROM team ORDER BY id),
 'accounts', ARRAY(SELECT json_build_object('id',id,'name',name,'team',team_id,'role',role,'enabled',enabled,
   'twoFactor',totp_secret IS NOT NULL,'blockedUntil',CASE WHEN blocked_until>now() THEN blocked_until END,
   'sessions',coalesce(active.total,0))
   FROM accounts LEFT JOIN (SELECT account,count(*) AS total FROM sessions WHERE expires>now() GROUP BY account) active
   ON active.account=accounts.id ORDER BY name),
 'providers', ARRAY(SELECT json_build_object('id',id,'name',name,'base',base,'protocol',protocol,'enabled',enabled,'status',status,'owner',(SELECT name FROM accounts WHERE id=providers.owner),'consented',consented,'paused',CASE WHEN blocked_until>now() THEN blocked_until END,
  'diagnostic',diagnostic,'live',EXISTS(SELECT 1 FROM live_providers l WHERE l.id=providers.id),'ownerTeam',(SELECT team_id FROM accounts WHERE id=providers.owner),
  'fault',fault,'faulted',faulted,'moved',EXISTS(SELECT 1 FROM models m JOIN accounts a ON a.id=providers.owner WHERE m.provider=providers.id AND m.team_id<>a.team_id)) FROM providers ORDER BY status='pending' DESC, id DESC),
 'models', ARRAY(SELECT json_build_object('id',m.id,'name',m.name,'provider',p.name,'providerId',m.provider,'team',m.team_id,'upstream',m.upstream,'daily',m.daily,'used',CASE WHEN m.day=current_date THEN m.used ELSE 0 END,'tokenDaily',m.token_daily,'tokens',CASE WHEN m.day=current_date THEN m.tokens ELSE 0 END,'enabled',m.enabled,'balance',m.balance,'available',m.enabled AND EXISTS(SELECT 1 FROM live_routes l WHERE l.model=m.id),
 'fallbacks',ARRAY(SELECT json_build_object('provider',f.provider,'name',fp.name,'upstream',f.upstream) FROM model_fallbacks f JOIN providers fp ON fp.id=f.provider WHERE f.model=m.id ORDER BY f.position)) FROM models m JOIN providers p ON m.provider=p.id ORDER BY m.name),
 'keys', ARRAY(SELECT json_build_object('id',id,'name',name,'daily',daily,'used',CASE WHEN day=current_date THEN used ELSE 0 END,'tokenDaily',token_daily,'tokens',CASE WHEN day=current_date THEN tokens ELSE 0 END,'enabled',enabled,'team',team_id,'account',account,
  'models',CASE WHEN restricted THEN ARRAY(SELECT model FROM key_models WHERE key=api_keys.id ORDER BY model) END) FROM api_keys ORDER BY id DESC),
 'usage', ARRAY(SELECT json_build_object('date',d::date,'count',count(r.id),'errors',count(*) FILTER(WHERE status>=400)) FROM generate_series(current_date-6,current_date,interval '1 day') d LEFT JOIN requests r ON started>=d AND started<d+interval '1 day' GROUP BY d ORDER BY d),
 'logs', ARRAY(SELECT json_build_object('id',r.id::text,'started',started,'name',k.name,'member',k.id,'model',model,'endpoint',endpoint,'status',status,'ms',ms,'detail',detail,'charged',charged,'tokens',r.tokens) FROM requests r JOIN api_keys k ON k.id=r.member ORDER BY r.id DESC LIMIT 100)
)`

func (g *gateway) state(w http.ResponseWriter, r *http.Request) {
	var data json.RawMessage
	if err := g.db.QueryRow(r.Context(), snapshot).Scan(&data); err != nil {
		dbError(w, err)
		return
	}
	version, err := json.Marshal(g.release.Status())
	if err != nil || len(data) < 2 || data[0] != '{' {
		send(w, 200, data)
		return
	}
	// The snapshot is a non-empty JSON object, so prepend the release field.
	send(w, 200, json.RawMessage(append(append([]byte(`{"release":`), version...), append([]byte{','}, data[1:]...)...)))
}
func (g *gateway) models(w http.ResponseWriter, r *http.Request) {
	id := g.member(w, r)
	if id == 0 {
		return
	}
	if !g.active.take(id) {
		lw := &logWriter{ResponseWriter: w}
		fail(lw, 429, "Too many concurrent requests for this key")
		g.logRejected(id, "", "/models", lw, time.Now())
		return
	}
	defer g.active.release(id)
	models, err := g.keyModels(r.Context(), id)
	if err != nil {
		dbError(w, err)
		return
	}
	list := make([]publicModel, 0, len(models))
	for _, m := range models {
		list = append(list, publish(m))
	}
	send(w, 200, map[string]any{"object": "list", "data": list})
}

// publicModel is an OpenAI list entry with the fields OpenRouter adds to it.
// Clients that know them, OpenCode 2 among others, set the model up themselves.
type publicModel struct {
	ID           string        `json:"id"`
	Object       string        `json:"object"`
	Created      int           `json:"created"`
	OwnedBy      string        `json:"owned_by"`
	Endpoint     string        `json:"endpoint"`
	Context      int           `json:"context_length,omitempty"`
	Input        int           `json:"max_input_tokens,omitempty"`
	Output       int           `json:"max_output_tokens,omitempty"`
	Architecture *architecture `json:"architecture,omitempty"`
	Parameters   []string      `json:"supported_parameters,omitempty"`
	Reasoning    *efforts      `json:"reasoning,omitempty"`
}

type efforts struct {
	Supported []string `json:"supported_efforts"`
}

type architecture struct {
	Input  []string `json:"input_modalities"`
	Output []string `json:"output_modalities"`
}

func publish(m keyModel) publicModel {
	p := publicModel{ID: m.Name, Object: "model", OwnedBy: "camarades", Endpoint: "chat/completions"}
	switch m.Protocol {
	case "codex":
		p.Endpoint = "responses"
	case "anthropic":
		p.Endpoint = "messages"
	}
	spec, known := describe(m.Protocol, m.Base, m.Upstream)
	if !chats(m.Protocol, m.Base, m.Upstream) {
		p.Architecture = &architecture{[]string{"text"}, []string{"other"}}
		return p
	}
	if known {
		p.Context, p.Input, p.Output = spec.context, spec.input, spec.output
		p.Architecture = &architecture{[]string{"text"}, []string{"text"}}
		p.Parameters = []string{"max_tokens"}
		if spec.tools {
			p.Parameters = append(p.Parameters, "tools")
		}
		if spec.reasoning {
			p.Parameters = append(p.Parameters, "reasoning", "reasoning_effort")
			p.Reasoning = &efforts{append([]string{}, spec.efforts...)}
		}
	}
	if seesImages(m.Protocol, spec, known) {
		p.Architecture = &architecture{[]string{"text", "image"}, []string{"text"}}
	}
	return p
}

func (g *gateway) me(w http.ResponseWriter, r *http.Request) {
	var data json.RawMessage
	err := g.db.QueryRow(r.Context(), `SELECT json_build_object(
 'name',a.name,'team',json_build_object('name',t.name,'daily',t.daily,'tokenDaily',t.token_daily,'tokens',CASE WHEN t.day=current_date THEN t.tokens ELSE 0 END,'tokensRemaining',CASE WHEN t.token_daily IS NOT NULL THEN greatest(0,t.token_daily-CASE WHEN t.day=current_date THEN t.tokens ELSE 0 END) END,'used',CASE WHEN t.day=current_date THEN t.used ELSE 0 END,
 'remaining',CASE WHEN t.daily IS NOT NULL THEN greatest(0,t.daily-CASE WHEN t.day=current_date THEN t.used ELSE 0 END) END),
 'keys',ARRAY(SELECT json_build_object('name',k.name,'id',k.id,'daily',k.daily,'tokenDaily',k.token_daily,'tokens',CASE WHEN k.day=current_date THEN k.tokens ELSE 0 END,'tokensRemaining',CASE WHEN k.token_daily IS NOT NULL THEN greatest(0,k.token_daily-CASE WHEN k.day=current_date THEN k.tokens ELSE 0 END) END,'used',CASE WHEN k.day=current_date THEN k.used ELSE 0 END,
 'remaining',CASE WHEN k.daily IS NOT NULL THEN greatest(0,k.daily-CASE WHEN k.day=current_date THEN k.used ELSE 0 END) END,
 'models',CASE WHEN k.restricted THEN ARRAY(SELECT m.name FROM key_models x JOIN models m ON m.id=x.model WHERE x.key=k.id ORDER BY m.name) END)
 FROM api_keys k WHERE k.account=a.id AND k.enabled ORDER BY k.id),
 'models',ARRAY(SELECT json_build_object('name',m.name,'daily',m.daily,'tokenDaily',m.token_daily,'tokens',CASE WHEN m.day=current_date THEN m.tokens ELSE 0 END,'tokensRemaining',CASE WHEN m.token_daily IS NOT NULL THEN greatest(0,m.token_daily-CASE WHEN m.day=current_date THEN m.tokens ELSE 0 END) END,'used',CASE WHEN m.day=current_date THEN m.used ELSE 0 END,
 'remaining',CASE WHEN m.daily IS NOT NULL THEN greatest(0,m.daily-CASE WHEN m.day=current_date THEN m.used ELSE 0 END) END)
 FROM models m WHERE m.team_id=t.id AND m.enabled
 AND (EXISTS(SELECT 1 FROM api_keys k WHERE k.account=a.id AND k.enabled AND key_allows(k,m.id)) OR NOT EXISTS(SELECT 1 FROM api_keys k WHERE k.account=a.id AND k.enabled)) AND EXISTS(SELECT 1 FROM live_routes l WHERE l.model=m.id) ORDER BY m.name),
 'offers',json_build_object(
  'gemini',ARRAY(SELECT json_build_object('id',g.id,'name',g.name,'kind',g.kind,'project',g.project,'status',g.status,'enabled',g.enabled,'moved',g.team_id<>a.team_id)
   FROM gemini_accounts g WHERE g.owner=a.id ORDER BY g.id),
  'providers',ARRAY(SELECT json_build_object('id',p.id,'name',p.name,'base',p.base,'protocol',p.protocol,'status',p.status,'enabled',p.enabled,
   'moved',EXISTS(SELECT 1 FROM models m WHERE m.provider=p.id AND m.team_id<>a.team_id),
   'models',ARRAY(SELECT m.name FROM models m WHERE m.provider=p.id ORDER BY m.name)) FROM providers p WHERE p.owner=a.id ORDER BY p.id),
  'chatgpt',ARRAY(SELECT json_build_object('id',c.id,'name',c.name,'status',c.status,'enabled',c.enabled,'moved',c.team_id<>a.team_id) FROM chatgpt_accounts c WHERE c.owner=a.id ORDER BY c.id)))
 FROM sessions s JOIN accounts a ON a.id=s.account JOIN team t ON a.team_id=t.id
 WHERE a.enabled AND s.expires>now() AND s.digest=$1`, digest(sessionToken(r))).Scan(&data)
	if err != nil {
		fail(w, 401, "Invalid login or password")
		return
	}
	g.touch(r.Context(), sessionToken(r))
	send(w, 200, data)
}
