-- +goose Up
ALTER TABLE iam.audit_events DROP CONSTRAINT audit_events_target_type_check;
ALTER TABLE iam.audit_events ADD CONSTRAINT audit_events_target_type_check
    CHECK (target_type IN ('user','session','role','platform','input','parsing_rule','event')) NOT VALID;
COMMENT ON COLUMN iam.audit_events.target_type IS '审计目标类别：user 账号、session 会话、role 角色、platform 平台整体、input 数据接入、parsing_rule 解析规则、event 标准事件。';

-- +goose Down
ALTER TABLE iam.audit_events DROP CONSTRAINT audit_events_target_type_check;
ALTER TABLE iam.audit_events ADD CONSTRAINT audit_events_target_type_check
    CHECK (target_type IN ('user','session','role','platform','input','parsing_rule'));
COMMENT ON COLUMN iam.audit_events.target_type IS '审计目标类别：user 账号、session 会话、role 角色、platform 平台整体、input 数据接入、parsing_rule 解析规则。';
