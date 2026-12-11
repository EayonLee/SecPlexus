package parsingrule

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

// HTTPBodyEvidence 定位原始报文中的 HTTP 请求和响应正文。
type HTTPBodyEvidence struct {
	RequestPath    *string `json:"request_body_path"`
	ResponsePath   *string `json:"response_body_path"`
	RequestStatus  *string `json:"request_body_status,omitempty"`
	ResponseStatus *string `json:"response_body_status,omitempty"`
}

// ParsedFields 保存解析器输出及未冲突的补充字段。
type ParsedFields struct {
	ClassUID *int64            `json:"class_uid"`
	Fields   map[string]any    `json:"fields"`
	Evidence *HTTPBodyEvidence `json:"http_evidence,omitempty"`
}

// Candidate 保留解析输出顺序，包括候选级错误。
type Candidate struct {
	Fields ParsedFields
	Issue  *event.Issue
}

// ParseResult 保存一条报文的有序解析结果。
type ParseResult struct {
	Candidates []Candidate
	Code       string
}

// Parse 为预览或实收执行一条报文。
func (rule *Rule) Parse(ctx context.Context, record vrl.Record) (ParseResult, error) {
	results, err := rule.program.Execute(ctx, []vrl.Record{record})
	if err != nil {
		return ParseResult{}, err
	}
	raw := results[0]
	if raw.Code != "" {
		return ParseResult{Code: raw.Code}, nil
	}
	out := ParseResult{Candidates: make([]Candidate, 0, len(raw.Candidates))}
	remaining := maxParsedFieldsBytes
	for _, candidate := range raw.Candidates {
		fields, issue := rule.parseCandidate(candidate)
		if issue == nil {
			size, err := jsonSize(fields)
			if err != nil {
				// 来源值已从合法 JSON 解码；重新编码失败表示服务内部错误，不能确认源位点。
				return ParseResult{}, err
			}
			if size > remaining {
				return ParseResult{Code: "output_too_large"}, nil
			}
			remaining -= size
		}
		out.Candidates = append(out.Candidates, Candidate{Fields: fields, Issue: issue})
	}
	return out, nil
}

func (rule *Rule) parseCandidate(candidate vrl.Candidate) (ParsedFields, *event.Issue) {
	var out ParsedFields
	if candidate.Type != "candidate" {
		return out, &event.Issue{Code: "invalid_candidate"}
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(candidate.Fields, &root); err != nil || root == nil {
		return out, &event.Issue{Code: "invalid_candidate"}
	}
	if class := root["class_uid"]; class != nil {
		if err := json.Unmarshal(class, &out.ClassUID); err != nil || out.ClassUID == nil {
			return out, &event.Issue{Code: "invalid_field", Field: "class_uid"}
		}
	}
	fields := json.NewDecoder(bytes.NewReader(root["fields"]))
	fields.UseNumber()
	if err := fields.Decode(&out.Fields); err != nil || out.Fields == nil {
		return out, &event.Issue{Code: "invalid_field", Field: "fields"}
	}
	if evidence := root["http_evidence"]; evidence != nil {
		decoder := json.NewDecoder(bytes.NewReader(evidence))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&out.Evidence); err != nil || !validEvidence(out.Evidence) {
			return out, &event.Issue{Code: "invalid_field", Field: "http_evidence"}
		}
	}
	delete(root, "class_uid")
	delete(root, "fields")
	delete(root, "http_evidence")
	if len(root) != 0 {
		return out, &event.Issue{Code: "invalid_candidate"}
	}
	var conflict string
	for name, value := range rule.additional {
		if _, exists := out.Fields[name]; exists {
			if conflict == "" || name < conflict {
				conflict = name
			}
			continue
		}
		out.Fields[name] = value
	}
	if conflict != "" {
		return out, &event.Issue{Code: "field_conflict", Field: conflict}
	}
	return out, nil
}

func validEvidence(evidence *HTTPBodyEvidence) bool {
	if evidence == nil || evidence.RequestPath == nil && evidence.ResponsePath == nil && evidence.RequestStatus == nil && evidence.ResponseStatus == nil {
		return false
	}
	for _, path := range []*string{evidence.RequestPath, evidence.ResponsePath} {
		if path != nil {
			if _, ok := parsePointer(*path); !ok {
				return false
			}
		}
	}
	for _, status := range []*string{evidence.RequestStatus, evidence.ResponseStatus} {
		if status != nil && *status != "truncated" && *status != "summary" {
			return false
		}
	}
	return true
}

// Normalize 映射一个候选并验证标准事件。
func (rule *Rule) Normalize(candidate ParsedFields, context event.Context) (map[string]any, *event.Issue) {
	var uid int64
	switch {
	case candidate.ClassUID != nil:
		uid = *candidate.ClassUID
	case len(rule.mappings) == 1:
		for key := range rule.mappings {
			uid = key
		}
	default:
		return nil, &event.Issue{Code: "missing_field", Field: "class_uid"}
	}
	mapping, exists := rule.mappings[uid]
	if !exists {
		return nil, &event.Issue{Code: "unknown_class"}
	}
	document := map[string]any{"class_uid": uid}
	for _, field := range mapping {
		value, found := valueAtPointer(candidate.Fields, field.source)
		if !found {
			switch {
			case field.receivedAt:
				value = context.ReceivedAtMS
			case field.fallback != nil:
				value = field.fallback
			default:
				continue
			}
		}
		parent := document
		for _, segment := range field.target[:len(field.target)-1] {
			object, found := parent[segment].(map[string]any)
			if !found {
				object = make(map[string]any)
				parent[segment] = object
			}
			parent = object
		}
		parent[field.target[len(field.target)-1]] = value
	}
	eventDocument, issue := rule.catalog.Normalize(document, context)
	if issue != nil {
		return nil, issue
	}
	if candidate.Evidence != nil {
		if uid != 4002 {
			return nil, &event.Issue{Code: "invalid_field", Field: "http_evidence"}
		}
		eventDocument["metadata"].(map[string]any)["spx"].(map[string]any)["http_evidence"] = candidate.Evidence
	}
	return eventDocument, nil
}
