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
	a := handler.Inputs{Store: repository.NewAdminStore(pool)}
	g := gin.New()
	g.POST("/inputs", a.CreateInput)
	g.DELETE("/inputs/:id", a.DeleteInput)
	for _, s := range []struct{ method, path, body string }{
		{"POST", "/inputs", `{"protocol":"http","name":"review","parsing_rule_id":"bad-id","expected_parsing_rule_version":1}`},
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

func TestRejectedInputPatchPreservesStoredStateAndAudit(t *testing.T) {
	ctx := t.Context()
	pool := openPool(t)
	store := repository.NewAdminStore(pool)
	auditCtx := iamclient.ContextWithAudit(ctx, iamclient.AuditEvent{Action: "ingest.input.write", TargetType: "input", Outcome: "success", RequestID: "patch-contract"})
	created, _, err := store.CreateInput(auditCtx, repository.CreateInputParams{Name: "existing", Protocol: "http"})
	if err != nil {
		t.Fatal(err)
	}
	before, err := store.ReadInput(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	g := gin.New()
	inputs := handler.Inputs{Store: store}
	g.PATCH("/inputs/:id", inputs.UpdateInput)
	for _, payload := range []string{"{}", `{"rotate_token":false}`, `{"expected_parsing_rule_version":1}`, `{"parsing_rule_id":"ef84fefa-4939-4188-b5ad-f41e332622ab"}`, `{"unbind_parsing_rule":true,"parsing_rule_id":"ef84fefa-4939-4188-b5ad-f41e332622ab","expected_parsing_rule_version":1}`} {
		req := httptest.NewRequest("PATCH", "/inputs/"+created.ID, strings.NewReader(payload)).WithContext(auditCtx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		g.ServeHTTP(rec, req)
		if rec.Code != 400 {
			t.Fatalf("patch %s returned %d", payload, rec.Code)
		}
	}
	after, err := store.ReadInput(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	depth, _, err := store.AuditOutboxHealth(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if after.Revision != before.Revision || after.CredentialGeneration != before.CredentialGeneration || after.ParsingRuleID != nil || depth != 1 {
		t.Fatal("rejected patches changed the input or produced a success audit")
	}
}
