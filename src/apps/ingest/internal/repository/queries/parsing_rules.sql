-- name: InstallBuiltinRule :exec
INSERT INTO ingest.parsing_rules
    (id, name, vendor_name, product_name, description, rule_definition, samples, builtin, input_protocol)
VALUES (
    sqlc.arg(id), sqlc.arg(name), sqlc.arg(vendor_name), sqlc.arg(product_name), sqlc.narg(description),
    sqlc.arg(rule_definition), ARRAY(SELECT jsonb_array_elements_text(sqlc.arg(samples)::jsonb)),
    true, sqlc.narg(input_protocol)
)
ON CONFLICT (id) DO UPDATE
SET name = EXCLUDED.name,
    vendor_name = EXCLUDED.vendor_name,
    product_name = EXCLUDED.product_name,
    description = EXCLUDED.description,
    rule_definition = EXCLUDED.rule_definition,
    samples = EXCLUDED.samples,
    input_protocol = EXCLUDED.input_protocol,
    version = parsing_rules.version + 1,
    updated_at = now()
WHERE parsing_rules.builtin
  AND (parsing_rules.name, parsing_rules.vendor_name, parsing_rules.product_name, parsing_rules.description,
       parsing_rules.rule_definition, parsing_rules.samples, parsing_rules.input_protocol)
      IS DISTINCT FROM
      (EXCLUDED.name, EXCLUDED.vendor_name, EXCLUDED.product_name, EXCLUDED.description,
       EXCLUDED.rule_definition, EXCLUDED.samples, EXCLUDED.input_protocol);

-- name: GetRule :one
SELECT id, name, vendor_name, product_name, description, version, builtin, input_protocol,
    created_at, updated_at, rule_definition, to_jsonb(samples)::jsonb AS samples
FROM ingest.parsing_rules
WHERE id = sqlc.arg(id);

-- name: CreateRule :exec
INSERT INTO ingest.parsing_rules (id, name, vendor_name, product_name, description, rule_definition, samples)
VALUES (
    sqlc.arg(id), sqlc.arg(name), sqlc.arg(vendor_name), sqlc.arg(product_name), sqlc.narg(description),
    sqlc.arg(rule_definition), ARRAY(SELECT jsonb_array_elements_text(sqlc.arg(samples)::jsonb))
);

-- name: UpdateRule :execrows
UPDATE ingest.parsing_rules SET name=sqlc.arg(name), vendor_name=sqlc.arg(vendor_name), product_name=sqlc.arg(product_name),
 description=sqlc.narg(description), rule_definition=sqlc.arg(rule_definition),
 samples=ARRAY(SELECT jsonb_array_elements_text(sqlc.arg(samples)::jsonb)), version=version+1, updated_at=now()
WHERE id=sqlc.arg(id) AND version=sqlc.arg(version) AND NOT builtin;

-- name: DeleteRule :execrows
DELETE FROM ingest.parsing_rules WHERE id=sqlc.arg(id) AND version=sqlc.arg(version) AND NOT builtin;

-- name: ListRules :many
SELECT id,name,vendor_name,product_name,description,version,builtin,input_protocol,created_at,updated_at,
 to_jsonb(ARRAY(SELECT (mapping->>'class_uid')::bigint FROM jsonb_array_elements(rule_definition->'output_mappings') AS mapping))::jsonb AS event_class_uids
FROM ingest.parsing_rules
WHERE (strpos(name_normalized, lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(vendor_name), lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(product_name), lower(sqlc.arg(search)::text)) > 0)
  AND (NOT sqlc.arg(templates)::boolean OR (builtin AND input_protocol IS NOT NULL))
  AND (sqlc.arg(ids)::text = '' OR id = ANY(string_to_array(sqlc.arg(ids)::text, ',')::uuid[]))
ORDER BY name_normalized,id LIMIT sqlc.arg(page_limit)::int OFFSET sqlc.arg(page_offset)::int;

-- name: CountRules :one
SELECT count(*)
FROM ingest.parsing_rules
WHERE (strpos(name_normalized, lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(vendor_name), lower(sqlc.arg(search)::text)) > 0 OR strpos(lower(product_name), lower(sqlc.arg(search)::text)) > 0)
  AND (NOT sqlc.arg(templates)::boolean OR (builtin AND input_protocol IS NOT NULL))
  AND (sqlc.arg(ids)::text = '' OR id = ANY(string_to_array(sqlc.arg(ids)::text, ',')::uuid[]));
