package parsingrule

import (
	"bytes"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// StorageIssue 标出 PostgreSQL 文本无法保存的值；转义的日志报文可正常保存。
func (d Draft) StorageIssue(description *string) string {
	for _, v := range []struct {
		field, value string
		max          int
	}{{"name", d.Name, 100}, {"vendor_name", d.Vendor, 120}, {"product_name", d.Product, 120}} {
		t := strings.TrimSpace(v.value)
		if t == "" || utf8.RuneCountInString(t) > v.max || strings.ContainsRune(t, 0) {
			return v.field
		}
	}
	if description != nil && (utf8.RuneCountInString(strings.TrimSpace(*description)) > 1000 || strings.ContainsRune(*description, 0)) {
		return "description"
	}
	for i, v := range d.Samples {
		if strings.ContainsRune(v, 0) {
			return "samples." + strconv.Itoa(i)
		}
	}
	b, err := json.Marshal(d.Definition)
	if err != nil {
		return "definition"
	}
	if bytes.Contains(b, []byte(`\u0000`)) {
		var tree any
		if json.Unmarshal(b, &tree) != nil {
			return "definition"
		}
		return nulField("definition", tree)
	}
	return ""
}

func nulField(path string, v any) string {
	switch item := v.(type) {
	case string:
		if strings.ContainsRune(item, 0) {
			return path
		}
	case []any:
		for i, child := range item {
			if p := nulField(path+"."+strconv.Itoa(i), child); p != "" {
				return p
			}
		}
	case map[string]any:
		for k, child := range item {
			if p := nulField(path+"."+k, child); p != "" {
				return p
			}
		}
	}
	return ""
}

// StorageJSON 将空集合写为数组，与解析规则详情的公开契约保持一致。
func (d Definition) StorageJSON() ([]byte, error) {
	if d.AdditionalFields == nil {
		d.AdditionalFields = []Additional{}
	}
	if d.OutputMappings == nil {
		d.OutputMappings = []OutputMapping{}
	} else {
		d.OutputMappings = slices.Clone(d.OutputMappings)
		for i := range d.OutputMappings {
			if d.OutputMappings[i].Fields == nil {
				d.OutputMappings[i].Fields = []FieldMapping{}
			}
		}
	}
	return json.Marshal(d)
}
