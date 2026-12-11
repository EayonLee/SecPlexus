//go:build integration

package testutil

import (
	"context"
	"crypto/tls"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
)

// ClickHouse 保留独占测试库名。先验证身份，再登记仅回收本次数据库的清理动作。
func ClickHouse(t *testing.T) config.ClickHouse {
	t.Helper()
	addr := os.Getenv("SPX_TEST_CLICKHOUSE_URL")
	if addr == "" {
		t.Skip("requires ClickHouse integration endpoint")
	}
	u, err := url.Parse(addr)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" {
		t.Fatal("invalid ClickHouse test URL")
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.ClickHouse{Endpoint: config.Endpoint{Host: u.Hostname(), Port: port}, Database: "spx_test_" + strings.ReplaceAll(uuid.NewString(), "-", ""), TLS: u.Scheme == "https", Timeout: 15 * time.Second}
	if u.User != nil {
		cfg.Username = u.User.Username()
		cfg.Password, _ = u.User.Password()
	}
	opts := &clickhouse.Options{Addr: []string{cfg.Address()}, Protocol: clickhouse.HTTP, Auth: clickhouse.Auth{Database: "default", Username: cfg.Username, Password: cfg.Password}, DialTimeout: cfg.Timeout, ReadTimeout: cfg.Timeout}
	if cfg.TLS {
		opts.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	admin, err := clickhouse.Open(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), cfg.Timeout)
	defer cancel()
	// CREATE 不加 IF NOT EXISTS，确保不能接管碰巧同名的数据库。
	if err = admin.Exec(ctx, "CREATE DATABASE "+cfg.Database); err != nil {
		t.Fatal("could not create isolated ClickHouse database", err)
	}
	t.Cleanup(func() {
		ctx, stop := context.WithTimeout(context.Background(), cfg.Timeout)
		defer stop()
		if err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+cfg.Database); err != nil {
			t.Error(err)
		}
	})
	return cfg
}
