package handler_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/console/internal/handler"
)

func TestReadinessReportsChangedFailure(t *testing.T) {
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(old)
	var status atomic.Int32
	cli := fakeIAM(t, func(w http.ResponseWriter) { w.WriteHeader(int(status.Load())) })
	s := &handler.Server{IAM: cli}
	for _, code := range []int{403, 503, 503} {
		status.Store(int32(code))
		if get(t, s, "/health/ready").Code != 503 {
			t.Fatal("expected 503")
		}
	}
	if strings.Count(out.String(), `"event":"dependency.unready"`) != 2 || !strings.Contains(out.String(), `"status":503`) {
		t.Fatal(out.String())
	}
}
