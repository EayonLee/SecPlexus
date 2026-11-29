-- name: CreateInput :one
INSERT INTO ingest.inputs (id,name,vendor,product,protocol,parsing_rule_id,configuration)
VALUES (gen_random_uuid(),$1,$2,$3,$4,$5,$6) RETURNING *;

-- name: LockInputParsingRuleVersion :one
SELECT version FROM ingest.parsing_rules WHERE id = $1 FOR SHARE;

-- name: UpdateInput :one
UPDATE ingest.inputs SET name = coalesce(sqlc.narg(name),name), vendor = coalesce(sqlc.narg(vendor),vendor),
product = coalesce(sqlc.narg(product),product), enabled = coalesce(sqlc.narg(enabled),enabled),
parsing_rule_id = CASE WHEN sqlc.arg(change_parsing_rule)::boolean THEN sqlc.narg(parsing_rule_id)::uuid ELSE parsing_rule_id END,
configuration = CASE WHEN sqlc.narg(digest)::text IS NULL THEN configuration
                     ELSE jsonb_set(configuration, '{token_sha256}', to_jsonb(sqlc.narg(digest)::text)) END,
revision = revision + 1,
credential_generation = credential_generation + CASE WHEN sqlc.narg(digest)::text IS NULL THEN 0 ELSE 1 END,
updated_at = now()
WHERE id = sqlc.arg(id) AND (sqlc.narg(digest)::text IS NULL OR protocol = 'http') RETURNING *;

-- name: LoadInputs :many
SELECT s.id,s.name,s.vendor,s.product,s.protocol,s.configuration,s.parsing_rule_id,s.revision,s.credential_generation,s.enabled,s.created_at,coalesce(r.version,0)::integer AS parsing_rule_version,r.definition
FROM ingest.inputs s LEFT JOIN ingest.parsing_rules r ON r.id = s.parsing_rule_id ORDER BY s.name;

-- name: ReadInput :one
SELECT sqlc.embed(i), coalesce(r.version,0)::integer AS parsing_rule_version
FROM ingest.inputs i LEFT JOIN ingest.parsing_rules r ON r.id=i.parsing_rule_id WHERE i.id=$1;

-- name: ListInputPage :many
SELECT sqlc.embed(i), coalesce(r.version,0)::integer AS parsing_rule_version, count(*) OVER () AS total
FROM ingest.inputs i LEFT JOIN ingest.parsing_rules r ON r.id=i.parsing_rule_id
WHERE (sqlc.arg(q)::text = '' OR strpos(lower(concat_ws(' ', i.name, i.vendor, i.product)), lower(sqlc.arg(q))) > 0)
  AND (sqlc.arg(protocol)::text = '' OR i.protocol = sqlc.arg(protocol))
  AND (sqlc.narg(enabled)::boolean IS NULL OR i.enabled = sqlc.narg(enabled))
  AND (sqlc.narg(parsing_rule_id)::uuid IS NULL OR i.parsing_rule_id = sqlc.narg(parsing_rule_id))
  AND (sqlc.arg(exact_name)::text = '' OR i.name_normalized = lower(btrim(sqlc.arg(exact_name))))
  AND (sqlc.narg(syslog_port)::text IS NULL OR (i.protocol = 'syslog' AND i.configuration->>'port' = sqlc.narg(syslog_port)))
ORDER BY i.name_normalized
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: ParsingRuleInputCounts :many
SELECT parsing_rule_id, count(*) AS input_count
FROM ingest.inputs WHERE parsing_rule_id = ANY(sqlc.arg(ids)::uuid[])
GROUP BY parsing_rule_id;

-- name: DeleteInput :execrows
DELETE FROM ingest.inputs WHERE id = $1;

-- name: InputExists :one
SELECT EXISTS (SELECT 1 FROM ingest.inputs WHERE id = $1);
