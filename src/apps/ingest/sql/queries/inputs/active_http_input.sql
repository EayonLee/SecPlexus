SELECT
    i.id, i.name, r.vendor_name, r.product_name, i.protocol, i.configuration, i.revision,
    r.id AS rule_id, r.version AS rule_version, r.name AS rule_name, r.rule_definition AS "definition: Json<RuleDefinition>", i.created_at
FROM ingest.inputs AS i
JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE i.enabled AND i.protocol = 'http' AND i.id = $1
