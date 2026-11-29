package repository

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// AuditEvent 是一条审计事实。游标边界就是 OccurredAt 与 ID，服务端自己编码。
type AuditEvent struct {
	ID         uuid.UUID       // 事件标识。
	OccurredAt time.Time       // 审计事实发生时间。
	ActorType  string          // 触发者类型，取值见 enum.ActorType。
	ActorName  *string         // 触发者名称；系统事件为空。
	Action     string          // 稳定动作名，形如 iam.auth.login。
	TargetType string          // 目标类型。
	TargetID   *uuid.UUID      // 目标标识；无具体目标时为空。
	Outcome    string          // 结果，取值见 enum.AuditOutcome。
	ReasonCode *string         // 拒绝或失败原因；成功时为空。
	RequestID  string          // 关联请求标识。
	Metadata   json.RawMessage // 结构化扩展值，大小受限。
}

// AuditFilter 是审计列表的服务端筛选条件；可见范围由 iam.audit.read 决定，没有组织维度。
type AuditFilter struct {
	Actor   string     // 触发者名称模糊匹配；空串表示不筛选。
	Outcome string     // 结果精确匹配；空串表示不筛选。
	From    *time.Time // 起始时刻（含）；nil 表示不限。
	To      *time.Time // 结束时刻（不含）；nil 表示不限。
}

// AuditPage 是审计列表的一页；NextCursor 为空表示没有更早的事件。
type AuditPage struct {
	Items      []AuditEvent // 当前页，按时间倒序。
	NextCursor string       // 下一页游标；空表示已到最早一条。
}

// encodeAuditCursor 把排序键 (occurred_at,id) 编码成不透明游标。
func encodeAuditCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id))
}

// decodeAuditCursor 只接受本服务签发的游标形状；非法值按无效输入拒绝。
func decodeAuditCursor(value string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return time.Time{}, "", ErrInvalid
	}

	at, id, found := strings.Cut(string(raw), "|")
	if !found {
		return time.Time{}, "", ErrInvalid
	}

	parsed, err := time.Parse(time.RFC3339Nano, at)
	// occurred_at 始终由数据库默认值写入，零值游标不是本服务签发过的边界。
	if err != nil || parsed.IsZero() {
		return time.Time{}, "", ErrInvalid
	}

	if _, err = uuid.Parse(id); err != nil {
		return time.Time{}, "", ErrInvalid
	}

	return parsed, id, nil
}

// ListAuditEvents 按筛选条件读取审计，用 (occurred_at,id) 键集分页。
// 审计行数与时间同向增长，OFFSET 深翻会随历史线性变慢，因此只提供向前游标。
func ListAuditEvents(ctx context.Context, db DB, filter AuditFilter, limit int, cursor string) (AuditPage, error) {
	page := AuditPage{Items: []AuditEvent{}}
	params := sqlcgen.ListAuditEventsParams{
		Outcome:   filter.Outcome,
		PageLimit: int32(limit + 1),
	}

	if filter.From != nil {
		params.FromTime = sql.NullTime{Time: filter.From.UTC(), Valid: true}
	}
	if filter.To != nil {
		params.ToTime = sql.NullTime{Time: filter.To.UTC(), Valid: true}
	}

	if filter.Actor != "" {
		params.Actor = likePattern(filter.Actor)
	}

	if cursor != "" {
		at, id, err := decodeAuditCursor(cursor)
		if err != nil {
			return page, err
		}

		params.CursorAt = at
		params.CursorID = id
	}

	rows, err := queries(db).ListAuditEvents(ctx, params)
	if err != nil {
		return page, err
	}

	// 多取一行只用于判断是否还有下一页，返回给客户端的仍是 limit 条。
	boundaries := make([]string, 0, len(rows))
	for _, row := range rows {
		event := AuditEvent{
			ID:         row.ID,
			OccurredAt: row.OccurredAt,
			ActorType:  row.ActorType,
			Action:     row.Action,
			TargetType: row.TargetType,
			TargetID:   row.TargetID,
			Outcome:    row.Outcome,
			RequestID:  row.RequestID,
			Metadata:   row.Metadata,
		}

		if row.ActorName.Valid {
			event.ActorName = &row.ActorName.String
		}

		if row.ReasonCode.Valid {
			event.ReasonCode = &row.ReasonCode.String
		}

		page.Items = append(page.Items, event)
		boundaries = append(boundaries, encodeAuditCursor(row.OccurredAt, row.ID.String()))
	}

	if len(page.Items) > limit {
		page.Items = page.Items[:limit]
		page.NextCursor = boundaries[limit-1]
	}

	return page, nil
}
