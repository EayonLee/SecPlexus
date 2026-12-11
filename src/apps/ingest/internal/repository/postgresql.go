// Package repository 管理 Ingest 的持久化、迁移和事务边界。
package repository

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/postgresql"
)

// Store 通过同一连接池运行生成查询、迁移和业务事务。
type Store struct {
	pool    *pgxpool.Pool
	db      *sql.DB
	queries *sqlcgen.Queries
}

// Open 以共享诊断器和 UTC 会话设置创建并核验 pgx 连接池。
func Open(ctx context.Context, dsn string) (*Store, error) {
	if dsn == "" {
		return nil, errors.New("ingest database URL is required")
	}
	config, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("invalid Ingest database configuration")
	}
	config.ConnConfig.Tracer = postgresql.QueryTracer{}
	config.ConnConfig.RuntimeParams["timezone"] = "UTC"
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, errors.New("could not initialize Ingest database pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		logging.From(ctx).Error("PostgreSQL connection failed", "event", "dependency.failed",
			"dependency", "postgresql", "error", logging.Error(err))
		return nil, errors.New("ingest PostgreSQL unavailable")
	}
	db := stdlib.OpenDBFromPool(pool)
	return &Store{pool: pool, db: db, queries: sqlcgen.New(db)}, nil
}

// Close 先关闭 SQL 适配器，再停止底层连接池。
func (store *Store) Close() {
	_ = store.db.Close()
	store.pool.Close()
}

func (store *Store) transact(ctx context.Context, run func(*sqlcgen.Queries) error) error {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := run(store.queries.WithTx(tx)); err != nil {
		return err
	}
	return tx.Commit()
}

// Ping 供进程就绪检查核验已有数据库连接池。
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }
