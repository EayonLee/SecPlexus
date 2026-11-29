package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

const ManagementLock int64 = 0x73707869616d

var (
	ErrUnauthenticated = errors.New("authentication required")
	// ErrConflict 表示通用并发冲突；以下错误细分了冲突原因，便于前端给出可操作提示。
	ErrConflict                = errors.New("resource changed or is still in use")
	ErrInvalid                 = errors.New("invalid input")
	ErrNotFound                = errors.New("resource not found")
	ErrRoleInUse               = errors.New("role is still assigned to users")
	ErrRoleNameTaken           = errors.New("role name is already taken")
	ErrBuiltinRoleImmutable    = errors.New("builtin role cannot be modified or deleted")
	ErrConfiguredUserImmutable = errors.New("configured administrator cannot be deleted, disabled or re-passworded")
	// ErrLastSuperAdmin 守住平台底线：任何变更都必须留下至少一名启用中的超级管理员。
	ErrLastSuperAdmin = errors.New("at least one active super administrator is required")
	// ErrSelfTarget 拒绝对当前登录账号的自伤操作，避免会话进行中被自己删除或停用。
	ErrSelfTarget    = errors.New("operation is not allowed on the signed-in account")
	ErrUsernameTaken = errors.New("username is already taken")
	ErrEmailTaken    = errors.New("email is already taken")
)

// Store 持有 IAM 使用的 PostgreSQL 连接池。
type Store struct {
	Pool *pgxpool.Pool // SCS 与迁移检查共用的原生池，由创建者关闭。
	DB   *sql.DB       // 业务查询与事务使用的 database/sql 适配，复用同一池。
}

// NewStore 基于现有连接池创建 database/sql 适配；失败时不接管调用方连接池。
func NewStore(pool *pgxpool.Pool) (*Store, error) {
	return &Store{Pool: pool, DB: stdlib.OpenDBFromPool(pool)}, nil
}

// Close 关闭 database/sql 适配；外部拥有的 pgx 池仍由创建者关闭。
func (s *Store) Close() error { return s.DB.Close() }

// Transaction 在单一事务内执行 change，提交前的任何失败都会回滚。
// 事务句柄按 database/sql 的语义下传，仓库函数与生成查询共用同一条连接。
func (s *Store) Transaction(ctx context.Context, change func(*sql.Tx) error) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}

	// 已经提交后再回滚是空操作，因此这里可以无条件登记。
	defer func() { _ = tx.Rollback() }()

	if err = change(tx); err != nil {
		return err
	}

	return tx.Commit()
}

// VerifySchema 校验迁移版本兼容，不在服务启动时自动改表。
func (s *Store) VerifySchema(ctx context.Context) error {
	current, target, pending, err := schemaState(ctx, s.DB)
	if err != nil || pending || current != target {
		return errors.New("IAM schema version is incompatible; run the matching migration before serving")
	}

	return nil
}
