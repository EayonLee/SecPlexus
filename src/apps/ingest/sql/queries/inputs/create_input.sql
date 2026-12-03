WITH written AS (
    INSERT INTO ingest.inputs (id, name, protocol, parsing_rule_id, configuration, enabled)
    VALUES ($1, $2, $3, $4, $5, $6)
    RETURNING *
)
SELECT i.id, i.name, r.vendor_name AS "vendor_name?", r.product_name AS "product_name?",
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM written AS i LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
