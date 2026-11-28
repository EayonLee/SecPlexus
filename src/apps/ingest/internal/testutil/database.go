//go:build integration

// Package testutil 为 Ingest 集成验证创建仅归测试所有的 PostgreSQL 数据库。
package testutil

import (
	"context"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

// UnmigratedPool 使用提供的 DSN 创建和清理临时库。
func UnmigratedPool(t *testing.T) *pgxpool.Pool {
	t.Helper()

	dsn := os.Getenv("SPX_TEST_POSTGRESQL_URL")
	if dsn == "" {
		t.Skip("SPX_TEST_POSTGRESQL_URL is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("cannot connect to test PostgreSQL administrator")
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })

	name := "spx_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	identifier := pgx.Identifier{name}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE DATABASE "+identifier); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()

		if _, err := admin.Exec(cleanup, "DROP DATABASE "+identifier+" WITH (FORCE)"); err != nil {
			t.Errorf("remove test database: %v", err)
		}
	})

	testURL, err := url.Parse(dsn)
	if err != nil {
		t.Fatal("invalid test PostgreSQL URL")
	}
	testURL.Path = "/" + name
	pool, err := repository.Open(ctx, testURL.String())
	if err != nil {
		t.Fatal("cannot open owned test database")
	}
	t.Cleanup(pool.Close)

	return pool
}
