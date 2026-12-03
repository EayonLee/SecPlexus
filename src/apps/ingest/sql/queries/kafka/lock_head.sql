SELECT topic_id, prepared_through, prepared_received_at FROM ingest.kafka_partition_heads
WHERE input_id = $1 AND partition = $2 FOR UPDATE
