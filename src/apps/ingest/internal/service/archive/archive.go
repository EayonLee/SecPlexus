// Package archive 按消费组归档标准事件与来源原文，存储和诊断均确认后再提交位点。
package archive

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/eventstore"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Worker 是单个归档消费组。失败后销毁消费者，确保重试从已提交位点开始。
type Worker struct {
	ready                     atomic.Bool
	catalog                   *event.Catalog
	store                     *eventstore.Store
	producer                  *kafka.Publisher
	source                    bool
	topic, group, diagnostics string
	limits                    config.Archive
	options                   []kgo.Opt
}

// New 创建消费组配置并限制拉取缓存和批次体积。首条超大消息允许单独处理。
func New(cfg config.Config, store *eventstore.Store, catalog *event.Catalog, producer *kafka.Publisher, source bool) (*Worker, error) {
	topics, err := kafka.PlatformTopics(cfg.Kafka.Namespace)
	if err != nil {
		return nil, err
	}
	w := &Worker{catalog: catalog, store: store, producer: producer, limits: cfg.Events, source: source, topic: topics.Events, group: topics.ArchiveGroup, diagnostics: topics.Failures}
	if source {
		w.topic, w.group = topics.SourceRecords, topics.SourceGroup
	}
	if w.limits.BatchBytes <= 0 || w.limits.BatchBytes > math.MaxInt32 || w.limits.BatchRecords <= 0 || w.limits.CheckInterval <= 0 {
		return nil, errors.New("invalid archive limits")
	}
	opts, err := kafka.Options(cfg.Kafka.Security)
	if err != nil {
		return nil, err
	}
	w.options = opts
	w.options = append(w.options,
		kgo.SeedBrokers(cfg.Kafka.Brokers...), kgo.ConsumeTopics(w.topic), kgo.ConsumerGroup(w.group),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll(), kgo.Balancers(kgo.RangeBalancer()),
		// 首次消费从最早位点开始。已提交位点被清理时报告缺口，禁止静默跳过。
		kgo.ConsumeResetOffset(kgo.NoResetOffset().AtStart()),
		kgo.FetchMaxWait(250*time.Millisecond), kgo.MaxConcurrentFetches(1),
		kgo.FetchMaxBytes(int32(w.limits.BatchBytes)), kgo.FetchMaxPartitionBytes(int32(w.limits.BatchBytes)),
	)
	return w, nil
}

// Ready 只在有效分配且已核对存储契约时返回真。
func (w *Worker) Ready() bool { return w.ready.Load() }

// Run 在批次之间检查重平衡、结构漂移和停机，连续失败只记录首次与恢复。
func (w *Worker) Run(ctx context.Context) {
	failed := false
	for ctx.Err() == nil {
		err := w.consume(ctx, &failed)
		w.ready.Store(false)
		if ctx.Err() != nil {
			return
		}
		if !failed {
			logging.From(ctx).WarnContext(ctx, "Could not archive records", "event", "ingest.archive.failed", "topic", w.topic, "error", logging.Error(err))
			failed = true
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

func (w *Worker) consume(ctx context.Context, failed *bool) error {
	if err := w.store.CheckWriter(ctx, w.source); err != nil {
		return err
	}
	client, err := kgo.NewClient(w.options...)
	if err != nil {
		return err
	}
	defer client.CloseAllowingRebalance()
	nextCheck := time.Now().Add(w.limits.CheckInterval)
	for ctx.Err() == nil {
		poll, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		fs := client.PollRecords(poll, w.limits.BatchRecords)
		cancel()
		if err := fs.Err(); err != nil && !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		records := fs.Records()
		for len(records) > 0 {
			n, bytes := 1, len(records[0].Value)
			for n < len(records) && len(records[n].Value) <= w.limits.BatchBytes-bytes {
				bytes += len(records[n].Value)
				n++
			}
			if err := w.write(ctx, records[:n]); err != nil {
				return err
			}
			if err := client.CommitRecords(ctx, records[:n]...); err != nil {
				return err
			}
			records = records[n:]
		}
		member, _ := client.GroupMetadata()
		w.ready.Store(member != "")
		client.AllowRebalance()
		if *failed && w.Ready() {
			logging.From(ctx).InfoContext(ctx, "Archive recovered", "event", "ingest.archive.recovered", "topic", w.topic)
			*failed = false
		}
		if time.Now().After(nextCheck) {
			if err := w.store.CheckWriter(ctx, w.source); err != nil {
				return err
			}
			nextCheck = time.Now().Add(w.limits.CheckInterval)
		}
	}
	return ctx.Err()
}

func (w *Worker) write(ctx context.Context, records []*kgo.Record) error {
	var events []eventstore.Row
	var sources []eventstore.SourceRecord
	type rejection struct {
		record *kgo.Record
		code   string
	}
	var rejected []rejection
	for _, r := range records {
		code := ""
		if w.source {
			v, err := eventstore.DecodeSource(r.Value)
			if err != nil {
				code = "invalid_source_record"
			} else {
				sources = append(sources, v)
			}
		} else {
			switch {
			case r.Value == nil || !utf8.Valid(r.Value):
				code = "invalid_event_encoding"
			case len(r.Value) > 4<<20:
				code = "event_too_large"
			default:
				v, err := eventstore.Project(w.catalog, r.Value)
				if err != nil {
					code = "invalid_event"
				} else {
					events = append(events, v)
				}
			}
		}
		if code != "" {
			rejected = append(rejected, rejection{r, code})
		}
	}
	if err := w.store.InsertEvents(ctx, events); err != nil {
		return err
	}
	if err := w.store.InsertSources(ctx, sources); err != nil {
		return err
	}
	for _, v := range rejected {
		r := v.record
		key := fmt.Sprintf("%s/%d/%d", w.topic, r.Partition, r.Offset)
		_, err := w.producer.Write(ctx, w.diagnostics, key, map[string]any{"topic": w.topic, "partition": r.Partition, "offset": r.Offset, "code": v.code, "stage": "archive"})
		if err != nil {
			return err
		}
	}
	return nil
}
