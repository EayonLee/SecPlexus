-- +goose Up
ALTER TABLE iam.audit_events VALIDATE CONSTRAINT audit_events_target_type_check;

-- +goose Down
-- 验证不改变约束允许的值；前一迁移负责还原定义。
SELECT 1;
