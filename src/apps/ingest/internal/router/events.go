package router

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/router/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// RegisterEventReads 把事件和来源原文查询挂载至同一监听器，逐项声明基础权限及原文动作。
func RegisterEventReads(base *gin.RouterGroup, iam *iamclient.Client, store *eventstore.Store, observations *observation.Store, catalog *event.Catalog, progress service.ArchiveProgress) {
	h := handler.Events{Reader: service.EventReads{Store: store, Observations: observations, Progress: progress}, Catalog: catalog}
	const eventRead = iamclient.PermissionIngestEventsRead
	base.GET("/events/:id", middleware.ProtectedRead(iam, eventRead, eventRead, "event", h.ReadEvent(false, false)))
	for _, mode := range []struct {
		suffix, action string
		download       bool
	}{{"", iamclient.PermissionIngestEventsReadRaw, false}, {"/download", iamclient.PermissionIngestEventsDownloadRaw, true}} {
		base.GET("/events/:id/raw-data"+mode.suffix, middleware.ProtectedRead(iam, eventRead, mode.action, "event", h.ReadEvent(true, mode.download)))
		base.GET("/inputs/:id/source-records/:record"+mode.suffix, middleware.ProtectedRead(iam, iamclient.PermissionIngestInputRead, mode.action, "input", h.ReadInputRaw(mode.download)))
	}
}
