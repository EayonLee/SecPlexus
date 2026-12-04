// Package repository 负责 Ingest 自身的数据库连接与迁移。
package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"
	"github.com/pressly/goose/v3/lock"

	migrations "github.com/EayonLee/SecPlexus/src/apps/ingest/migrations/postgresql"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/postgresql"
)

// Open 建立连接池；调用方负责关闭。
func Open(ctx context.Context, dsn string) (*pgxpool.Pool, error) {
	if dsn == "" {
		return nil, errors.New("database URL is required")
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}
	cfg.ConnConfig.Tracer = postgresql.QueryTracer{}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("invalid database configuration")
	}

	if err = pool.Ping(ctx); err != nil {
		pool.Close()
		logging.From(ctx).Error("PostgreSQL connection failed", "event", "dependency.failed", "dependency", "postgresql", "error", logging.Error(err))
		return nil, errors.New("database unavailable")
	}

	return pool, nil
}

// VerifySchema 在常驻进程启动时只读核验当前迁移，避免不同版本同时解释配置。
func VerifySchema(ctx context.Context, pool *pgxpool.Pool) error {
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	ledger, err := database.NewStore(database.DialectPostgres, "ingest.goose_db_version")
	if err != nil {
		return err
	}
	if _, err := ledger.GetMigration(ctx, db, 0); err != nil {
		return errors.New("run the matching migration to initialize the Ingest schema before serving")
	}
	provider, err := goose.NewProvider("", db, migrations.Files, goose.WithStore(ledger), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return fmt.Errorf("read ingest schema version: %w", err)
	}
	if current > target {
		return newerSchemaError(current, target)
	}
	if current < target {
		return errors.New("run the matching migration to update the incompatible Ingest schema before serving")
	}
	pending, err := provider.HasPending(ctx)
	if err != nil || pending {
		return errors.New("missing migrations for the Ingest schema")
	}
	return nil
}

// Migrate 执行未应用的迁移，并把结果记录成一条迁移事件。
func Migrate(ctx context.Context, dsn string) (err error) {
	started := time.Now()
	completed := false

	defer func() {
		if err != nil || !completed {
			logging.From(ctx).Error("Database migration failed", "event", "migration.failed",
				"duration_ms", time.Since(started).Milliseconds(), "error", logging.Error(err))

			return
		}

		logging.From(ctx).Info("Database migration completed", "event", "migration.completed",
			"duration_ms", time.Since(started).Milliseconds())
	}()

	pool, err := Open(ctx, dsn)
	if err != nil {
		return err
	}

	defer pool.Close()

	db := stdlib.OpenDBFromPool(pool)
	defer func() { err = errors.Join(err, db.Close()) }()

	if _, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS ingest"); err != nil {
		return err
	}
	store, err := database.NewStore(database.DialectPostgres, "ingest.goose_db_version")
	if err != nil {
		return err
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider("", db, migrations.Files, goose.WithStore(store),
		goose.WithSessionLocker(locker), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return err
	}
	current, target, err := provider.GetVersions(ctx)
	if err != nil {
		return err
	}
	if current > target {
		ctx = logging.With(ctx, "database_version", current, "source_version", target)
		return newerSchemaError(current, target)
	}
	if _, err = provider.Up(ctx); err != nil {
		var failed *goose.PartialError
		var pgErr *pgconn.PgError
		const duplicateRelation = "42P07"
		if errors.As(err, &failed) && failed.Failed.Source.Version == 1 &&
			errors.As(err, &pgErr) && pgErr.Code == duplicateRelation {
			// 基线事务未提交。保留旧表和账本，由库所有者确认如何恢复。
			ctx = logging.With(ctx, "reason", "baseline_conflict", "migration_version", failed.Failed.Source.Version)
			return fmt.Errorf("Ingest baseline conflicts with existing database objects: check the database and follow the PostgreSQL recovery steps in src/apps/ingest/README.md: %w", err)
		}
		return fmt.Errorf("could not apply migrations: %w", err)
	}

	completed = true

	return nil
}

// newerSchemaError 指向模块级恢复步骤，避免误重建 IAM 共用的数据库。
func newerSchemaError(current, target int64) error {
	return fmt.Errorf("ingest schema version %d exceeds source version %d: use the matching source or follow the PostgreSQL recovery steps in src/apps/ingest/README.md", current, target)
}
