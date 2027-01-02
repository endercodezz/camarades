-- Only the last sanitized result per connection. No request or response data.
ALTER TABLE providers ADD COLUMN diagnostic jsonb;
ALTER TABLE chatgpt_accounts ADD COLUMN diagnostic jsonb;
ALTER TABLE gemini_accounts ADD COLUMN diagnostic jsonb;

UPDATE providers SET diagnostic=jsonb_build_object(
 'kind',CASE WHEN fault=402 THEN 'billing' ELSE 'auth' END,
 'http',fault,'at',faulted)
 WHERE fault IS NOT NULL;
