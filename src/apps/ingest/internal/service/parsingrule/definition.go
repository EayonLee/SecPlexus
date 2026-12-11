// Package parsingrule 编译规则定义并将解析候选映射为 OCSF 事件。
package parsingrule

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
)

// Definition 表示已保存的解析规则及 OCSF 字段映射。
type Definition struct {
	Parser               Parser          `json:"parser"`
	AdditionalFields     []Additional    `json:"additional_fields"`
	EventContractVersion string          `json:"event_contract_version"`
	OutputMappings       []OutputMapping `json:"output_mappings"`
}

// DecodeDefinition 验证一个完整规则对象，管理预览、设备实收和 CLI 共用此边界。
// 拒绝未知配置，防止管理界面接受执行器无法加载的规则。
func DecodeDefinition(data []byte) (Definition, error) {
	var d *Definition
	reader := json.NewDecoder(bytes.NewReader(data))
	reader.DisallowUnknownFields()
	if err := reader.Decode(&d); err != nil {
		return Definition{}, err
	}
	if d == nil || reader.Decode(new(json.RawMessage)) != io.EOF {
		return Definition{}, errors.New("expected one rule definition object")
	}
	return *d, nil
}

// Parser 定义类型化的解析配置，当前启用 VRL。
type Parser struct {
	Type   enum.ParserType `json:"type"`
	Source string          `json:"source"`
}

// Additional 定义脚本执行后补充的固定源字段。
type Additional struct {
	Name  string  `json:"name"`
	Value Literal `json:"value"`
}

// OutputMapping 指定一个 OCSF 事件类的输出字段映射。
type OutputMapping struct {
	ClassUID int64          `json:"class_uid"`
	Fields   []FieldMapping `json:"fields"`
}

// FieldMapping 将 JSON Pointer 指向的值或显式默认值映射到标准字段。
type FieldMapping struct {
	TargetPath string   `json:"target_path"`
	SourcePath *string  `json:"source_path"`
	Default    *Literal `json:"default"`
}

// Literal 保存带类型的固定值或显式接收时间默认值。
type Literal struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value,omitempty"`
}

func (literal Literal) scalar() (any, bool) {
	switch literal.Type {
	case "string", "integer", "number":
		var text *string
		if err := json.Unmarshal(literal.Value, &text); err != nil || text == nil {
			return nil, false
		}
		switch literal.Type {
		case "integer":
			number, err := strconv.ParseInt(*text, 10, 64)
			return number, err == nil
		case "number":
			number, err := strconv.ParseFloat(*text, 64)
			return number, err == nil && !math.IsNaN(number) && !math.IsInf(number, 0)
		default:
			return *text, true
		}
	case "boolean":
		var value *bool
		err := json.Unmarshal(literal.Value, &value)
		if err != nil || value == nil {
			return nil, false
		}
		return *value, true
	default:
		return nil, false
	}
}
