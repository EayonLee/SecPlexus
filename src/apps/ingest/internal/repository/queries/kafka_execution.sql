-- name: EnsureKafkaHead :exec
INSERT INTO ingest.kafka_partition_heads
    (input_id, partition, topic_id, first_offset, prepared_through, prepared_received_at)
VALUES ($1, $2, $3, $4, $4, $5) ON CONFLICT (input_id, partition) DO NOTHING;

-- name: LockKafkaHead :one
SELECT topic_id, prepared_through, prepared_received_at FROM ingest.kafka_partition_heads
WHERE input_id = $1 AND partition = $2 FOR UPDATE;

-- name: AdvanceKafkaHead :exec
UPDATE ingest.kafka_partition_heads SET prepared_through = $3, prepared_received_at = $4
WHERE input_id = $1 AND partition = $2;

-- name: LockKafkaInput :one
SELECT i.revision, r.id, r.version FROM ingest.inputs AS i JOIN ingest.parsing_rules AS r
    ON i.parsing_rule_id = r.id WHERE i.id = $1 AND i.enabled FOR SHARE OF i, r;

-- name: KafkaBoundaryAtOffset :one
SELECT
    source_revision, source_name, vendor_name, product_name, parsing_rule_id,
    parsing_rule_version, parsing_rule_name, rule_definition, execution_contract, raw_retention
FROM ingest.kafka_execution_boundaries
WHERE input_id = $1 AND partition = $2 AND first_offset <= $3
ORDER BY first_offset DESC
LIMIT 1;

-- name: InsertKafkaBoundary :one
INSERT INTO ingest.kafka_execution_boundaries
    (input_id, partition, first_offset, source_revision, source_name, vendor_name, product_name,
     parsing_rule_id, parsing_rule_version, parsing_rule_name, rule_definition, execution_contract, raw_retention)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, 'rule-v1', $12)
RETURNING source_revision, source_name, vendor_name, product_name, parsing_rule_id,
          parsing_rule_version, parsing_rule_name, rule_definition, execution_contract, raw_retention;

-- name: SocketInputs :many
SELECT i.id, i.name, i.revision, i.configuration, r.id AS rule_id, r.version AS rule_version,
    r.name AS rule_name, r.vendor_name, r.product_name, r.rule_definition, i.created_at
FROM ingest.inputs AS i JOIN ingest.parsing_rules AS r ON i.parsing_rule_id = r.id
WHERE i.enabled AND i.protocol = sqlc.arg(protocol) ORDER BY i.id;
