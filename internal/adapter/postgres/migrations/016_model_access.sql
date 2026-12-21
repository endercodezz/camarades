-- A NULL daily limit means the model is unlimited, as for teams and keys.
ALTER TABLE models ALTER COLUMN daily DROP NOT NULL;
-- Spread personal keys over the provider keys of a model instead of always
-- starting with the main one.
ALTER TABLE models ADD COLUMN balance boolean NOT NULL DEFAULT false;
-- A key opens every model of its team unless restricted to a list. The flag is
-- separate from the list: removing the last listed model must not open the rest.
ALTER TABLE api_keys ADD COLUMN restricted boolean NOT NULL DEFAULT false;
CREATE TABLE key_models (
 key integer NOT NULL REFERENCES api_keys ON DELETE CASCADE,
 model integer NOT NULL REFERENCES models ON DELETE CASCADE,
 PRIMARY KEY(key,model)
);
CREATE INDEX key_models_model ON key_models(model);
CREATE FUNCTION key_allows(k api_keys, model integer) RETURNS boolean
 LANGUAGE sql STABLE AS $$
 SELECT NOT k.restricted OR EXISTS(SELECT 1 FROM key_models a WHERE a.key=k.id AND a.model=$2)
$$;
-- The last time the provider refused this key (HTTP 401-403). Never its text.
ALTER TABLE providers ADD COLUMN fault smallint, ADD COLUMN faulted timestamptz;
-- The view lists its columns when created, so it learns the new ones here.
CREATE OR REPLACE VIEW live_providers AS
 SELECT p.* FROM providers p WHERE p.enabled AND p.status='approved'
 AND (p.owner IS NULL OR EXISTS(SELECT 1 FROM accounts o WHERE o.id=p.owner AND o.enabled));
