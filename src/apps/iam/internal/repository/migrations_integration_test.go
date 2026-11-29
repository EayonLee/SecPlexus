//go:build integration

package repository_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/database"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/apps/iam/migrations"
)

func TestFailedMigrationCanBeRetriedAndConcurrentMigrationsConverge(t *testing.T) {
	store := testutil.UnmigratedDatabase(t)
	ctx := context.Background()
	dsn := store.Pool.Config().ConnConfig.ConnString()
	if _, err := store.Pool.Exec(ctx, `CREATE SCHEMA iam; CREATE TABLE iam.users(sentinel boolean)`); err != nil {
		t.Fatal(err)
	}

	if err := repository.Migrate(ctx, dsn); err == nil {
		t.Fatal("conflicting schema did not fail migration")
	}

	var partiallyApplied bool
	if err := store.Pool.QueryRow(ctx, `SELECT to_regclass('iam.password_credentials') IS NOT NULL`).Scan(&partiallyApplied); err != nil {
		t.Fatal(err)
	}

	if partiallyApplied {
		t.Fatal("failed migration left partially applied tables")
	}

	if _, err := store.Pool.Exec(ctx, `DROP TABLE iam.users`); err != nil {
		t.Fatal(err)
	}

	errors := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errors <- repository.Migrate(ctx, dsn)
		}()
	}

	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}

	// 版本账本与业务表同处 iam schema：它随 schema 一起创建、一起销毁。
	var count, ledger int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='iam' AND table_type='BASE TABLE' AND table_name <> 'goose_db_version'`).Scan(&count); err != nil {
		t.Fatal(err)
	}

	if count != 9 {
		t.Fatalf("expected 9 IAM business tables, got %d", count)
	}

	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='iam' AND table_name='goose_db_version'`).Scan(&ledger); err != nil {
		t.Fatal(err)
	}

	if ledger != 1 {
		t.Fatal("migration ledger must live inside the iam schema")
	}
}

// TestBaselineHasNoOrganizationSurface 固定最终 schema：没有组织表、组织列或超管标记。
// 授权只由 users → user_roles → roles → role_permissions → permissions 表达。
func TestBaselineHasNoOrganizationSurface(t *testing.T) {
	store := testutil.Database(t)
	ctx := context.Background()
	var tables int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.tables WHERE table_schema='iam' AND table_name LIKE '%organi%'`).Scan(&tables); err != nil {
		t.Fatal(err)
	}

	if tables != 0 {
		t.Fatalf("baseline still has %d organization tables", tables)
	}

	var columns int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='iam' AND (column_name LIKE '%org%' OR column_name IN ('is_super_admin','authz_epoch','scope','slug','membership_id'))`).Scan(&columns); err != nil {
		t.Fatal(err)
	}

	if columns != 0 {
		t.Fatalf("baseline still has %d organization/scope columns", columns)
	}

	var legacy int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM information_schema.columns WHERE table_schema='iam' AND table_name='audit_events' AND column_name LIKE '%org%'`).Scan(&legacy); err != nil {
		t.Fatal(err)
	}

	if legacy != 0 {
		t.Fatal("audit_events still has organization columns")
	}
}

// TestSchemaInspectionNeverInitializesVersionTable 验证 serve/status 在空库中只读失败。
func TestSchemaInspectionNeverInitializesVersionTable(t *testing.T) {
	store := testutil.UnmigratedDatabase(t)
	ctx := context.Background()
	if err := store.VerifySchema(ctx); err == nil {
		t.Fatal("empty schema reported ready")
	}
	var output bytes.Buffer
	if err := repository.Status(ctx, store.Pool.Config().ConnConfig.ConnString(), &output); err == nil {
		t.Fatal("empty schema reported initialized")
	}
	var exists bool
	if err := store.Pool.QueryRow(ctx, `SELECT to_regclass('iam.goose_db_version') IS NOT NULL OR to_regnamespace('iam') IS NOT NULL`).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("schema inspection issued implicit initialization DDL")
	}
}

// TestMigrationStatusDistinguishesPendingCurrentAndAhead 验证版本来自 Provider 而非硬编码常量，
// 并区分 schema 版本与启动同步的内置数据。
func TestMigrationStatusDistinguishesPendingCurrentAndAhead(t *testing.T) {
	store := testutil.UnmigratedDatabase(t)
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(store.Pool)
	defer func() { _ = db.Close() }()
	versionStore, err := database.NewStore(database.DialectPostgres, "iam.goose_db_version")
	if err != nil {
		t.Fatal(err)
	}

	// 账本在 iam schema 内，因此必须先建 schema（与 Migrate 的 ensureSchema 一致）。
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS iam"); err != nil {
		t.Fatal(err)
	}

	// 从只有空账本的实例验证就绪检查和迁移追平。
	if _, err = db.ExecContext(ctx, "DROP SCHEMA IF EXISTS iam CASCADE"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "CREATE SCHEMA IF NOT EXISTS iam"); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifySchema(ctx); err == nil {
		t.Fatal("schema behind the target version reported ready")
	}
	readStatus := func() (current, target int64, pending bool) {
		t.Helper()
		var output bytes.Buffer
		if err = repository.Status(ctx, store.Pool.Config().ConnConfig.ConnString(), &output); err != nil {
			t.Fatal(err)
		}
		var state struct {
			Current int64 `json:"current_version"`
			Target  int64 `json:"target_version"`
			Pending bool  `json:"pending"`
		}
		if err = json.Unmarshal(output.Bytes(), &state); err != nil {
			t.Fatal(err)
		}
		return state.Current, state.Target, state.Pending
	}
	// 账本与 provider 在 schema 被清空前已读取过状态，必须重建后再追平。
	if versionStore, err = database.NewStore(database.DialectPostgres, "iam.goose_db_version"); err != nil {
		t.Fatal(err)
	}
	if err = repository.Migrate(ctx, store.Pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifySchema(ctx); err != nil {
		t.Fatal(err)
	}

	current, target, pending := readStatus()
	if pending || target != current {
		t.Fatalf("unexpected migration state current=%d target=%d pending=%v", current, target, pending)
	}
	state := struct{ Target int64 }{Target: target}

	var configured int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM iam.users WHERE configured`).Scan(&configured); err != nil {
		t.Fatal(err)
	}
	if configured != 0 {
		t.Fatal("migration created a configured administrator")
	}

	if err := store.InitializeAdministrator(ctx, "status-admin", "isolated migration status password"); err != nil {
		t.Fatal(err)
	}
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM iam.users WHERE configured AND status='active'`).Scan(&configured); err != nil {
		t.Fatal(err)
	}
	if configured != 1 {
		t.Fatalf("seed created %d configured administrators", configured)
	}
	var builtin int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM iam.roles WHERE builtin`).Scan(&builtin); err != nil {
		t.Fatal(err)
	}
	if builtin != 1 {
		t.Fatalf("seed created %d builtin roles", builtin)
	}
	if err := versionStore.Insert(ctx, db, database.InsertRequest{Version: state.Target + 100}); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifySchema(ctx); err == nil {
		t.Fatal("future schema accepted by older application")
	}
}

func TestParsingRuleAuditTargetMigration(t *testing.T) {
	ctx := context.Background()
	store := testutil.UnmigratedDatabase(t)
	db := stdlib.OpenDBFromPool(store.Pool)
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA iam"); err != nil {
		t.Fatal(err)
	}
	ledger, err := database.NewStore(database.DialectPostgres, "iam.goose_db_version")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider("", db, migrations.Files, goose.WithStore(ledger), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 2); err != nil {
		t.Fatal(err)
	}
	const insertAudit = `INSERT INTO iam.audit_events(id, actor_type, action, target_type, outcome, request_id)
		VALUES(gen_random_uuid(), 'system', 'ingest.parsing_rule.write', $1, 'success', 'rename-test') RETURNING id`
	var id string
	if err := db.QueryRowContext(ctx, insertAudit, "mapping").Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := repository.Migrate(ctx, store.Pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	var target string
	if err := db.QueryRowContext(ctx, "SELECT target_type FROM iam.audit_events WHERE id = $1", id).Scan(&target); err != nil || target != "parsing_rule" {
		t.Fatalf("migrated target = %q, err = %v", target, err)
	}
	for _, stmt := range []string{"UPDATE iam.audit_events SET action = 'changed' WHERE id = $1", "DELETE FROM iam.audit_events WHERE id = $1"} {
		_, err := db.ExecContext(ctx, stmt, id)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected append-only protection, got %v", err)
		}
	}
	var pgErr *pgconn.PgError
	if err := db.QueryRowContext(ctx, insertAudit, "mapping").Scan(&id); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Fatalf("expected old target to violate check constraint, got %v", err)
	}
}

func TestEventAuditTargetValidationAllowsConcurrentWrites(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	store := testutil.UnmigratedDatabase(t)
	db := store.DB
	if _, err := db.ExecContext(ctx, "CREATE SCHEMA iam"); err != nil {
		t.Fatal(err)
	}
	ledger, err := database.NewStore(database.DialectPostgres, "iam.goose_db_version")
	if err != nil {
		t.Fatal(err)
	}
	provider, err := goose.NewProvider("", db, migrations.Files, goose.WithStore(ledger), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.UpTo(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `INSERT INTO iam.audit_events(id,actor_type,action,target_type,outcome,request_id)
	SELECT gen_random_uuid(),'system','ingest.input.read','input','denied',i::text FROM generate_series(1,10000) s(i)`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err = provider.UpTo(ctx, 4); err != nil {
		t.Fatal(err)
	}
	t.Logf("installed expanded audit target on 10000 rows in %s", time.Since(start))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT INTO iam.audit_events(id,actor_type,action,target_type,outcome,request_id)
	VALUES(gen_random_uuid(),'system','ingest.events.read','event','denied','concurrent')`); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if _, err = provider.UpTo(ctx, 5); err != nil {
		t.Fatal(err)
	}
	t.Logf("validated audit target with open writer in %s", time.Since(start))
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
