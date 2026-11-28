package redis

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// Open 用配置创建并验证 Redis 连接。
//
// 每个模块都需要同一套超时与失败语义，抽在这里避免各写一份后逐渐分叉。
// 失败时不遗留客户端连接；调用方只负责在成功时关闭。
func Open(ctx context.Context, cfg Config) (*redis.Client, error) {
	options, err := redis.ParseURL(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid Redis connection configuration")
	}

	options.DialTimeout = 3 * time.Second
	options.ReadTimeout = 2 * time.Second
	options.WriteTimeout = 2 * time.Second
	options.PoolTimeout = 3 * time.Second
	options.MaxRetries = -1

	client := redis.NewClient(options)
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()

		reason := "connection_failed"
		var reply redis.Error
		var timeout net.Error
		switch {
		case errors.As(err, &reply):
			code, _, _ := strings.Cut(reply.Error(), " ")
			if code == "NOAUTH" || code == "WRONGPASS" || code == "NOPERM" {
				reason = "authentication_rejected"
			}
		case errors.As(err, &timeout) && timeout.Timeout():
			reason = "timeout"
		case errors.Is(err, context.Canceled):
			reason = "canceled"
		}
		return nil, &pingError{reason, err}
	}

	return client, nil
}

// pingError 保留驱动错误链，命令行只显示允许公开的阶段和原因。
type pingError struct {
	reason string
	cause  error
}

func (e *pingError) Error() string { return "Redis ping: " + e.reason }
func (e *pingError) Unwrap() error { return e.cause }

func (e *pingError) DiagnosticFields() []slog.Attr {
	return []slog.Attr{slog.String("phase", "ping"), slog.String("failure", e.reason)}
}
