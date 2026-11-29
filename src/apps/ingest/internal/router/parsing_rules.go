package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func registerParsingRules(routes gin.IRouter, rules *handler.ParsingRules, iam *iamclient.Client) {
	preview := middleware.Guard(iam, iamclient.PermissionIngestParsingRuleWrite, "parsing_rule", "")
	routes.POST("/validate", preview, rules.ValidateParsingRule)
	routes.POST("/extract", preview, rules.ExtractParsingRule)
	read := middleware.Guard(iam, iamclient.PermissionIngestParsingRuleRead, "parsing_rule", "id")
	routes.GET("", middleware.Guard(iam, iamclient.PermissionIngestParsingRuleRead, "parsing_rule", ""), rules.ListParsingRules)
	routes.GET("/:id", read, rules.ReadParsingRule)
	routes.GET("/:id/revisions", read, rules.ListParsingRuleRevisions)
	routes.GET("/:id/revisions/:version", read, rules.ReadParsingRuleRevision)
	write := middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestParsingRuleWrite, "parsing_rule", "id")
	routes.POST("", middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestParsingRuleWrite, "parsing_rule", ""), rules.CreateParsingRule)
	routes.PATCH("/:id", write, rules.UpdateParsingRule)
	routes.POST("/:id/revisions/:version/restore", write, rules.RestoreParsingRuleRevision)
	routes.DELETE("/:id", write, rules.DeleteParsingRule)
}
