package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Ready 检查真实依赖，不触发迁移或初始化。
func (s *Server) Ready(c *gin.Context) {
	if err := s.ReadyCheck(c.Request.Context()); err != nil {
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return
	}
	result.Success(c.Writer, map[string]bool{"ready": true})
}
