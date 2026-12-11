package router

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
)

func TestReadinessReportsDependencyLoss(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{{nil, 204}, {errors.New("down"), 503}} {
		engine := middleware.NewEngine()
		registerReadiness(engine, func(context.Context) error { return tc.err })
		r := httptest.NewRecorder()
		engine.ServeHTTP(r, httptest.NewRequest("GET", "/health/ready", nil))
		if r.Code != tc.want || r.Header().Get("X-Request-ID") == "" {
			t.Fatalf("ready status %d request id %q", r.Code, r.Header().Get("X-Request-ID"))
		}
	}
}
