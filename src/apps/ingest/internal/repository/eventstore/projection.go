package eventstore

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	schema "github.com/EayonLee/SecPlexus/src/apps/ingest/schema/events"
)

type projectionColumn struct{ Name, Path, Type, Conversion string }

var projection = sync.OnceValues(func() ([]projectionColumn, error) {
	var spec struct{ Columns []projectionColumn }
	data, err := schema.Files.ReadFile("projection.json")
	if err != nil {
		return nil, err
	}
	err = json.Unmarshal(data, &spec)
	return spec.Columns, err
})

// Row 保持目录定义的写入顺序，只有通过投影校验才能构造。
type Row struct{ values []any }

// Project 校验 Kafka 事件契约，并依目录产生类型化列值。保留完整标准事件 JSON。
func Project(c *event.Catalog, data []byte) (Row, error) {
	if len(data) > 4<<20 || !utf8.Valid(data) {
		return Row{}, errors.New("invalid event encoding or size")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var d map[string]any
	if err := dec.Decode(&d); err != nil {
		return Row{}, err
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF || !c.ValidArchive(d) {
		return Row{}, errors.New("invalid archived event")
	}
	cols, err := projection()
	if err != nil {
		return Row{}, err
	}
	row := Row{values: make([]any, 0, len(cols)+1)}
	for _, col := range cols {
		v, err := col.value(d, data)
		if err != nil {
			return Row{}, fmt.Errorf("project %s: %w", col.Name, err)
		}
		row.values = append(row.values, v)
	}
	meta, _ := d["metadata"].(map[string]any)
	spx, _ := meta["spx"].(map[string]any)
	outcome, _ := spx["parse.outcome"].(string)
	uid, _ := event.Integer(d["class_uid"])
	if outcome != "ok" && outcome != "partial" && (outcome != "error" || uid != 0) {
		return Row{}, errors.New("invalid parse outcome")
	}
	row.values = append(row.values, outcome)
	return row, nil
}

func (col projectionColumn) value(d map[string]any, data []byte) (any, error) {
	v, ok := event.ValueAt(d, col.Path)
	if col.Conversion == "first_blank_to_null" {
		list, _, _ := strings.Cut(col.Path, "[]")
		arr, _ := event.ValueAt(d, list)
		items, _ := arr.([]any)
		if len(items) == 0 {
			return nil, nil
		}
		first, _ := items[0].(map[string]any)
		v, ok = first["name"]
	}
	if !ok && strings.Contains(col.Type, "Nullable(") {
		return nil, nil
	}
	s, isString := v.(string)
	n, isInt := event.Integer(v)
	switch col.Conversion {
	case "event_json":
		return string(data), nil
	case "uuid", "optional_uuid":
		id, err := uuid.Parse(s)
		if err == nil && id != uuid.Nil {
			return id, nil
		}
	case "epoch_millis":
		if isInt && event.StorableMillis(n) {
			return time.UnixMilli(n).UTC(), nil
		}
	case "unsigned":
		if !isInt || n < 0 {
			break
		}
		switch strings.TrimSuffix(strings.TrimPrefix(col.Type, "Nullable("), ")") {
		case "UInt16":
			if n <= 65535 {
				return uint16(n), nil
			}
		case "UInt8":
			if n <= 255 {
				return uint8(n), nil
			}
		case "UInt32":
			if n <= 4294967295 {
				return uint32(n), nil
			}
		case "UInt64":
			return uint64(n), nil
		}
	case "string", "blank_to_null", "first_blank_to_null":
		if isString {
			if s == "" && col.Conversion != "string" {
				return nil, nil
			}
			return s, nil
		}
	case "ipv4_mapped_ipv6":
		if ip := net.ParseIP(s); ip != nil {
			return ip.To16(), nil
		}
	}
	return nil, errors.New("invalid column value")
}

// InsertEvents 批次发送成功才返回；重投由事件表的排序键消除逻辑重复。
func (s *Store) InsertEvents(ctx context.Context, rows []Row) error {
	if len(rows) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	cols, err := projection()
	if err != nil {
		return err
	}
	types := make([]clickhouse.ColumnNameAndType, 0, len(cols)+1)
	names := make([]string, 0, len(cols)+1)
	for _, c := range cols {
		names = append(names, c.Name)
		types = append(types, clickhouse.ColumnNameAndType{Name: c.Name, Type: c.Type})
	}
	names = append(names, "parse_outcome")
	types = append(types, clickhouse.ColumnNameAndType{Name: "parse_outcome", Type: "LowCardinality(String)"})
	ctx = clickhouse.Context(ctx, clickhouse.WithColumnNamesAndTypes(types))
	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO "+s.db+".events ("+strings.Join(names, ",")+")")
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	for _, r := range rows {
		if err = b.Append(r.values...); err != nil {
			return err
		}
	}
	return b.Send()
}

// DecodeSource 在 Kafka 边界限制消息大小、标识、保留时间和 Base64 解码后的长度。
func DecodeSource(data []byte) (SourceRecord, error) {
	const maxBytes = 512 * 1024
	var wire struct {
		InputID  uuid.UUID `json:"input_id"`
		ID       uuid.UUID `json:"source_record_id"`
		Received *int64    `json:"received_at"`
		Expires  *int64    `json:"expires_at"`
		Raw      *string   `json:"raw_data"`
	}
	invalid := errors.New("invalid source record")
	if len(data) > 704*1024 || !utf8.Valid(data) || json.Unmarshal(data, &wire) != nil || wire.Raw == nil || wire.Received == nil || wire.Expires == nil || wire.ID == uuid.Nil || wire.InputID == uuid.Nil {
		return SourceRecord{}, invalid
	}
	received, expires := *wire.Received, *wire.Expires
	if !event.StorableMillis(received) || !event.StorableMillis(expires) {
		return SourceRecord{}, invalid
	}
	const dayMS int64 = 24 * 60 * 60 * 1000
	retainedMS := expires - received
	if retainedMS < dayMS || retainedMS > 365*dayMS || len(*wire.Raw) > base64.StdEncoding.EncodedLen(maxBytes) || strings.ContainsAny(*wire.Raw, "\r\n") {
		return SourceRecord{}, invalid
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(*wire.Raw)
	if err != nil || len(raw) > maxBytes {
		return SourceRecord{}, invalid
	}
	return SourceRecord{InputID: wire.InputID, ID: wire.ID, ReceivedAt: received, ExpiresAt: expires, Raw: raw}, nil
}
