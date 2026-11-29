package repository

import (
	"context"
	"database/sql"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// syncPermissions 按 IAM 的目录同步权限和内置角色，不改变任何登录凭据。
func (s *Store) syncPermissions(ctx context.Context) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		if err := LockManagement(ctx, tx, ManagementLock); err != nil {
			return err
		}
		if err := syncCatalog(ctx, tx); err != nil {
			return err
		}
		return syncBuiltinRole(ctx, tx)
	})
}

// syncCatalog 以代码中的权限目录为准逐键 upsert：缺失插入、元数据更新、移除的键标记 retired。
func syncCatalog(ctx context.Context, tx *sql.Tx) error {
	q := queries(tx)
	catalog := authorization.Catalog()
	keys := make([]string, 0, len(catalog))
	for _, p := range catalog {
		err := q.SyncPermission(ctx, sqlcgen.SyncPermissionParams{
			PermissionKey: p.Key, Description: p.Description, RiskLevel: p.RiskLevel,
			Delegable: p.Delegable, RequiresRecentAuth: p.RequiresRecentAuth,
		})
		if err != nil {
			return err
		}
		keys = append(keys, p.Key)
	}
	active, err := textArray(keys)
	if err != nil {
		return err
	}
	return q.RetireMissingPermissions(ctx, active)
}
