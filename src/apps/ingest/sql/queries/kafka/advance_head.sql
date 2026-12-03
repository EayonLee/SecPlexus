UPDATE ingest.kafka_partition_heads SET prepared_through = $3, prepared_received_at = $4
WHERE input_id = $1 AND partition = $2
