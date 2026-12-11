package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
)

func registerDevice(base *gin.RouterGroup, h *handler.DeviceEvents) {
	base.POST("/events/:id", h.Receive)
}
