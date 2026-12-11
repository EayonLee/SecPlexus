package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema"
)

// Topics 定义标准事件、诊断和原文投递主题。
type Topics struct {
	Events        string
	Failures      string
	SourceRecords string
	ArchiveGroup  string
	SourceGroup   string
}

// PlatformTopics 从权威目录派生当前命名空间的主题。
func PlatformTopics(namespace string) (Topics, error) {
	data, err := schema.Files.ReadFile("kafka-resources.json")
	if err != nil {
		return Topics{}, err
	}
	var suffix struct {
		Events        string `json:"event_topic_suffix"`
		Failures      string `json:"failure_topic_suffix"`
		SourceRecords string `json:"source_record_topic_suffix"`
		ArchiveGroup  string `json:"archive_group_suffix"`
		SourceGroup   string `json:"source_record_group_suffix"`
	}
	if err := json.Unmarshal(data, &suffix); err != nil {
		return Topics{}, err
	}
	return Topics{namespace + suffix.Events, namespace + suffix.Failures, namespace + suffix.SourceRecords, namespace + suffix.ArchiveGroup, namespace + suffix.SourceGroup}, nil
}

// Position 定位平台 Kafka 已确认的分区和位点。
type Position struct {
	Partition int32 `json:"partition"`
	Offset    int64 `json:"offset"`
}

// Publisher 向平台 Kafka 写入并等待确认。
type Publisher struct {
	client *kgo.Client
}

// NewPublisher 设置缓冲区上限和全副本确认模式。
func NewPublisher(brokers []string, security Security) (*Publisher, error) {
	options, err := Options(security)
	if err != nil {
		return nil, err
	}
	options = append(options,
		kgo.SeedBrokers(brokers...), kgo.RequiredAcks(kgo.AllISRAcks()),
		kgo.RecordDeliveryTimeout(6*time.Second), kgo.MaxBufferedBytes(64*1024*1024))
	client, err := kgo.NewClient(options...)
	if err != nil {
		return nil, fmt.Errorf("create platform Kafka producer: %w", err)
	}
	return &Publisher{client: client}, nil
}

// Write 同步确认一条平台消息并返回其 Kafka 位置。
func (producer *Publisher) Write(ctx context.Context, topic, key string, value any) (Position, error) {
	if topic == "" {
		return Position{}, errors.New("platform Kafka topic is required")
	}
	payload, err := json.Marshal(value)
	if err != nil {
		return Position{}, err
	}
	results := producer.client.ProduceSync(ctx, &kgo.Record{Topic: topic, Key: []byte(key), Value: payload})
	record, err := results.First()
	if err != nil {
		return Position{}, fmt.Errorf("kafka confirmation failed: %w", err)
	}
	return Position{Partition: record.Partition, Offset: record.Offset}, nil
}

// Close 关闭平台 Kafka 生产者。
func (producer *Publisher) Close() { producer.client.Close() }

// ArchiveProgress 使用同一平台连接查询原文归档消费组的确认位点。
func (producer *Publisher) ArchiveProgress(topics Topics) GroupProgress {
	return GroupProgress{Client: producer.client, Topic: topics.SourceRecords, Group: topics.SourceGroup}
}
