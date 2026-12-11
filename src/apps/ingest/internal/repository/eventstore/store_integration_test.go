//go:build integration

package eventstore

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
)

func TestMigrateStoreAndReadExactSource(t *testing.T) {
	cfg := testutil.ClickHouse(t)
	db := cfg.Database
	s, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for range 2 {
		if err = s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	id, input := uuid.New(), uuid.New()
	r := SourceRecord{InputID: input, ID: id, ReceivedAt: now.UnixMilli(), ExpiresAt: now.Add(24 * time.Hour).UnixMilli(), Raw: []byte{0, 255, 10}}
	if err = s.InsertSources(ctx, []SourceRecord{r}); err != nil {
		t.Fatal(err)
	}
	row, err := s.ReadSource(ctx, input, now.UnixMilli(), id)
	if err != nil || row == nil || string(row.Raw) != string(r.Raw) {
		t.Fatalf("read: %v %v", row, err)
	}
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	eventID := uuid.New()
	e, issue := catalog.Normalize(map[string]any{"class_uid": int64(0), "activity_id": int64(0), "severity_id": int64(2), "time": now.UnixMilli()}, event.Context{InputID: input.String(), EventID: eventID.String(), Vendor: "Device", Product: "Sensor", ReceivedAtMS: now.UnixMilli()})
	if issue != nil {
		t.Fatal(issue)
	}
	payload, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	projected, err := Project(catalog, payload)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.InsertEvents(ctx, []Row{projected, projected}); err != nil {
		t.Fatal(err)
	}
	actual, err := s.ReadEvent(ctx, eventID, now.UnixMilli(), now.UnixMilli()+1)
	if err != nil || string(actual) != string(payload) {
		t.Fatalf("standard event mismatch: %v", err)
	}
	missed, err := s.ReadEvent(ctx, eventID, now.UnixMilli()-1, now.UnixMilli())
	if err != nil || missed != nil {
		t.Fatalf("excluded end timestamp returned record: %v", err)
	}
	if err = s.conn.Exec(ctx, "DROP TABLE "+db+".event_schema_migrations SYNC"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	var count uint64
	if err = s.conn.QueryRow(ctx, "SELECT count() FROM "+db+".events FINAL").Scan(&count); err != nil || count != 1 {
		t.Fatalf("ledger repair lost or duplicated events: %d %v", count, err)
	}
	if err = s.CheckReadPermissions(ctx); err != nil {
		t.Fatal(err)
	}
	for _, source := range []bool{true, false} {
		if err = s.CheckWriter(ctx, source); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("read-only account", func(t *testing.T) {
		who := "spx_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
		secret := uuid.NewString()
		if err := s.conn.Exec(ctx, "CREATE USER "+who+" IDENTIFIED WITH sha256_password BY ?", secret); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := s.conn.Exec(ctx, "DROP USER "+who); err != nil {
				t.Error(err)
			}
		}()
		for _, table := range []string{"events", "source_records"} {
			if err := s.conn.Exec(ctx, "GRANT SELECT ON "+db+"."+table+" TO "+who); err != nil {
				t.Fatal(err)
			}
		}
		ro := cfg
		ro.Username, ro.Password = who, secret
		reader, err := Open(ro)
		if err != nil {
			t.Fatal(err)
		}
		defer reader.Close()
		if err = reader.CheckReadPermissions(ctx); err != nil {
			t.Fatal(err)
		}
		for _, source := range []bool{true, false} {
			if err = reader.CheckWriter(ctx, source); err == nil {
				t.Fatal("accepted read-only archive writer")
			}
		}
		actual, err := reader.ReadEvent(ctx, eventID, now.UnixMilli(), now.UnixMilli()+1)
		if err != nil || string(actual) != string(payload) {
			t.Fatal("read-only lookup failed", err)
		}
	})
	if os.Getenv("SPX_TEST_CLICKHOUSE_BACKUPS") == "1" {
		t.Run("restore complete archive", func(t *testing.T) {
			// 此选项仅用于已配置可回收 File 备份目录的独占测试部署。
			target := testutil.ClickHouse(t)
			tables := []string{"events", "source_records", "event_schema_migrations"}
			var from, into []string
			for _, name := range tables {
				from = append(from, "TABLE "+db+"."+name)
				into = append(into, "TABLE "+db+"."+name+" AS "+target.Database+"."+name)
			}
			file := fmt.Sprintf("File('spx_%s.zip')", uuid.NewString())
			if err := s.conn.Exec(ctx, "BACKUP "+strings.Join(from, ",")+" TO "+file); err != nil {
				t.Fatal(err)
			}
			if err := s.conn.Exec(ctx, "RESTORE "+strings.Join(into, ",")+" FROM "+file); err != nil {
				t.Fatal(err)
			}
			recovered, err := Open(target)
			if err != nil {
				t.Fatal(err)
			}
			defer recovered.Close()
			if err = recovered.Migrate(ctx); err != nil {
				t.Fatal(err)
			}
			restored, err := recovered.ReadEvent(ctx, eventID, now.UnixMilli(), now.UnixMilli()+1)
			if err != nil || string(restored) != string(payload) {
				t.Fatal("restored event changed", err)
			}
			src, err := recovered.ReadSource(ctx, input, r.ReceivedAt, id)
			if err != nil || src == nil || string(src.Raw) != string(r.Raw) {
				t.Fatal("restored original bytes changed", err)
			}
		})
	}
	r.ID = uuid.New()
	r.ReceivedAt = now.Add(-48 * time.Hour).UnixMilli()
	r.ExpiresAt = now.Add(-24 * time.Hour).UnixMilli()
	if err = s.InsertSources(ctx, []SourceRecord{r}); err != nil {
		t.Fatal(err)
	}
	expired, err := s.ReadSource(ctx, input, r.ReceivedAt, r.ID)
	if err != nil || expired != nil {
		t.Fatalf("expired source visible: %v", err)
	}
	if err = s.conn.Exec(ctx, "ALTER TABLE "+db+".source_records REMOVE TTL"); err != nil {
		t.Fatal(err)
	}
	if err = s.Migrate(ctx); err == nil {
		t.Fatal("accepted drifted source retention")
	}
}
