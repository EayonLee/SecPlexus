// Package event 按版本化 OCSF 目录校验和归一化事件。
package event

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	eventschema "github.com/EayonLee/SecPlexus/src/apps/ingest/schema/events"
)

// Catalog 索引受支持的事件类及其字段契约。
type Catalog struct {
	ContractVersion string  `json:"contract_version"`
	OCSFVersion     string  `json:"ocsf_version"`
	Classes         []class `json:"classes"`
	classes         map[int64]*class
}

type class struct {
	UID            int64               `json:"class_uid"`
	Category       int64               `json:"category_uid"`
	Deprecated     bool                `json:"deprecated"`
	Fields         []field             `json:"fields"`
	Constraints    []constraint        `json:"constraints"`
	HTTPActivities map[string]int64    `json:"http_method_activities"`
	ProfileRoots   map[string][]string `json:"profile_roots"`
	mappings       map[string]*field
}

type field struct {
	Path         string           `json:"path"`
	Owner        string           `json:"owner"`
	Requirement  string           `json:"requirement"`
	LogicalType  string           `json:"logical_type"`
	JSONType     string           `json:"json_type"`
	Array        bool             `json:"array"`
	Enum         []intValue       `json:"enum"`
	StringEnum   []string         `json:"string_enum"`
	IntegerRange *integerRange    `json:"integer_range"`
	Members      map[string]field `json:"members"`
	Constraints  []constraint     `json:"member_constraints"`
}

type intValue struct {
	Value int64 `json:"value"`
}

type integerRange struct {
	Min int64 `json:"min"`
	Max int64 `json:"max"`
}

type constraint struct {
	Paths []string `json:"paths"`
	When  string   `json:"when"`
	Mode  string   `json:"mode"`
}

// Issue 描述候选失败的稳定机器码及可选字段路径。
type Issue struct {
	Code  string `json:"code"`
	Field string `json:"field,omitempty"`
}

func (issue *Issue) Error() string {
	if issue.Field == "" {
		return issue.Code
	}
	return issue.Code + ": " + issue.Field
}

// LoadCatalog 加载随二进制发布的 OCSF 目录。
func LoadCatalog() (*Catalog, error) {
	data, err := eventschema.Files.ReadFile("catalog.json")
	if err != nil {
		return nil, err
	}
	var catalog Catalog
	if err := json.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("decode OCSF catalog: %w", err)
	}
	catalog.classes = make(map[int64]*class, len(catalog.Classes))
	for index := range catalog.Classes {
		class := &catalog.Classes[index]
		if class.Deprecated {
			continue
		}
		class.mappings = make(map[string]*field, len(class.Fields))
		for index := range class.Fields {
			field := &class.Fields[index]
			if field.Owner == "mapping" || field.Path == "time" || field.Path == "severity_id" {
				class.mappings[field.Path] = field
			}
		}
		catalog.classes[class.UID] = class
	}
	return &catalog, nil
}

// SupportsClass 判断是否可以配置该类的字段映射。
func (catalog *Catalog) SupportsClass(uid int64) bool { return catalog.classes[uid] != nil }

// AllowsMapping 检查标准字段是否由用户映射负责。
func (catalog *Catalog) AllowsMapping(uid int64, path string) bool {
	return catalog.SupportsClass(uid) && catalog.classes[uid].mappings[path] != nil
}

// ValidMapping 检查默认值是否满足目标字段的类型和约束。
func (catalog *Catalog) ValidMapping(uid int64, path string, value any) bool {
	return catalog.AllowsMapping(uid, path) && catalog.classes[uid].mappings[path].valid(value)
}

func (field *field) valid(value any) bool {
	if !field.Array {
		return field.validScalar(value)
	}
	items, ok := value.([]any)
	if !ok || len(items) > 64 {
		return false
	}
	for _, item := range items {
		if !field.validScalar(item) {
			return false
		}
	}
	return true
}

func (field *field) validScalar(value any) bool {
	switch field.JSONType {
	case "string":
		text, ok := value.(string)
		if !ok || (len(field.StringEnum) > 0 && !slices.Contains(field.StringEnum, text)) {
			return false
		}
		if field.LogicalType == "ip_t" {
			address, err := netip.ParseAddr(text)
			return err == nil && address.Zone() == ""
		}
		return true
	case "integer":
		number, ok := Integer(value)
		return ok &&
			(len(field.Enum) == 0 || slices.Contains(field.Enum, intValue{number})) &&
			(field.IntegerRange == nil || number >= field.IntegerRange.Min && number <= field.IntegerRange.Max) &&
			(field.LogicalType != "port_t" || number >= 0 && number <= 65535) &&
			(field.Path != "connection_info.protocol_num" || number >= 0 && number <= 255) &&
			(!strings.HasPrefix(field.Path, "cumulative_traffic.") || number >= 0)
	case "number":
		switch value.(type) {
		case json.Number, int64, float64:
			return true
		default:
			return false
		}
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "object":
		object, ok := value.(map[string]any)
		if !ok || len(field.Members) == 0 {
			return ok
		}
		if len(object) == 0 {
			return false
		}
		for key, value := range object {
			member, ok := field.Members[key]
			if !ok || !present(value) || !member.valid(value) {
				return false
			}
		}
		return validateConstraints(object, field.Constraints) == nil
	default:
		return false
	}
}

// Integer 识别有符号 64 位整数，拒绝浮点数或超出范围的数字。
func Integer(value any) (int64, bool) {
	switch value := value.(type) {
	case int64:
		return value, true
	case json.Number:
		number, err := value.Int64()
		return number, err == nil
	default:
		return 0, false
	}
}

// ValueAt 读取标准字段路径并区分空值和缺失字段。
func ValueAt(event map[string]any, path string) (any, bool) {
	object := event
	for {
		key, tail, nested := strings.Cut(path, ".")
		value, ok := object[key]
		if !nested || !ok {
			return value, ok
		}
		object, ok = value.(map[string]any)
		if !ok {
			return nil, false
		}
		path = tail
	}
}

func present(value any) bool {
	switch value := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(value) != ""
	case map[string]any:
		return len(value) != 0
	case []any:
		return len(value) != 0
	default:
		return true
	}
}

func validateConstraints(document map[string]any, constraints []constraint) *Issue {
	for _, rule := range constraints {
		if value, _ := ValueAt(document, rule.When); rule.When != "" && !present(value) {
			continue
		}
		matches := 0
		for _, path := range rule.Paths {
			if value, _ := ValueAt(document, path); present(value) {
				matches++
			}
		}
		if matches == 0 {
			return &Issue{Code: "missing_field", Field: strings.Join(rule.Paths, "|")}
		}
		if rule.Mode == "just_one" && matches != 1 {
			return &Issue{Code: "invalid_field", Field: strings.Join(rule.Paths, "|")}
		}
	}
	return nil
}
