package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// syncBuiltinRole 保证内置角色存在并持有目录中全部 active 权限。
// 权限只增不删：迁移补齐新增键，移除的键保留原授权。
func syncBuiltinRole(ctx context.Context, tx *sql.Tx) error {
	q := queries(tx)
	id, err := q.ReadBuiltinRoleID(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		id = uuid.New()
		err = q.InsertBuiltinRole(ctx, sqlcgen.InsertBuiltinRoleParams{ID: id, Name: authorization.BuiltinRoleName})
	case err == nil:
		err = q.RenameBuiltinRole(ctx, sqlcgen.RenameBuiltinRoleParams{ID: id, Name: authorization.BuiltinRoleName})
	}
	if err != nil {
		return err
	}
	if err = q.GrantBuiltinPermissions(ctx, id); err != nil {
		return err
	}
	return EnsureBaselineRole(ctx, tx)
}

// EnsureBaselineRole 幂等补齐基线角色及其读取权限。
//
// 权限目录同步后再补齐授权，使新增权限同样生效。
// 基线角色不是 builtin——roles_single_builtin 唯一索引只允许一个内置角色。
func EnsureBaselineRole(ctx context.Context, tx DB) error {
	q := queries(tx)
	if err := q.EnsureBaselineRole(ctx, sqlcgen.EnsureBaselineRoleParams{
		Name: AuthorizationBaselineRoleName, Description: "每个已登录用户自动拥有；由授权流程隐式并入",
	}); err != nil {
		return err
	}
	keys, err := textArray(BaselinePermissionKeys)
	if err != nil {
		return err
	}
	return q.GrantBaselinePermissions(ctx, sqlcgen.GrantBaselinePermissionsParams{RoleName: AuthorizationBaselineRoleName, Keys: keys})
}

// AuthorizationBaselineRoleName 是所有已登录用户共享的基线角色名。
const AuthorizationBaselineRoleName = "authenticated"

// BaselinePermissionKeys 是基线角色授予的权限：只允许读取，写操作必须显式授权。
var BaselinePermissionKeys = []string{
	// 登录即可读取自身的运营授权上下文。
	"console.context.read",
	// 阅读数据接入与解析规则：足以排障，不构成管理能力。
	"ingest.input.read",
	"ingest.parsing_rule.read",
}

// BaselinePermissions 读取基线角色（authenticated）授予的权限键。
//
// 基线角色不放进 builtin：roles_single_builtin 唯一索引只允许一个内置角色。
// 授权流程把这里的权限与用户自身角色权限取并集，"登录即可"因而是数据而非代码分支。
func BaselinePermissions(ctx context.Context, db DB) ([]string, error) {
	return queries(db).ListBaselinePermissions(ctx, AuthorizationBaselineRoleName)
}
