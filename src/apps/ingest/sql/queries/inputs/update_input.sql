WITH written AS (
    UPDATE ingest.inputs
    SET name = $2, parsing_rule_id = $3, configuration = $4, enabled = $5,
        revision = revision + 1, credential_generation = credential_generation + $6, updated_at = now()
    WHERE id = $1 RETURNING *
)
SELECT i.id, i.name, r.vendor_name AS "vendor_name?", r.product_name AS "product_name?",
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM written AS i LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
