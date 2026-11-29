package pipeline

import (
	"sync/atomic"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
)

// Stats 是可观测计数，供健康检查与运行指标使用。
type Stats struct {
	Accepted     uint64 // 受理的报文数。
	Parsed       uint64 // 解析成功的事件数。
	ParseFailed  uint64 // 解析失败的事件数（仍会发布）。
	Published    uint64 // 已发布的事件数。
	PublishRetry uint64 // 发布重试次数。
	Dropped      uint64 // 排空超时被丢弃的事件数；正常应恒为 0。
	// ByProtocol 是按接入协议分维度的计数，键是 http / syslog / kafka。
	// 看板需要"哪个通道出了问题"，全局计数回答不了。
	ByProtocol map[string]ProtocolStats
	// ByInput 是按接入点分维度的计数，键是接入点标识。
	// 基数受 maxInputSeries 限制：标签值来自用户创建的资源，必须设上限。
	ByInput       map[string]InputStats
	Panics        uint64 // 被 recover 兜住的引擎 panic 次数。
	QueueDepth    int    // 当前待解析队列长度。
	InFlightBytes int64  // 解析队列及 worker 持有的输入字节预算。
}

// Stats 返回当前计数快照。
func (p *Pipeline) Stats() Stats {
	return Stats{
		Accepted:      p.accepted.Load(),
		Parsed:        p.parsed.Load(),
		ParseFailed:   p.parseFailed.Load(),
		Published:     p.published.Load(),
		PublishRetry:  p.publishRetry.Load(),
		Panics:        p.panics.Load(),
		Dropped:       p.dropped.Load(),
		ByProtocol:    p.protocolSnapshot(),
		ByInput:       p.inputSnapshot(),
		QueueDepth:    len(p.jobs),
		InFlightBytes: p.inputBytes.Load(),
	}
}

func (p *Pipeline) countOutcome(source input.Entry, status Status) {
	parsed := status == StatusOK
	p.countProtocol(source.Protocol, parsed)
	p.countInput(source.ID, status)
	if parsed {
		p.parsed.Add(1)
	} else {
		p.parseFailed.Add(1)
	}
}

// ProtocolStats 是单个协议的计数。
type ProtocolStats struct {
	Accepted uint64
	Parsed   uint64
}

// countProtocol 累加分协议计数；解析成功与否分别记账。
func (p *Pipeline) countProtocol(protocol input.Protocol, parsed bool) {
	switch protocol {
	case input.ProtocolHTTP:
		p.httpAccepted.Add(1)
		if parsed {
			p.httpParsed.Add(1)
		}
	case input.ProtocolSyslog:
		p.syslogAccepted.Add(1)
		if parsed {
			p.syslogParsed.Add(1)
		}
	case input.ProtocolPull:
		p.pullAccepted.Add(1)
		if parsed {
			p.pullParsed.Add(1)
		}
	case input.ProtocolKafka:
		p.kafkaAccepted.Add(1)
		if parsed {
			p.kafkaParsed.Add(1)
		}
	}
}

// protocolSnapshot 读取分协议计数。
func (p *Pipeline) protocolSnapshot() map[string]ProtocolStats {
	return map[string]ProtocolStats{
		string(input.ProtocolHTTP):   {Accepted: p.httpAccepted.Load(), Parsed: p.httpParsed.Load()},
		string(input.ProtocolSyslog): {Accepted: p.syslogAccepted.Load(), Parsed: p.syslogParsed.Load()},
		string(input.ProtocolKafka):  {Accepted: p.kafkaAccepted.Load(), Parsed: p.kafkaParsed.Load()},
		string(input.ProtocolPull):   {Accepted: p.pullAccepted.Load(), Parsed: p.pullParsed.Load()},
	}
}

// maxInputSeries 限制按接入点的序列数。
//
// 指标标签的高基数是采集侧的真实风险；接入点是用户创建的资源，
// 必须设上限，否则一次误操作（批量建接入点）就能拖垮抓取端。
const maxInputSeries = 512

// inputCounters 是单个接入点的计数。
type inputCounters struct {
	partial      atomic.Uint64
	unclassified atomic.Uint64
	accepted     atomic.Uint64
	parsed       atomic.Uint64
	lastReceived atomic.Int64
}

// InputStats 是本进程观察到的接入点累计收包和解析结果。
type InputStats struct {
	ProtocolStats
	Partial      uint64
	Unclassified uint64
	LastReceived time.Time
}

// countInput 累加按接入点的计数。
//
// 超过上限后不再新增序列：宁可在指标里"看不到那个接入点"，
// 也不能让内存与抓取端基数无限增长。
func (p *Pipeline) countInput(inputID string, status Status) {
	if inputID == "" {
		return
	}

	value, ok := p.byInput.Load(inputID)
	if !ok {
		if p.inputSeries.Load() >= maxInputSeries {
			return
		}

		counters := &inputCounters{}
		actual, loaded := p.byInput.LoadOrStore(inputID, counters)
		if !loaded {
			p.inputSeries.Add(1)
		}

		value = actual
	}

	counters, ok := value.(*inputCounters)
	if !ok {
		return
	}

	counters.accepted.Add(1)
	counters.lastReceived.Store(time.Now().UnixMilli())
	switch status {
	case StatusOK:
		counters.parsed.Add(1)
	case StatusPartial:
		counters.partial.Add(1)
	default:
		counters.unclassified.Add(1)
	}
}

// inputSnapshot 读取按接入点的计数。
func (p *Pipeline) inputSnapshot() map[string]InputStats {
	snapshot := make(map[string]InputStats, 8)
	p.byInput.Range(func(key, value any) bool {
		inputID, keyOK := key.(string)
		counters, valueOK := value.(*inputCounters)
		if keyOK && valueOK {
			parsed := counters.parsed.Load()
			if last := counters.lastReceived.Load(); last > 0 {
				snapshot[inputID] = InputStats{
					ProtocolStats: ProtocolStats{Accepted: counters.accepted.Load(), Parsed: parsed},
					LastReceived:  time.UnixMilli(last).UTC(),
					Partial:       counters.partial.Load(), Unclassified: counters.unclassified.Load(),
				}
			}
		}

		return true
	})

	return snapshot
}
