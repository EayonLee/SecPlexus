// Package middleware 管理 Ingest 独有的原文授权与同步读取审计。
package middleware

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	shared "github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// ProtectedRead 在数据库读取之后、向客户端发出任何字节之前完成敏感原文审计。
// read 返回延迟写出函数，以避免审计服务失败时泄漏原文。
func ProtectedRead(iam *iamclient.Client, baseAction, action, target string, read func(*gin.Context) (func(), result.Code)) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx := c.Request.Context()
		id, err := uuid.Parse(c.Param("id"))
		if err != nil || id == uuid.Nil {
			result.Fail(c.Writer, result.CodeInvalidRequest)
			return
		}
		sensitive := action != baseAction
		audit := iamclient.AuditEvent{Action: action, TargetType: target, TargetID: id.String(), RequestID: shared.RequestID(c.Request), Metadata: map[string]any{}}
		if target == "input" {
			rid, err := uuid.Parse(c.Param("record"))
			if err != nil || rid == uuid.Nil {
				result.Fail(c.Writer, result.CodeInvalidRequest)
				return
			}
			audit.Metadata["source_record_id"] = rid.String()
		}
		permissions := []string{baseAction}
		if sensitive {
			permissions = append(permissions, action)
		}
		for _, permission := range permissions {
			d, err := iam.Authorize(ctx, c.Request, permission)
			if err != nil {
				var failure *iamclient.Error
				if errors.As(err, &failure) && (failure.Status == http.StatusForbidden || failure.Status == http.StatusUnauthorized || failure.Status == http.StatusTooManyRequests) {
					audit.Outcome = string(iamclient.AuditOutcomeDenied)
					recordRead(ctx, iam, audit)
					result.Fail(c.Writer, failure.Code)
				} else {
					result.Fail(c.Writer, result.CodeServiceUnavailable)
				}
				return
			}
			if permission == action {
				audit.DecisionID = d.DecisionID
				audit.Metadata["user_id"] = d.Principal.UserID
				audit.Metadata["session_id"] = d.Principal.SessionID
			}
		}
		emit, code := read(c)
		if code != result.CodeOK {
			audit.Outcome = string(iamclient.AuditOutcomeFailure)
			recordRead(ctx, iam, audit)
			result.Fail(c.Writer, code)
			return
		}
		if sensitive {
			audit.Outcome = string(iamclient.AuditOutcomeSuccess)
			if !recordRead(ctx, iam, audit) {
				result.Fail(c.Writer, result.CodeServiceUnavailable)
				return
			}
		}
		emit()
	}
}

func recordRead(ctx context.Context, iam *iamclient.Client, a iamclient.AuditEvent) bool {
	bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if err := iam.RecordAudit(bounded, a); err != nil {
		logging.From(ctx).Error("Could not record audit event", "event", "audit.write_failed", "action", a.Action, "error", logging.Error(err))
		return false
	}
	return true
}
