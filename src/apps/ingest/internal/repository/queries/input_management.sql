-- name: ReadInput :one
SELECT i.id, i.name, r.vendor_name AS vendor_name, r.product_name AS product_name,
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id WHERE i.id = sqlc.arg(id);

-- name: LockInput :one
SELECT i.id, i.name, r.vendor_name AS vendor_name, r.product_name AS product_name,
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id WHERE i.id = sqlc.arg(id) FOR UPDATE OF i;

-- name: ListInputs :many
SELECT i.id, i.name, r.vendor_name AS vendor_name, r.product_name AS product_name,
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE (sqlc.narg(rule_id)::uuid IS NULL OR parsing_rule_id = sqlc.narg(rule_id))
  AND (strpos(i.name_normalized, lower(sqlc.arg(search)::text)) > 0
       OR strpos(lower(r.vendor_name), lower(sqlc.arg(search)::text)) > 0
       OR strpos(lower(r.product_name), lower(sqlc.arg(search)::text)) > 0)
  AND (sqlc.narg(protocol)::text IS NULL OR i.protocol = sqlc.narg(protocol))
  AND (sqlc.narg(enabled)::boolean IS NULL OR enabled = sqlc.narg(enabled))
  AND (sqlc.narg(exact_name)::text IS NULL OR i.name_normalized = lower(btrim(sqlc.narg(exact_name))))
  AND (sqlc.narg(port)::text IS NULL OR (i.protocol = 'syslog' AND configuration->>'port' = sqlc.narg(port)))
ORDER BY i.name_normalized, i.id LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: CountInputs :one
SELECT count(*) AS count FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE (sqlc.narg(rule_id)::uuid IS NULL OR parsing_rule_id = sqlc.narg(rule_id))
  AND (strpos(i.name_normalized, lower(sqlc.arg(search)::text)) > 0
       OR strpos(lower(r.vendor_name), lower(sqlc.arg(search)::text)) > 0
       OR strpos(lower(r.product_name), lower(sqlc.arg(search)::text)) > 0)
  AND (sqlc.narg(protocol)::text IS NULL OR i.protocol = sqlc.narg(protocol))
  AND (sqlc.narg(enabled)::boolean IS NULL OR enabled = sqlc.narg(enabled))
  AND (sqlc.narg(exact_name)::text IS NULL OR i.name_normalized = lower(btrim(sqlc.narg(exact_name))))
  AND (sqlc.narg(port)::text IS NULL OR (i.protocol = 'syslog' AND configuration->>'port' = sqlc.narg(port)));

-- name: CountInputsByRule :many
SELECT parsing_rule_id AS rule_id, count(*) AS count
FROM ingest.inputs
WHERE parsing_rule_id IN (SELECT value::uuid FROM jsonb_array_elements_text(sqlc.arg(ids)::jsonb))
GROUP BY parsing_rule_id;

-- name: LockInputRuleVersion :one
SELECT version FROM ingest.parsing_rules
WHERE id = sqlc.arg(id) AND (input_protocol IS NULL OR input_protocol = sqlc.arg(protocol))
FOR SHARE;

-- name: InsertInput :exec
INSERT INTO ingest.inputs(id,name,protocol,parsing_rule_id,configuration,enabled)
VALUES(sqlc.arg(id),sqlc.arg(name),sqlc.arg(protocol),sqlc.narg(rule_id),sqlc.arg(configuration),sqlc.arg(enabled));

-- name: UpdateInput :exec
UPDATE ingest.inputs SET name=sqlc.arg(name), parsing_rule_id=sqlc.narg(rule_id), configuration=sqlc.arg(configuration),
 enabled=sqlc.arg(enabled), revision=revision+1, credential_generation=credential_generation+sqlc.arg(rotation)::bigint, updated_at=now()
WHERE id=sqlc.arg(id);

-- name: DeleteInput :execrows
DELETE FROM ingest.inputs WHERE id=sqlc.arg(id);
