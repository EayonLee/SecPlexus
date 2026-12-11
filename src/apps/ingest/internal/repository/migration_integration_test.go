//go:build integration

package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
)

func TestMigrateInstallsOnlyOneVersionOfBuiltInRules(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.VerifySchema(ctx); !errors.Is(err, ErrSchemaNotReady) {
		t.Fatalf("uninitialized schema = %v", err)
	}
	assets, err := parsingrule.BuiltinRules()
	if err != nil {
		t.Fatal(err)
	}
	builtins := make([]BuiltinRule, 0, len(assets))
	for _, asset := range assets {
		definition, err := json.Marshal(asset.Definition)
		if err != nil {
			t.Fatal(err)
		}
		samples, err := json.Marshal(asset.Samples)
		if err != nil {
			t.Fatal(err)
		}
		builtins = append(builtins, BuiltinRule{
			RuleWrite: RuleWrite{
				ID: uuid.MustParse(asset.ID), Name: asset.Name, VendorName: asset.VendorName,
				ProductName: asset.ProductName, Description: &asset.Description, Definition: definition, Samples: samples,
			},
			Protocol: &asset.Protocol,
		})
	}
	for range 2 {
		if err := store.Migrate(ctx, builtins); err != nil {
			t.Fatal(err)
		}
		if err := store.VerifySchema(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var count, versionOne int
	err = store.db.QueryRowContext(ctx, "SELECT count(*), count(*) FILTER (WHERE version = 1) FROM ingest.parsing_rules WHERE builtin").Scan(&count, &versionOne)
	if err != nil || count != 2 || versionOne != count {
		t.Fatalf("built-in count = %d, initial version = %d, error = %v", count, versionOne, err)
	}
}

func TestCreateRuleCommitsWithAuditOrRollsBack(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	store, err := Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	write := RuleWrite{
		ID: uuid.New(), Name: "Audited rule", VendorName: "Vendor", ProductName: "Product",
		Definition: json.RawMessage(`{"parser":{"type":"vrl","source":". = {}"},"output_mappings":[{"class_uid":4001,"fields":[]}],"event_contract_version":"v1"}`),
		Samples:    json.RawMessage(`["sample"]`),
	}
	if _, err := store.SaveRule(ctx, write, 0, json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing request ID was accepted in durable audit outbox")
	}
	if _, err := store.queries.GetRule(ctx, write.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("rule survived failed audit transaction: %v", err)
	}
	if _, err := store.SaveRule(ctx, write, 0, json.RawMessage(`{"request_id":"ingest-test"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.queries.GetRule(ctx, write.ID); err != nil {
		t.Fatal(err)
	}
	if rows, err := store.queries.PendingAudit(ctx); err != nil || len(rows) != 1 {
		t.Fatalf("durable audit count = %d, error = %v", len(rows), err)
	}
}

func TestVersionedRuleMutation(t *testing.T) {
	ctx := t.Context()
	s, err := Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	audit := json.RawMessage(`{"request_id":"rule-management"}`)
	w := RuleWrite{ID: uuid.New(), Name: "Example", VendorName: "Vendor", ProductName: "Device", Definition: json.RawMessage(`{"parser":{"type":"vrl","source":". = {}"},"output_mappings":[{"class_uid":4001,"fields":[]}],"event_contract_version":"v1"}`), Samples: json.RawMessage(`["one"]`)}
	if _, err = s.SaveRule(ctx, w, 0, audit); err != nil {
		t.Fatal(err)
	}
	w.Name = "Updated"
	if _, err = s.SaveRule(ctx, w, 1, audit); err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteRule(ctx, w.ID, 1, audit); !errors.Is(err, ErrRuleConflict) {
		t.Fatalf("stale delete: %v", err)
	}
	page, total, err := s.ListRules(ctx, RuleFilter{Search: "updated", Limit: 10})
	if err != nil || total != 1 || len(page) != 1 || page[0].Version != 2 {
		t.Fatalf("page=%+v total=%d err=%v", page, total, err)
	}
	if err = s.DeleteRule(ctx, w.ID, 2, audit); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Rule(ctx, w.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal(err)
	}
	rows, err := s.queries.PendingAudit(ctx)
	if err != nil || len(rows) != 3 {
		t.Fatalf("audit=%v err=%v", len(rows), err)
	}
}

func TestMigrationRefusesUnownedTablesBeforeCreatingLedger(t *testing.T) {
	ctx := t.Context()
	store, err := Open(ctx, testutil.PostgreSQL(t, ctx))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if _, err := store.db.ExecContext(ctx, "CREATE SCHEMA ingest; CREATE TABLE ingest.unrelated(id integer)"); err != nil {
		t.Fatal(err)
	}
	if err := store.CheckMigrationBase(ctx); !errors.Is(err, ErrUnmanagedSchema) {
		t.Fatalf("preflight = %v", err)
	}
	if err := store.Migrate(ctx, nil); !errors.Is(err, ErrUnmanagedSchema) {
		t.Fatalf("migrate = %v", err)
	}
	var untouched bool
	if err := store.db.QueryRowContext(ctx, "SELECT to_regclass('ingest.unrelated') IS NOT NULL AND to_regclass('ingest.goose_db_version') IS NULL").Scan(&untouched); err != nil || !untouched {
		t.Fatalf("schema changed: %v", err)
	}
}
