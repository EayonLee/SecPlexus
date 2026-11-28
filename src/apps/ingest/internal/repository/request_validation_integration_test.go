//go:build integration

package repository_test

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestInvalidInputDoesNotBecomeDatabaseFailure(t *testing.T) {
	pool := openPool(t)
	a := handler.Admin{Store: repository.NewAdminStore(pool)}
	g := gin.New()
	g.POST("/inputs", a.CreateInput)
	g.DELETE("/inputs/:id", a.DeleteInput)
	for _, s := range []struct{ method, path, body string }{
		{"POST", "/inputs", `{"protocol":"http","name":"review","parsing_rule_id":"bad-id","expected_rule_version":1}`},
		{"POST", "/inputs", `{"protocol":"http","name":"a\u0000b"}`},
		{"DELETE", "/inputs/urn:uuid:34200f0d-9d7c-40a3-ae92-baabae717507", ""},
	} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(s.method, s.path, strings.NewReader(s.body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(iamclient.ContextWithAudit(req.Context(), iamclient.AuditEvent{Action: "ingest.input.write", TargetType: "input", Outcome: "success", RequestID: "review"}))
		g.ServeHTTP(w, req)
		want := 400
		if s.method == "DELETE" {
			want = 404
		}
		if w.Code != want {
			t.Errorf("%s %s got %d want %d", s.method, s.path, w.Code, want)
		}
	}
}
