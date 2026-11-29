package repository

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/postgresql"
)

// DeliverAudit 发送一批已提交的审计事实，收到确认后才删除待投递记录。
func (s *AdminStore) DeliverAudit(ctx context.Context, send func(context.Context, iamclient.AuditEvent) error) error {
	queries := sqlcgen.New(s.pool)
	queryCtx := postgresql.WithCallerReportedQueryErrors(ctx)
	rows, err := queries.ListAuditOutbox(queryCtx)
	observeOutboxQuery(ctx, &s.outboxRead, "list", err)
	if err != nil {
		return err
	}
	for _, row := range rows {
		var event iamclient.AuditEvent
		if err = json.Unmarshal(row.Event, &event); err == nil {
			occurredAt := row.QueuedAt.UTC()
			event.EventID = row.ID
			event.OccurredAt = &occurredAt
			err = send(ctx, event)
		} else {
			err = iamclient.ErrInvalidAuditEvent
		}
		if errors.Is(err, iamclient.ErrInvalidAuditEvent) {
			markErr := queries.RejectAuditOutbox(queryCtx, row.ID)
			observeOutboxQuery(ctx, &s.outboxReject, "reject", markErr)
			if markErr != nil {
				return markErr
			}
			logging.From(ctx).Warn("Audit event needs review", "event", "audit.delivery_rejected", "audit_id", row.ID, "error", logging.Error(err))
			continue
		}
		if err != nil {
			return err
		}
		// 确认后删除失败或多个进程同时发送时，IAM 仍按同一个事件标识入账一次。
		err = queries.DeleteAuditOutbox(queryCtx, row.ID)
		observeOutboxQuery(ctx, &s.outboxDelete, "delete", err)
		if err != nil {
			return err
		}
	}

	return nil
}

// 同一条 SQL 成功才能确认该操作恢复；SQLSTATE 改变时保留新的故障证据。
func observeOutboxQuery(ctx context.Context, state *logging.DependencyState, operation string, err error) {
	reason := "query_failed"
	var failure *pgconn.PgError
	if errors.As(err, &failure) {
		reason = failure.Code
	} else if errors.Is(err, context.DeadlineExceeded) {
		reason = "timeout"
	}
	state.Observe(ctx, "audit_outbox."+operation, reason, err)
}

// AuditOutboxHealth 只读取索引前 10001 条，避免投递故障反过来拖慢监控。
func (s *AdminStore) AuditOutboxHealth(ctx context.Context) (depth, oldestSeconds int64, err error) {
	bounds, err := sqlcgen.New(s.pool).AuditOutboxHealth(ctx)
	return bounds.Depth, bounds.OldestSeconds, err
}
