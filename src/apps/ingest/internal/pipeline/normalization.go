package pipeline

import (
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/normalizer"
)

// parseLoop 消费队列，直到停止接收并结清队列内的报文。
func (p *Pipeline) parseLoop() {
	for job := range p.jobs {
		p.handle(job)
	}
}

// handle 解析一条报文并投给批处理器。
func (p *Pipeline) handle(job Job) {
	defer p.inflight.Done()
	defer p.inputBytes.Add(-job.bytes())
	if p.publishContext.Err() != nil {
		p.dropped.Add(1)
		return
	}

	event := p.parse(job)
	select {
	case p.events <- event:
	case <-p.publishContext.Done():
		p.dropped.Add(1)
	}
}

// Parse 只做解析与信封构造，不发布。
// Kafka 消费需要"确认发布成功后再提交位移"，因此由它自己掌控发布与提交的顺序。
func (p *Pipeline) Parse(entry input.Entry, raw []byte, received time.Time, eventID string) Event {
	return p.parse(Job{Input: entry, Raw: raw, Received: received, eventID: eventID})
}

// ParseKafka 解析已由分区边界固定配置的记录，并保留独立的来源身份。
func (p *Pipeline) ParseKafka(entry input.Entry, raw []byte, received time.Time, eventID, sourceRecordID string) Event {
	if p.options.Observations != nil {
		p.options.Observations.Receive(entry.ID, time.Now())
	}
	return p.parse(Job{Input: entry, Raw: raw, Received: received, eventID: eventID, Meta: Meta{SourceRecordID: sourceRecordID}})
}

// parse 把一条报文解析成事件。
// 引擎 panic 只影响这一条：记原因码、计数，事件照常发布——
// 单条坏消息不能拖垮 worker，也不能让整批消失。
func (p *Pipeline) parse(job Job) Event {
	event := Event{
		InputID:   job.Input.ID,
		EventID:   job.eventID,
		confirmed: job.confirmed,
		observer:  p.options.Observations,
	}
	if event.EventID == "" {
		event.EventID = normalizer.EventID(job.Input.ID, p.epoch, p.sequence.Add(1), job.Raw)
	}

	event, _, _ = job.mixedEvent(event)
	if event.Outcome.Reason == ReasonEnginePanic {
		p.panics.Add(1)
	}
	p.diagnostics.observe(p.publishContext, job.Input, event.Outcome)
	if p.options.Observations != nil {
		p.options.Observations.Normalize(job.Input.ID, time.Now(), event.Outcome.Status)
	}
	p.countOutcome(job.Input, event.Outcome.Status)
	return event
}
