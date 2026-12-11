package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func registerInputs(base *gin.RouterGroup, iam *iamclient.Client, h *handler.Inputs) {
	group := base.Group("/inputs", middleware.InputBoundary(nil))
	read := middleware.Guard(iam, iamclient.PermissionIngestInputRead, "input", "id")
	write := middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestInputWrite, "input", "id")
	group.GET("", read, h.List)
	group.GET("/counts-by-parsing-rule", read, h.Counts)
	group.GET("/:id", read, h.Detail)
	group.POST("", write, h.Create)
	group.PATCH("/:id", write, h.Update)
	group.DELETE("/:id", write, h.Delete)
}
