SELECT id, name, vendor_name, product_name, description, version, builtin, input_protocol, created_at, updated_at, rule_definition AS "definition: Json<RuleDefinition>", samples
FROM ingest.parsing_rules WHERE id = $1
