//go:build integration

// Package testutil 构建 Ingest 自有的隔离集成测试资源。
package testutil

import (
	"context"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PostgreSQL 为本次用例创建独占数据库，并在用例结束时只回收该库。
func PostgreSQL(t *testing.T, ctx context.Context) string {
	t.Helper()
	dsn := os.Getenv("SPX_TEST_POSTGRESQL_URL")
	if dsn == "" {
		t.Skip("requires an isolated PostgreSQL integration endpoint")
	}
	config, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal("invalid PostgreSQL test configuration")
	}
	admin, err := pgx.ConnectConfig(ctx, config.Copy())
	if err != nil {
		t.Fatal("could not connect to PostgreSQL test endpoint")
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = admin.Close(cleanup)
	})
	config.Database = "spx_test_" + uuid.NewString()
	identifier := pgx.Identifier{config.Database}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+identifier); err != nil {
		t.Fatal("could not create isolated Ingest test database", err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanup, "DROP DATABASE "+identifier+" WITH (FORCE)"); err != nil {
			t.Error("could not remove the owned Ingest test database", err)
		}
	})
	target, err := url.Parse(dsn)
	if err != nil || (target.Scheme != "postgresql" && target.Scheme != "postgres") {
		t.Fatal("PostgreSQL test configuration must be a URL")
	}
	target.Path = "/" + config.Database
	target.RawPath = ""
	return target.String()
}
