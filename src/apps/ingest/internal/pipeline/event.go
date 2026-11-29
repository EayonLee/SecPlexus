package pipeline

import (
	"encoding/json"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/normalizer"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/schema/events"
)

// Product 描述产出方，填进 OCSF 必填的 metadata.product。
var Product = map[string]any{
	"name":        "SecPlexus ingest",
	"vendor_name": "SecPlexus",
	"version":     "0.1.0",
}

// Event 是一条待发布的事件。
type Event struct {
	BranchID        string
	CandidateClass  int
	TimeSource      string
	AppliedDefaults []string
	Issues          []normalizer.Issue
	InputID         string  // 来源接入点。
	EventID         string  // 确定性标识，供下游去重。
	PartitionKey    string  // 分区键，保证同一实体的事件落在同一分区。
	Body            []byte  // OCSF 事件 JSON。
	Outcome         Outcome // 解析结果：状态、阶段、原因码与细节。

	// Truncated 与 OriginalBytes 是数据完整性事实，与"解析是否成功"分开：
	// 一条被截断的报文可能仍然解析成功（字段都在头部），
	// 下游需要能分别对"不完整"和"解析失败"告警。
	Truncated     bool
	OriginalBytes int
	observer      Observations
	confirmed     chan struct{} // HTTP 等待 Kafka 确认的单次回执。
}

// partitionKey 按 spec 的实体优先级取分区键：
// src_endpoint.ip → device.hostname → user.name → event_id。
// 同一实体的事件必须落在同一分区，否则下游无法按实体保序。
func partitionKey(fields map[string]any, eventID string) string {
	for _, path := range []string{"src_endpoint.ip", "device.hostname"} {
		if value := nestedString(fields, path); value != "" {
			return value
		}
	}

	if user, ok := fields["user"].(map[string]any); ok {
		if name, ok := user["name"].(string); ok && name != "" {
			return name
		}
	}

	return eventID
}

// nestedString 读取 dot-path 上的字符串值。
func nestedString(fields map[string]any, path string) string {
	current := any(fields)

	for _, segment := range splitPath(path) {
		nested, ok := current.(map[string]any)
		if !ok {
			return ""
		}

		current, ok = nested[segment]
		if !ok {
			return ""
		}
	}

	value, _ := current.(string)
	return value
}

// buildBody 组装发布正文。无分类的诊断记录保留接收时间和来源。
func buildBody(job Job, fields, unmapped map[string]any, event Event) ([]byte, error) {
	envelope := make(map[string]any, len(fields)+2)
	for key, value := range fields {
		envelope[key] = value
	}

	// OCSF base_event 的 required 属性：category_uid、type_uid、activity_id、metadata。
	// 缺了它们，任何 OCSF 消费者都无法分类或建表，所以在这里补齐而不是留给下游猜。
	if classUID, ok := numeric(envelope["class_uid"]); ok {
		activityID := activityIDOf(envelope)
		envelope["activity_id"] = activityID
		envelope["category_uid"] = classUID / 1000
		envelope["type_uid"] = classUID*100 + activityID
	}

	// OCSF 的 unmapped 属性就是给"规则未使用的源字段"准备的；
	// 丢掉它们会让排查时看不到原始上下文，也会让脱敏逻辑变成死代码。
	if len(unmapped) > 0 {
		envelope["unmapped"] = unmapped
	}

	// 我方簿记放进 metadata.spx：metadata 是 OCSF 预留对象，
	// 直接塞 input_id/parse.outcome 会占用标准语义并挡掉必填的 version/product。
	bookkeeping := map[string]any{
		"input_id":      job.Input.ID,
		"vendor":        job.Input.Vendor,
		"product":       job.Input.Product,
		"parse.outcome": string(event.Outcome.Status),
	}

	if job.Meta.SourceRecordID != "" {
		bookkeeping["source_record_id"] = job.Meta.SourceRecordID
		bookkeeping["source_revision"] = job.Input.Revision
	}
	if event.BranchID != "" {
		bookkeeping["branch_id"] = event.BranchID
	}
	bookkeeping["time_source"] = event.TimeSource
	if len(event.Issues) > 0 {
		bookkeeping["parse.issues"] = event.Issues
	}
	if event.CandidateClass > 0 {
		bookkeeping["candidate_class_uid"] = event.CandidateClass
	}
	if job.Input.ParsingRuleID != "" {
		bookkeeping["parsing_rule_id"] = job.Input.ParsingRuleID
		bookkeeping["parsing_rule_version"] = job.Input.ParsingRuleVersion
	}

	if !event.Outcome.OK() {
		bookkeeping["parse.error"] = map[string]any{
			"stage":   string(event.Outcome.Stage),
			"reason":  string(event.Outcome.Reason),
			"message": "Could not parse event",
		}
	}

	if event.Truncated {
		bookkeeping["truncated"] = true
		bookkeeping["original_bytes"] = event.OriginalBytes
	}

	// 规则若已写 metadata（如 product 常量），合并而不是丢弃。
	metadata := map[string]any{}
	if existing, ok := envelope["metadata"].(map[string]any); ok {
		for key, value := range existing {
			metadata[key] = value
		}
	}

	metadata["version"] = events.CurrentOCSFVersion
	bookkeeping["contract_version"] = events.CurrentVersion
	bookkeeping["received_at"] = job.Received.UTC().UnixMilli()
	product, _ := metadata["product"].(map[string]any)
	if product == nil {
		product = make(map[string]any, 2)
	}
	defaults := Product
	if job.Input.Product != "" {
		defaults = map[string]any{"name": job.Input.Product, "vendor_name": job.Input.Vendor}
	}
	for _, key := range []string{"name", "vendor_name"} {
		if _, exists := product[key]; !exists && defaults[key] != "" {
			product[key] = defaults[key]
		}
	}
	metadata["product"] = product

	metadata["uid"] = event.EventID

	metadata["spx"] = bookkeeping
	envelope["metadata"] = metadata

	return json.Marshal(envelope)
}

// activityIDOf 取规则声明的活动标识；未声明时用 OCSF 的 0（Unknown）。
func activityIDOf(envelope map[string]any) int64 {
	if value, ok := numeric(envelope["activity_id"]); ok {
		return value
	}

	return 0
}

// numeric 把 JSON 数字或整型统一成 int64。
// 规则常量可能是 int、int64 或 float64，这里一处收口，避免三处类型断言。
func numeric(value any) (int64, bool) {
	switch typed := value.(type) {
	case int:
		return int64(typed), true
	case int64:
		return typed, true
	case float64:
		return int64(typed), true
	}

	return 0, false
}

// splitPath 按点号切分路径。
func splitPath(path string) []string {
	segments := make([]string, 0, 4)
	start := 0

	for index := 0; index < len(path); index++ {
		if path[index] == '.' {
			segments = append(segments, path[start:index])
			start = index + 1
		}
	}

	return append(segments, path[start:])
}
