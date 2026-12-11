//go:build integration && ingest_vrl_runner

package router

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/ingestion"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/testutil"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx/middleware"
	"github.com/EayonLee/SecPlexus/tests/integration/kafkafixture"
)

func TestDeviceReceiveConfirmsKafkaOutputAndRawBytes(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	dsn := testutil.PostgreSQL(t, ctx)
	store, err := repository.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}

	redisURL, brokers, runnerPath := os.Getenv("SPX_TEST_REDIS_URL"), os.Getenv("SPX_TEST_KAFKA_BROKERS"), os.Getenv("SPX_TEST_VRL_RUNNER")
	if redisURL == "" || brokers == "" || runnerPath == "" {
		t.Fatal("Redis, Kafka and VRL runner settings are required for device integration")
	}
	options, err := redis.ParseURL(redisURL)
	if err != nil {
		t.Fatal("invalid Redis test URL")
	}
	cache := redis.NewClient(options)
	t.Cleanup(func() { _ = cache.Close() })
	if err := cache.Ping(ctx).Err(); err != nil {
		t.Fatal("Redis integration endpoint is unavailable")
	}

	inputID := uuid.New()
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := cache.Del(cleanup, "spx:ingest:rate:"+inputID.String()).Err(); err != nil {
			t.Error("could not delete the owned rate limit key", err)
		}
	})
	ruleID := uuid.New()
	raw := []byte(" {\"ip\":\"192.0.2.50\"}\r\n")
	token := "spx_" + uuid.NewString()
	setupDevice(t, ctx, store, dsn, inputID, ruleID, raw, token)
	limiter, err := observation.NewRateLimiter(cache)
	if err != nil {
		t.Fatal(err)
	}
	client, err := vrl.Open(ctx, runnerPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	catalog, err := event.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	topics, err := kafka.PlatformTopics("spx-test-go-" + inputID.String())
	if err != nil {
		t.Fatal(err)
	}
	addrs := strings.Split(brokers, ",")
	consumer := openTopics(t, ctx, addrs, topics)
	producer, err := kafka.NewPublisher(addrs, kafka.Security{Protocol: "plaintext"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	receiver, err := ingestion.NewReceiver(producer, topics, 2, 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	inputs := ingestion.NewHTTPReceiver(store, receiver, ingestion.NewRuleCache(catalog, client, 65536))
	engine := middleware.NewEngine()
	registerDevice(engine.Group("/api/v1/ingest"), handler.NewDeviceEvents(inputs, limiter, 2, 65536, 50, 200))
	server := httptest.NewServer(engine)
	t.Cleanup(server.Close)
	deviceURL := server.URL + "/api/v1/ingest/events/" + inputID.String()

	send := func(credential string) (int, []byte) {
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, deviceURL, bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Authorization", "Bearer "+credential)
		request.Header.Set("Content-Type", "application/json")
		response, err := server.Client().Do(request)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, body
	}
	if status, _ := send("invalid"); status != http.StatusUnauthorized {
		t.Fatalf("invalid device token status = %d", status)
	}
	if status, counts := send(token); status != http.StatusAccepted || string(counts) != `{"accepted":1,"rejected":0}` {
		t.Fatalf("authorized push status = %d, result = %s", status, counts)
	}

	found := map[string][]byte{}
	for len(found) < 2 && ctx.Err() == nil {
		fetches := consumer.PollFetches(ctx)
		if err := fetches.Err0(); err != nil {
			t.Fatal(err)
		}
		fetches.EachRecord(func(record *kgo.Record) { found[record.Topic] = record.Value })
	}
	var archived struct {
		Bytes []byte `json:"raw_data"`
	}
	if err := json.Unmarshal(found[topics.SourceRecords], &archived); err != nil || !bytes.Equal(archived.Bytes, raw) {
		t.Fatalf("raw bytes were not retained unchanged: %v", err)
	}
	var document map[string]any
	if err := json.Unmarshal(found[topics.Events], &document); err != nil {
		t.Fatal(err)
	}
	if ip, _ := event.ValueAt(document, "src_endpoint.ip"); ip != "192.0.2.50" {
		t.Errorf("OCSF source IP = %v", ip)
	}
	if status, _ := event.ValueAt(document, "metadata.spx.raw_data_status"); status != "queued" {
		t.Errorf("raw data status = %v", status)
	}
}

const wireRuleDefinition = `{
		"parser":{"type":"vrl","source":"log = parse_json!(.message)\n. = {\"fields\":{\"ip\":log.ip}}"},
		"event_contract_version":"v1","output_mappings":[{"class_uid":4001,"fields":[
			{"target_path":"time","default":{"type":"received_at"}},
			{"target_path":"activity_id","default":{"type":"integer","value":"6"}},
			{"target_path":"severity_id","default":{"type":"integer","value":"0"}},
			{"target_path":"src_endpoint.ip","source_path":"/ip"}
		]}]
	}`

func setupRule(t *testing.T, ctx context.Context, store *repository.Store, ruleID uuid.UUID, sample []byte) {
	t.Helper()
	samples, err := json.Marshal([]string{string(sample)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := store.SaveRule(ctx, repository.RuleWrite{
		ID: ruleID, Name: "Wire rule", VendorName: "Fixture", ProductName: "Source",
		Definition: json.RawMessage(wireRuleDefinition), Samples: samples,
	}, 0, json.RawMessage(`{"action":"ingest.parsing_rule.write","request_id":"go-device-fixture"}`)); err != nil {
		t.Fatal(err)
	}
}

func setupDevice(t *testing.T, ctx context.Context, store *repository.Store, dsn string, inputID, ruleID uuid.UUID, sample []byte, token string) {
	t.Helper()
	setupRule(t, ctx, store, ruleID, sample)
	db, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal("could not open owned device fixture database")
	}
	defer db.Close(ctx)
	digest := sha256.Sum256([]byte(token))
	if _, err := db.Exec(ctx, `INSERT INTO ingest.inputs (id,name,protocol,parsing_rule_id,configuration,enabled)
VALUES ($1,'Go device','http',$2,jsonb_build_object('token_sha256',$3::text,'raw_retention','{"enabled":true,"days":1,"max_bytes":512}'::jsonb),true)`,
		inputID, ruleID, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal(err)
	}
}

func openTopics(t *testing.T, ctx context.Context, brokers []string, topics kafka.Topics, inbound ...string) *kgo.Client {
	t.Helper()
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(topics.Events, topics.SourceRecords),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	names := append([]string{topics.Events, topics.Failures, topics.SourceRecords}, inbound...)
	create := kmsg.NewPtrCreateTopicsRequest()
	for _, name := range names {
		create.Topics = append(create.Topics, kmsg.CreateTopicsRequestTopic{Topic: name, NumPartitions: 1, ReplicationFactor: 1})
	}
	created, err := create.RequestWith(ctx, client)
	if err != nil {
		t.Fatal(err)
	}
	for _, topic := range created.Topics {
		if err := kerr.ErrorForCode(topic.ErrorCode); err != nil {
			t.Fatal(err)
		}
		name := topic.Topic
		t.Cleanup(func() {
			if err := kafkafixture.DeleteTopic(client, name); err != nil {
				t.Errorf("could not delete owned topic %s: %v", name, err)
			}
		})
	}
	return client
}
