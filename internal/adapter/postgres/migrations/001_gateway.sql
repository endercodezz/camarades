CREATE TABLE providers (
 id serial PRIMARY KEY, name text UNIQUE NOT NULL, base text NOT NULL,
 protocol text NOT NULL CHECK(protocol IN ('openai','anthropic')),
 secret bytea NOT NULL, enabled boolean NOT NULL DEFAULT true
);
CREATE TABLE models (
 id serial PRIMARY KEY, name text UNIQUE NOT NULL,
 provider integer NOT NULL REFERENCES providers, enabled boolean NOT NULL DEFAULT true
);
CREATE TABLE api_keys (
 id serial PRIMARY KEY, name text NOT NULL, digest bytea UNIQUE NOT NULL,
 daily integer NOT NULL CHECK(daily>0), enabled boolean NOT NULL DEFAULT true,
 used integer NOT NULL DEFAULT 0, day date NOT NULL DEFAULT CURRENT_DATE
);
CREATE TABLE team (
 id boolean PRIMARY KEY DEFAULT true CHECK(id),
 daily integer NOT NULL CHECK(daily>0), used integer NOT NULL DEFAULT 0,
 day date NOT NULL DEFAULT CURRENT_DATE
);
INSERT INTO team(daily) VALUES(1000);
CREATE TABLE requests (
 id bigserial PRIMARY KEY, started timestamptz NOT NULL DEFAULT now(),
 member integer NOT NULL REFERENCES api_keys, model text NOT NULL,
 endpoint text NOT NULL, status integer, ms bigint
);
CREATE INDEX requests_started ON requests(started);
