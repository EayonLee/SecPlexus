package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

func sourceOptions(s input.Configuration, in repository.SocketInput, credentials map[string]kafka.SourceCredential) ([]kgo.Opt, error) {
	if len(s.Brokers) == 0 || s.Topic == "" {
		return nil, errors.New("missing Kafka broker or topic")
	}
	var security kafka.Security
	if s.Credential != "" {
		credential, ok := credentials[s.Credential]
		if !ok || !credential.Allows(s.Brokers) {
			return nil, errors.New("kafka credential does not allow these brokers")
		}
		security = credential.Security
	}
	opts, err := kafka.Options(security)
	if err != nil {
		return nil, err
	}
	start := kgo.NewOffset().AtStart()
	switch s.StartPosition {
	case enum.KafkaEarliest:
	case enum.KafkaSinceCreated:
		start = kgo.NewOffset().AfterMilli(in.CreatedAt.UnixMilli())
	default:
		return nil, errors.New("unknown Kafka start position")
	}
	return append(opts, kgo.SeedBrokers(s.Brokers...), kgo.ConsumeTopics(s.Topic), kgo.ConsumerGroup(schema.KafkaInputGroup(in.ID)), kgo.Balancers(kgo.RangeBalancer()), kgo.ConsumeStartOffset(start), kgo.ConsumeResetOffset(kgo.NoResetOffset()), kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(), kgo.MaxConcurrentFetches(1), kgo.FetchMaxBytes(4<<20)), nil
}

func consumeKafka(ctx context.Context, in repository.SocketInput, cfg config.ExternalKafka, store *repository.Store, recv *Receiver, rules *RuleCache) error {
	var settings input.Configuration
	if err := json.Unmarshal(in.Configuration, &settings); err != nil {
		return err
	}
	opts, err := sourceOptions(settings, in, cfg.Credentials)
	if err != nil {
		return err
	}
	client, err := kgo.NewClient(opts...)
	if err != nil {
		return err
	}
	defer client.CloseAllowingRebalance()
	// 每个失败分区只保存重试时间。回到该位点重新拉取，避免把报文积压在 Go 堆上。
	type retry struct {
		after  time.Time
		stage  string
		offset int64
	}
	paused := map[int32]retry{}
	var identity uuid.UUID
	for ctx.Err() == nil {
		var wake time.Time
		for p, state := range paused {
			due := state.after
			if due.IsZero() {
				continue
			}
			if !due.After(time.Now()) {
				client.ResumeFetchPartitions(map[string][]int32{settings.Topic: {p}})
				state.after = time.Time{}
				paused[p] = state
			} else if wake.IsZero() || due.Before(wake) {
				wake = due
			}
		}
		pollCtx := ctx
		var cancel context.CancelFunc
		if !wake.IsZero() {
			pollCtx, cancel = context.WithDeadline(ctx, wake)
		}
		fetches := client.PollRecords(pollCtx, 1)
		if cancel != nil {
			cancel()
		}
		if err := fetches.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		iter := fetches.RecordIter()
		if iter.Done() {
			client.AllowRebalance()
			continue
		}
		record := iter.Next()
		var topicID uuid.UUID
		fetches.EachTopic(func(t kgo.FetchTopic) {
			if t.Topic == record.Topic {
				topicID = uuid.UUID(t.TopicID)
			}
		})

		if topicID == uuid.Nil || (identity != uuid.Nil && identity != topicID) {
			return repository.ErrKafkaIdentity
		}
		identity = topicID
		prepared, err := store.PrepareKafka(ctx, in, topicID, record.Partition, record.Offset, time.Now())
		if errors.Is(err, repository.ErrEarlierOffset) {
			covered, verifyErr := (kafka.GroupProgress{Client: client, Topic: record.Topic, Group: schema.KafkaInputGroup(in.ID)}).Committed(ctx, kafka.Position{Partition: record.Partition, Offset: record.Offset})
			if verifyErr != nil {
				return verifyErr
			}
			if covered {
				client.AllowRebalance()
				continue
			}
		}
		if err != nil {
			return err
		}
		stage := "reject_wire"
		if record.Value == nil {
			err = recv.RejectWire(ctx, in.ID, "missing_payload")
		} else {
			stage, err = deliverKafka(ctx, recv, rules, in.ID, prepared, topicID, record)
		}
		if err != nil {
			client.PauseFetchPartitions(map[string][]int32{record.Topic: {record.Partition}})
			client.SetOffsets(map[string]map[int32]kgo.EpochOffset{record.Topic: {record.Partition: {Epoch: record.LeaderEpoch, Offset: record.Offset}}})
			previous, wasPaused := paused[record.Partition]
			if !wasPaused || previous.stage != stage || previous.offset != record.Offset {
				logging.From(ctx).Warn("Kafka partition waits for delivery retry", "event", "ingest.kafka.partition_paused", "input_id", in.ID, "partition", record.Partition, "offset", record.Offset, "stage", stage, "error", logging.Error(err))
			}
			paused[record.Partition] = retry{time.Now().Add(5 * time.Second), stage, record.Offset}
			client.AllowRebalance()
			continue
		}
		if err := client.CommitRecords(ctx, record); err != nil {
			return err
		}
		if _, ok := paused[record.Partition]; ok {
			delete(paused, record.Partition)
			logging.From(ctx).Info("Kafka partition delivery recovered", "event", "ingest.kafka.partition_recovered", "input_id", in.ID, "partition", record.Partition, "offset", record.Offset)
		}
		client.AllowRebalance()
	}
	return ctx.Err()
}

func deliverKafka(ctx context.Context, recv *Receiver, rules *RuleCache, id uuid.UUID, prepared repository.PreparedKafka, topicID uuid.UUID, r *kgo.Record) (string, error) {
	snapshot := Snapshot{InputID: id, InputName: prepared.SourceName, SourceRevision: prepared.SourceRevision, RuleID: prepared.ParsingRuleID, RuleVersion: prepared.ParsingRuleVersion, RuleName: prepared.ParsingRuleName, VendorName: prepared.VendorName, ProductName: prepared.ProductName}
	if err := json.Unmarshal(prepared.RawRetention, &snapshot.Retention); err != nil {
		return "retention_decode", err
	}
	rule, err := rules.program(ctx, snapshot, prepared.RuleDefinition)
	if err != nil {
		return "rule_load", err
	}
	return "receive", recv.Receive(ctx, snapshot, Incoming{Bytes: r.Value, ReceivedAtMS: prepared.ReceivedAt.UnixMilli(), Kafka: &KafkaPosition{TopicID: topicID, Partition: r.Partition, Offset: r.Offset}}, rule)
}
