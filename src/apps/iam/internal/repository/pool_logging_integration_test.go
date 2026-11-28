//go:build integration

package repository_test

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// 经过运行连接池触发失败和慢调用，验证请求号与脱敏边界。
func TestRuntimePoolLogsQueries(t *testing.T) {
	ctx := logging.With(context.Background(), "request_id", "pool-check")
	pool, err := repository.Open(ctx, os.Getenv("SPX_TEST_POSTGRESQL_URL"))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(previous)
	if _, err = pool.Exec(ctx, "SELECT 1 / 0 /* private-marker */"); err == nil {
		t.Fatal("expected division by zero")
	}
	if _, err = pool.Exec(ctx, "SELECT pg_sleep(1.05)"); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"pool-check", "postgresql.failed", "22012", "postgresql.slow"} {
		if !strings.Contains(out.String(), key) {
			t.Fatalf("missing %s", key)
		}
	}
	if strings.Contains(out.String(), "private-marker") {
		t.Fatal("query leaked")
	}
}
