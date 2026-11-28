package bootstrap

import (
	"context"
	"maps"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// sourceRefresher 让运行期的接入点集合跟随数据库变化。
//
// 数据库不可访问时，上一份快照只在租期内可用。单条配置损坏时只隔离对应接入。
type sourceRefresher struct {
	pool         *pgxpool.Pool
	registry     *input.Memory
	interval     time.Duration
	observations *observation.Store
	activation   func(input.Entry) input.ChannelActivation

	mu            sync.RWMutex
	targets       map[string]input.SourceActivation
	state         logging.DependencyState
	lastConfirmed time.Time // 最近一次完成配置及运行确认的本地时间。
}

// newSourceRefresher 创建刷新器。
func newSourceRefresher(pool *pgxpool.Pool, registry *input.Memory, observations *observation.Store, activation func(input.Entry) input.ChannelActivation, interval time.Duration) *sourceRefresher {
	if interval <= 0 {
		interval = repository.ReloadInterval
	}

	return &sourceRefresher{pool: pool, registry: registry, interval: interval, observations: observations, activation: activation}
}

const sourceLease = 15 * time.Second

// Load 读取一次权威快照，失败时不会续期。
func (r *sourceRefresher) Load(ctx context.Context) error {
	expires := time.Now().Add(sourceLease)
	loadContext, cancel := context.WithTimeout(ctx, r.interval)
	defer cancel()
	phase := "load_inputs"
	snapshot, err := repository.LoadInputs(loadContext, r.pool)
	if err == nil {
		phase = "participate"
		err = r.observations.Participate(loadContext, expires)
	}
	if err != nil {
		r.state.Observe(ctx, "input_configuration", phase, err)
		return err
	}

	r.registry.ReplaceUntil(snapshot.Entries, expires)
	for _, entry := range snapshot.Entries {
		target := snapshot.Targets[entry.ID]
		state := r.activation(entry)
		target.Online, target.Draining, target.Problem = state.Online, state.Draining, state.Problem
		snapshot.Targets[entry.ID] = target
	}
	if err := r.observations.Acknowledge(loadContext, snapshot.Targets, expires); err != nil {
		r.registry.ReplaceUntil(nil, time.Now())
		r.state.Observe(ctx, "input_configuration", "acknowledge", err)
		return err
	}
	r.state.Observe(ctx, "input_configuration", "", nil)
	r.mu.Lock()
	previous := r.targets
	first := r.lastConfirmed.IsZero()
	r.lastConfirmed = time.Now()
	r.targets = snapshot.Targets
	r.mu.Unlock()
	if first || !maps.Equal(previous, snapshot.Targets) {
		for id, target := range snapshot.Targets {
			if target.Problem != "" && previous[id].Problem != target.Problem {
				logging.From(ctx).Warn("Source configuration rejected", "event", "input.configuration.rejected", "input_id", id, "reason", target.Problem)
			}
		}
		logging.From(ctx).Info("Sources loaded", "event", "input.loaded", "count", len(snapshot.Entries))
	}
	return nil
}

// SnapshotAge 返回距上次确认的时间，用于在快照租期内发现故障。
func (r *sourceRefresher) SnapshotAge() time.Duration {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.lastConfirmed.IsZero() {
		return 0
	}
	return time.Since(r.lastConfirmed)
}

// Watch 周期刷新，并在 SIGHUP 时立即刷新；ctx 取消后退出。
func (r *sourceRefresher) Watch(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	defer signal.Stop(hangup)

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = r.Load(ctx)
		case <-hangup:
			logging.From(ctx).Info("SIGHUP requested source reload", "event", "input.reload_requested")
			_ = r.Load(ctx)
		}
	}
}
