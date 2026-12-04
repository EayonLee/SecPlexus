CREATE TABLE IF NOT EXISTS source_records
(
    input_id UUID COMMENT '数据接入 ID',
    received_at DateTime64(3, 'UTC') COMMENT 'UTC 接收时间',
    source_record_id UUID COMMENT '可重试的来源记录 ID',
    expires_at DateTime64(3, 'UTC') COMMENT '原文授权读取截止时间',
    raw_data String COMMENT '保留来源报文的完整原字节',
    size_bytes UInt32 COMMENT '原文字节数'
)
ENGINE = ReplacingMergeTree
PARTITION BY toYYYYMM(received_at)
ORDER BY (input_id, received_at, source_record_id)
TTL toDateTime(expires_at) DELETE;
