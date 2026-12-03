SELECT i.id, i.name, r.vendor_name AS "vendor_name?", r.product_name AS "product_name?",
    i.protocol, i.parsing_rule_id, i.configuration, i.enabled, i.revision, i.credential_generation, i.created_at, i.updated_at
FROM ingest.inputs AS i
LEFT JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id WHERE i.id = $1 FOR UPDATE OF i
