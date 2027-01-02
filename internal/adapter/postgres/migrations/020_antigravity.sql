-- Google accounts of two kinds: Vertex AI with its own OAuth client, and
-- Antigravity subscriptions. Both share consent, approval and team isolation.
ALTER TABLE providers DROP CONSTRAINT providers_protocol_check;
ALTER TABLE providers ADD CONSTRAINT providers_protocol_check
 CHECK(protocol IN ('openai','anthropic','codex','gemini','opencode','antigravity'));
CREATE UNIQUE INDEX providers_antigravity ON providers(protocol) WHERE protocol='antigravity';
ALTER TABLE gemini_accounts ADD COLUMN kind text NOT NULL DEFAULT 'gemini' CHECK(kind IN ('gemini','antigravity'));
-- A subscription has separate limits per model: model ID -> end of its pause.
ALTER TABLE gemini_accounts ADD COLUMN paused_models jsonb NOT NULL DEFAULT '{}';
-- SELECT * was expanded when the view was created: recreate it with the new columns.
CREATE OR REPLACE VIEW live_gemini AS
 SELECT g.* FROM gemini_accounts g WHERE g.enabled AND g.status='approved'
 AND (g.owner IS NULL OR EXISTS(SELECT 1 FROM accounts a
   WHERE a.id=g.owner AND a.enabled AND a.team_id=g.team_id AND a.role='user'));
