//go:build integration

package input_test

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestInputManagementCommitsWithAuditAndBinding(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	dsn := testutil.PostgreSQL(t, ctx)
	store, err := repository.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	id := uuid.New()
	version := int64(1)
	if _, err = store.SaveRule(ctx, repository.RuleWrite{ID: id, Name: "golden", VendorName: "vendor", ProductName: "product", Definition: json.RawMessage(`{"parser":{"type":"vrl","source":"."},"event_contract_version":"v1","output_mappings":[{"class_uid":4002,"fields":[]}]}`), Samples: json.RawMessage(`["{}"]`)}, 0, json.RawMessage(`{"request_id":"fixture"}`)); err != nil {
		t.Fatal(err)
	}
	actor := iamclient.ContextWithAudit(ctx, iamclient.AuditEvent{RequestID: uuid.NewString(), DecisionID: uuid.NewString(), TargetType: "input", Action: iamclient.PermissionIngestInputWrite, Outcome: "success", Metadata: map[string]any{"user_id": uuid.NewString(), "session_id": uuid.NewString()}})
	assertCounts := func(inputs, audits int) {
		t.Helper()
		var i, a int
		if err := db.QueryRow(ctx, "SELECT (SELECT count(*) FROM ingest.inputs),(SELECT count(*) FROM ingest.audit_outbox WHERE event->>'target_type'='input')").Scan(&i, &a); err != nil || i != inputs || a != audits {
			t.Fatalf("inputs=%d audits=%d; %v", i, a, err)
		}
	}
	stale := int64(2)
	if _, _, err = input.Create(actor, store, "stale", input.Settings{Protocol: enum.InputHTTP}, &id, &stale, nil); !errors.Is(err, repository.ErrRuleBindingChanged) {
		t.Fatal(err)
	}
	if _, token, err := input.Create(ctx, store, "without audit", input.Settings{Protocol: enum.InputHTTP}, &id, &version, nil); err == nil || token != "" {
		t.Fatal("unaudited input creation was accepted")
	}
	assertCounts(0, 0)
	rows := map[enum.InputProtocol]repository.Input{}
	var original string
	for _, cfg := range []input.Settings{{Protocol: enum.InputHTTP}, {Protocol: enum.InputSyslog, Port: 1514}, {Protocol: enum.InputKafka, Topic: "source", Brokers: []string{"kafka.invalid:9092"}, StartPosition: "earliest"}} {
		row, token, e := input.Create(actor, store, "  "+string(cfg.Protocol)+" ", cfg, &id, &version, nil)
		if e != nil {
			t.Fatal(e)
		}
		if !row.Enabled || row.Revision != 1 || row.ParsingRuleID == nil || *row.ParsingRuleID != id || row.Name != string(cfg.Protocol) || row.VendorName.String != "vendor" || row.ProductName.String != "product" {
			t.Fatalf("invalid saved %s settings", cfg.Protocol)
		}
		if cfg.Protocol == enum.InputHTTP {
			if token == "" || strings.Contains(string(row.Configuration), token) {
				t.Fatal("device credential persisted in plaintext or missing")
			}
			original = token
		} else if token != "" {
			t.Fatal("non-HTTP input issued a token")
		}
		rows[cfg.Protocol] = row
	}
	assertCounts(3, 3)
	h := rows[enum.InputHTTP]
	if _, _, err = (input.Change{RuleID: &id, Version: &stale}).Update(actor, store, h.ID); !errors.Is(err, repository.ErrRuleBindingChanged) {
		t.Fatal(err)
	}
	if _, _, err = (input.Change{Rotate: true}).Update(actor, store, rows[enum.InputKafka].ID); !errors.Is(err, input.ErrInvalid) {
		t.Fatal(err)
	}
	if _, _, err = (input.Change{Rotate: true}).Update(ctx, store, h.ID); err == nil {
		t.Fatal("missing audit did not roll back rotation")
	}
	current, err := store.ReadInput(ctx, h.ID)
	if err != nil || current.Revision != 1 || current.CredentialGeneration != 1 {
		t.Fatal("failed mutation changed stored state", err)
	}
	assertCounts(3, 3)
	rotated, token, err := (input.Change{Rotate: true}).Update(actor, store, h.ID)
	digest := sha256.Sum256([]byte(token))
	if err != nil || original == token || token == "" || rotated.CredentialGeneration != 2 || !strings.Contains(string(rotated.Configuration), hex.EncodeToString(digest[:])) {
		t.Fatal("rotation failed", err)
	}
	disabled, _, err := (input.Change{Unbind: true}).Update(actor, store, h.ID)
	if err != nil || disabled.Enabled || disabled.ParsingRuleID != nil || disabled.CredentialGeneration != 2 || disabled.Revision != 3 {
		t.Fatal("unbind failed", err)
	}
	if _, err = store.ActiveHTTPInput(ctx, h.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("disabled device still accessible", err)
	}
	if err = store.DeleteInput(ctx, h.ID); err == nil {
		t.Fatal("delete accepted without audit")
	}
	assertCounts(3, 5)
	if err = store.DeleteInput(actor, h.ID); err != nil {
		t.Fatal(err)
	}
	assertCounts(2, 6)
}
