package event

import (
	"slices"
	"strings"
)

// RuleProvenance 保存生成事件时采用的规则快照身份。
type RuleProvenance struct {
	Name    string
	ID      string
	Version *int64
}

// Context 提供由平台签发的稳定标识和 UTC 接收毫秒。
type Context struct {
	InputID      string
	EventID      string
	Vendor       string
	Product      string
	Rule         *RuleProvenance
	ReceivedAtMS int64
}

// Normalize 校验映射文档并填充平台拥有的 OCSF 元数据。
func (catalog *Catalog) Normalize(document map[string]any, context Context) (map[string]any, *Issue) {
	if document == nil {
		return nil, &Issue{Code: "invalid_candidate"}
	}
	raw, ok := document["class_uid"]
	if !ok {
		return nil, &Issue{Code: "missing_field", Field: "class_uid"}
	}
	uid, ok := Integer(raw)
	if !ok {
		return nil, &Issue{Code: "invalid_field", Field: "class_uid"}
	}
	class := catalog.classes[uid]
	if class == nil {
		return nil, &Issue{Code: "unknown_class"}
	}

	for _, path := range []string{
		"category_uid", "type_uid", "metadata.uid", "metadata.spx", "metadata.product",
		"metadata.version", "metadata.profiles", "metadata.transformation_info_list", "raw_data",
	} {
		if _, exists := ValueAt(document, path); exists {
			return nil, &Issue{Code: "reserved_field", Field: path}
		}
	}
	sourceMetadata := map[string]any(nil)
	if value, exists := document["metadata"]; exists {
		sourceMetadata, ok = value.(map[string]any)
		if !ok {
			return nil, &Issue{Code: "invalid_field", Field: "metadata"}
		}
		for name := range sourceMetadata {
			path := "metadata." + name
			if !catalog.AllowsMapping(uid, path) {
				return nil, &Issue{Code: "reserved_field", Field: path}
			}
		}
	}

	method, _ := ValueAt(document, "http_request.http_method")
	if method, ok := method.(string); ok {
		if expected, known := class.HTTPActivities[method]; known {
			supplied, exists := document["activity_id"]
			activity, isInteger := Integer(supplied)
			switch {
			case !exists || isInteger && activity == 0:
				document["activity_id"] = expected
			case !isInteger || activity != expected:
				return nil, &Issue{Code: "invalid_field", Field: "activity_id"}
			}
		}
	}
	if issue := validateFields(document, class); issue != nil {
		return nil, issue
	}
	activity, ok := Integer(document["activity_id"])
	if !ok {
		return nil, &Issue{Code: "missing_field", Field: "activity_id"}
	}
	document["category_uid"] = class.Category
	document["type_uid"] = uid*100 + activity

	spx := map[string]any{
		"input_id": context.InputID, "contract_version": catalog.ContractVersion,
		"received_at": context.ReceivedAtMS, "parse.outcome": "ok",
	}
	metadata := map[string]any{
		"uid": context.EventID, "version": catalog.OCSFVersion, "spx": spx,
		"product": map[string]any{"name": context.Product, "vendor_name": context.Vendor},
	}
	for key, value := range sourceMetadata {
		metadata[key] = value
	}
	document["metadata"] = metadata
	if rule := context.Rule; rule != nil {
		transformation := map[string]any{
			"name": rule.Name, "lang": "VRL", "product": map[string]any{"name": "SecPlexus Ingest"},
		}
		if rule.ID != "" {
			transformation["uid"] = rule.ID
		}
		if rule.Version != nil {
			spx["parsing_rule_version"] = *rule.Version
		}
		metadata["transformation_info_list"] = []any{transformation}
	}
	var profiles []string
	for name, roots := range class.ProfileRoots {
		for _, root := range roots {
			if value, _ := ValueAt(document, root); present(value) {
				profiles = append(profiles, name)
				break
			}
		}
	}
	if len(profiles) != 0 {
		slices.Sort(profiles)
		metadata["profiles"] = profiles
	}
	return document, nil
}

func validateFields(document map[string]any, class *class) *Issue {
	for _, field := range class.Fields {
		if field.Owner == "derived" || field.Owner == "platform" && strings.HasPrefix(field.Path, "metadata") {
			continue
		}
		if value, found := ValueAt(document, field.Path); found {
			if !field.valid(value) {
				return &Issue{Code: "invalid_field", Field: field.Path}
			}
		} else if field.Requirement == "required" {
			lastDot := strings.LastIndexByte(field.Path, '.')
			if lastDot == -1 {
				return &Issue{Code: "missing_field", Field: field.Path}
			}
			if _, found := ValueAt(document, field.Path[:lastDot]); found {
				return &Issue{Code: "missing_field", Field: field.Path}
			}
		}
	}
	if issue := validateConstraints(document, class.Constraints); issue != nil {
		return issue
	}
	for _, pair := range [][2]string{{"activity_id", "activity_name"}, {"severity_id", "severity"}, {"status_id", "status"}} {
		if number, _ := Integer(document[pair[0]]); number == 99 && !present(document[pair[1]]) {
			return &Issue{Code: "missing_field", Field: pair[1]}
		}
	}
	timeMS, ok := Integer(document["time"])
	if !ok || !StorableMillis(timeMS) {
		return &Issue{Code: "invalid_field", Field: "time"}
	}
	return nil
}

// StorableMillis 检查业务时间能否用 ClickHouse DateTime64(3, UTC) 表示。
func StorableMillis(ms int64) bool { return ms >= -2_208_988_800_000 && ms < 10_413_792_000_000 }
