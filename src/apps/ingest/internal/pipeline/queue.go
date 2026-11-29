package pipeline

import (
	"context"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
)

// Meta 是通道提供的报文元信息。
// 截断必须随事件一起落库：分析师看到的是不完整数据，这一点不能只写在日志里。
type Meta struct {
	SourceRecordID string // Kafka 来源消息关联标识。
	Decoded        bool   // 通道已完成字符集转换。
	DecodeFailed   bool   // 通道的字符集转换失败。
	Truncated      bool   // 报文是否被截断。
	OriginalBytes  int    // 截断前的原始长度；未截断时为 0。
}

// Job 是一条待解析的报文。
type Job struct {
	Input    input.Entry
	Raw      []byte
	Received time.Time
	// Fields 非空表示第 1 层已由通道完成（如 syslog 剥信封），
	// 管道直接进第 2 层映射，不再调用解析器。
	Fields    map[string]any
	Meta      Meta
	confirmed chan struct{}
	eventID   string
}

// SubmitFields 受理一条已由通道完成线格式解析的报文。
// syslog 通道用 go-syslog 剥完信封后走这里：字段已就绪，只差规则映射。
func (p *Pipeline) SubmitFields(ctx context.Context, entry input.Entry, fields map[string]any, received time.Time, meta Meta) error {
	return p.submit(ctx, Job{Input: entry, Fields: fields, Received: received, Meta: meta})
}

// Submit 受理一条报文。条数及在途字节预算用尽时返回 ErrBusy。
func (p *Pipeline) Submit(ctx context.Context, entry input.Entry, raw []byte, received time.Time, meta Meta) error {
	return p.submit(ctx, Job{Input: entry, Raw: raw, Received: received, Meta: meta})
}

// SubmitTracked 受理一条需确认的报文。回执只在 Kafka 已确认后关闭。
func (p *Pipeline) SubmitTracked(ctx context.Context, entry input.Entry, raw []byte, received time.Time) (<-chan struct{}, error) {
	confirmed := make(chan struct{})
	err := p.submit(ctx, Job{Input: entry, Raw: raw, Received: received, confirmed: confirmed})
	return confirmed, err
}

func (p *Pipeline) submit(ctx context.Context, job Job) error {
	p.submitMu.Lock()
	if err := ctx.Err(); err != nil {
		p.submitMu.Unlock()
		return err
	}
	select {
	case <-p.done:
		p.submitMu.Unlock()
		return ErrClosed
	default:
	}
	p.submitters.Add(1)
	p.submitMu.Unlock()
	defer p.submitters.Done()

	size := job.bytes()
	for {
		used := p.inputBytes.Load()
		if p.options.MaxInFlightBytes > 0 && size > p.options.MaxInFlightBytes-used {
			return ErrBusy
		}
		if p.inputBytes.CompareAndSwap(used, used+size) {
			break
		}
	}

	// Flush 必须能看到正在提交的报文，即使此时仍在等队列空位。
	p.inflight.Add(1)
	if err := p.enqueue(ctx, job); err != nil {
		p.inflight.Done()
		p.inputBytes.Add(-size)
		return err
	}
	p.accepted.Add(1)
	if p.options.Observations != nil {
		p.options.Observations.Receive(job.Input.ID, time.Now())
	}
	return nil
}

func (j Job) bytes() int64 {
	return int64(max(cap(j.Raw), j.Meta.OriginalBytes))
}

// enqueue 先快速尝试入队，队列满时最多等待 OverflowGrace。
//
// 有界等待是刻意的：设备端的重试节奏应来自我们的 503 + Retry-After，
// 而不是让它一直挂到 TCP 超时才发现没人收。
func (p *Pipeline) enqueue(ctx context.Context, job Job) error {
	select {
	case p.jobs <- job:
		return nil
	default:
	}

	timer := time.NewTimer(p.options.OverflowGrace)
	defer timer.Stop()

	select {
	case p.jobs <- job:
		return nil
	case <-p.done:
		return ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrBusy
	}
}
