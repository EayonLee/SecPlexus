package handler

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/account"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Errors 将 Gin 收集的业务错误在响应及会话提交前统一映射。
func (s *Server) Errors(c *gin.Context) {
	c.Next()
	if len(c.Errors) > 0 && !c.Writer.Written() {
		s.writeError(c.Writer, c.Request, c.Errors.Last().Err)
	}
}

// writeError 将业务错误集中映射为公共注册表中的结果码。
func (s *Server) writeError(w http.ResponseWriter, r *http.Request, err error) {
	code := result.CodeInternalError
	switch {
	case errors.Is(err, authentication.ErrUnavailable), errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled), errors.Is(err, sql.ErrConnDone):
		code = result.CodeServiceUnavailable
	case errors.Is(err, authentication.ErrInvalidCredentials):
		code = result.CodeInvalidCredentials
	case errors.Is(err, account.ErrPasswordMismatch):
		code = result.CodeInvalidCurrentPassword
	case errors.Is(err, repository.ErrUnauthenticated):
		code = result.CodeUnauthenticated
	case errors.Is(err, authorization.ErrRecentAuthRequired):
		code = result.CodeRecentAuthRequired
	case errors.Is(err, authorization.ErrDenied):
		code = result.CodePermissionDenied
	case errors.Is(err, repository.ErrInvalid):
		code = result.CodeInvalidRequest
	case errors.Is(err, repository.ErrUsernameTaken):
		code = result.CodeUsernameTaken
	case errors.Is(err, repository.ErrEmailTaken):
		code = result.CodeEmailTaken
	case errors.Is(err, repository.ErrRoleInUse):
		code = result.CodeRoleInUse
	case errors.Is(err, repository.ErrRoleNameTaken):
		code = result.CodeRoleNameTaken
	case errors.Is(err, repository.ErrBuiltinRoleImmutable):
		code = result.CodeBuiltinRoleImmutable
	case errors.Is(err, repository.ErrConfiguredUserImmutable):
		code = result.CodeConfiguredUserImmutable
	case errors.Is(err, repository.ErrLastSuperAdmin):
		code = result.CodeLastSuperAdmin
	case errors.Is(err, repository.ErrSelfTarget):
		code = result.CodeSelfTargetForbidden
	case errors.Is(err, repository.ErrConflict):
		code = result.CodeConflict
	case errors.Is(err, repository.ErrNotFound), errors.Is(err, sql.ErrNoRows):
		code = result.CodeNotFound
	case errors.Is(err, authentication.ErrRateLimited):
		code = result.CodeRateLimited
		w.Header().Set("Retry-After", "1")
		var limited *authentication.RateLimitError
		if errors.As(err, &limited) {
			w.Header().Set("Retry-After", strconv.FormatInt(limited.RetryAfter, 10))
		}
	default:
		switch repository.SQLState(err) {
		case "08000", "08001", "08003", "08004", "08006", "08007", "08P01", "57P01", "57P02", "57P03":
			code = result.CodeServiceUnavailable
		case "23505", "23503":
			code = result.CodeConflict
		case "23514", "22P02":
			code = result.CodeInvalidRequest
		}
	}

	var network *net.OpError
	if code == result.CodeInternalError && errors.As(err, &network) {
		code = result.CodeServiceUnavailable
	}

	level := slog.LevelWarn
	if code == result.CodeInternalError || code == result.CodeServiceUnavailable {
		level = slog.LevelError
	}
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		// 浏览器导航取消请求属于正常中断，不作为内部故障告警。
		level = slog.LevelDebug
	}
	logging.From(r.Context()).Log(r.Context(), level, "IAM request rejected", "event", "iam.rejected", "code", code, "error", logging.Error(err))

	result.Fail(w, code)
}

// requestID 读取入口生成的关联标识。
func requestID(r *http.Request) string { return middleware.RequestID(r) }
