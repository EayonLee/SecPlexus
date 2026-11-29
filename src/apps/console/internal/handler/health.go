package handler

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Live 报告 Console HTTP 进程可响应。
func (s *Server) Live(c *gin.Context) {
	result.Success(c.Writer, map[string]bool{"live": true})
}

// Ready 核对 Console 的服务凭据能访问 IAM，且依赖的权限已登记。
func (s *Server) Ready(c *gin.Context) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
	defer cancel()

	err := s.IAM.ValidateActions(ctx, iamclient.PermissionConsoleContextRead, iamclient.PermissionIAMAuditWrite)
	reason := "catalog_check_failed"
	var failure *iamclient.Error
	if errors.As(err, &failure) {
		reason = failure.Reason
	}
	s.catalog.Observe(ctx, "iam_permission_catalog", reason, err)
	if err != nil {
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return
	}

	result.Success(c.Writer, map[string]bool{"ready": true})
}
