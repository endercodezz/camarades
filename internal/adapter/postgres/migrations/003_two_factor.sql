ALTER TABLE accounts
 ADD COLUMN totp_secret bytea,
 ADD COLUMN totp_step bigint NOT NULL DEFAULT -1,
 ADD COLUMN recovery bytea[] NOT NULL DEFAULT '{}';

ALTER TABLE sessions
 ADD COLUMN pending_secret bytea,
 ADD COLUMN pending_until timestamptz;
