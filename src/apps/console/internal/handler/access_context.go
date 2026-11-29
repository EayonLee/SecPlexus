package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/console/internal/model"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// AccessContext 返回已经 IAM 验证的当前身份上下文。
func (s *Server) AccessContext(c *gin.Context) {
	w := c.Writer
	decision, ok := principal(c)
	if !ok {
		result.Fail(w, result.CodeUnauthenticated)

		return
	}

	result.Success(w, model.AccessContext{
		UserID:     decision.Principal.UserID,
		DecisionID: decision.DecisionID,
	})
}

// principal 从 gin 上下文取出 Guard 写入的会话主体。
//
// 鉴权与审计已在中间件完成，handler 只读取所需信息。
func principal(c *gin.Context) (iamclient.CapabilityDecision, bool) {
	value, exists := c.Get(iamclient.PrincipalKey)
	if !exists {
		return iamclient.CapabilityDecision{}, false
	}

	decision, ok := value.(iamclient.CapabilityDecision)

	return decision, ok
}
