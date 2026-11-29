package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/router"
	iammiddleware "github.com/EayonLee/SecPlexus/src/apps/iam/internal/router/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Serve 初始化 IAM 运行依赖，并负责 HTTP 服务的启动与关闭。
func Serve(ctx context.Context, cfg config.Config) (outcome error) {
	if err := cfg.ValidateServe(); err != nil {
		return err
	}

	startup, cancelStartup := context.WithTimeout(ctx, 15*time.Second)
	defer cancelStartup()

	pool, err := repository.Open(startup, cfg.PostgreSQL.DSN())
	if err != nil {
		return err
	}

	defer pool.Close()

	store, err := repository.NewStore(pool)
	if err != nil {
		return err
	}

	defer func() { outcome = errors.Join(outcome, store.Close()) }()

	if err = store.VerifySchema(startup); err != nil {
		return err
	}

	if err = store.VerifyPermissionCatalog(startup); err != nil {
		return err
	}

	client, err := openRedis(startup, cfg.Redis)
	if err != nil {
		return err
	}

	defer func() { outcome = errors.Join(outcome, client.Close()) }()

	sessions := authentication.NewSessions(store, cfg)
	security, err := iammiddleware.NewSecurity(cfg)
	if err != nil {
		return err
	}

	limiter, err := authentication.NewLimiter(client, cfg.Auth.LoginIPRate, cfg.Auth.LoginAccountRate)
	if err != nil {
		return err
	}
	var pgState, redisState logging.DependencyState
	slots := make(chan struct{}, 4)
	auth, err := authentication.NewAuthenticator(sessions, limiter, slots)
	if err != nil {
		return err
	}
	server := &handler.Server{
		Auth:      auth,
		Security:  security,
		Limiter:   limiter,
		HashSlots: slots,
		Service: &service.Service{
			Store:    store,
			Sessions: sessions,
			Config:   cfg,
		},
		ReadyCheck: func(ctx context.Context) error {
			err := pool.Ping(ctx)
			pgState.Observe(ctx, "postgresql", "ping", err)
			if err != nil {
				return err
			}

			err = client.Ping(ctx).Err()
			redisState.Observe(ctx, "redis", "ping", err)
			if err != nil {
				return err
			}
			return nil
		},
	}

	httpServer := &http.Server{
		Addr:              cfg.App.Addr(),
		Handler:           router.Handler(server),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       20 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}

	if len(cfg.App.TrustedProxyCIDRs) == 0 {
		// 不是错误，但部署形态很容易踩：反代之后所有请求的来源都是反代地址，
		// 登录限流会退化成全站共用一个桶。启动时提示一次，让运维在日志里看到。
		slog.Info("No trusted proxy configured; client address comes from the direct peer",
			"event", "service.proxy_trust_disabled",
			"hint", "Set SPX_IAM_TRUSTED_PROXY_CIDRS when a reverse proxy forwards client addresses")
	}

	slog.Info("Starting HTTP listener", "event", "service.starting", "addr", cfg.App.Addr())
	if err := httpx.Serve(ctx, httpServer); err != nil {
		logging.From(ctx).Error("Could not stop HTTP server", "event", "service.listener_failed", "error", logging.Error(err))
		return err
	}
	return nil
}
