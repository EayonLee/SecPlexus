package service

import (
	"context"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// ListUsers 校验用户读取权限后读取列表；支持用户名、显示名与邮箱模糊搜索。
func (s *Service) ListUsers(ctx context.Context, limit, offset int, filter repository.UserListFilter) (repository.UserPage, error) {
	if _, err := s.Authorize(ctx, iamclient.PermissionIAMUsersRead); err != nil {
		return repository.UserPage{}, err
	}

	return repository.ListUsers(ctx, s.Store.DB, limit, offset, filter)
}

// GetUser 查询前校验用户读取权限。
func (s *Service) GetUser(ctx context.Context, id string) (repository.UserSummary, error) {
	if _, err := s.Authorize(ctx, iamclient.PermissionIAMUsersRead); err != nil {
		return repository.UserSummary{}, err
	}

	userID, err := uuid.Parse(id)
	if err != nil {
		return repository.UserSummary{}, repository.ErrInvalid
	}

	return repository.GetUser(ctx, s.Store.DB, userID)
}
