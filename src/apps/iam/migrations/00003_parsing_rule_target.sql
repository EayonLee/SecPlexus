-- +goose Up
-- Goose 在同一事务内持有表锁。仅在改名期间暂停追加保护，保留审计记录和业务事实。
ALTER TABLE iam.audit_events DROP CONSTRAINT audit_events_target_type_check;
ALTER TABLE iam.audit_events DISABLE TRIGGER audit_events_append_only_bu;
UPDATE iam.audit_events SET target_type = 'parsing_rule' WHERE target_type = 'mapping';
ALTER TABLE iam.audit_events ENABLE TRIGGER audit_events_append_only_bu;
ALTER TABLE iam.audit_events ADD CONSTRAINT audit_events_target_type_check
    CHECK (target_type IN ('user','session','role','platform','input','parsing_rule'));
COMMENT ON COLUMN iam.audit_events.target_type IS '审计目标类别：user 账号、session 会话、role 角色、platform 平台、input 数据接入、parsing_rule 解析规则。';

-- +goose Down
ALTER TABLE iam.audit_events DROP CONSTRAINT audit_events_target_type_check;
ALTER TABLE iam.audit_events DISABLE TRIGGER audit_events_append_only_bu;
UPDATE iam.audit_events SET target_type = 'mapping' WHERE target_type = 'parsing_rule';
ALTER TABLE iam.audit_events ENABLE TRIGGER audit_events_append_only_bu;
ALTER TABLE iam.audit_events ADD CONSTRAINT audit_events_target_type_check
    CHECK (target_type IN ('user','session','role','platform','input','mapping'));
COMMENT ON COLUMN iam.audit_events.target_type IS '审计目标类别，闭集：user 账号、session 会话、role 角色、platform 平台整体、input 数据接入点、mapping 解析映射。';
