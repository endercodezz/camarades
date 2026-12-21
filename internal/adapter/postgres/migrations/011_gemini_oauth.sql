ALTER TABLE providers DROP CONSTRAINT providers_protocol_check;
ALTER TABLE providers ADD CONSTRAINT providers_protocol_check
 CHECK(protocol IN ('openai','anthropic','codex','gemini'));
CREATE UNIQUE INDEX providers_gemini ON providers(protocol) WHERE protocol='gemini';

-- Only the digest of state + PKCE verifier is kept. Starting a new login
-- replaces the previous attempt. Logging out invalidates it immediately.
CREATE TABLE gemini_logins (
 session_digest bytea PRIMARY KEY REFERENCES sessions(digest) ON DELETE CASCADE,
 challenge bytea NOT NULL UNIQUE,
 name text NOT NULL,
 project text NOT NULL,
 team_id integer REFERENCES team,
 consented timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE gemini_accounts (
 id serial PRIMARY KEY,
 name text UNIQUE NOT NULL,
 project text NOT NULL,
 sealed bytea NOT NULL,
 enabled boolean NOT NULL DEFAULT true,
 blocked_until timestamptz,
 owner integer REFERENCES accounts,
 team_id integer REFERENCES team,
 status text NOT NULL CHECK(status IN ('pending','approved','rejected')),
 consented timestamptz NOT NULL,
 CHECK ((owner IS NULL) = (team_id IS NULL))
);
CREATE INDEX gemini_owner ON gemini_accounts(owner);
CREATE VIEW live_gemini AS
 SELECT g.* FROM gemini_accounts g WHERE g.enabled AND g.status='approved'
 AND (g.owner IS NULL OR EXISTS(SELECT 1 FROM accounts a
   WHERE a.id=g.owner AND a.enabled AND a.team_id=g.team_id AND a.role='user'));
