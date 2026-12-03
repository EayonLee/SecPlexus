SELECT
    source_revision, source_name, vendor_name, product_name, parsing_rule_id,
    parsing_rule_version, parsing_rule_name, rule_definition AS "definition: Json<RuleDefinition>", execution_contract, raw_retention
FROM ingest.kafka_execution_boundaries
WHERE input_id = $1 AND partition = $2 AND first_offset <= $3
ORDER BY first_offset DESC
LIMIT 1
