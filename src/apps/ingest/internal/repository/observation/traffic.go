package observation

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Diagnostic 保存已确认诊断的定位信息，不含设备报文。
type Diagnostic struct {
	ID         uuid.UUID       `json:"id"`
	SourceID   uuid.UUID       `json:"source_record_id"`
	ReceivedAt int64           `json:"received_at"`
	Stage      string          `json:"stage"`
	Code       string          `json:"code"`
	Status     string          `json:"raw_data_status"`
	ExpiresAt  *int64          `json:"raw_data_expires_at"`
	Position   *kafka.Position `json:"raw_data_position"`
}

type diagnosticEntry struct {
	input      uuid.UUID
	diagnostic Diagnostic
}

type bucket struct {
	input  uuid.UUID
	minute int64
}

// Store 聚合本实例短期观测并读写 Redis 窗口，Redis 不参与 Kafka 的确认。
type Store struct {
	client      *redis.Client
	mu          sync.Mutex
	counters    map[bucket]map[string]int64
	diagnostics []diagnosticEntry
	rejections  map[string]uint64
}

// NewStore 创建供所有接入协议共用的观测缓冲。
func NewStore(client *redis.Client) *Store {
	return &Store{client: client, counters: make(map[bucket]map[string]int64), rejections: make(map[string]uint64)}
}

// Count 按接收实例的 UTC 分钟分桶；仅在短临界区更新内存。
func (s *Store) Count(input uuid.UUID, event string) {
	if s == nil {
		return
	}
	now := time.Now().UnixMilli()
	k := bucket{input, now / 60000}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.counters[k]
	if m == nil {
		m = make(map[string]int64)
		s.counters[k] = m
	}
	m[event]++
	if event == "received" || event == "confirmed" {
		key := "last_" + event
		m[key] = max(now, m[key])
	}
}

// Rejected 汇总 Syslog 丢弃原因，避免在过载时逐帧写日志。
func (s *Store) Rejected(input uuid.UUID, reason string) {
	if s == nil {
		return
	}
	s.Count(input, "discarded")
	s.mu.Lock()
	s.rejections[reason]++
	s.mu.Unlock()
}

// Diagnostic 缓存最近确认的诊断，过载时优先保留新数据。
func (s *Store) Diagnostic(input uuid.UUID, d Diagnostic) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.diagnostics) >= 1000 {
		s.diagnostics = s.diagnostics[1:]
	}
	s.diagnostics = append(s.diagnostics, diagnosticEntry{input, d})
}

const setLatest = "local v=redis.call('HGET',KEYS[1],ARGV[1]); if not v or tonumber(v)<tonumber(ARGV[2]) then redis.call('HSET',KEYS[1],ARGV[1],ARGV[2]) end; return 1"

// Flush 提交一批增量。Redis 超时可能已经生效，因此不重投未确认的计数。
func (s *Store) Flush(ctx context.Context) error {
	s.mu.Lock()
	counts, diags, rejects := s.counters, s.diagnostics, s.rejections
	s.counters = make(map[bucket]map[string]int64)
	s.diagnostics = nil
	s.rejections = make(map[string]uint64)
	s.mu.Unlock()
	for reason, count := range rejects {
		logging.From(ctx).Warn("Discarded Syslog records", "event", "ingest.receive_rejection_summary", "reason", reason, "count", count)
	}
	pipe := s.client.Pipeline()
	for k, values := range counts {
		key := trafficKey(k.input, k.minute)
		for field, value := range values {
			if field == "last_confirmed" || field == "last_received" {
				pipe.Eval(ctx, setLatest, []string{key}, field, value)
			} else {
				pipe.HIncrBy(ctx, key, field, value)
			}
		}
		pipe.Expire(ctx, key, trafficTTLSeconds*time.Second)
		if pipe.Len() >= 1000 {
			if _, err := pipe.Exec(ctx); err != nil {
				return err
			}
		}
	}
	for _, entry := range diags {
		member, err := json.Marshal(entry.diagnostic)
		if err != nil {
			return err
		}
		key := recentDiagnosticsKey(entry.input)
		pipe.Eval(ctx, "redis.call('ZADD',KEYS[1],ARGV[1],ARGV[2]);redis.call('ZREMRANGEBYRANK',KEYS[1],0,-21);redis.call('EXPIRE',KEYS[1],ARGV[3]);return 1", []string{key}, entry.diagnostic.ReceivedAt, member, recentDiagnosticsTTLSeconds)
	}
	if pipe.Len() == 0 {
		return nil
	}
	_, err := pipe.Exec(ctx)
	return err
}

// Details 合并最近五个 UTC 分钟并返回至多 20 条诊断。
func (s *Store) Details(ctx context.Context, id uuid.UUID) (map[string]any, []Diagnostic, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	p := s.client.Pipeline()
	var rows []*redis.MapStringStringCmd
	now := time.Now().Unix() / 60
	for m := now - 4; m <= now; m++ {
		rows = append(rows, p.HGetAll(ctx, trafficKey(id, m)))
	}
	recent := p.ZRevRange(ctx, recentDiagnosticsKey(id), 0, 19)
	if _, err := p.Exec(ctx); err != nil {
		return nil, nil, err
	}
	stats := map[string]any{"last_received": nil, "last_confirmed": nil}
	fields := []string{"received", "confirmed", "parsed", "partial", "unclassified", "parse_failed", "output_events", "discarded", "last_received", "last_confirmed"}
	for _, field := range fields {
		var value int64
		timestamp := field == "last_received" || field == "last_confirmed"
		for _, r := range rows {
			if text := r.Val()[field]; text != "" {
				n, err := strconv.ParseInt(text, 10, 64)
				if err != nil {
					return nil, nil, err
				}
				if timestamp {
					value = max(value, n)
				} else {
					value += n
				}
			}
		}
		if !timestamp {
			stats[field] = value
		} else if value != 0 {
			stats[field] = time.UnixMilli(value).UTC()
		}
	}
	diags := make([]Diagnostic, 0, len(recent.Val()))
	for _, d := range recent.Val() {
		var item Diagnostic
		if err := json.Unmarshal([]byte(d), &item); err != nil {
			return nil, nil, err
		}
		diags = append(diags, item)
	}
	return stats, diags, nil
}
