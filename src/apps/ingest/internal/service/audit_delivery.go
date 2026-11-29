package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// AuditDelivery 跟踪 IAM 对审计事件的确认，空队列不能证明 IAM 恢复。
type AuditDelivery struct {
	store    *repository.AdminStore
	iam      *iamclient.Client
	delivery logging.DependencyState
}

// NewAuditDelivery 使用同一仓储和 IAM 客户端跨批次跟踪投递状态。
func NewAuditDelivery(store *repository.AdminStore, iam *iamclient.Client) *AuditDelivery {
	return &AuditDelivery{store: store, iam: iam}
}

// RunBatch 尝试投递一批待确认的审计事实。
func (d *AuditDelivery) RunBatch(ctx context.Context) {
	batch, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// 队列读写由仓储分别记录，IAM 投递结果在此记录。
	_ = d.store.DeliverAudit(batch, func(sendCtx context.Context, fact iamclient.AuditEvent) error {
		err := d.iam.RecordAudit(sendCtx, fact)
		if errors.Is(err, iamclient.ErrInvalidAuditEvent) {
			// 队列保留单条拒绝记录；无效事件不能证明投递已恢复。
			return err
		}
		reason := "iam_request"
		var failure *iamclient.Error
		if errors.As(err, &failure) {
			reason = fmt.Sprintf("iam_%s_%d", failure.Reason, failure.Status)
		}
		d.delivery.Observe(ctx, "audit_delivery", reason, err)
		return err
	})
}
