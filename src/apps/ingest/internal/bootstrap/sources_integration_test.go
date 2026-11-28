//go:build integration

package bootstrap

import (
	"bytes"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
)

func TestSourceReloadTransitions(t *testing.T) {
	// 此测试写实例成员租约，使用整套临时容器，避免干扰共享 Redis 的在线判定。
	if os.Getenv("SPX_TEST_POSTGRESQL_CONTAINER") == "" {
		t.Skip("requires isolated integration runner --docker")
	}
	ctx := t.Context()
	pool := testutil.UnmigratedPool(t)
	if err := repository.Migrate(ctx, pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	opts, err := redis.ParseURL(os.Getenv("SPX_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal("invalid test Redis endpoint")
	}
	client := redis.NewClient(opts)
	defer client.Close()
	r := newSourceRefresher(pool, input.NewMemory(), observation.New(client), func(input.Entry) input.ChannelActivation { return input.ChannelActivation{Online: true} }, time.Second)
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(old)
	load := func() {
		t.Helper()
		if err := r.Load(ctx); err != nil {
			t.Fatal(err)
		}
	}
	load()
	load()
	_, _, err = repository.CreateInput(ctx, pool, repository.CreateInputParams{Name: "owned-source", Protocol: "http"})
	if err != nil {
		t.Fatal(err)
	}
	load()
	load()
	bad := redis.NewClient(opts)
	_ = bad.Close()
	r.observations = observation.New(bad)
	for range 2 {
		if err := r.Load(ctx); err == nil {
			t.Fatal("participation unexpectedly succeeded")
		}
	}
	r.observations = observation.New(client)
	load()
	load()
	for event, want := range map[string]int{"input.loaded": 2, "dependency.unready": 1, "dependency.recovered": 1} {
		if strings.Count(out.String(), event) != want {
			t.Errorf("unexpected %s count", event)
		}
	}
	if !r.registry.Loaded() || !strings.Contains(out.String(), `"reason":"participate"`) {
		t.Error("snapshot or failure stage missing")
	}
}
