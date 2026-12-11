package ingestion

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

// 一条日志可能还没有进入接收计数便无法继续，分区告警要能区分配置解码和规则加载。
func TestKafkaDeliveryReportsConfigurationFailureStage(t *testing.T) {
	for _, tc := range []struct{ name, retention, stage string }{
		{"invalid retention", "17", "retention_decode"}, {"invalid rule", "null", "rule_load"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var p repository.PreparedKafka
			p.RawRetention = json.RawMessage(tc.retention)
			p.RuleDefinition = json.RawMessage(`{"unsupported_key":"device payload hidden"}`)
			stage, err := deliverKafka(context.Background(), nil, NewRuleCache(nil, nil, 32), uuid.New(), p, uuid.New(), &kgo.Record{})
			if err == nil || stage != tc.stage {
				t.Fatalf("got stage %q, err %v", stage, err)
			}
		})
	}
}
