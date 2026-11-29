package service

import (
	"context"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// ListAuditEvents 读取审计日志。可见范围完全由 iam.audit.read 决定，
// 客户端提交的筛选条件只能收窄结果；分页只向前，避免深 OFFSET。
func (s *Service) ListAuditEvents(ctx context.Context, filter AuditFilter) (repository.AuditPage, error) {
	if _, err := s.Authorize(ctx, iamclient.PermissionIAMAuditRead); err != nil {
		return repository.AuditPage{}, err
	}

	return repository.ListAuditEvents(ctx, s.Store.DB, repository.AuditFilter{
		Actor:   filter.Actor,
		Outcome: filter.Outcome,
		From:    filter.From,
		To:      filter.To,
	}, filter.Limit, filter.Cursor)
}
