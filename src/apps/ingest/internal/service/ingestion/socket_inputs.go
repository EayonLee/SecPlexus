package ingestion

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"strconv"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/syslog"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	inputconfig "github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// RunSources 管理动态接入监听和 Kafka 消费组。配置版本变化时先回收旧实例，再接管端口或分区。
func RunSources(ctx context.Context, cfg config.Input, host string, store *repository.Store, recv *Receiver, rules *RuleCache) error {
	if cfg.Syslog.Host != "" {
		host = cfg.Syslog.Host
	}
	slots := make(chan struct{}, 256)
	group, ctx := errgroup.WithContext(ctx)
	group.Go(func() error {
		return watchInputs(ctx, store, enum.InputSyslog, cfg.Syslog.ReloadInterval, func(ctx context.Context, input repository.SocketInput) error {
			return listenSyslog(ctx, input, cfg.Syslog.FrameBytes, host, slots, recv, rules)
		})
	})
	group.Go(func() error {
		return watchInputs(ctx, store, enum.InputKafka, cfg.Kafka.ReloadInterval, func(ctx context.Context, input repository.SocketInput) error {
			return consumeKafka(ctx, input, cfg.Kafka, store, recv, rules)
		})
	})
	return group.Wait()
}

type sourceVersion struct {
	revision    int64
	rule        uuid.UUID
	ruleVersion int64
}

type sourceTask struct {
	version sourceVersion
	cancel  context.CancelFunc
	done    chan struct{}
}

func watchInputs(ctx context.Context, store *repository.Store, protocol enum.InputProtocol, interval time.Duration, run func(context.Context, repository.SocketInput) error) error {
	running := map[uuid.UUID]sourceTask{}
	timer := time.NewTicker(interval)
	defer timer.Stop()
	defer func() {
		for _, task := range running {
			task.cancel()
		}
		for _, task := range running {
			<-task.done
		}
	}()
	failed := false
	for ctx.Err() == nil {
		inputs, err := store.SocketInputs(ctx, protocol)
		if err != nil {
			if !failed && ctx.Err() == nil {
				logging.From(ctx).Warn("Could not refresh Ingest sources", "event", "ingest.inputs.refresh_failed", "protocol", protocol)
			}
			failed = true
		} else {
			if failed {
				logging.From(ctx).Info("Ingest source refresh recovered", "event", "ingest.inputs.refresh_recovered", "protocol", protocol)
			}
			failed = false
			wanted := make(map[uuid.UUID]sourceVersion, len(inputs))
			for _, in := range inputs {
				wanted[in.ID] = sourceVersion{in.Revision, in.RuleID, in.RuleVersion}
			}
			for id, task := range running {
				if v, ok := wanted[id]; ok && v == task.version {
					select {
					case <-task.done:
					default:
						continue
					}
				}
				task.cancel()
				<-task.done
				delete(running, id)
			}
			for _, in := range inputs {
				if _, ok := running[in.ID]; ok {
					continue
				}
				taskCtx, cancel := context.WithCancel(ctx)
				task := sourceTask{wanted[in.ID], cancel, make(chan struct{})}
				running[in.ID] = task
				go func() {
					defer close(task.done)
					if err := run(taskCtx, in); err != nil && taskCtx.Err() == nil {
						logging.From(taskCtx).Warn("Could not run Ingest source", "event", "ingest.input.stopped", "protocol", protocol, "input_id", in.ID, "error", logging.Error(err))
					}
				}()
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
	}
	return nil
}

func listenSyslog(ctx context.Context, input repository.SocketInput, frameBytes int, host string, slots chan struct{}, recv *Receiver, rules *RuleCache) error {
	var cfg struct {
		Port      uint16                   `json:"port"`
		Retention inputconfig.RawRetention `json:"raw_retention"`
	}
	if err := json.Unmarshal(input.Configuration, &cfg); err != nil {
		return err
	}
	if cfg.Port == 0 {
		return errors.New("missing Syslog port")
	}
	snapshot := Snapshot{InputID: input.ID, InputName: input.Name, SourceRevision: input.Revision, RuleID: input.RuleID, RuleVersion: input.RuleVersion, RuleName: input.RuleName, VendorName: input.VendorName, ProductName: input.ProductName, Retention: cfg.Retention}
	rule, err := rules.program(ctx, snapshot, input.RuleDefinition)
	if err != nil {
		return err
	}
	return syslog.Listen(ctx, net.JoinHostPort(host, strconv.Itoa(int(cfg.Port))), frameBytes, slots, func(ctx context.Context, wire []byte) {
		if err := recv.Receive(ctx, snapshot, Incoming{Bytes: wire, ReceivedAtMS: time.Now().UnixMilli()}, rule); err != nil {
			reason := "syslog_publish_failed"
			if errors.Is(err, ErrBusy) {
				reason = "syslog_busy"
			}
			recv.SyslogDiscarded(ctx, input.ID, reason)
		}
	}, func(ctx context.Context, code string) {
		reason := "syslog_invalid_frame"
		if code == "message_too_large" {
			reason = "syslog_message_too_large"
		}
		recv.SyslogDiscarded(ctx, input.ID, reason)
		_ = recv.RejectWire(ctx, input.ID, code)
	})
}
