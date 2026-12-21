-- An OpenCode Console key serves Chat Completions, Responses and Messages from
-- one base URL. Each provider row is one OpenCode account. Accounts of the same
-- plan (base URL) stand in for each other while one is paused after a limit.
ALTER TABLE providers DROP CONSTRAINT providers_protocol_check;
ALTER TABLE providers ADD CONSTRAINT providers_protocol_check CHECK(protocol IN ('openai','anthropic','codex','gemini','opencode'));
ALTER TABLE providers ADD COLUMN blocked_until timestamptz;
-- SELECT * was expanded when the view was created: recreate it with the new column.
CREATE OR REPLACE VIEW live_providers AS
 SELECT p.* FROM providers p WHERE p.enabled AND p.status='approved'
 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.enabled));
