// Package ingestion 负责报文接收后的执行与平台投递。
package ingestion

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/semaphore"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

// ErrBusy 表示接收处理预算暂时不足。
var ErrBusy = errors.New("ingest receive capacity exhausted")

// KafkaPosition 是源 Kafka 的主题 UUID、分区及位点。
type KafkaPosition struct {
	TopicID   uuid.UUID
	Partition int32
	Offset    int64
}

// SourceID 为相同源位点派生可重放标识。
func (position KafkaPosition) SourceID(inputID uuid.UUID) uuid.UUID {
	key := fmt.Appendf(nil, "spx-kafka-source/%s/%s/%d/%d", inputID, position.TopicID, position.Partition, position.Offset)
	return uuid.NewSHA1(uuid.NameSpaceOID, key)
}

// Snapshot 保存此次执行采用的接入和规则版本及原文留存策略。
type Snapshot struct {
	InputID        uuid.UUID
	InputName      string
	SourceRevision int64
	RuleID         uuid.UUID
	RuleName       string
	RuleVersion    int64
	VendorName     string
	ProductName    string
	Retention      input.RawRetention
}

// Incoming 是分帧后的原始报文及其平台接收时间。
type Incoming struct {
	Bytes        []byte
	ReceivedAtMS int64
	Kafka        *KafkaPosition
}

type publisher interface {
	Write(ctx context.Context, topic, key string, value any) (kafka.Position, error)
}

// Receiver 实施资源预算并确认每条报文的全部平台输出。
type Receiver struct {
	observations *observation.Store
	publisher    publisher
	topics       kafka.Topics
	workers      *semaphore.Weighted
	bytes        *semaphore.Weighted
	maxBytes     int64
}

// NewReceiver 初始化在线接入的并发和原始报文字节预算。
func NewReceiver(producer publisher, topics kafka.Topics, workers int, maxBytes int64) (*Receiver, error) {
	if workers < 1 || maxBytes < 1 || topics.Events == "" || topics.Failures == "" || topics.SourceRecords == "" {
		return nil, errors.New("invalid Ingest receiver settings")
	}
	return &Receiver{
		publisher: producer, topics: topics, workers: semaphore.NewWeighted(int64(workers)),
		bytes: semaphore.NewWeighted(maxBytes), maxBytes: maxBytes,
	}, nil
}

type rawReceipt struct {
	status    string
	expiresAt int64
	position  kafka.Position
}

func (receipt rawReceipt) metadata(fields map[string]any, event bool) {
	fields["raw_data_status"] = receipt.status
	if receipt.status != "queued" {
		return
	}
	fields["raw_data_expires_at"] = receipt.expiresAt
	if event {
		fields["raw_data_partition"] = receipt.position.Partition
		fields["raw_data_offset"] = receipt.position.Offset
	} else {
		fields["raw_data_position"] = receipt.position
	}
}

// Receive 发布原文和各候选输出，调用方在全部输出得到确认后才提交源位点。
// VRL 执行器断开属于暂时故障，保留原位点供重试。
func (receiver *Receiver) Receive(ctx context.Context, snapshot Snapshot, record Incoming, rule *parsingrule.Rule) error {
	receiver.observations.Count(snapshot.InputID, "received")
	sourceID := uuid.New()
	if record.Kafka != nil {
		sourceID = record.Kafka.SourceID(snapshot.InputID)
	}
	size := int64(len(record.Bytes))
	if size > receiver.maxBytes && record.Kafka != nil {
		receipt := rawReceipt{status: "disabled"}
		if snapshot.Retention.Enabled {
			receipt.status = "size_exceeded"
		}
		return receiver.failedParse(ctx, snapshot, sourceID, record, receipt, "message_too_large")
	}
	if !receiver.bytes.TryAcquire(size) {
		return ErrBusy
	}
	defer receiver.bytes.Release(size)
	if !receiver.workers.TryAcquire(1) {
		return ErrBusy
	}
	receipt, err := receiver.retain(ctx, snapshot, sourceID, record)
	if err != nil {
		receiver.workers.Release(1)
		return err
	}
	outputs, code, err := func() ([]normalizedOutput, string, error) {
		defer receiver.workers.Release(1)
		return normalize(ctx, snapshot, sourceID, record, rule)
	}()
	if err != nil {
		return err
	}
	if code != "" {
		return receiver.failedParse(ctx, snapshot, sourceID, record, receipt, code)
	}
	valid, unknown := 0, 0
	for _, out := range outputs {
		if out.issue == nil {
			valid++
		} else if out.issue.Code == "unknown_class" {
			unknown++
		}
	}
	outcome := "parsed"
	switch {
	case valid == 0 && unknown > 0 && unknown == len(outputs):
		outcome = "unclassified"
	case valid == 0:
		outcome = "parse_failed"
	case valid < len(outputs):
		outcome = "partial"
	}
	receiver.observations.Count(snapshot.InputID, outcome)
	for index, out := range outputs {
		if out.issue != nil {
			if err := receiver.sendDiagnostic(ctx, snapshot, sourceID, record, receipt, &index, out.issue, ""); err != nil {
				return err
			}
			continue
		}
		id, document := out.id, out.document
		fields := document["metadata"].(map[string]any)["spx"].(map[string]any)
		fields["source_record_id"] = sourceID
		fields["input_name"] = snapshot.InputName
		fields["source_revision"] = snapshot.SourceRevision
		fields["output_index"] = index
		receipt.metadata(fields, true)
		key := id.String()
		for _, path := range []string{"src_endpoint.ip", "device.hostname", "user.name"} {
			if value, _ := event.ValueAt(document, path); value != nil {
				if text, ok := value.(string); ok {
					key = text
					break
				}
			}
		}
		if _, err := receiver.publisher.Write(ctx, receiver.topics.Events, key, document); err != nil {
			return err
		}
		receiver.observations.Count(snapshot.InputID, "output_events")
	}
	receiver.observations.Count(snapshot.InputID, "confirmed")
	return nil
}

type normalizedOutput struct {
	id       uuid.UUID
	document map[string]any
	issue    *event.Issue
}

// normalize 仅占用解析额度。Kafka 确认期间继续保留在途字节预算以限制内存。
func normalize(ctx context.Context, snapshot Snapshot, sourceID uuid.UUID, record Incoming, rule *parsingrule.Rule) ([]normalizedOutput, string, error) {
	parsed, err := rule.Parse(ctx, vrl.Record{Message: record.Bytes, ReceivedAtMS: record.ReceivedAtMS})
	if err != nil || parsed.Code != "" {
		return nil, parsed.Code, err
	}
	outputs := make([]normalizedOutput, len(parsed.Candidates))
	for i, candidate := range parsed.Candidates {
		if candidate.Issue != nil {
			outputs[i].issue = candidate.Issue
			continue
		}
		out := &outputs[i]
		out.id = outputID(sourceID, &i)
		out.document, out.issue = rule.Normalize(candidate.Fields, event.Context{
			InputID: snapshot.InputID.String(), EventID: out.id.String(), Vendor: snapshot.VendorName, Product: snapshot.ProductName, ReceivedAtMS: record.ReceivedAtMS,
			Rule: &event.RuleProvenance{Name: snapshot.RuleName, ID: snapshot.RuleID.String(), Version: &snapshot.RuleVersion},
		})
	}
	return outputs, "", nil
}

func (receiver *Receiver) retain(ctx context.Context, snapshot Snapshot, id uuid.UUID, record Incoming) (rawReceipt, error) {
	policy := snapshot.Retention
	if !policy.Enabled {
		return rawReceipt{status: "disabled"}, nil
	}
	if policy.Days < 1 || policy.Days > 365 || policy.MaxBytes < 1 || policy.MaxBytes > 512*1024 {
		return rawReceipt{}, errors.New("invalid Ingest raw retention policy")
	}
	if len(record.Bytes) > policy.MaxBytes {
		return rawReceipt{status: "size_exceeded"}, nil
	}
	expiresAt := record.ReceivedAtMS + int64(policy.Days)*(24*time.Hour).Milliseconds()
	raw := record.Bytes
	if raw == nil {
		raw = []byte{}
	}
	document := map[string]any{
		"input_id": snapshot.InputID, "source_record_id": id,
		"received_at": record.ReceivedAtMS, "expires_at": expiresAt, "raw_data": raw,
	}
	position, err := receiver.publisher.Write(ctx, receiver.topics.SourceRecords, id.String(), document)
	if err != nil {
		return rawReceipt{}, err
	}
	return rawReceipt{status: "queued", expiresAt: expiresAt, position: position}, nil
}

func outputID(source uuid.UUID, index *int) uuid.UUID {
	if index == nil {
		return uuid.NewSHA1(source, []byte("spx-kafka-output/v1/record"))
	}
	return uuid.NewSHA1(source, strconv.AppendInt([]byte("spx-kafka-output/v1/event/"), int64(*index), 10))
}

func (receiver *Receiver) sendDiagnostic(ctx context.Context, snapshot Snapshot, sourceID uuid.UUID, record Incoming, receipt rawReceipt, index *int, issue *event.Issue, code string) error {
	document := map[string]any{"input_id": snapshot.InputID, "source_record_id": sourceID, "received_at": record.ReceivedAtMS}
	if issue != nil {
		document["stage"], document["index"], document["issue"] = "normalize", index, issue
	} else {
		document["stage"], document["code"] = "parse", code
	}
	receipt.metadata(document, false)
	if record.Kafka != nil {
		document["partition"] = record.Kafka.Partition
		document["offset"] = record.Kafka.Offset
	}
	id := outputID(sourceID, index)
	_, err := receiver.publisher.Write(ctx, receiver.topics.Failures, id.String(), document)
	if err == nil {
		d := observation.Diagnostic{ID: id, SourceID: sourceID, ReceivedAt: record.ReceivedAtMS, Code: code, Stage: "parse", Status: receipt.status}
		if issue != nil {
			d.Stage = "normalize"
			d.Code = issue.Code
		}
		if receipt.status == "queued" {
			d.Position = &receipt.position
			d.ExpiresAt = &receipt.expiresAt
		}
		receiver.observations.Diagnostic(snapshot.InputID, d)
	}
	return err
}

// Observe 由启动入口在开始接收请求前注入短期流量统计。
func (receiver *Receiver) Observe(stats *observation.Store) { receiver.observations = stats }

// RejectWire 发布分帧错误，不将无效帧当作可重放的完整报文。
func (receiver *Receiver) RejectWire(ctx context.Context, id uuid.UUID, code string) error {
	_, err := receiver.publisher.Write(ctx, receiver.topics.Failures, id.String(), map[string]any{"input_id": id, "stage": "receive", "code": code})
	return err
}

// SyslogDiscarded 汇总没有源端重试能力的 Syslog 丢帧。
func (receiver *Receiver) SyslogDiscarded(_ context.Context, id uuid.UUID, reason string) {
	receiver.observations.Rejected(id, reason)
}

func (receiver *Receiver) failedParse(ctx context.Context, snapshot Snapshot, id uuid.UUID, record Incoming, receipt rawReceipt, code string) error {
	receiver.observations.Count(snapshot.InputID, "parse_failed")
	if err := receiver.sendDiagnostic(ctx, snapshot, id, record, receipt, nil, nil, code); err != nil {
		return err
	}
	receiver.observations.Count(snapshot.InputID, "confirmed")
	return nil
}
