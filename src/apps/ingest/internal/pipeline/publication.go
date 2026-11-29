package pipeline

import (
	"context"
	"time"

	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Publisher 是事件出口。管道只依赖这个接口，Kafka 是它的一个实现。
// Publish 返回 PartialPublishError 时仅重试指定记录，其他错误重试整批。
type Publisher interface {
	Publish(ctx context.Context, events []Event) error
}

// batchLoop 累积事件并在满批或超时时发布；events 关闭后发布最后一批再退出。
func (p *Pipeline) batchLoop() {
	batch := make([]Event, 0, p.options.BatchSize)
	ticker := time.NewTicker(p.options.FlushInterval)
	defer ticker.Stop()

	for {
		select {
		case event, ok := <-p.events:
			if !ok {
				p.publish(batch)
				return
			}

			batch = append(batch, event)
			if len(batch) >= p.options.BatchSize {
				p.publish(batch)
				clear(batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				p.publish(batch)
				clear(batch)
				batch = batch[:0]
			}
		case done := <-p.flush:
			// Flush 保证在途任务都已投递到 events，但可能还在缓冲里；
			// select 可能先选中 flush，所以先非阻塞排空再发布。
			batch = drain(p.events, batch)
			p.publish(batch)
			clear(batch)
			batch = batch[:0]

			close(done)
		}
	}
}

// drain 非阻塞地把事件通道里已就绪的事件并入当前批次。
func drain(events <-chan Event, batch []Event) []Event {
	for {
		select {
		case pending, open := <-events:
			if !open {
				return batch
			}

			batch = append(batch, pending)
		default:
			return batch
		}
	}
}

// publish 发送一批事件。
//
// 稳态下无限重试：发布失败意味着下游缺数据，背压继续往上游传。
// 关停时改为有界——从进入关停起 DrainTimeout 内还发不出去就丢弃并记 Error，
// 因为无界等待会让进程永远退不出，而编排层强杀只会丢数据。
func (p *Pipeline) publish(batch []Event) {
	if len(batch) == 0 {
		return
	}

	backoff := 100 * time.Millisecond

	ctx := p.publishContext
	for ctx.Err() == nil {
		size := len(batch)
		pending, err := PublishPending(ctx, p.publisher, batch)
		p.published.Add(uint64(size - len(pending)))
		batch = pending
		if err == nil {
			return
		}

		if ctx.Err() != nil {
			break
		}

		p.publishRetry.Add(1)
		logging.From(context.Background()).Warn("Publish failed; retrying", "event", "publish.retry",
			"events", len(batch), "confirmed", size-len(batch), "phase", "publish", "outcome", "retry", "backoff_ms", backoff.Milliseconds(), "error", logging.Error(err))

		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		timer.Stop()
		backoff = min(backoff*2, 5*time.Second)
	}

	p.dropped.Add(uint64(len(batch)))
}
