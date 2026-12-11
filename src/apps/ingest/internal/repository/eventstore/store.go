// Package eventstore 管理 ClickHouse 事件与原文的写入和有界回查。
package eventstore

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
)

var databaseName = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]{0,62}$")

// Store 使用官方驱动的 HTTP 传输；连接池在进程内复用。
type Store struct {
	conn    clickhouse.Conn
	db      string
	timeout time.Duration
}

// Open 校验数据库标识，部署使用 TLS 时由系统信任库验证服务端。
func Open(cfg config.ClickHouse) (*Store, error) {
	if !databaseName.MatchString(cfg.Database) || cfg.Timeout <= 0 {
		return nil, errors.New("invalid ClickHouse database or timeout")
	}
	opts := &clickhouse.Options{
		Addr: []string{cfg.Address()}, Protocol: clickhouse.HTTP,
		Auth:        clickhouse.Auth{Database: "default", Username: cfg.Username, Password: cfg.Password},
		DialTimeout: cfg.Timeout, ReadTimeout: cfg.Timeout,
		// 异步确认会让 Kafka 位点领先于已落盘的数据。
		Settings: clickhouse.Settings{"async_insert": 0, "wait_end_of_query": 1},
	}
	if cfg.TLS {
		opts.TLS = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	conn, err := clickhouse.Open(opts)
	if err != nil {
		return nil, err
	}
	return &Store{conn: conn, db: cfg.Database, timeout: cfg.Timeout}, nil
}

// Close 释放连接池。
func (s *Store) Close() error { return s.conn.Close() }

// ReadEvent 只在授权时间范围内查询，FINAL 合并重复投递。
func (s *Store) ReadEvent(ctx context.Context, id uuid.UUID, fromMS, toMS int64) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var raw string
	err := s.conn.QueryRow(ctx, "SELECT event_json FROM "+s.db+".events FINAL WHERE event_time >= fromUnixTimestamp64Milli(?, 'UTC') AND event_time < fromUnixTimestamp64Milli(?, 'UTC') AND event_id = toUUID(?) LIMIT 1 SETTINGS max_threads=2,max_execution_time=5", fromMS, toMS, id.String()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !json.Valid([]byte(raw)) {
		return nil, errors.New("invalid archived event JSON")
	}
	return json.RawMessage(raw), nil
}

// SourceRecord 是 Kafka 原文信封；Raw 在传输层为 Base64，在存储层为原始字节。
type SourceRecord struct {
	InputID    uuid.UUID `json:"input_id"`         // 数据接入标识，也是读取原文的授权边界。
	ID         uuid.UUID `json:"source_record_id"` // 原文重投时保持不变。
	ReceivedAt int64     `json:"received_at"`      // 接收时刻，UTC Unix 毫秒。
	ExpiresAt  int64     `json:"expires_at"`       // 截止时刻，UTC Unix 毫秒，到期不可再读取。
	Raw        []byte    `json:"raw_data"`         // 完整原字节，保留非 UTF-8 报文。
}

// ReadSource 使用完整排序键点查，在 ClickHouse 物理清理前也不可读过期原文。
func (s *Store) ReadSource(ctx context.Context, inputID uuid.UUID, receivedAtMS int64, id uuid.UUID) (*SourceRecord, error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	r := &SourceRecord{InputID: inputID, ID: id, ReceivedAt: receivedAtMS}
	var raw string
	err := s.conn.QueryRow(ctx, "SELECT raw_data,toUnixTimestamp64Milli(expires_at) FROM "+s.db+".source_records FINAL WHERE input_id=toUUID(?) AND received_at=fromUnixTimestamp64Milli(?, 'UTC') AND source_record_id=toUUID(?) AND expires_at>now64(3,'UTC') LIMIT 1 SETTINGS max_threads=2,max_execution_time=5", inputID.String(), receivedAtMS, id.String()).Scan(&raw, &r.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Raw = []byte(raw)
	return r, nil
}

// InsertSources 在 ClickHouse 确认整个批次后返回，原文不经过 UTF-8 转换。
func (s *Store) InsertSources(ctx context.Context, records []SourceRecord) error {
	if len(records) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	b, err := s.conn.PrepareBatch(ctx, "INSERT INTO "+s.db+".source_records (input_id,received_at,source_record_id,expires_at,raw_data,size_bytes)")
	if err != nil {
		return err
	}
	defer func() { _ = b.Close() }()
	for _, r := range records {
		if err = b.Append(r.InputID, time.UnixMilli(r.ReceivedAt).UTC(), r.ID, time.UnixMilli(r.ExpiresAt).UTC(), string(r.Raw), uint32(len(r.Raw))); err != nil {
			return err
		}
	}
	return b.Send()
}
