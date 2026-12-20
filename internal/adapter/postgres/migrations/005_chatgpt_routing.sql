-- ChatGPT accounts become a route only after an administrator publishes a model.
ALTER TABLE providers DROP CONSTRAINT providers_protocol_check;
ALTER TABLE providers ADD CONSTRAINT providers_protocol_check CHECK(protocol IN ('openai','anthropic','codex'));
CREATE UNIQUE INDEX providers_codex ON providers(protocol) WHERE protocol='codex';
ALTER TABLE chatgpt_accounts
 ADD COLUMN enabled boolean NOT NULL DEFAULT true,
 ADD COLUMN blocked_until timestamptz;
INSERT INTO providers(name,base,protocol,secret)
 SELECT 'ChatGPT Codex','https://chatgpt.com/backend-api/codex','codex','' WHERE EXISTS(SELECT 1 FROM chatgpt_accounts)
 ON CONFLICT DO NOTHING;
