// Package pipeline 把通道收到的原始报文变成已发布的 OCSF 事件。
//
// 它负责三件通道不该操心的事：固定 worker 池解析、按批流转、失败事件照常发布。
// 通道只调用 Submit；解析规则、并发、批大小与背压都在这里。
package pipeline

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Status 是事件的解析状态，随事件发布到 metadata.spx.parse.outcome。
type Status string

const (
	StatusPartial Status = "partial" // 部分字段通过验证，已生成 Event。
	StatusOK      Status = "ok"      // 规则解析成功。
	StatusError   Status = "error"   // 解析失败；事件仍发布，可查询、可补救。
)

// Stage 是失败发生的层次，决定排查方向：
// decode 看报文与解析模式，map 看字段映射与规则，limit 看上限与设备侧写法。
type Stage string

const (
	StageClassify Stage = "classify" // 未确定事件类别。
	StageDecode   Stage = "decode"   // 第 1 层：线格式解析失败。
	StageMap      Stage = "map"      // 第 2 层：规则映射失败。
)

// Reason 是稳定的机器可读原因码，用于聚合、告警与看板。
// 取值一旦发布不能改名：下游按它分组统计。
// 它与人类可读的描述刻意分开——原因码可枚举，描述不可枚举。
type Reason string

const (
	ReasonNoMatchingBranch  Reason = "no_matching_branch" // 没有符合条件的分支。
	ReasonNoParsingRule     Reason = "no_rule"            // 接入点未挂解析规则，原文透传。
	ReasonFormatMismatch    Reason = "format_mismatch"    // 报文与规则的线格式不符。
	ReasonMultipleRecords   Reason = "multiple_records"   // 单条报文包含多条记录。
	ReasonTruncated         Reason = "truncated"          // 报文超上限被截断，解析结果不可信。
	ReasonContractViolation Reason = "contract_violation" // 映射结果不满足所选事件类的字段约束。
	ReasonEnginePanic       Reason = "engine_panic"       // 引擎 panic，正常不应出现。
)

// Outcome 是一次解析的结果。
// 四个字段回答四个不同的问题：Status 什么结果、Stage 哪一层失败、
// Reason 为什么（可聚合）。
type Outcome struct {
	Status Status // ok 或 error。
	Stage  Stage  // 失败层次；成功时为空。
	Reason Reason // 稳定原因码；成功时为空。
}

// OK 报告解析是否成功。
func (o Outcome) OK() bool { return o.Status == StatusOK }

// ErrClosed 表示管道已进入关停，不再受理新报文。
// 调用方应把报文退回上游（HTTP 返回 503 让设备重推），而不是当作已受理。
var ErrClosed = errors.New("pipeline is closed")

// ErrBusy 表示队列在宽限期内仍无法接纳：调用方应回 503 + Retry-After 让上游重试。
var ErrBusy = errors.New("pipeline queue is full")

// Observations 接收本地流水线阶段，不在受理或确认路径访问网络。
type Observations interface {
	Receive(string, time.Time)
	Normalize(string, time.Time, Status)
	Confirm(string, time.Time)
}

// Options 是管道容量参数。
type Options struct {
	Observations     Observations
	Workers          int           // 解析 worker 数；默认等于 CPU 核数。
	QueueDepth       int           // 待解析队列长度；默认 10000（约 0.2 秒的 5w EPS）。
	MaxInFlightBytes int64         // 等待及解析中的输入字节上限；独立构造时零表示无上限。
	BatchSize        int           // 每批事件数；默认 500。
	FlushInterval    time.Duration // 批量最长等待；默认 2 秒。
	// OverflowGrace 是队列满时允许等待的上限；默认 250 毫秒。
	// 与其让设备等到 TCP 超时，不如尽快回 503 + Retry-After，让重试有明确节奏。
	OverflowGrace time.Duration
	// DrainTimeout 是关停时排空与最后一批发布的预算；默认 15 秒。
	// 有界是刻意的：无界排空会让进程永远退不出，强制杀掉又会丢数据。
	// 超时后丢弃并记 Error，让运维看得见，而不是静默卡住。
	DrainTimeout time.Duration
}

// defaults 填齐零值参数，让调用方只关心想改的那几个。
func (o Options) defaults() Options {
	if o.Workers <= 0 {
		o.Workers = runtime.NumCPU()
	}
	if o.QueueDepth <= 0 {
		o.QueueDepth = 10000
	}
	if o.BatchSize <= 0 {
		o.BatchSize = 500
	}
	if o.FlushInterval <= 0 {
		o.FlushInterval = 2 * time.Second
	}
	if o.OverflowGrace <= 0 {
		o.OverflowGrace = 250 * time.Millisecond
	}
	if o.DrainTimeout <= 0 {
		o.DrainTimeout = 15 * time.Second
	}

	return o
}

// Pipeline 是接收与发布之间的解析流水线。
// 启动后由固定数量的 worker 消费队列，无 per-event goroutine。
type Pipeline struct {
	options   Options
	publisher Publisher

	// 停机先关闭受理入口，再等待提交者离开后关闭 jobs。
	jobs   chan Job
	events chan Event
	flush  chan chan struct{}

	done           chan struct{}
	closeOnce      sync.Once
	submitMu       sync.Mutex
	submitters     sync.WaitGroup
	inputBytes     atomic.Int64
	workers        sync.WaitGroup
	batcher        chan struct{}
	publishContext context.Context
	cancelPublish  context.CancelFunc
	drainTimer     *time.Timer

	sequence atomic.Uint64
	// epoch 标识本次进程启动；参与 event_id，避免重启后与上一批事件撞 ID。
	epoch [16]byte

	// inflight 统计已提交但尚未进入批处理的报文数。
	// Flush 与优雅停机都靠它判断"在途是否排空"，只看批处理缓冲区会漏掉解析队列里的事件。
	inflight sync.WaitGroup

	accepted     atomic.Uint64
	diagnostics  parseDiagnostics
	parsed       atomic.Uint64
	parseFailed  atomic.Uint64
	published    atomic.Uint64
	publishRetry atomic.Uint64
	panics       atomic.Uint64
	dropped      atomic.Uint64
	// 分协议计数：固定三组原子量，避免热路径上出现 map 锁。
	httpAccepted   atomic.Uint64
	httpParsed     atomic.Uint64
	syslogAccepted atomic.Uint64
	syslogParsed   atomic.Uint64
	pullAccepted   atomic.Uint64
	// byInput 按接入点计数；sync.Map 让热路径无锁，容量由 maxInputSeries 兜底。
	byInput       sync.Map
	inputSeries   atomic.Int64
	pullParsed    atomic.Uint64
	kafkaAccepted atomic.Uint64
	kafkaParsed   atomic.Uint64
}

// New 创建管道；Start 才会启动 worker。
func New(options Options, publisher Publisher) *Pipeline {
	options = options.defaults()
	publishContext, cancelPublish := context.WithCancel(context.Background())

	instance := &Pipeline{
		options:        options,
		publisher:      publisher,
		jobs:           make(chan Job, options.QueueDepth),
		events:         make(chan Event, options.BatchSize*2),
		flush:          make(chan chan struct{}),
		done:           make(chan struct{}),
		batcher:        make(chan struct{}),
		publishContext: publishContext,
		cancelPublish:  cancelPublish,
	}

	// 启动期标识：取不到随机源时退化为时间戳，仍能区分进程。
	if _, err := rand.Read(instance.epoch[:]); err != nil {
		binary.BigEndian.PutUint64(instance.epoch[:8], uint64(time.Now().UnixNano()))
	}

	return instance
}

// Done 在发布排空期限结束或流水线退出时关闭。
func (p *Pipeline) Done() <-chan struct{} { return p.publishContext.Done() }

// Start 启动解析 worker 与批处理器，阻塞到 ctx 取消或 Close 被调用，然后按顺序关停：
// 拒绝新提交 → 排空在途解析 → 用独立预算发布最后一批。
func (p *Pipeline) Start(ctx context.Context) error {
	for worker := 0; worker < p.options.Workers; worker++ {
		p.workers.Add(1)

		go func() {
			defer p.workers.Done()
			p.parseLoop()
		}()
	}

	go func() {
		p.batchLoop()
		close(p.batcher)
	}()

	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.diagnostics.report(ctx)
		case <-ctx.Done():
			return p.shutdown()
		case <-p.done:
			return p.shutdown()
		}
	}
}

// Close 让管道进入关停：不再受理新报文，已在途的继续处理。
// 幂等，可在信号处理器里直接调用。
func (p *Pipeline) Close() {
	p.closeOnce.Do(func() {
		p.submitMu.Lock()
		p.drainTimer = time.AfterFunc(p.options.DrainTimeout, p.cancelPublish)
		close(p.done)
		p.submitMu.Unlock()
	})
}

// shutdown 执行有序关停，返回最后一批的发布错误。
func (p *Pipeline) shutdown() error {
	p.Close()
	defer p.drainTimer.Stop()
	defer p.cancelPublish()

	p.submitters.Wait()
	close(p.jobs)
	p.workers.Wait()
	close(p.events)
	<-p.batcher
	p.diagnostics.report(p.publishContext)

	if p.publishContext.Err() != nil {
		logging.From(p.publishContext).Error("Pipeline drain deadline reached",
			"event", "publish.drain_timeout", "dropped_total", p.dropped.Load())
	}

	return nil
}

// Flush 等待在途报文全部解析完，再让批处理器立刻发送当前批次。
// 只冲刷批处理缓冲区是不够的：解析队列里的事件还没变成事件，
// 调用方会看到"零事件"而误判为丢数据。
func (p *Pipeline) Flush(ctx context.Context) error {
	drained := make(chan struct{})
	go func() {
		p.inflight.Wait()
		close(drained)
	}()

	select {
	case <-drained:
	case <-ctx.Done():
		return ctx.Err()
	}

	done := make(chan struct{})
	select {
	case p.flush <- done:
		<-done
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
