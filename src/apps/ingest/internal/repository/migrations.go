package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	migrations "github.com/EayonLee/SecPlexus/src/apps/ingest/migrations/postgresql"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

const (
	migrationTable = "ingest.goose_db_version"
	// Ingest 的迁移锁独立于共享该 PostgreSQL 实例的其他模块。
	migrationLock int64 = 0x535058494e474553
)

// ErrUnmanagedSchema 表示目标模式包含未受本模块迁移账本管理的关系。
var ErrUnmanagedSchema = errors.New("ingest schema contains unmanaged tables; use a fresh isolated database")

// ErrSchemaNotReady 表示必须先在目标数据库应用当前迁移。
var ErrSchemaNotReady = errors.New("ingest database schema is not ready; run migrate")

// Migrate 应用迁移并同步内置规则。
func (store *Store) Migrate(ctx context.Context, rules []BuiltinRule) (err error) {
	started := time.Now()
	defer func() {
		duration := time.Since(started).Milliseconds()
		if err != nil {
			logging.From(ctx).Error("Database migration failed", "event", "migration.failed",
				"duration_ms", duration, "error", logging.Error(err))
			return
		}
		logging.From(ctx).Info("Database migration completed", "event", "migration.completed", "duration_ms", duration)
	}()

	if err := store.CheckMigrationBase(ctx); err != nil {
		return err
	}

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock($1)", migrationLock); err != nil {
		return fmt.Errorf("lock Ingest schema bootstrap: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS ingest"); err != nil {
		return fmt.Errorf("initialize Ingest schema: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	provider, err := migrationProvider(store.db)
	if err != nil {
		return err
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("ingest migration failed: %w", err)
	}

	return store.transact(ctx, func(queries *sqlcgen.Queries) error {
		for _, rule := range rules {
			if err := queries.InstallBuiltinRule(ctx, builtinParams(rule)); err != nil {
				return fmt.Errorf("install Ingest built-in rule: %w", err)
			}
		}
		return nil
	})
}

// CheckMigrationBase 只读判定数据库能否接受 Go Ingest 迁移。
func (store *Store) CheckMigrationBase(ctx context.Context) error {
	// 空模式允许首次启动或中断后重试。未知对象不接管，也不自动删除。
	var unmanaged bool
	if err := store.db.QueryRowContext(ctx, `SELECT to_regclass('ingest.goose_db_version') IS NULL
		AND EXISTS (SELECT FROM pg_catalog.pg_class
			WHERE relnamespace = to_regnamespace('ingest') AND relkind IN ('r','p','v','m','f','S'))`).Scan(&unmanaged); err != nil {
		return fmt.Errorf("check Ingest migration baseline: %w", err)
	}
	if unmanaged {
		return ErrUnmanagedSchema
	}

	return nil
}

// VerifySchema 核对当前版本，不写迁移账本和业务表。
func (store *Store) VerifySchema(ctx context.Context) error {
	var initialized bool
	if err := store.db.QueryRowContext(ctx, "SELECT to_regclass('ingest.goose_db_version') IS NOT NULL").Scan(&initialized); err != nil {
		return fmt.Errorf("check Ingest migration ledger: %w", err)
	}
	if !initialized {
		return ErrSchemaNotReady
	}
	provider, err := migrationProvider(store.db)
	if err != nil {
		return err
	}
	current, expected, err := provider.GetVersions(ctx)
	if err != nil {
		return err
	}
	pending, err := provider.HasPending(ctx)
	if err != nil {
		return err
	}
	if current != expected || pending {
		return fmt.Errorf("%w (database=%d, code=%d)", ErrSchemaNotReady, current, expected)
	}
	return nil
}

func migrationProvider(db *sql.DB) (*goose.Provider, error) {
	store, err := database.NewStore(database.DialectPostgres, migrationTable)
	if err != nil {
		return nil, err
	}
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLock))
	if err != nil {
		return nil, err
	}
	return goose.NewProvider("", db, migrations.Files, goose.WithStore(store),
		goose.WithSessionLocker(locker), goose.WithDisableGlobalRegistry(true))
}
