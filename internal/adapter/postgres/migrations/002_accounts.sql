ALTER TABLE team DROP COLUMN id;
ALTER TABLE team ADD COLUMN id serial PRIMARY KEY;
ALTER TABLE team ADD COLUMN name text NOT NULL DEFAULT 'Camarades' UNIQUE;

CREATE TABLE accounts(
 id serial PRIMARY KEY, name text NOT NULL UNIQUE,
 team_id integer NOT NULL REFERENCES team,
 role text NOT NULL CHECK(role IN ('admin','user')),
 salt bytea NOT NULL, password_hash bytea NOT NULL,
 enabled boolean NOT NULL DEFAULT true,
 failures integer NOT NULL DEFAULT 0, blocked_until timestamptz,
 UNIQUE(id,team_id)
);
CREATE TABLE sessions(
 digest bytea PRIMARY KEY, account integer NOT NULL REFERENCES accounts,
 expires timestamptz NOT NULL DEFAULT now()+interval '12 hours'
);
ALTER TABLE api_keys ADD COLUMN team_id integer NOT NULL DEFAULT 1 REFERENCES team;
ALTER TABLE api_keys ADD COLUMN account integer;
ALTER TABLE api_keys ADD FOREIGN KEY(account,team_id) REFERENCES accounts(id,team_id);

ALTER TABLE models DROP CONSTRAINT models_name_key;
ALTER TABLE models ADD COLUMN team_id integer NOT NULL DEFAULT 1 REFERENCES team;
ALTER TABLE models ADD UNIQUE(team_id,name);
ALTER TABLE models ADD COLUMN daily integer NOT NULL DEFAULT 1000 CHECK(daily>0);
ALTER TABLE models ADD COLUMN day date NOT NULL DEFAULT current_date;
ALTER TABLE models ADD COLUMN used integer NOT NULL DEFAULT 0;
ALTER TABLE models ADD COLUMN upstream text;
CREATE INDEX keys_account ON api_keys(account);
CREATE INDEX session_expiry ON sessions(expires);
