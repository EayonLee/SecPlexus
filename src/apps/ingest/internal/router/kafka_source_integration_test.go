//go:build integration && ingest_vrl_runner

package router

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/ingestion"
	inputconfig "github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema"
)

func TestExternalKafkaSourceConfirmsOriginalAndEventBeforeCommit(t *testing.T) {
	for _, start := range []string{"earliest", "since_created"} {
		t.Run(start, func(t *testing.T) { checkExternalKafkaSource(t, start) })
	}
}

func checkExternalKafkaSource(t *testing.T, start string) {
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	dsn := testutil.PostgreSQL(t, ctx)
	store, err := repository.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	inputID, rule := uuid.New(), uuid.New()
	raw := []byte(`{"ip":"192.0.2.50"}`)
	setupRule(t, ctx, store, rule, raw)
	brokers := strings.Split(os.Getenv("SPX_TEST_KAFKA_BROKERS"), ",")
	inbound := "spx-test-kafka-in-" + inputID.String()
	topics, err := kafka.PlatformTopics("spx-test-" + inputID.String())
	if err != nil {
		t.Fatal(err)
	}
	reader := openTopics(t, ctx, brokers, topics, inbound)
	if start == "since_created" {
		if err := reader.ProduceSync(ctx, &kgo.Record{Topic: inbound, Value: []byte("before the input"), Timestamp: time.Now().Add(-time.Minute)}).FirstErr(); err != nil {
			t.Fatal(err)
		}
	}
	settingsMap := map[string]any{"brokers": brokers, "topic": inbound, "start_position": start}
	retain := start == "earliest"
	wantTopics := 1
	if retain {
		settingsMap["raw_retention"] = inputconfig.RawRetention{Enabled: true, Days: 1, MaxBytes: 1024}
		wantTopics = 2
	}
	settings, err := json.Marshal(settingsMap)
	if err != nil {
		t.Fatal(err)
	}
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	var created time.Time
	err = db.QueryRow(ctx, `INSERT INTO ingest.inputs (id,name,protocol,parsing_rule_id,configuration,enabled) VALUES ($1,'external','kafka',$2,$3,true) RETURNING created_at`, inputID, rule, settings).Scan(&created)
	if err != nil {
		t.Fatal(err)
	}
	record, err := reader.ProduceSync(ctx, &kgo.Record{Topic: inbound, Value: raw, Timestamp: created.Add(time.Millisecond)}).First()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	worker, err := vrl.Open(ctx, os.Getenv("SPX_TEST_VRL_RUNNER"))
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	producer, err := kafka.NewPublisher(brokers, kafka.Security{})
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()
	recv, err := ingestion.NewReceiver(producer, topics, 2, 65536)
	if err != nil {
		t.Fatal(err)
	}
	group := schema.KafkaInputGroup(inputID)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req := kmsg.NewPtrDeleteGroupsRequest()
		req.Groups = []string{group}
		result, err := req.RequestWith(ctx, reader)
		if err != nil {
			t.Error(err)
			return
		}
		for _, g := range result.Groups {
			if err := kerr.ErrorForCode(g.ErrorCode); err != nil && err != kerr.GroupIDNotFound {
				t.Error(err)
			}
		}
	})
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- ingestion.RunSources(runCtx, config.Input{Kafka: config.ExternalKafka{ReloadInterval: time.Second}, Syslog: config.Syslog{ReloadInterval: time.Second}}, "127.0.0.1", store, recv, ingestion.NewRuleCache(catalog, worker, 65536))
	}()
	defer func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("source did not shut down")
		}
	}()
	found := map[string][]byte{}
	for len(found) < wantTopics {
		batch := reader.PollFetches(ctx)
		if err := batch.Err(); err != nil {
			t.Fatal(err)
		}
		batch.EachRecord(func(r *kgo.Record) { found[r.Topic] = r.Value })
	}
	var original struct {
		Data []byte    `json:"raw_data"`
		ID   uuid.UUID `json:"source_record_id"`
	}
	if retain {
		if err = json.Unmarshal(found[topics.SourceRecords], &original); err != nil || !bytes.Equal(original.Data, raw) || original.ID == uuid.Nil {
			t.Fatal("incorrect original record", err)
		}
	}
	var doc map[string]any
	if err = json.Unmarshal(found[topics.Events], &doc); err != nil {
		t.Fatal(err)
	}
	if got, _ := event.ValueAt(doc, "metadata.spx.source_record_id"); retain && got != original.ID.String() {
		t.Fatalf("event refers to a different original %v", got)
	}
	progress := kafka.GroupProgress{Client: reader, Group: group, Topic: inbound}
	tick := time.NewTicker(25 * time.Millisecond)
	defer tick.Stop()
	for {
		passed, err := progress.Committed(ctx, kafka.Position{Partition: record.Partition, Offset: record.Offset})
		if err != nil {
			t.Fatal(err)
		}
		if passed {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-tick.C:
		}
	}
}
