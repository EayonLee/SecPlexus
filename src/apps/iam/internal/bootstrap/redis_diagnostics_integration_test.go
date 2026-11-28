//go:build integration

package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"net"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	redisconn "github.com/EayonLee/SecPlexus/src/packages/go/redis"
)

func TestRedisStartupDiagnostics(t *testing.T) {
	u, err := url.Parse(os.Getenv("SPX_TEST_REDIS_URL"))
	if err != nil || u.Host == "" {
		t.Fatal("isolated Redis required")
	}
	u.User = url.UserPassword(uuid.NewString(), "private-marker")
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	for _, test := range []struct{ addr, reason string }{{u.String(), "authentication_rejected"}, {"redis://" + server.Addr().String(), "timeout"}} {
		var out bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		client, err := openRedis(ctx, redisconn.Config{URL: test.addr})
		cancel()
		slog.SetDefault(old)
		if client != nil || err == nil {
			t.Fatal("connection should fail")
		}
		if !strings.Contains(err.Error(), test.reason) || !strings.Contains(out.String(), test.reason) || strings.Count(out.String(), "dependency.failed") != 1 || strings.Contains(out.String()+err.Error(), "private-marker") || strings.Contains(out.String()+err.Error(), "redis://") {
			t.Errorf("missing or unsafe %s diagnostic: %s", test.reason, out.String())
		}
	}
}
