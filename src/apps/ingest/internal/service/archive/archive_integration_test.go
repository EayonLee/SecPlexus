//go:build integration

package archive

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/tests/integration/kafkafixture"
)

func TestGroupCommitsAfterArchiveAndDiagnostic(t *testing.T) {
	for _, source := range []bool{true, false} {
		name := "events"
		if source {
			name = "source_records"
		}
		t.Run(name, func(t *testing.T) { testArchiveGroup(t, source) })
	}
}

func testArchiveGroup(t *testing.T, source bool) {
	cfg := config.Config{ClickHouse: testutil.ClickHouse(t), Events: config.Archive{BatchRecords: 16, BatchBytes: 128, CheckInterval: time.Minute}}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	store, err := eventstore.Open(cfg.ClickHouse)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	brokers := os.Getenv("SPX_TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Fatal("requires isolated Kafka integration endpoint")
	}
	cfg.Kafka = config.Kafka{Brokers: strings.Split(brokers, ","), Namespace: "spx-test-" + uuid.NewString(), Security: kafka.Security{Protocol: "plaintext"}}
	topics, err := kafka.PlatformTopics(cfg.Kafka.Namespace)
	if err != nil {
		t.Fatal(err)
	}
	topic, group, code := topics.Events, topics.ArchiveGroup, "invalid_event"
	if source {
		topic, group, code = topics.SourceRecords, topics.SourceGroup, "invalid_source_record"
	}
	admin, err := kgo.NewClient(kgo.SeedBrokers(cfg.Kafka.Brokers...))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	for _, name := range []string{topic, topics.Failures} {
		if err = kafkafixture.CreateTopic(admin, name, 1); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := kafkafixture.DeleteTopic(admin, name); err != nil {
				t.Error(err)
			}
		})
	}
	t.Cleanup(func() {
		if err := kafkafixture.DeleteGroup(admin, group); err != nil {
			t.Error(err)
		}
	})
	producer, err := kafka.NewPublisher(cfg.Kafka.Brokers, cfg.Kafka.Security)
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	now := time.Now().UnixMilli()
	r := eventstore.SourceRecord{InputID: uuid.New(), ID: uuid.New(), ReceivedAt: now, ExpiresAt: now + 86400000, Raw: []byte{0, 255}}
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var value any = r
	if !source {
		doc, issue := catalog.Normalize(map[string]any{"class_uid": int64(0), "activity_id": int64(0), "severity_id": int64(0), "time": now}, event.Context{InputID: r.InputID.String(), EventID: r.ID.String(), Vendor: "V", Product: "P", ReceivedAtMS: now})
		if issue != nil {
			t.Fatal(issue)
		}
		value = doc
	}
	if _, err = producer.Write(ctx, topic, "", value); err != nil {
		t.Fatal(err)
	}
	badPosition, err := producer.Write(ctx, topic, "", map[string]any{"raw_data": "private bytes"})
	if err != nil {
		t.Fatal(err)
	}
	worker, err := New(cfg, store, catalog, producer, source)
	if err != nil {
		t.Fatal(err)
	}
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); worker.Run(run) }()
	defer func() { stop(); <-done }()
	diagnostic, err := kgo.NewClient(kgo.SeedBrokers(cfg.Kafka.Brokers...), kgo.ConsumePartitions(map[string]map[int32]kgo.Offset{topics.Failures: {0: kgo.NewOffset().AtStart()}}))
	if err != nil {
		t.Fatal(err)
	}
	defer diagnostic.Close()
	fs := diagnostic.PollRecords(ctx, 1)
	if err = fs.Err(); err != nil {
		t.Fatal(err)
	}
	records := fs.Records()
	var issue map[string]any
	if len(records) != 1 || json.Unmarshal(records[0].Value, &issue) != nil || issue["code"] != code || issue["offset"] != float64(badPosition.Offset) || issue["stage"] != "archive" || issue["partition"] != float64(badPosition.Partition) || issue["topic"] != topic || len(issue) != 5 {
		t.Fatal("missing safe rejection position")
	}
	if source {
		row, err := store.ReadSource(ctx, r.InputID, r.ReceivedAt, r.ID)
		if err != nil || row == nil || string(row.Raw) != string(r.Raw) {
			t.Fatalf("missing archived bytes: %v", err)
		}
		other, err := store.ReadSource(ctx, uuid.New(), r.ReceivedAt, r.ID)
		if err != nil || other != nil {
			t.Fatal("source lookup crossed inputs")
		}
	} else {
		raw, err := store.ReadEvent(ctx, r.ID, now, now+1)
		want, _ := json.Marshal(value)
		if err != nil || string(raw) != string(want) {
			t.Fatalf("missing archived event: %v", err)
		}
	}
	progress := kafka.GroupProgress{Client: admin, Group: group, Topic: topic}
	ticks := time.NewTicker(50 * time.Millisecond)
	defer ticks.Stop()
	for {
		passed, err := progress.Committed(ctx, badPosition)
		if err != nil {
			t.Fatal(err)
		}
		if passed {
			break
		}
		select {
		case <-ticks.C:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}
