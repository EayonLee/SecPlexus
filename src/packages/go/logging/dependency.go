package logging

import (
	"context"
	"errors"
	"sync"
)

// DependencyState 跟踪单个依赖的就绪状态，仅记录首次故障、故障原因变化和恢复。
type DependencyState struct {
	mu     sync.Mutex
	reason string
}

// Observe 在依赖检查结束后比较本次原因与上次状态；调用方取消不会改变状态。
func (s *DependencyState) Observe(ctx context.Context, dependency, reason string, err error) {
	if errors.Is(ctx.Err(), context.Canceled) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err == nil {
		reason = ""
	}
	if s.reason == reason {
		return
	}
	s.reason = reason
	if err != nil {
		From(ctx).Error("Dependency is not ready", "event", "dependency.unready", "dependency", dependency, "reason", reason, "error", Error(err))
		return
	}
	From(ctx).Info("Dependency recovered", "event", "dependency.recovered", "dependency", dependency)
}
