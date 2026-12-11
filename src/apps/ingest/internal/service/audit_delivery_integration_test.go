//go:build integration

package service_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestAuditDeliveryRetriesTheSameCommittedFact(t *testing.T) {
	ctx := t.Context()
	store, err := repository.Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err = store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	rule := repository.RuleWrite{ID: uuid.New(), Name: "Audit delivery", VendorName: "Vendor", ProductName: "Product",
		Definition: json.RawMessage(`{"parser":{"type":"vrl","source":". = {}"},"output_mappings":[{"class_uid":4001,"fields":[]}],"event_contract_version":"v1"}`), Samples: json.RawMessage(`["sample"]`)}
	if _, err = store.SaveRule(ctx, rule, 0, json.RawMessage(`{"request_id":"delivery-test"}`)); err != nil {
		t.Fatal(err)
	}
	facts := make(chan iamclient.AuditEvent, 2)
	replies := make(chan int, 2)
	replies <- http.StatusServiceUnavailable
	replies <- http.StatusNoContent
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var fact iamclient.AuditEvent
		if err := json.NewDecoder(r.Body).Decode(&fact); err != nil {
			t.Error(err)
		}
		facts <- fact
		w.WriteHeader(<-replies)
	}))
	t.Cleanup(upstream.Close)
	iam, err := iamclient.New(upstream.URL, "test-only-service-credential-for-audit-delivery")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(iam.Close)
	outbox := store.AuditOutbox()
	if err = service.DeliverAudit(ctx, outbox, iam); err == nil {
		t.Fatal("temporary failure must leave the fact pending")
	}
	rows, err := outbox.PendingAudit(ctx)
	if err != nil || len(rows) != 1 {
		t.Fatalf("pending after failed delivery = %d, err = %v", len(rows), err)
	}
	if err = service.DeliverAudit(ctx, outbox, iam); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f := <-facts
		if f.EventID != rows[0].ID.String() || f.OccurredAt == nil || !f.OccurredAt.Equal(rows[0].QueuedAt) || f.RequestID != "delivery-test" {
			t.Fatalf("wrong audit identity or time: %+v", f)
		}
	}
	remaining, err := outbox.PendingAudit(ctx)
	if err != nil || len(remaining) != 0 {
		t.Fatalf("pending after acknowledgment = %d, err = %v", len(remaining), err)
	}
}
