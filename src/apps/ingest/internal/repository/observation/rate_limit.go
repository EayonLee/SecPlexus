// Package observation 保存 Ingest 的短期运行观测数据。
package observation

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema"
)

// RateLimiter 通过 Redis 令牌桶保护设备接入。
type RateLimiter struct {
	client redis.Scripter
	script *redis.Script
}

// NewRateLimiter 加载权威键模板及共享限流脚本。
func NewRateLimiter(client redis.Scripter) (*RateLimiter, error) {
	script, err := schema.Files.ReadFile("rate-limit.lua")
	if err != nil {
		return nil, err
	}
	return &RateLimiter{client: client, script: redis.NewScript(string(script))}, nil
}

// Allow 原子消耗一个令牌，Redis 不可用时返回错误供接入拒绝推送。
func (limiter *RateLimiter) Allow(ctx context.Context, input uuid.UUID, rate float64, burst int) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	key := rateLimitKey(input)
	value, err := limiter.script.Run(ctx, limiter.client, []string{key}, burst, rate).Int64()
	return value == 1, err
}
