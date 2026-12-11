package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// DeliverAudit 重投相同事实 ID 和发生时间，不在 IAM 网络请求期间占用数据库事务。
func DeliverAudit(ctx context.Context, outbox repository.AuditOutbox, iam *iamclient.Client) error {
	rows, err := outbox.PendingAudit(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		var fact iamclient.AuditEvent
		err = json.Unmarshal(row.Event, &fact)
		if err == nil {
			fact.EventID = row.ID.String()
			utc := row.QueuedAt.UTC()
			fact.OccurredAt = &utc
			err = iam.RecordAudit(ctx, fact)
			if err != nil && !errors.Is(err, iamclient.ErrInvalidAuditEvent) {
				return err
			}
		}
		if err != nil {
			logging.From(ctx).Warn("Audit event needs review", "event", "audit.delivery_rejected", "audit_id", row.ID)
			err = outbox.RejectAudit(ctx, row.ID)
		} else {
			err = outbox.ConfirmAudit(ctx, row.ID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
