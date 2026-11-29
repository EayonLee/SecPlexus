package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func registerInputs(routes gin.IRouter, inputs *handler.Inputs, iam *iamclient.Client) {
	read := middleware.Guard(iam, iamclient.PermissionIngestInputRead, "input", "id")
	collectionRead := middleware.Guard(iam, iamclient.PermissionIngestInputRead, "input", "")
	routes.GET("", collectionRead, inputs.ListInputs)
	routes.GET("/counts-by-parsing-rule", collectionRead, inputs.ParsingRuleInputCounts)
	routes.GET("/:id", read, inputs.ReadInput)
	write := middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestInputWrite, "input", "id")
	routes.POST("", middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestInputWrite, "input", ""), inputs.CreateInput)
	routes.PATCH("/:id", write, inputs.UpdateInput)
	routes.DELETE("/:id", write, inputs.DeleteInput)
}
