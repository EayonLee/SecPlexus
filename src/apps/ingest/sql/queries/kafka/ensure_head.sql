INSERT INTO ingest.kafka_partition_heads
    (input_id, partition, topic_id, first_offset, prepared_through, prepared_received_at)
VALUES ($1, $2, $3, $4, $4, $5) ON CONFLICT (input_id, partition) DO NOTHING
