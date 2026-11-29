package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// Audit 描述需要在事务中记录的审计事件。
// 审计没有组织维度，目标由 target_type/target_id 表达。
type Audit struct {
	EventID    uuid.UUID         // 服务重投时复用的标识；零值由 IAM 生成。
	OccurredAt *time.Time        // 已知的事实发生时间；为空时使用当前事务的数据库时钟。
	ActorID    *uuid.UUID        // 操作者标识，系统事件可为空。
	ActorName  string            // 审计时的操作者名称快照。
	ActorType  enum.ActorType    // 用户、系统或部署操作员，取值见 enum.ActorType。
	Action     string            // 稳定的动作名称。
	TargetType string            // 被操作资源类型。
	TargetID   *uuid.UUID        // 被操作资源标识。
	Outcome    enum.AuditOutcome // 成功、拒绝或失败，取值见 enum.AuditOutcome。
	Reason     string            // 不包含敏感值的原因代码。
	RequestID  string            // 关联本次请求的标识。
	DecisionID *uuid.UUID        // 授权决定标识，可为空。
	Metadata   map[string]any    // 经过筛选的审计扩展字段，编码后不超过 8192 字节。
}

// RecordAudit 登记一个独立的审计事实，由事件 ID 支持幂等重投。
func (s *Store) RecordAudit(ctx context.Context, audit Audit) error {
	return AppendAudit(ctx, s.DB, audit)
}

// AppendAudit 在调用方给出的连接或事务中写入审计事件。
// 需要与业务变更同生共死时必须传事务句柄。
func AppendAudit(ctx context.Context, tx DB, a Audit) error {
	if a.ActorType == "" {
		a.ActorType = enum.ActorTypeUser
	}

	if a.Outcome == "" {
		a.Outcome = enum.AuditOutcomeSuccess
	}

	metadata := a.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}

	data, err := json.Marshal(metadata)
	if err != nil || len(data) > 8192 {
		return ErrInvalid
	}

	if a.EventID == uuid.Nil {
		a.EventID = uuid.New()
	}
	var occurredAt sql.NullTime
	if a.OccurredAt != nil {
		occurredAt = sql.NullTime{Time: a.OccurredAt.UTC(), Valid: true}
	}

	return queries(tx).InsertAuditEvent(ctx, sqlcgen.InsertAuditEventParams{
		ID:         a.EventID,
		ActorType:  string(a.ActorType),
		ActorID:    a.ActorID,
		ActorName:  sql.NullString{String: a.ActorName, Valid: true},
		Action:     a.Action,
		TargetType: a.TargetType,
		TargetID:   a.TargetID,
		Outcome:    string(a.Outcome),
		ReasonCode: sql.NullString{String: a.Reason, Valid: true},
		RequestID:  a.RequestID,
		DecisionID: a.DecisionID,
		Metadata:   data,
		OccurredAt: occurredAt,
	})
}
