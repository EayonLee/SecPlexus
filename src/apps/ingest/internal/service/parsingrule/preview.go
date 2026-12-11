package parsingrule

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

// SamplePreview 包含某条样例的解析字段、标准事件及诊断。
type SamplePreview struct {
	Events      []map[string]any   `json:"events"`
	Diagnostics []SampleDiagnostic `json:"diagnostics"`
	Candidates  []SampleCandidate  `json:"candidates"`
}

// SampleDiagnostic 定位报文级错误或指定输出位置的候选错误。
type SampleDiagnostic struct {
	Code   string       `json:"code,omitempty"`
	Index  *int         `json:"index,omitempty"`
	Issue  *event.Issue `json:"issue,omitempty"`
	Actual *int         `json:"actual,omitempty"`
	Limit  *int         `json:"limit,omitempty"`
}

// SampleCandidate 是用于预览的只读解析候选。
type SampleCandidate struct {
	Index    int           `json:"index"`
	ClassUID *int64        `json:"class_uid"`
	Fields   []SampleField `json:"fields"`
}

// SampleField 携带字段类型及精确文本，避免前端数值舍入。
type SampleField struct {
	Path      string `json:"path"`
	ValueType string `json:"value_type"`
	Display   string `json:"display"`
}

// Preview 通过与实收共用的编译规则生成样例预览。
func (rule *Rule) Preview(ctx context.Context, received []byte, source event.Context, sampleIndex int, fieldsOnly bool) (SamplePreview, error) {
	preview := SamplePreview{
		Events: []map[string]any{}, Diagnostics: []SampleDiagnostic{}, Candidates: []SampleCandidate{},
	}
	parsed, err := rule.Parse(ctx, vrl.Record{Message: received, ReceivedAtMS: source.ReceivedAtMS})
	if err != nil {
		return preview, err
	}
	if parsed.Code != "" {
		preview.Diagnostics = append(preview.Diagnostics, SampleDiagnostic{Code: parsed.Code})
		return preview, nil
	}
	for index, candidate := range parsed.Candidates {
		if candidate.Issue != nil {
			preview.Diagnostics = append(preview.Diagnostics, SampleDiagnostic{Index: &index, Issue: candidate.Issue})
			continue
		}
		fields := make([]SampleField, 0)
		for _, key := range slices.Sorted(maps.Keys(candidate.Fields.Fields)) {
			fields = appendPreviewField(fields, "/"+escaped(key), candidate.Fields.Fields[key])
		}
		preview.Candidates = append(preview.Candidates, SampleCandidate{Index: index, ClassUID: candidate.Fields.ClassUID, Fields: fields})
		if fieldsOnly {
			continue
		}
		source.EventID = uuid.NewSHA1(uuid.NameSpaceOID, fmt.Appendf(nil, "spx-preview/%d/%d", sampleIndex, index)).String()
		document, issue := rule.Normalize(candidate.Fields, source)
		if issue != nil {
			preview.Diagnostics = append(preview.Diagnostics, SampleDiagnostic{Index: &index, Issue: issue})
		} else {
			preview.Events = append(preview.Events, document)
		}
	}
	return preview, nil
}

var pointerEscape = strings.NewReplacer("~", "~0", "/", "~1")

func escaped(segment string) string { return pointerEscape.Replace(segment) }

func appendPreviewField(fields []SampleField, path string, value any) []SampleField {
	if len(fields) == 512 {
		return fields
	}
	entry := SampleField{Path: path}
	switch value := value.(type) {
	case nil:
		entry.ValueType, entry.Display = "null", "null"
	case bool:
		entry.ValueType, entry.Display = "boolean", strconv.FormatBool(value)
	case string:
		entry.ValueType, entry.Display = "string", value
	case json.Number:
		entry.ValueType, entry.Display = "number", string(value)
		if _, err := value.Int64(); err == nil {
			entry.ValueType = "integer"
		} else if _, err := strconv.ParseUint(string(value), 10, 64); err == nil {
			entry.ValueType = "integer"
		}
	case int64:
		entry.ValueType, entry.Display = "integer", strconv.FormatInt(value, 10)
	case float64:
		entry.ValueType, entry.Display = "number", strconv.FormatFloat(value, 'g', -1, 64)
	case []any:
		entry.ValueType, entry.Display = "array", fmt.Sprintf("[%d]", len(value))
	case map[string]any:
		entry.ValueType, entry.Display = "object", fmt.Sprintf("{%d}", len(value))
	}
	fields = append(fields, entry)
	switch value := value.(type) {
	case []any:
		for index, item := range value {
			if len(fields) == 512 {
				break
			}
			fields = appendPreviewField(fields, path+"/"+strconv.Itoa(index), item)
		}
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(value)) {
			if len(fields) == 512 {
				break
			}
			fields = appendPreviewField(fields, path+"/"+escaped(key), value[key])
		}
	}
	return fields
}
