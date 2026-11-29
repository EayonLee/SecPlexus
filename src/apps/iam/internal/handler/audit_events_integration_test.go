//go:build integration

package handler_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestServiceAuditKeepsOriginalOccurrenceTime(t *testing.T) {
	f := newFixture(t, func(cfg *config.Config) {
		client := cfg.ServiceClients["console"]
		client.Actions = append(client.Actions, iamclient.PermissionIAMAuditWrite)
		cfg.ServiceClients["console"] = client
	})
	client, err := iamclient.New(f.public.URL, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	occurredAt := time.Now().Add(-2 * time.Hour).Truncate(time.Second).In(time.FixedZone("UTC+8", 8*60*60))
	event := iamclient.AuditEvent{
		EventID: uuid.NewString(), Action: "ingest.input.write", TargetType: "input",
		Outcome: "success", RequestID: "delayed-audit", OccurredAt: &occurredAt,
	}
	ctx := context.Background()
	if err := client.RecordAudit(ctx, event); err != nil {
		t.Fatal(err)
	}
	retryTime := occurredAt.Add(time.Hour)
	event.OccurredAt = &retryTime
	if err := client.RecordAudit(ctx, event); err != nil {
		t.Fatal(err)
	}
	var got time.Time
	var rows int
	if err := f.server.Service.Store.DB.QueryRowContext(ctx,
		"SELECT min(occurred_at), count(*) FROM iam.audit_events WHERE request_id = $1", event.RequestID,
	).Scan(&got, &rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 || !got.Equal(occurredAt) {
		t.Fatalf("audit occurrence = %v (%d rows), want %v (1 row)", got, rows, occurredAt)
	}
}

func TestServiceAuditValidatesCorrelation(t *testing.T) {
	f := newFixture(t, func(cfg *config.Config) {
		client := cfg.ServiceClients["console"]
		client.Actions = append(client.Actions, iamclient.PermissionIAMAuditWrite)
		cfg.ServiceClients["console"] = client
	})
	client, err := iamclient.New(f.public.URL, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, invalid := range []string{"bad-id", uuid.Nil.String()} {
		for _, field := range []string{"target", "decision"} {
			event := iamclient.AuditEvent{TargetType: "event", Action: iamclient.PermissionIngestEventsRead, Outcome: "denied", RequestID: uuid.NewString()}
			if field == "target" {
				event.TargetID = invalid
			} else {
				event.DecisionID = invalid
			}
			if err := client.RecordAudit(t.Context(), event); !errors.Is(err, iamclient.ErrInvalidAuditEvent) {
				t.Fatalf("%s: got %v", field, err)
			}
			var count int
			if err := f.server.Service.Store.DB.QueryRowContext(t.Context(), "SELECT count(*) FROM iam.audit_events WHERE request_id=$1", event.RequestID).Scan(&count); err != nil || count != 0 {
				t.Fatalf("unexpected audit count %d: %v", count, err)
			}
		}
	}

	event := iamclient.AuditEvent{TargetType: "event", TargetID: uuid.NewString(), DecisionID: uuid.NewString(), Action: iamclient.PermissionIngestEventsRead, Outcome: "denied", RequestID: uuid.NewString()}
	if err := client.RecordAudit(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	var target, decision string
	if err := f.server.Service.Store.DB.QueryRowContext(t.Context(), "SELECT target_id, decision_id FROM iam.audit_events WHERE request_id=$1", event.RequestID).Scan(&target, &decision); err != nil {
		t.Fatal(err)
	}
	if target != event.TargetID || decision != event.DecisionID {
		t.Fatal("audit correlation changed in storage")
	}
}
