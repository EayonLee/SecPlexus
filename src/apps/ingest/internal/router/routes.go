// Package router 将 Ingest 的设备请求和 IAM 管理面分别注册在同一 Gin 引擎。
package router

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Dependencies 在进程启动时一次性组装各资源的依赖。
type Dependencies struct {
	Ready    func(context.Context) error
	Device   *handler.DeviceEvents
	IAM      *iamclient.Client
	Rules    *parsingrule.Previews
	Catalog  *event.Catalog
	Store    *repository.Store
	Events   *eventstore.Store
	Traffic  *observation.Store
	Progress kafka.GroupProgress
}

// Handler 返回所有生产路由；不按依赖是否为空静默省略必需路由。
func Handler(d Dependencies) http.Handler {
	e := middleware.NewEngine()
	registerReadiness(e, d.Ready)
	api := e.Group("/api/v1/ingest")
	registerDevice(api, d.Device)
	registerInputs(api, d.IAM, &handler.Inputs{Store: d.Store, Observations: d.Traffic})
	RegisterParsingRules(api, d.IAM, d.Store, d.Rules)
	RegisterEventReads(api, d.IAM, d.Events, d.Traffic, d.Catalog, d.Progress)
	return e
}

func registerReadiness(e *gin.Engine, check func(context.Context) error) {
	e.GET("/health/ready", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := check(ctx); err != nil {
			result.Fail(c.Writer, result.CodeServiceUnavailable)
			return
		}
		c.Status(http.StatusNoContent)
	})
}
