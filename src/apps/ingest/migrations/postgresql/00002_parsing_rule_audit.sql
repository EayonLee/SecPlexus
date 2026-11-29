-- +goose Up
COMMENT ON COLUMN ingest.parsing_rules.id IS '解析规则标识';

-- 保留事件 ID、入队时间及既有拒收状态，确保重投仍按原事实去重。
UPDATE ingest.audit_outbox
SET event = jsonb_set(event, '{target_type}', '"parsing_rule"')
WHERE event->>'target_type' = 'mapping';

-- +goose Down
COMMENT ON COLUMN ingest.parsing_rules.id IS '映射标识';
UPDATE ingest.audit_outbox
SET event = jsonb_set(event, '{target_type}', '"mapping"')
WHERE event->>'target_type' = 'parsing_rule';
