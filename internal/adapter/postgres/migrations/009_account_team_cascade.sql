-- Moving an account to another team moves its API keys with it.
ALTER TABLE api_keys DROP CONSTRAINT api_keys_account_team_id_fkey;
ALTER TABLE api_keys ADD CONSTRAINT api_keys_account_team_id_fkey
 FOREIGN KEY(account,team_id) REFERENCES accounts(id,team_id) ON UPDATE CASCADE;
