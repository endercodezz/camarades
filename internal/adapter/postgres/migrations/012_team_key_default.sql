-- Preserve the previous issue-key form default. NULL means unlimited.
ALTER TABLE team ADD COLUMN default_key_daily integer DEFAULT 100 CHECK (default_key_daily > 0);
