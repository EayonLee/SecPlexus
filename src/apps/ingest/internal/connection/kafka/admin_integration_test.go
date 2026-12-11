//go:build integration

package kafka

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"

	"github.com/EayonLee/SecPlexus/tests/integration/kafkafixture"
)

func TestArchiveProgressAfterKafkaRetention(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	brokers := os.Getenv("SPX_TEST_KAFKA_BROKERS")
	if brokers == "" {
		t.Fatal("SPX_TEST_KAFKA_BROKERS is required")
	}
	c, err := kgo.NewClient(kgo.SeedBrokers(strings.Split(brokers, ",")...))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	topics, err := PlatformTopics("spx-test-" + uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	admin := EventTopics{Topics: topics, RetentionDays: 7}
	for _, topic := range []string{topics.Events, topics.Failures, topics.SourceRecords} {
		defer func() {
			if err := kafkafixture.DeleteTopic(c, topic); err != nil {
				t.Error(err)
			}
		}()
	}
	if err = admin.Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err = admin.Create(ctx, c); err != nil {
		t.Fatal(err)
	}
	if err = admin.Check(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	progress := GroupProgress{Client: c, Topic: topics.SourceRecords, Group: topics.SourceGroup}
	record, err := c.ProduceSync(ctx, &kgo.Record{Topic: topics.SourceRecords, Value: []byte("retention fixture")}).First()
	if err != nil {
		t.Fatal(err)
	}
	pos := Position{Partition: record.Partition, Offset: record.Offset}
	if passed, err := progress.Passed(ctx, pos); err != nil || passed {
		t.Fatalf("original should still be available in Kafka, passed=%v err=%v", passed, err)
	}
	// 仅截去此测试独占主题中已发送的一条记录；组从未确认该位点。
	req := kmsg.NewPtrDeleteRecordsRequest()
	req.Topics = []kmsg.DeleteRecordsRequestTopic{{Topic: topics.SourceRecords, Partitions: []kmsg.DeleteRecordsRequestTopicPartition{{Partition: pos.Partition, Offset: pos.Offset + 1}}}}
	result, err := req.RequestWith(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Topics) != 1 || len(result.Topics[0].Partitions) != 1 {
		t.Fatal("broker did not acknowledge truncation")
	}
	if err = kerr.ErrorForCode(result.Topics[0].Partitions[0].ErrorCode); err != nil {
		t.Fatal(err)
	}
	if passed, err := progress.Passed(ctx, pos); err != nil || !passed {
		t.Fatalf("original was already removed, passed=%v err=%v", passed, err)
	}
	if committed, err := progress.Committed(ctx, pos); err != nil || committed {
		t.Fatalf("expiration must not count as an external offset commit, committed=%v err=%v", committed, err)
	}
}
