//go:build integration

package bootstrap

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestAuditDeliveryReportsRecoveryOnlyAfterAcknowledgement(t *testing.T) {
	ctx := t.Context()
	pool := testutil.UnmigratedPool(t)
	if err := repository.Migrate(ctx, pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	var status atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(int(status.Load()))
	}))
	defer server.Close()
	client, err := iamclient.New(server.URL, strings.Repeat("t", 32))
	if err != nil {
		t.Fatal(err)
	}
	worker := auditDelivery{store: repository.NewAdminStore(pool), iam: client}
	fact := iamclient.AuditEvent{Action: "ingest.input.write", Outcome: "success", TargetType: "input", RequestID: "delivery-test"}
	enqueue := func(name string) {
		t.Helper()
		if _, _, err := worker.store.CreateInput(iamclient.ContextWithAudit(ctx, fact), repository.CreateInputParams{Name: name, Protocol: "http"}); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(old)
	enqueue("first")
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	status.Store(http.StatusForbidden)
	worker.runBatch(ctx)
	status.Store(http.StatusBadRequest)
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	if strings.Count(logs.String(), "dependency.unready") != 2 || strings.Contains(logs.String(), "dependency.recovered") {
		t.Fatal("expected two distinct failures and no recovery after rejection or an empty queue")
	}
	enqueue("next")
	status.Store(http.StatusNoContent)
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	for _, expected := range []string{"iam_upstream_rejected_503", "iam_upstream_rejected_403", "dependency.recovered", "audit.delivery_rejected"} {
		if strings.Count(logs.String(), expected) != 1 {
			t.Errorf("expected one %s diagnostic", expected)
		}
	}
}

func TestOutboxFailureStaysVisibleUntilSameOperationRecovers(t *testing.T) {
	ctx := t.Context()
	pool := testutil.UnmigratedPool(t)
	if err := repository.Migrate(ctx, pool.Config().ConnConfig.ConnString()); err != nil {
		t.Fatal(err)
	}
	var status atomic.Int32
	status.Store(http.StatusNoContent)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(status.Load())) }))
	defer server.Close()
	client, err := iamclient.New(server.URL, strings.Repeat("c", 32))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	worker := auditDelivery{store: repository.NewAdminStore(pool), iam: client}
	fact := iamclient.AuditEvent{Action: "ingest.input.write", Outcome: "success", TargetType: "input", RequestID: "storage-test"}
	if _, _, err := worker.store.CreateInput(iamclient.ContextWithAudit(ctx, fact), repository.CreateInputParams{Name: "outbox", Protocol: "http"}); err != nil {
		t.Fatal(err)
	}
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&out, nil)))
	defer slog.SetDefault(old)
	exec("ALTER TABLE ingest.audit_outbox RENAME TO hidden_outbox")
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	if strings.Contains(out.String(), "postgresql.failed") || strings.Count(out.String(), "dependency.unready") != 1 {
		t.Error("repeated queue read failures produced duplicate diagnostics")
	}
	exec("CREATE VIEW ingest.audit_outbox AS SELECT 1 AS id")
	worker.runBatch(ctx)
	if !strings.Contains(out.String(), "42P01") || !strings.Contains(out.String(), "42703") || strings.Count(out.String(), "dependency.unready") != 2 {
		t.Fatal("changed SQLSTATE must produce a new read failure")
	}
	exec("DROP VIEW ingest.audit_outbox")
	exec("ALTER TABLE ingest.hidden_outbox RENAME TO audit_outbox")
	exec("CREATE FUNCTION ingest.deny_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE insufficient_privilege; END $$")
	exec("CREATE TRIGGER deny_delete BEFORE DELETE ON ingest.audit_outbox FOR EACH ROW EXECUTE FUNCTION ingest.deny_delete()")
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	if !strings.Contains(out.String(), "42501") || strings.Count(out.String(), "dependency.unready") != 3 || strings.Count(out.String(), "dependency.recovered") != 1 {
		t.Fatal("the read must recover and repeated delete failures must be grouped")
	}
	out.Reset()
	status.Store(http.StatusServiceUnavailable)
	worker.runBatch(ctx)
	if strings.Contains(out.String(), "dependency.recovered") {
		t.Error("IAM error incorrectly reported that the failed delete recovered")
	}
	exec("DROP TRIGGER deny_delete ON ingest.audit_outbox")
	status.Store(http.StatusNoContent)
	out.Reset()
	worker.runBatch(ctx)
	worker.runBatch(ctx)
	if strings.Count(out.String(), "dependency.recovered") != 2 {
		t.Error("expected confirmed IAM and queue delete recoveries")
	}
	// 普通查询仍通过生产驱动的日志钩子记录。
	_, _ = pool.Exec(ctx, "SELECT 1 FROM ingest.absent_test_table")
	if strings.Count(out.String(), "postgresql.failed") != 1 {
		t.Error("ordinary SQL errors should retain driver diagnostics")
	}
}
