package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
)

func registerEventSchema(routes gin.IRouter, schema *handler.EventSchema) {
	routes.GET("", schema.List)
	routes.GET("/classes/:class_uid", schema.GetClass)
	routes.GET("/fields", schema.Fields)
}
