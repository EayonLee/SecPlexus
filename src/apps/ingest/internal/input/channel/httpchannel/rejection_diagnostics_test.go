package httpchannel_test

import (
	"bytes"
	"context"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input/channel/httpchannel"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
)

type canceledLimiter struct{}

func (canceledLimiter) Allow(ctx context.Context, id string) error { return ctx.Err() }

func TestRejectionFloodAndCallerCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var out bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
		defer slog.SetDefault(old)
		r := input.NewMemory()
		r.Replace([]input.Entry{{ID: "conn-1", Protocol: input.ProtocolHTTP, Token: input.DigestToken(testToken)}})
		c := httpchannel.New(r, &fakeLimiter{err: httpchannel.ErrRateLimited}, nil)
		send := func(ctx context.Context) int {
			req := httptest.NewRequest("POST", "/", nil).WithContext(ctx)
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+testToken)
			w := httptest.NewRecorder()
			c.Handle(w, req, "conn-1")
			return w.Code
		}
		for range 1000 {
			if send(t.Context()) != 429 {
				t.Fatal("expected quota refusal")
			}
		}
		time.Sleep(time.Minute)
		synctest.Wait()
		if strings.Count(out.String(), `"event":"ingest.receive_rejected"`) != 1 || strings.Count(out.String(), `"event":"ingest.receive_rejection_summary"`) != 1 || !strings.Contains(out.String(), `"count":1000`) {
			t.Fatal(out.String())
		}
		out.Reset()
		c = httpchannel.New(r, canceledLimiter{}, nil)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		send(ctx)
		if strings.Contains(out.String(), "rate_limiter_unavailable") {
			t.Fatal(out.String())
		}
	})
}
