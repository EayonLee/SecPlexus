package handler

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// PostAuditEvent 接收平台内服务提交的审计事实。
//
// 鉴权用服务凭证而不是用户会话：调用方是受信服务，写的是它刚完成的操作。
// 操作者身份由服务在 metadata 中注明；IAM 不据请求体推断 actor_type，
// 因此这类记录一律记为 system，避免伪造用户身份。
func (s *Server) PostAuditEvent(c *gin.Context) {
	r := c.Request

	if !s.Security.ServiceClient(r, iamclient.PermissionIAMAuditWrite) {
		httpx.Reject(c, authorization.ErrDenied)

		return
	}

	var event iamclient.AuditEvent
	if err := httpx.Bind(c, &event); err != nil {
		httpx.Reject(c, repository.ErrInvalid)

		return
	}

	if err := s.Service.RecordServiceAudit(r.Context(), service.ServiceAuditInput{
		EventID: event.EventID, OccurredAt: event.OccurredAt, Action: event.Action,
		TargetType: event.TargetType, TargetID: event.TargetID, Outcome: event.Outcome,
		Reason: event.Reason, RequestID: event.RequestID, DecisionID: event.DecisionID, Metadata: event.Metadata,
	}); err != nil {
		httpx.Reject(c, err)
		return
	}

	c.Status(http.StatusNoContent)
}
