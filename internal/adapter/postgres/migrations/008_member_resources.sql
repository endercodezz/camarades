-- Members may offer their own provider keys and ChatGPT accounts. Each offer
-- records the member's consent and stays unused until an administrator approves it.
ALTER TABLE providers
 ADD COLUMN owner integer REFERENCES accounts,
 ADD COLUMN status text NOT NULL DEFAULT 'approved' CHECK(status IN ('pending','approved','rejected')),
 ADD COLUMN consented timestamptz,
 ADD CHECK(owner IS NULL OR consented IS NOT NULL);
-- A member's ChatGPT account serves only that member's team.
ALTER TABLE chatgpt_accounts
 ADD COLUMN owner integer REFERENCES accounts,
 ADD COLUMN team_id integer REFERENCES team,
 ADD COLUMN status text NOT NULL DEFAULT 'approved' CHECK(status IN ('pending','approved','rejected')),
 ADD COLUMN consented timestamptz,
 ADD CHECK(owner IS NULL OR (consented IS NOT NULL AND team_id IS NOT NULL));
CREATE INDEX providers_owner ON providers(owner);
CREATE INDEX chatgpt_owner ON chatgpt_accounts(owner);
-- Routes use only enabled, approved resources whose owner is still active.
-- SELECT * expands now: recreate both views when a later migration adds columns.
CREATE VIEW live_providers AS
 SELECT p.* FROM providers p WHERE p.enabled AND p.status='approved'
 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.enabled));
CREATE VIEW live_chatgpt AS
 SELECT c.* FROM chatgpt_accounts c WHERE c.enabled AND c.status='approved'
 AND (c.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=c.owner AND o.enabled));
