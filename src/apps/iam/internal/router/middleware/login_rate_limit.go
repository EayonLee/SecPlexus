package middleware

import (
	"context"
	"errors"
	"log/slog"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// LoginIPLimit 在凭据绑定前按路由限制登录尝试，并记录拒绝原因。
func LoginIPLimit(limiter *authentication.Limiter, limited func(string) bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !limited(c.FullPath()) {
			c.Next()
			return
		}
		ctx := c.Request.Context()
		if err := limiter.CheckIP(ctx, c.ClientIP()); err != nil {
			level, reason := slog.LevelError, "rate_limiter_unavailable"
			switch {
			case errors.Is(err, authentication.ErrRateLimited):
				level, reason = slog.LevelWarn, "ip_rate_limited"
			case errors.Is(ctx.Err(), context.Canceled):
				level, reason = slog.LevelDebug, "canceled"
			}
			logging.From(ctx).Log(ctx, level, "Authentication request stopped", "event", "auth.login_rejected", "route", c.FullPath(), "reason", reason, "error", logging.Error(err))
			httpx.Reject(c, err)
			return
		}
		c.Next()
	}
}
