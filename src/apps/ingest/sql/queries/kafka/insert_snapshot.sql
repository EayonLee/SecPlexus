INSERT INTO ingest.kafka_execution_boundaries
    (input_id, partition, first_offset, source_revision, source_name, vendor_name, product_name,
     parsing_rule_id, parsing_rule_version, parsing_rule_name, rule_definition, execution_contract, raw_retention)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'rule-v1', $12)
RETURNING source_revision, source_name, vendor_name, product_name, parsing_rule_id,
          parsing_rule_version, parsing_rule_name, rule_definition AS "definition: Json<RuleDefinition>", execution_contract, raw_retention
