package service

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

// ArchiveProgress 判断原文消费者是否已确认超过该记录的位置。
type ArchiveProgress interface {
	Passed(context.Context, kafka.Position) (bool, error)
}

// EventReads 使用归档和短期诊断定位事件及其原始字节。
type EventReads struct {
	Store        *eventstore.Store
	Observations *observation.Store
	Progress     ArchiveProgress
}

// RawRead 描述原文的保留状态，只有可用时才携带字节。
type RawRead struct {
	Status    string
	Bytes     []byte
	ExpiresAt *int64
}

var ErrEventMissing = errors.New("archived event or diagnostic not found")

// BoundsMillis 向上对齐到毫秒，半开时间窗口两端都保留亚毫秒语义。
func BoundsMillis(t time.Time) int64 {
	ms := t.UnixMilli()
	if t.Nanosecond()%1_000_000 != 0 {
		ms++
	}
	return ms
}

// Read 在有界时间片中查找事件文档。
func (s EventReads) Read(ctx context.Context, id uuid.UUID, from, to time.Time) (json.RawMessage, error) {
	raw, err := s.Store.ReadEvent(ctx, id, BoundsMillis(from), BoundsMillis(to))
	if err == nil && raw == nil {
		return nil, ErrEventMissing
	}
	return raw, err
}

// InputRaw 优先读取有效的原文归档，未落库时用诊断中的提交位置判定积压。
func (s EventReads) InputRaw(ctx context.Context, input, record uuid.UUID, received int64) (RawRead, error) {
	row, err := s.Store.ReadSource(ctx, input, received, record)
	if err != nil {
		return RawRead{}, err
	}
	if row != nil {
		return RawRead{"available", row.Raw, &row.ExpiresAt}, nil
	}
	_, entries, err := s.Observations.Details(ctx, input)
	if err != nil {
		return RawRead{}, err
	}
	for _, d := range entries {
		if d.SourceID == record && d.ReceivedAt == received {
			return s.resolve(ctx, input, record, received, RawRead{Status: d.Status, ExpiresAt: d.ExpiresAt}, d.Position)
		}
	}
	return RawRead{}, ErrEventMissing
}

// EventRaw 只信任归档文档中的内部来源上下文，再用完整主键读取原文。
func (s EventReads) EventRaw(ctx context.Context, raw json.RawMessage) (RawRead, error) {
	var doc struct {
		Metadata struct {
			SPX struct {
				Status    string    `json:"raw_data_status"`
				Expires   *int64    `json:"raw_data_expires_at"`
				Input     uuid.UUID `json:"input_id"`
				Record    uuid.UUID `json:"source_record_id"`
				Received  *int64    `json:"received_at"`
				Partition *int32    `json:"raw_data_partition"`
				Offset    *int64    `json:"raw_data_offset"`
			} `json:"spx"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return RawRead{}, err
	}
	r := doc.Metadata.SPX
	if r.Status == "" {
		r.Status = "disabled"
	}
	read := RawRead{Status: r.Status, ExpiresAt: r.Expires}
	if r.Status == "queued" && r.Expires != nil && *r.Expires > time.Now().UnixMilli() {
		if r.Input == uuid.Nil || r.Record == uuid.Nil || r.Received == nil || !event.StorableMillis(*r.Received) {
			return RawRead{}, errors.New("invalid raw event reference")
		}
		row, err := s.Store.ReadSource(ctx, r.Input, *r.Received, r.Record)
		if err != nil {
			return RawRead{}, err
		}
		if row != nil {
			read.Status = "available"
			read.Bytes = row.Raw
			return read, nil
		}
		var pos *kafka.Position
		if r.Partition != nil && r.Offset != nil {
			pos = &kafka.Position{Partition: *r.Partition, Offset: *r.Offset}
		}
		return s.resolve(ctx, r.Input, r.Record, *r.Received, read, pos)
	}
	return s.resolve(ctx, r.Input, r.Record, 0, read, nil)
}

func (s EventReads) resolve(ctx context.Context, input, record uuid.UUID, received int64, read RawRead, pos *kafka.Position) (RawRead, error) {
	switch read.Status {
	case "disabled", "size_exceeded":
		return read, nil
	case "queued":
	default:
		return RawRead{}, errors.New("unknown retention status")
	}
	if read.ExpiresAt == nil {
		return RawRead{}, errors.New("missing raw expiry")
	}
	if *read.ExpiresAt <= time.Now().UnixMilli() {
		read.Status = "expired"
		return read, nil
	}
	read.Status = "unavailable"
	if pos == nil || s.Progress == nil {
		return read, nil
	}
	passed, err := s.Progress.Passed(ctx, *pos)
	if err != nil {
		return read, err
	}
	if passed {
		// 消费位点可能在第一次原文查询结束后刚提交，再查一次避免误报缺失。
		row, err := s.Store.ReadSource(ctx, input, received, record)
		if err != nil {
			return read, err
		}
		if row != nil {
			read.Status = "available"
			read.Bytes = row.Raw
			return read, nil
		}
	} else {
		read.Status = "pending"
	}
	if *read.ExpiresAt <= time.Now().UnixMilli() {
		read.Status = "expired"
	}
	return read, nil
}
