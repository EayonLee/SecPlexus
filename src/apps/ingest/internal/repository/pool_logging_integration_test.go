//go:build integration

package repository_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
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

func TestClosedPoolListResponse(t *testing.T) {
	pool := openPool(t)
	pool.Close()
	a := handler.Inputs{Store: repository.NewAdminStore(pool)}
	router := gin.New()
	router.GET("/inputs", a.ListInputs)
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/inputs", nil))
	if w.Code != 503 {
		t.Fatalf("closed pool returned %d", w.Code)
	}
}
