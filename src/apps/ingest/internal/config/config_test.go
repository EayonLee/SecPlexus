package config

import (
	"path/filepath"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
)

func TestLoadDeploymentTemplate(t *testing.T) {
	t.Setenv("SPX_INGEST_IAM_TOKEN", "fixture-iam-token-0123456789abcdef")
	t.Setenv("SPX_INGEST_PORT", "18082")
	t.Setenv("SPX_INGEST_HTTP_MAX_BODY_BYTES", "65536")
	t.Setenv("SPX_INGEST_MAX_IN_FLIGHT_BYTES", "1048576")
	t.Setenv("SPX_INGEST_SYSLOG_FRAME_MAX_BYTES", "65536")
	config, err := Load(filepath.Join("..", "..", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := config.ValidateReceive(); err != nil {
		t.Fatal(err)
	}
	if config.App.Address() != "127.0.0.1:18082" || config.Input.HTTP.BodyBytes != 65536 {
		t.Fatalf("wrong effective listener or body limit")
	}

	t.Setenv("SPX_INGEST_SYSLOG_FRAME_MAX_BYTES", "1048577")
	config, err = Load(filepath.Join("..", "..", "config.yaml"))
	if err == nil {
		err = config.ValidateReceive()
	}
	if err == nil {
		t.Fatal("configuration accepted a Syslog frame beyond the pipeline byte budget")
	}
}

func TestRejectUnreferenceableKafkaCredential(t *testing.T) {
	t.Setenv("SPX_INGEST_IAM_TOKEN", "fixture-iam-token-0123456789abcdef")
	cfg, err := Load(filepath.Join("..", "..", "config.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	for name, valid := range map[string]bool{"soc-prod_1": true, "unusable.name": false, "bad space": false} {
		cfg.Input.Kafka.Credentials = map[string]kafka.SourceCredential{name: {Brokers: []string{"kafka.test:9092"}}}
		if err := cfg.ValidateReceive(); (err == nil) != valid {
			t.Errorf("credential %q: %v", name, err)
		}
	}
}

func TestEffectiveHTTPRequestsRespectInputMemoryBudget(t *testing.T) {
	var cfg Config
	cfg.Input.HTTP.Concurrency = 16
	cfg.Input.HTTP.BodyBytes = 10 << 20
	for _, test := range []struct {
		budget int64
		want   int
	}{{10 << 20, 1}, {64 << 20, 6}, {256 << 20, 16}} {
		cfg.Pipeline.MaxInFlightBytes = test.budget
		if got := cfg.HTTPBodySlots(); got != test.want {
			t.Errorf("budget %d: got %d slots, want %d", test.budget, got, test.want)
		}
	}
}
