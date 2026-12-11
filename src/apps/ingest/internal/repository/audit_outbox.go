package repository

import (
	"context"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
)

// AuditOutbox 限定投递任务可用的数据库操作。新增事实只能随管理事务入队。
type AuditOutbox interface {
	PendingAudit(context.Context) ([]sqlcgen.PendingAuditRow, error)
	RejectAudit(context.Context, uuid.UUID) error
	ConfirmAudit(context.Context, uuid.UUID) error
}

// AuditOutbox 提供批量读取和逐条确认接口，不持有跨网络调用的事务。
func (store *Store) AuditOutbox() AuditOutbox { return store.queries }
