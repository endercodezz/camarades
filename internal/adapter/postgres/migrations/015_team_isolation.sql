-- A member's resource serves only the member's current team. After a move to
-- another team the old team loses it at once; nothing else is changed.
CREATE OR REPLACE VIEW live_chatgpt AS
 SELECT c.* FROM chatgpt_accounts c WHERE c.enabled AND c.status='approved'
 AND (c.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=c.owner AND o.enabled AND o.team_id=c.team_id));
-- Routes that may serve a model now: main provider and backups alike.
CREATE VIEW live_routes AS
 SELECT r.model,r.provider,r.position FROM model_routes r
 JOIN models m ON m.id=r.model JOIN live_providers p ON p.id=r.provider
 WHERE p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.team_id=m.team_id);
