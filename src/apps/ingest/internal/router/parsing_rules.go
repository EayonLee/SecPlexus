package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// RegisterParsingRules 在模块的共享 Gin 路由组中注册目录、试算和规则管理。变更审计随业务事务提交。
func RegisterParsingRules(base *gin.RouterGroup, iam *iamclient.Client, store *repository.Store, previews *parsingrule.Previews) {
	h := handler.ParsingRules{Store: store, Previews: previews}
	read := middleware.Guard(iam, iamclient.PermissionIngestParsingRuleRead, "parsing_rule", "id")
	catalog := base.Group("/event-schema", read)
	view := handler.EventSchema()
	catalog.GET("", view)
	catalog.GET("/fields", view)
	catalog.GET("/classes/:class", view)
	rules := base.Group("/parsing-rules")
	rules.Use(middleware.InputBoundary(map[string]int64{rules.BasePath(): 4 << 20, rules.BasePath() + "/:id": 4 << 20, rules.BasePath() + "/preview": 4 << 20}))
	rules.GET("", read, h.List)
	rules.GET("/:id", read, h.Read)
	rules.GET("/:id/preview", read, h.StoredPreview)
	rules.POST("/preview", middleware.Guard(iam, iamclient.PermissionIngestParsingRuleWrite, "parsing_rule", ""), h.Preview)
	write := middleware.GuardWithDurableAudit(iam, iamclient.PermissionIngestParsingRuleWrite, "parsing_rule", "id")
	rules.POST("", write, h.Save)
	rules.PATCH("/:id", write, h.Save)
	rules.DELETE("/:id", write, h.Delete)
}
