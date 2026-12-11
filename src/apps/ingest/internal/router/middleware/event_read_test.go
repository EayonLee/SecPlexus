package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	shared "github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

func TestRawReadEmitsBytesOnlyAfterBothDecisionsAndAudit(t *testing.T) {
	for _, tc := range []struct {
		name, deny        string
		auditStatus, want int
		checks            int
	}{{"allowed", "", 204, 200, 2}, {"denied base", iamclient.PermissionIngestEventsRead, 204, 403, 1}, {"denied raw", iamclient.PermissionIngestEventsReadRaw, 204, 403, 2}, {"audit unavailable", "", 503, 503, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			var actions []string
			var facts []iamclient.AuditEvent
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/iam/authorize":
					var in iamclient.AuthorizeRequest
					if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
						t.Error(err)
					}
					actions = append(actions, in.Action)
					if in.Action == tc.deny {
						result.Fail(w, result.CodePermissionDenied)
						return
					}
					result.Success(w, iamclient.CapabilityDecision{Allowed: true, DecisionID: uuid.NewString(), Principal: iamclient.Principal{UserID: uuid.NewString(), SessionID: uuid.NewString()}})
				case "/api/v1/iam/audit-events":
					var a iamclient.AuditEvent
					if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
						t.Error(err)
					}
					facts = append(facts, a)
					w.WriteHeader(tc.auditStatus)
				default:
					http.NotFound(w, r)
				}
			}))
			defer upstream.Close()
			client, err := iamclient.New(upstream.URL, strings.Repeat("a", 32))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			engine := shared.NewEngine()
			engine.GET("/event/:id", ProtectedRead(client, iamclient.PermissionIngestEventsRead, iamclient.PermissionIngestEventsReadRaw, "event", func(c *gin.Context) (func(), result.Code) {
				return func() { c.String(http.StatusOK, "raw secret") }, result.CodeOK
			}))
			id := uuid.NewString()
			w := httptest.NewRecorder()
			engine.ServeHTTP(w, httptest.NewRequest("GET", "/event/"+id, nil))
			wantActions := []string{iamclient.PermissionIngestEventsRead, iamclient.PermissionIngestEventsReadRaw}[:tc.checks]
			if !slices.Equal(actions, wantActions) || len(facts) != 1 || facts[0].TargetID != id || facts[0].Action != iamclient.PermissionIngestEventsReadRaw || w.Code != tc.want || strings.Contains(w.Body.String(), "raw secret") != (tc.want == 200) {
				t.Fatalf("status=%d checks=%v audit=%+v body=%q", w.Code, actions, facts, w.Body.String())
			}
		})
	}
}
