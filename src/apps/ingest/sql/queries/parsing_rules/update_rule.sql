UPDATE ingest.parsing_rules
SET name = $3, vendor_name = $4, product_name = $5, description = $6,
    rule_definition = $7, samples = $8, version = version + 1, updated_at = now()
WHERE id = $1 AND version = $2 AND NOT builtin
RETURNING id, name, vendor_name, product_name, description, version, builtin, input_protocol, created_at, updated_at, rule_definition AS "definition: Json<RuleDefinition>", samples
