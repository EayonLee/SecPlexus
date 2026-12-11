package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
)

// ErrEarlierOffset 表示这个位点早于数据库准备水位，必须向 broker 验证提交。
var ErrEarlierOffset = errors.New("kafka record precedes prepared offset")

// ErrKafkaIdentity 表示主题已重建或接入配置已经改变。
var ErrKafkaIdentity = errors.New("kafka source identity changed")

// SocketInput 是启用的 Kafka 或 Syslog 接入与绑定规则的一致快照。
type SocketInput = sqlcgen.SocketInputsRow

// SocketInputs 只读取指定协议的启用接入。
func (store *Store) SocketInputs(ctx context.Context, protocol enum.InputProtocol) ([]SocketInput, error) {
	return store.queries.SocketInputs(ctx, protocol)
}

// PreparedKafka 保存分区首次准备时的规则、留存策略和接收时间。
type PreparedKafka struct {
	sqlcgen.KafkaBoundaryAtOffsetRow
	ReceivedAt time.Time
}

// PrepareKafka 在单个分区行锁下推进准备水位。事务不等待网络投递，也不表示 Kafka 已提交。
func (store *Store) PrepareKafka(ctx context.Context, in SocketInput, topic uuid.UUID, partition int32, offset int64, received time.Time) (PreparedKafka, error) {
	var result PreparedKafka
	if topic == uuid.Nil || partition < 0 || offset < 0 {
		return result, ErrKafkaIdentity
	}
	received = received.UTC().Truncate(time.Millisecond)
	err := store.transact(ctx, func(q *sqlcgen.Queries) error {
		if err := q.EnsureKafkaHead(ctx, sqlcgen.EnsureKafkaHeadParams{InputID: in.ID, Partition: partition, TopicID: topic, FirstOffset: offset, PreparedReceivedAt: received}); err != nil {
			return err
		}
		head, err := q.LockKafkaHead(ctx, sqlcgen.LockKafkaHeadParams{InputID: in.ID, Partition: partition})
		if err != nil {
			return err
		}
		if head.TopicID != topic {
			return ErrKafkaIdentity
		}
		if head.PreparedThrough > offset {
			return ErrEarlierOffset
		}
		snapshot, err := q.KafkaBoundaryAtOffset(ctx, sqlcgen.KafkaBoundaryAtOffsetParams{InputID: in.ID, Partition: partition, FirstOffset: offset})
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if errors.Is(err, sql.ErrNoRows) || (offset > head.PreparedThrough && (snapshot.SourceRevision != in.Revision || snapshot.ParsingRuleID != in.RuleID || snapshot.ParsingRuleVersion != in.RuleVersion)) {
			current, err := q.LockKafkaInput(ctx, in.ID)
			if err != nil {
				return err
			}
			if current.ID != in.RuleID || current.Version != in.RuleVersion || current.Revision != in.Revision {
				return ErrKafkaIdentity
			}
			var config struct {
				Retention json.RawMessage `json:"raw_retention"`
			}
			if err = json.Unmarshal(in.Configuration, &config); err != nil {
				return err
			}
			if config.Retention == nil {
				config.Retention = json.RawMessage("null")
			}
			row, err := q.InsertKafkaBoundary(ctx, sqlcgen.InsertKafkaBoundaryParams{InputID: in.ID, Partition: partition, FirstOffset: offset, SourceRevision: in.Revision, SourceName: in.Name, VendorName: in.VendorName, ProductName: in.ProductName, ParsingRuleID: in.RuleID, ParsingRuleVersion: in.RuleVersion, ParsingRuleName: in.RuleName, RuleDefinition: in.RuleDefinition, RawRetention: config.Retention})
			if err != nil {
				return err
			}
			snapshot = sqlcgen.KafkaBoundaryAtOffsetRow(row)
		}
		if snapshot.ExecutionContract != "rule-v1" {
			return ErrKafkaIdentity
		}
		result = PreparedKafka{snapshot, head.PreparedReceivedAt.UTC()}
		if offset > head.PreparedThrough {
			result.ReceivedAt = received
			return q.AdvanceKafkaHead(ctx, sqlcgen.AdvanceKafkaHeadParams{InputID: in.ID, Partition: partition, PreparedThrough: offset, PreparedReceivedAt: received})
		}
		return nil
	})
	return result, err
}
