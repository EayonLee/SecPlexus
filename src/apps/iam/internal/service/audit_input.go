package service

import (
	"time"
)

// 用例输入只表达业务需要的字段与已解析的取值。
// HTTP 结构留在 handler/model：service 不依赖任何传输协议类型，
// 因此换一种入口（CLI、消息队列）不需要改动业务代码。

// AuditFilter 是审计列表的筛选与分页输入。
// Cursor 为空表示从最新事件开始；Limit 由入口绑定限制上限。
type AuditFilter struct {
	Limit   int
	Cursor  string
	Actor   string
	Outcome string
	From    *time.Time
	To      *time.Time
}

// ServiceAuditInput 是平台服务提交给 IAM 的审计事实。
type ServiceAuditInput struct {
	OccurredAt *time.Time
	EventID    string
	Action     string
	TargetType string
	TargetID   string
	Outcome    string
	Reason     string
	RequestID  string
	DecisionID string
	Metadata   map[string]any
}
