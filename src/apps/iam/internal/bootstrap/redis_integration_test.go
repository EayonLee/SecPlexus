//go:build integration

package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	redisconn "github.com/EayonLee/SecPlexus/src/packages/go/redis"
)

// TestCacheACLConnection 验证结构化配置确实以指定 ACL 用户认证，而非回落到 default。
func TestCacheACLConnection(t *testing.T) {
	ctx := context.Background()
	options, err := redis.ParseURL(os.Getenv("SPX_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal("需要独立测试 Redis，使用集成测试入口运行")
	}

	admin := redis.NewClient(options)
	t.Cleanup(func() { _ = admin.Close() })
	username := "spx_test_" + uuid.NewString()
	password := "cache @:/?" + uuid.NewString()
	digest := sha256.Sum256([]byte(password))
	if err = admin.Do(ctx, "ACL", "SETUSER", username, "reset", "on", "#"+hex.EncodeToString(digest[:]), "~spx:*", "+@all").Err(); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		if err := admin.Do(ctx, "ACL", "DELUSER", username).Err(); err != nil {
			t.Error("未能删除本次测试创建的 ACL 用户")
		}
	})

	// ACL 用户名和密码中的特殊字符应原样传给 Redis 客户端。
	t.Setenv("SPX_REDIS_TLS", strconv.FormatBool(options.TLSConfig != nil))
	t.Setenv("SPX_REDIS_USER", username)
	t.Setenv("SPX_REDIS_PASSWORD", password)
	host, port, err := net.SplitHostPort(options.Addr)
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("SPX_REDIS_HOST", host)
	t.Setenv("SPX_REDIS_PORT", port)
	t.Setenv("SPX_REDIS_DB", strconv.Itoa(options.DB))
	cfg, err := config.Load("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}

	client, err := openRedis(ctx, cfg.Redis)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = client.Close() })
	actual, err := client.Do(ctx, "ACL", "WHOAMI").Text()
	if err != nil || actual != username {
		t.Fatal("没有使用配置的 ACL 用户")
	}

	cfg.Redis.Password = "incorrect-password"
	if rejected, err := openRedis(ctx, cfg.Redis); err == nil {
		_ = rejected.Close()
		t.Fatal("错误 ACL 密码不应建立连接")
	}
}

func testRedisConnection(t *testing.T, endpoint string) redisconn.Config {
	t.Helper()
	options, err := redis.ParseURL(endpoint)
	if err != nil {
		t.Fatal("invalid test Redis endpoint")
	}
	host, port, err := net.SplitHostPort(options.Addr)
	if err != nil {
		t.Fatal(err)
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	return redisconn.Config{Host: host, Port: n, User: options.Username, Password: options.Password, DB: options.DB, TLS: options.TLSConfig != nil}
}
