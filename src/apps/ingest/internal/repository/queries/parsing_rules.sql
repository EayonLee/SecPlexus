-- name: CreateParsingRule :one
INSERT INTO ingest.parsing_rules (id,name,vendor,product,definition,verification,author_id)
VALUES (gen_random_uuid(),$1,$2,$3,$4,sqlc.narg(verification),sqlc.narg(author_id)) RETURNING *;

-- name: UpdateParsingRule :one
UPDATE ingest.parsing_rules SET name=$2, vendor=$3, product=$4, definition=$5, verification=sqlc.narg(verification),
author_id=sqlc.narg(author_id), version=version+1, updated_at=now()
WHERE id=$1 AND NOT builtin AND version = sqlc.arg(expected_version)::integer RETURNING *;

-- name: ReadParsingRule :one
SELECT * FROM ingest.parsing_rules WHERE id=$1;

-- name: ListParsingRuleRevisions :many
SELECT parsing_rule_id, version, name, vendor, product, recorded_at, verification, author_id
FROM ingest.parsing_rule_revisions
WHERE parsing_rule_id=$1 AND (sqlc.narg(before_version)::integer IS NULL OR version < sqlc.narg(before_version))
ORDER BY version DESC
LIMIT sqlc.arg(page_limit);

-- name: ReadParsingRuleRevision :one
SELECT * FROM ingest.parsing_rule_revisions WHERE parsing_rule_id=$1 AND version=$2;

-- name: ListParsingRulePage :many
SELECT id, name, vendor, product, version, builtin, created_at, updated_at,
       coalesce(definition->>'description', '') ::text AS description,
       coalesce(definition#>>'{parse,mode}', '') ::text AS parse_type,
       classes.class_uids,
       count(*) OVER () AS total
FROM ingest.parsing_rules
CROSS JOIN LATERAL (
    SELECT coalesce(nullif(ARRAY(
        SELECT DISTINCT (branch->>'class_uid')::integer
        FROM jsonb_array_elements(
            CASE WHEN jsonb_typeof(definition->'branches') = 'array' THEN definition->'branches' ELSE '[]'::jsonb END
        ) AS branch
        WHERE (branch->>'class_uid')::integer > 0
        ORDER BY 1
    ), ARRAY[]::integer[]), ARRAY[0])::integer[] AS class_uids
) AS classes
WHERE (sqlc.arg(q)::text = '' OR strpos(lower(concat_ws(' ', name, vendor, product, definition->>'description')), lower(sqlc.arg(q))) > 0)
  AND (sqlc.arg(parse_type)::text = '' OR definition#>>'{parse,mode}' = sqlc.arg(parse_type))
  AND (sqlc.narg(class_uid)::integer IS NULL OR sqlc.narg(class_uid) = ANY(classes.class_uids))
  AND (sqlc.narg(builtin)::boolean IS NULL OR builtin = sqlc.narg(builtin))
  AND (coalesce(cardinality(sqlc.arg(ids)::uuid[]), 0) = 0 OR id = ANY(sqlc.arg(ids)::uuid[]))
ORDER BY name_normalized
LIMIT sqlc.arg(page_limit) OFFSET sqlc.arg(page_offset);

-- name: DeleteParsingRule :execrows
DELETE FROM ingest.parsing_rules WHERE id = $1 AND NOT builtin;
