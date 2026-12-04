//go:build integration

package repository_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/migrations/postgresql"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestFirstSchemaIsEmptyAndMigrationPreservesCurrentData(t *testing.T) {
	pool := testutil.UnmigratedPool(t)
	ctx := context.Background()
	dsn := pool.Config().ConnConfig.ConnString()
	if err := repository.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	var rules, version int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM ingest.parsing_rules").Scan(&rules); err != nil || rules != 0 {
		t.Fatalf("fresh schema unexpectedly contains rules: %d, %v", rules, err)
	}
	if err := pool.QueryRow(ctx, "SELECT max(version_id) FROM ingest.goose_db_version WHERE is_applied").Scan(&version); err != nil || version != 2 {
		t.Fatalf("expected current schema version: %d, %v", version, err)
	}
	created, _, err := repository.CreateInput(ctx, pool, repository.CreateInputParams{Name: "new-input", Protocol: "http", Vendor: "Example", Product: "Edge"})
	if err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := repository.VerifySchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var vendor, product string
	if err := pool.QueryRow(ctx, "SELECT vendor, product FROM ingest.inputs WHERE id=$1", created.ID).Scan(&vendor, &product); err != nil || vendor != "Example" || product != "Edge" {
		t.Fatalf("repeat migration altered input: %q, %q, %v", vendor, product, err)
	}
}

func TestFirstSchemaEnforcesPublishedRuleShape(t *testing.T) {
	pool := openPool(t)
	ctx := context.Background()
	const insert = `INSERT INTO ingest.parsing_rules(id,name,vendor,definition) VALUES (gen_random_uuid(),$1,$2,$3::jsonb)`
	for _, test := range []struct{ name, vendor, rule string }{
		{"prototype", "Example", `{"contract_version":"1.1.0","parse":{"mode":"json"},"description":"fixture"}`},
		{"non-text description", "Example", `{"contract_version":"v1","parse":{"mode":"json"},"description":42}`},
		{"oversized vendor", strings.Repeat("厂", 121), validRule},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, insert, test.name, test.vendor, test.rule); err == nil {
				t.Fatalf("invalid rule was saved: %s", test.name)
			}
		})
	}
}

func TestMigrationRejectsNewerLedgerAndPreservesSchema(t *testing.T) {
	ctx := context.Background()
	pool := openPool(t)
	if _, err := pool.Exec(ctx, "INSERT INTO ingest.goose_db_version(version_id, is_applied) VALUES (15, true)"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(previous)

	dsn := pool.Config().ConnConfig.ConnString()
	if err := repository.Migrate(ctx, dsn); err == nil {
		t.Fatal("migration accepted newer schema")
	}
	for _, field := range []string{`"event":"migration.failed"`, `"database_version":15`, `"source_version":2`} {
		if !strings.Contains(out.String(), field) {
			t.Errorf("missing diagnostic field %s", field)
		}
	}
	if _, err := pool.Exec(ctx, "ALTER SCHEMA ingest RENAME TO ingest_before_baseline"); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := repository.VerifySchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := pool.QueryRow(ctx, "SELECT max(version_id) FROM ingest_before_baseline.goose_db_version WHERE is_applied").Scan(&version); err != nil || version != 15 {
		t.Fatalf("previous ledger changed: %d, %v", version, err)
	}
}

func TestMigrationRejectsUntrackedBaselineAndSupportsRecovery(t *testing.T) {
	pool := testutil.UnmigratedPool(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "CREATE SCHEMA ingest; CREATE TABLE ingest.audit_outbox (marker text); INSERT INTO ingest.audit_outbox VALUES ('retained')"); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	dsn := pool.Config().ConnConfig.ConnString()
	var pgErr *pgconn.PgError
	if err := repository.Migrate(ctx, dsn); !errors.As(err, &pgErr) || pgErr.Code != "42P07" {
		t.Fatalf("expected the original duplicate relation error: %v", err)
	}
	if !strings.Contains(out.String(), `"reason":"baseline_conflict"`) {
		t.Fatal("migration failure did not identify the baseline conflict")
	}

	var applied, baselineFunction bool
	if err := pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM ingest.goose_db_version WHERE version_id > 0 AND is_applied),
		to_regprocedure('ingest.record_parsing_rule_revision()') IS NOT NULL`).Scan(&applied, &baselineFunction); err != nil || applied || baselineFunction {
		t.Fatalf("failed baseline was applied or left its function behind: applied=%v function=%v err=%v", applied, baselineFunction, err)
	}
	if _, err := pool.Exec(ctx, "ALTER SCHEMA ingest RENAME TO ingest_before_baseline"); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx, dsn); err != nil {
		t.Fatal(err)
	}
	if err := repository.VerifySchema(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var marker string
	if err := pool.QueryRow(ctx, "SELECT marker FROM ingest_before_baseline.audit_outbox").Scan(&marker); err != nil || marker != "retained" {
		t.Fatalf("recovery altered previous data: %q, %v", marker, err)
	}
}

func TestQueuedParsingRuleAuditSurvivesUpgrade(t *testing.T) {
	ctx := context.Background()
	pool := testutil.UnmigratedPool(t)
	db := stdlib.OpenDBFromPool(pool)
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA ingest"); err != nil {
		t.Fatal(err)
	}
	ledger, err := database.NewStore(database.DialectPostgres, "ingest.goose_db_version")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider("", db, postgresql.Files, goose.WithStore(ledger), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 1); err != nil {
		t.Fatal(err)
	}
	const eventID = "85f1454f-8a5c-495d-986d-1bf4702ac843"
	if _, err := db.ExecContext(ctx, `INSERT INTO ingest.audit_outbox (id, event)
		VALUES ($1, jsonb_build_object('event_id', $1::uuid, 'target_type', 'mapping', 'request_id', 'upgrade'))`, eventID); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx, pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	var delivered bool
	err = repository.NewAdminStore(pool).DeliverAudit(ctx, func(_ context.Context, event iamclient.AuditEvent) error {
		delivered = true
		if event.EventID != eventID || event.RequestID != "upgrade" || event.TargetType != "parsing_rule" {
			t.Fatalf("unexpected audit fact: %+v", event)
		}
		return nil
	})
	if err != nil || !delivered {
		t.Fatalf("audit delivery after upgrade: delivered=%v err=%v", delivered, err)
	}
}
