-- These accounts cannot be selected as team API routes.
CREATE TABLE chatgpt_accounts (
 id serial PRIMARY KEY,
 name text UNIQUE NOT NULL,
 sealed bytea NOT NULL,
 limits jsonb,
 checked timestamptz NOT NULL DEFAULT now()
);
