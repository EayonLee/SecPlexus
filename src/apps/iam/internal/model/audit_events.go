package model

import (
	"encoding/json"
	"time"
)

// APIAuditEvent 是一条审计事实的 HTTP 投影；游标边界由服务端自己维护。
type APIAuditEvent struct {
	ID         string          `json:"id"`          // 事件标识。
	OccurredAt time.Time       `json:"occurred_at"` // 审计事实发生时间。
	ActorType  string          `json:"actor_type"`  // 触发者类型。
	ActorName  *string         `json:"actor_name"`  // 触发者名称；系统事件为 null。
	Action     string          `json:"action"`      // 稳定动作名。
	TargetType string          `json:"target_type"` // 目标类型。
	TargetID   *string         `json:"target_id"`   // 目标标识；无具体目标为 null。
	Outcome    string          `json:"outcome"`     // 结果。
	ReasonCode *string         `json:"reason_code"` // 拒绝或失败原因；成功为 null。
	RequestID  string          `json:"request_id"`  // 关联请求标识。
	Metadata   json.RawMessage `json:"metadata"`    // 结构化扩展值。
}

// APIAuditPage 是审计的一页；游标只向前，next_cursor 为空表示没有更早的事件。
type APIAuditPage struct {
	Items      []APIAuditEvent `json:"items"`       // 当前页，按时间倒序。
	Limit      int             `json:"limit"`       // 请求的页大小。
	NextCursor string          `json:"next_cursor"` // 下一页游标。
}

// AuditQuery 绑定审计列表的筛选与分页条件。
// 审计只支持向前游标：行数随时间单调增长，OFFSET 深翻会线性变慢。
// 可见范围由服务端的 iam.audit.read 决定，客户端不能指定额外范围。
type AuditQuery struct {
	Limit   int        `form:"limit,default=20" binding:"min=1,max=100"`
	Cursor  string     `form:"cursor" binding:"omitempty,max=128"`
	Actor   string     `form:"actor" binding:"omitempty,max=100"`
	Outcome string     `form:"outcome" binding:"omitempty,oneof=success failure denied"`
	From    *time.Time `form:"from" time_format:"2006-01-02T15:04:05Z07:00"`
	To      *time.Time `form:"to" time_format:"2006-01-02T15:04:05Z07:00"`
}
