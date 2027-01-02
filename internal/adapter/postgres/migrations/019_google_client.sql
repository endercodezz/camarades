CREATE TABLE google_client (
 singleton boolean PRIMARY KEY DEFAULT true CHECK (singleton),
 sealed bytea NOT NULL
);

-- In-flight requests from before this migration have no client binding.
DELETE FROM gemini_logins;
ALTER TABLE gemini_logins ADD COLUMN sealed_client bytea NOT NULL;
