package handler

import (
	"slices"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// PermissionCatalog 返回当前服务凭据获准调用的目录动作，用于启动和就绪检查。
func (s *Server) PermissionCatalog(c *gin.Context) {
	actions, ok := s.Security.AllowedActions(c.Request, iamclient.PermissionIAMPermissionsRead)
	if !ok {
		httpx.Reject(c, authorization.ErrDenied)

		return
	}

	catalog := authorization.Catalog()
	keys := make([]string, 0, len(catalog))
	for _, permission := range catalog {
		if slices.Contains(actions, permission.Key) {
			keys = append(keys, permission.Key)
		}
	}

	slices.Sort(keys)
	result.Success(c.Writer, map[string]any{"keys": keys})
}
