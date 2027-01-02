-- Optional daily token limits next to the request limits. NULL means no limit,
-- so existing teams, models and keys behave as before. Tokens share the day
-- column with the request counter and are counted with or without a limit.
ALTER TABLE team ADD COLUMN token_daily bigint CHECK(token_daily>0), ADD COLUMN tokens bigint NOT NULL DEFAULT 0;
ALTER TABLE models ADD COLUMN token_daily bigint CHECK(token_daily>0), ADD COLUMN tokens bigint NOT NULL DEFAULT 0;
ALTER TABLE api_keys ADD COLUMN token_daily bigint CHECK(token_daily>0), ADD COLUMN tokens bigint NOT NULL DEFAULT 0;
-- NULL means the provider did not report usage.
ALTER TABLE requests ADD COLUMN tokens bigint;
