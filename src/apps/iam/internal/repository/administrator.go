package repository

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/account"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// InitializeAdministrator 在管理锁内完成首次开户。重复启动不会替换账号、角色或密码。
func (s *Store) InitializeAdministrator(ctx context.Context, username, password string) error {
	return s.Transaction(ctx, func(tx *sql.Tx) error {
		if err := LockManagement(ctx, tx, ManagementLock); err != nil {
			return err
		}
		q := queries(tx)
		exists, err := q.AdministratorInitialized(ctx)
		if err != nil || exists {
			return err
		}
		username = strings.TrimSpace(username)
		normalized, err := account.NormalizeUsername(username)
		if err != nil {
			return err
		}
		if err := account.ValidatePassword(password); err != nil {
			return err
		}
		role, err := q.BuiltinRoleID(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("administrator role is missing; run IAM migrate first")
		}
		if err != nil {
			return err
		}
		id := uuid.New()
		if err := InsertUser(ctx, tx, id, username, normalized, username, "", true); err != nil {
			return err
		}
		hash, err := (account.PasswordHasher{}).GenerateHash(password)
		if err != nil {
			return err
		}
		if err := InsertPassword(ctx, tx, id, hash); err != nil {
			return err
		}
		if err := q.EnsureUserRole(ctx, sqlcgen.EnsureUserRoleParams{UserID: id, RoleID: role}); err != nil {
			return err
		}
		return AppendAudit(ctx, tx, Audit{ActorType: enum.ActorTypeDeploymentOperator, Action: "iam.administrator.configure", TargetType: "user", TargetID: &id, RequestID: uuid.NewString()})
	})
}
