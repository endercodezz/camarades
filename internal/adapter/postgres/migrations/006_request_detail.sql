-- Short machine-written reason for the outcome. Never request or response text.
ALTER TABLE requests ADD COLUMN detail text;
-- Rows for requests refused before quotas were charged.
ALTER TABLE requests ADD COLUMN charged boolean NOT NULL DEFAULT true;
