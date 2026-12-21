-- A model keeps its main provider in models.provider. Backup provider keys
-- follow in position order and stand in while earlier ones are paused after a
-- limit. Each link may name its own upstream model ID.
CREATE TABLE model_fallbacks (
 model integer NOT NULL REFERENCES models ON DELETE CASCADE,
 provider integer NOT NULL REFERENCES providers ON DELETE CASCADE,
 position smallint NOT NULL CHECK(position>0),
 upstream text,
 PRIMARY KEY(model,provider),
 UNIQUE(model,position)
);
CREATE INDEX model_fallbacks_provider ON model_fallbacks(provider);
-- Every provider that can answer for a model, main one first.
CREATE VIEW model_routes AS
 SELECT m.id AS model, m.provider, 0::smallint AS position, m.upstream FROM models m
 UNION ALL
 SELECT f.model, f.provider, f.position, f.upstream FROM model_fallbacks f;
