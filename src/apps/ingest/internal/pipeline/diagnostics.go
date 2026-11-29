package pipeline

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// 仅对出现异常的接入与规则修订计数。原因来自解析器的封闭枚举。
type parseSeries struct {
	inputID, ruleID string
	version         int
}
type parseWindow struct {
	counts map[Reason]int
	last   Status
}
type parseDiagnostics struct {
	mu       sync.Mutex
	active   atomic.Bool
	series   map[parseSeries]*parseWindow
	overflow int
}

func (d *parseDiagnostics) observe(ctx context.Context, source input.Entry, outcome Outcome) {
	if outcome.OK() && !d.active.Load() {
		return
	}
	key := parseSeries{source.ID, source.ParsingRuleID, source.ParsingRuleVersion}
	d.mu.Lock()
	window := d.series[key]
	first := window == nil
	if first {
		if outcome.OK() {
			d.mu.Unlock()
			return
		}
		if len(d.series) >= maxInputSeries {
			d.overflow++
			d.mu.Unlock()
			return
		}
		if d.series == nil {
			d.series = make(map[parseSeries]*parseWindow)
		}
		window = &parseWindow{counts: make(map[Reason]int)}
		d.series[key] = window
		d.active.Store(true)
	}
	firstPanic := outcome.Reason == ReasonEnginePanic && window.counts[ReasonEnginePanic] == 0
	window.last = outcome.Status
	if !outcome.OK() {
		window.counts[outcome.Reason]++
	}
	d.mu.Unlock()
	if first || firstPanic {
		level := slog.LevelWarn
		if outcome.Reason == ReasonEnginePanic {
			level = slog.LevelError
		}
		logging.From(ctx).Log(ctx, level, "Event parsing degraded",
			"event", "parse.degraded", "input_id", key.inputID, "parsing_rule_id", key.ruleID, "parsing_rule_version", key.version,
			"reason", outcome.Reason, "phase", outcome.Stage, "disposition", "forward_for_publication")
	}
}

// report 每个窗口最多输出一条接入/规则摘要。无新流量的序列释放，不推断恢复。
func (d *parseDiagnostics) report(ctx context.Context) {
	d.mu.Lock()
	reported := make(map[parseSeries]parseWindow, len(d.series))
	for key, state := range d.series {
		if len(state.counts) > 0 || state.last == StatusOK {
			reported[key] = *state
		}
		if len(state.counts) == 0 || state.last == StatusOK {
			delete(d.series, key)
		} else {
			state.counts = make(map[Reason]int)
		}
	}
	overflow := d.overflow
	d.overflow = 0
	d.active.Store(len(d.series) > 0)
	d.mu.Unlock()
	for key, state := range reported {
		log := logging.From(ctx).With("input_id", key.inputID, "parsing_rule_id", key.ruleID, "parsing_rule_version", key.version, "failures_by_reason", state.counts)
		if state.last == StatusOK {
			log.Info("Event parsing recovered", "event", "parse.recovered")
		} else {
			log.Warn("Event parsing errors counted", "event", "parse.summary", "disposition", "forward_for_publication")
		}
	}
	if overflow > 0 {
		logging.From(ctx).Warn("Additional parsing errors counted", "event", "parse.overflow", "count", overflow)
	}
}
