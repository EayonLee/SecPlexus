package kafka

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/kmsg"
)

// GroupProgress 读取消费组在指定主题的 broker 确认水位。
type GroupProgress struct {
	Client *kgo.Client
	Group  string
	Topic  string
}

// Passed 判定原文是否已经确认归档或已从 Kafka 留存窗口移除。
func (g GroupProgress) Passed(ctx context.Context, pos Position) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	passed, err := g.Committed(ctx, pos)
	if err != nil || passed {
		return passed, err
	}
	part := kmsg.NewListOffsetsRequestTopicPartition()
	part.Partition = pos.Partition
	part.Timestamp = -2
	req := kmsg.NewPtrListOffsetsRequest()
	req.Topics = []kmsg.ListOffsetsRequestTopic{{Topic: g.Topic, Partitions: []kmsg.ListOffsetsRequestTopicPartition{part}}}
	result, err := req.RequestWith(ctx, g.Client)
	if err != nil {
		return false, err
	}
	if len(result.Topics) != 1 || result.Topics[0].Topic != g.Topic || len(result.Topics[0].Partitions) != 1 {
		return false, errors.New("missing Kafka partition low watermark")
	}
	p := result.Topics[0].Partitions[0]
	if err := kerr.ErrorForCode(p.ErrorCode); err != nil {
		return false, err
	}
	if p.Partition != pos.Partition || p.Offset < 0 {
		return false, errors.New("invalid Kafka partition low watermark")
	}
	return p.Offset > pos.Offset, nil
}

// Committed 核对分区的下一条消费位点。未提交过的分区返回 false。
func (g GroupProgress) Committed(ctx context.Context, pos Position) (bool, error) {
	if pos.Offset < 0 || pos.Partition < 0 {
		return false, errors.New("invalid Kafka position")
	}
	offsets, err := g.committed(ctx, []int32{pos.Partition})
	if err != nil {
		return false, err
	}
	return offsets[pos.Partition] > pos.Offset, nil
}

func (g GroupProgress) committed(ctx context.Context, ps []int32) (map[int32]int64, error) {
	// 新 broker 创建 __consumer_offsets 或协调器换主时，franz-go 可能直接返回组级错误。
	// 只重读位点；权限错误立即交还调用者，任何错误都不能解释为已归档。
	for delay := 100 * time.Millisecond; ; delay *= 2 {
		offsets, err := g.fetchCommitted(ctx, ps)
		changingCoordinator := errors.Is(err, kerr.CoordinatorNotAvailable) ||
			errors.Is(err, kerr.CoordinatorLoadInProgress) || errors.Is(err, kerr.NotCoordinator)
		if !changingCoordinator || delay > 800*time.Millisecond {
			return offsets, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (g GroupProgress) fetchCommitted(ctx context.Context, ps []int32) (map[int32]int64, error) {
	req := kmsg.NewPtrOffsetFetchRequest()
	group := kmsg.NewOffsetFetchRequestGroup()
	group.Group = g.Group
	group.Topics = []kmsg.OffsetFetchRequestGroupTopic{{Topic: g.Topic, Partitions: ps}}
	req.Groups = []kmsg.OffsetFetchRequestGroup{group}
	got, err := req.RequestWith(ctx, g.Client)
	if err != nil {
		return nil, err
	}
	if len(got.Groups) != 1 || got.Groups[0].Group != g.Group {
		return nil, errors.New("missing Kafka group offsets")
	}
	result := got.Groups[0]
	if err := kerr.ErrorForCode(result.ErrorCode); err != nil {
		return nil, err
	}
	if len(result.Topics) != 1 || result.Topics[0].Topic != g.Topic {
		return nil, errors.New("missing Kafka topic offsets")
	}
	offsets := make(map[int32]int64, len(ps))
	for _, p := range result.Topics[0].Partitions {
		if err := kerr.ErrorForCode(p.ErrorCode); err != nil {
			return nil, err
		}
		offsets[p.Partition] = p.Offset
	}
	for _, p := range ps {
		if _, ok := offsets[p]; !ok {
			return nil, errors.New("missing Kafka partition offset")
		}
	}
	return offsets, nil
}

// EventTopics 封装发布和归档所需的主题配置。
type EventTopics struct {
	Topics
	RetentionDays int
}

func (t EventTopics) retention() map[string]int64 {
	return map[string]int64{t.Events: int64(t.RetentionDays) * 86400000, t.Failures: int64(t.RetentionDays) * 86400000, t.SourceRecords: 86400000}
}

// Create 在新环境建立缺少的主题。重复运行不改变已有保留策略。
func (t EventTopics) Create(ctx context.Context, client *kgo.Client) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req := kmsg.NewPtrCreateTopicsRequest()
	for topic, ms := range t.retention() {
		retention := strconv.FormatInt(ms, 10)
		spec := kmsg.CreateTopicsRequestTopic{Topic: topic, NumPartitions: 1, ReplicationFactor: 1, Configs: []kmsg.CreateTopicsRequestTopicConfig{{Name: "retention.ms", Value: &retention}}}
		if topic == t.SourceRecords {
			size := "1048576"
			spec.Configs = append(spec.Configs, kmsg.CreateTopicsRequestTopicConfig{Name: "max.message.bytes", Value: &size})
		}
		req.Topics = append(req.Topics, spec)
	}
	result, err := req.RequestWith(ctx, client)
	if err != nil {
		return err
	}
	if len(result.Topics) != len(req.Topics) {
		return errors.New("missing Kafka topic creation results")
	}
	for _, topic := range result.Topics {
		if err := kerr.ErrorForCode(topic.ErrorCode); err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
			return fmt.Errorf("create Kafka topic %s: %w", topic.Topic, err)
		}
	}
	return nil
}

// Check 仅读取主题设置；store 为真时额外核对两个归档消费组的位点访问权限。
func (t EventTopics) Check(ctx context.Context, client *kgo.Client, store bool) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	expected := t.retention()
	req := kmsg.NewPtrDescribeConfigsRequest()
	for name := range expected {
		req.Resources = append(req.Resources, kmsg.DescribeConfigsRequestResource{ResourceType: kmsg.ConfigResourceTypeTopic, ResourceName: name, ConfigNames: []string{"retention.ms", "max.message.bytes"}})
	}
	result, err := req.RequestWith(ctx, client)
	if err != nil {
		return err
	}
	if err := checkTopicSettings(result.Resources, expected, t.SourceRecords); err != nil {
		return err
	}
	if !store {
		return nil
	}
	groups := map[string]string{t.Events: t.ArchiveGroup, t.SourceRecords: t.SourceGroup}
	metadata := kmsg.NewPtrMetadataRequest()
	for topic := range groups {
		metadata.Topics = append(metadata.Topics, kmsg.MetadataRequestTopic{Topic: &topic})
	}
	metadata.AllowAutoTopicCreation = false
	topics, err := metadata.RequestWith(ctx, client)
	if err != nil {
		return err
	}
	if len(topics.Topics) != len(groups) {
		return errors.New("missing Kafka archive topics")
	}
	for _, t := range topics.Topics {
		if err := kerr.ErrorForCode(t.ErrorCode); err != nil {
			return err
		}
		if t.Topic == nil || groups[*t.Topic] == "" || len(t.Partitions) == 0 {
			return errors.New("missing Kafka archive partitions")
		}
		var ps []int32
		for _, p := range t.Partitions {
			if err := kerr.ErrorForCode(p.ErrorCode); err != nil {
				return err
			}
			ps = append(ps, p.Partition)
		}
		if _, err = (GroupProgress{client, groups[*t.Topic], *t.Topic}).committed(ctx, ps); err != nil {
			return err
		}
	}
	return nil
}

func checkTopicSettings(resources []kmsg.DescribeConfigsResponseResource, expected map[string]int64, raw string) error {
	seen := map[string]bool{}
	for _, r := range resources {
		ms, ok := expected[r.ResourceName]
		if !ok || seen[r.ResourceName] || r.ResourceType != kmsg.ConfigResourceTypeTopic {
			return errors.New("unexpected Kafka topic settings")
		}
		seen[r.ResourceName] = true
		if err := kerr.ErrorForCode(r.ErrorCode); err != nil {
			return err
		}
		var retention, limit int64
		for _, c := range r.Configs {
			if c.Value == nil {
				continue
			}
			switch c.Name {
			case "retention.ms":
				retention, _ = strconv.ParseInt(*c.Value, 10, 64)
			case "max.message.bytes":
				limit, _ = strconv.ParseInt(*c.Value, 10, 64)
			}
		}
		if retention != ms {
			return fmt.Errorf("unexpected retention for Kafka topic %s", r.ResourceName)
		}
		if r.ResourceName == raw && limit < 705*1024 {
			return errors.New("kafka raw topic message limit is too small")
		}
	}
	if len(seen) != len(expected) {
		return errors.New("missing Kafka topic configuration")
	}
	return nil
}
