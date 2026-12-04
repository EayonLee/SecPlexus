INSERT INTO ingest.parsing_rules (id, name, vendor_name, product_name, description, rule_definition, samples)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, name, vendor_name, product_name, description, version, builtin, input_protocol, created_at, updated_at, rule_definition AS "definition: Json<RuleDefinition>", samples
