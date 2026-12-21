-- A NULL daily limit means the team or API key is unlimited. Usage is still
-- counted, and the other quotas of a request keep applying.
ALTER TABLE team ALTER COLUMN daily DROP NOT NULL;
ALTER TABLE api_keys ALTER COLUMN daily DROP NOT NULL;
