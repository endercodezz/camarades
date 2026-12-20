package app

import (
	"encoding/json"
	"net/http"
)

const snapshot = `SELECT json_build_object(
 'team', (SELECT json_build_object('daily',daily,'used',CASE WHEN day=current_date THEN used ELSE 0 END) FROM team),
 'providers', ARRAY(SELECT json_build_object('id',id,'name',name,'base',base,'protocol',protocol,'enabled',enabled) FROM providers ORDER BY id DESC),
 'models', ARRAY(SELECT json_build_object('id',m.id,'name',m.name,'provider',p.name,'enabled',m.enabled,'available',p.enabled AND m.enabled) FROM models m JOIN providers p ON m.provider=p.id ORDER BY m.name),
 'keys', ARRAY(SELECT json_build_object('id',id,'name',name,'daily',daily,'used',CASE WHEN day=current_date THEN used ELSE 0 END,'enabled',enabled) FROM api_keys ORDER BY id DESC),
 'usage', ARRAY(SELECT json_build_object('date',d::date,'count',count(r.id),'errors',count(*) FILTER(WHERE status>=400)) FROM generate_series(current_date-6,current_date,interval '1 day') d LEFT JOIN requests r ON started>=d AND started<d+interval '1 day' GROUP BY d ORDER BY d),
 'logs', ARRAY(SELECT json_build_object('started',started,'name',k.name,'member',k.id,'model',model,'endpoint',endpoint,'status',status,'ms',ms) FROM requests r JOIN api_keys k ON k.id=r.member ORDER BY r.id DESC LIMIT 100)
)`

func (g *gateway) state(w http.ResponseWriter, r *http.Request) {
	var data json.RawMessage
	if err := g.db.QueryRow(r.Context(), snapshot).Scan(&data); err != nil {
		dbError(w, err)
		return
	}
	send(w, 200, data)
}
func (g *gateway) models(w http.ResponseWriter, r *http.Request) {
	if g.member(w, r) == 0 {
		return
	}
	var data json.RawMessage
	err := g.db.QueryRow(r.Context(), `SELECT json_build_object('object','list','data',ARRAY(
 SELECT json_build_object('id',m.name,'object','model','created',0,'owned_by','camarades')
 FROM models m JOIN providers p ON p.id=m.provider WHERE m.enabled AND p.enabled ORDER BY m.name))`).Scan(&data)
	if err != nil {
		dbError(w, err)
		return
	}
	send(w, 200, data)
}
