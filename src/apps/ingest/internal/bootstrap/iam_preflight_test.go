package bootstrap

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestServeStopsWhenIAMRefusesCatalog(t *testing.T) {
	t.Setenv("SPX_INGEST_IAM_TOKEN", strings.Repeat("t", 32))
	cfg, err := config.Load("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Logging.File = ""
	cfg.Logging.Stdout = true
	iam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }))
	defer iam.Close()
	cfg.IAM.BaseURL = iam.URL
	old := slog.Default()
	defer slog.SetDefault(old)
	if err := Serve(t.Context(), cfg); !errors.Is(err, iamclient.ErrServicePermissions) {
		t.Fatalf("expected startup to reject service permissions, got %v", err)
	}
}

func TestUnverifiedStartupGatesReadinessUntilIAMConfirmsActions(t *testing.T) {
	var status atomic.Int32
	iam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(int(status.Load()))
		if status.Load() == http.StatusOK {
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"keys": ingestActions}})
		}
	}))
	defer iam.Close()
	client, err := iamclient.New(iam.URL, strings.Repeat("s", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	verify := startupPermissionCheck(client)
	status.Store(http.StatusServiceUnavailable)
	if err := verify(t.Context()); err == nil || errors.Is(err, iamclient.ErrServicePermissions) {
		t.Fatalf("temporary outage misclassified: %v", err)
	}
	server := handler.Server{Ready: verify}
	r := gin.New()
	r.GET("/health/ready", server.ReadyHandler)
	for _, phase := range []struct{ upstream, ready int }{{503, 503}, {403, 503}, {200, 200}, {503, 200}} {
		status.Store(int32(phase.upstream))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest("GET", "/health/ready", nil))
		if rec.Code != phase.ready {
			t.Fatalf("upstream=%d, got readiness %d, want %d", phase.upstream, rec.Code, phase.ready)
		}
	}
}
