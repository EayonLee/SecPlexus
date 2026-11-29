package handler_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/console/internal/handler"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestHealthSeparatesProcessAndIAMReadiness(t *testing.T) {
	client := fakeIAM(t, func(w http.ResponseWriter) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	server := &handler.Server{IAM: client}

	if code := get(t, server, "/health/live").Code; code != http.StatusOK {
		t.Fatalf("liveness = %d, want 200", code)
	}
	if code := get(t, server, "/health/ready").Code; code != http.StatusServiceUnavailable {
		t.Fatalf("readiness = %d, want 503", code)
	}
}

func TestReadyReportsChangesOnly(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(previous)
	var status atomic.Int32
	client := fakeIAM(t, func(w http.ResponseWriter) {
		w.WriteHeader(int(status.Load()))
		if status.Load() == 200 {
			_, _ = w.Write([]byte(`{"data":{"keys":["console.context.read","iam.audit.write"]}}`))
		}
	})
	server := &handler.Server{IAM: client}
	for _, code := range []int{403, 403, 200, 200} {
		status.Store(int32(code))
		got := get(t, server, "/health/ready")
		if (got.Code == 200) != (code == 200) {
			t.Fatalf("status %d", got.Code)
		}
	}
	for _, attr := range []string{`"event":"dependency.unready"`, `"event":"dependency.recovered"`, `"reason":"upstream_rejected"`} {
		if strings.Count(out.String(), attr) != 1 {
			t.Fatalf("unexpected transition count for %s", attr)
		}
	}
}

func TestReadyClassifiesCatalogFailure(t *testing.T) {
	for _, test := range []struct {
		reason, body string
		status       int
	}{{"transport", "", 0}, {"upstream_rejected", "secret-detail", 403}, {"catalog_drift", `{"data":{"keys":[]}}`, 200}, {"decode_result", "secret-data", 200}} {
		t.Run(test.reason, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Request-ID", upstreamRequestID)
				w.WriteHeader(test.status)
				_, _ = w.Write([]byte(test.body))
			}))
			t.Cleanup(upstream.Close)
			client, err := iamclient.New(upstream.URL, strings.Repeat("x", 32))
			if err != nil {
				t.Fatal(err)
			}
			if test.status == 0 {
				upstream.Close()
			}
			var logs bytes.Buffer
			prior := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(prior)
			if got := get(t, &handler.Server{IAM: client}, "/health/ready"); got.Code != 503 {
				t.Fatalf("unexpected status %d", got.Code)
			}
			if !strings.Contains(logs.String(), `"reason":"`+test.reason+`"`) || strings.Contains(logs.String(), upstreamRequestID) != (test.status != 0) || strings.Contains(logs.String(), "secret-") {
				t.Fatal("wrong catalog evidence")
			}
		})
	}
}
