package parsingrule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

const (
	maxStaticFieldsBytes = 64 * 1024
	maxParsedFieldsBytes = 256 * 1024
)

// DefinitionError 定位规则编辑器中的配置错误。
type DefinitionError struct{ Field string }

func (err *DefinitionError) Error() string { return "invalid rule definition field " + err.Field }

// Rule 保存已编译的解析器和不可变的映射配置。
type Rule struct {
	catalog    *event.Catalog
	program    *vrl.Program
	additional map[string]any
	mappings   map[int64][]compiledField
}

type compiledField struct {
	target     []string
	source     []string
	fallback   any
	receivedAt bool
}

// Compile 构建预览与实收共用的已校验规则。
func Compile(ctx context.Context, runner *vrl.Client, catalog *event.Catalog, definition Definition, messageLimit int) (*Rule, error) {
	if definition.EventContractVersion != catalog.ContractVersion {
		return nil, &DefinitionError{Field: "event_contract_version"}
	}
	if definition.Parser.Type != enum.ParserVRL {
		return nil, &DefinitionError{Field: "parser.type"}
	}
	if len(definition.AdditionalFields) > 64 {
		return nil, &DefinitionError{Field: "additional_fields"}
	}
	additional := make(map[string]any, len(definition.AdditionalFields))
	for index, field := range definition.AdditionalFields {
		key := field.Name
		_, duplicate := additional[key]
		if duplicate || key == "" || len(key) > 128 || strings.TrimSpace(key) != key || strings.ContainsFunc(key, unicode.IsControl) {
			return nil, &DefinitionError{Field: fmt.Sprintf("additional_fields.%d.name", index)}
		}
		value, ok := field.Value.scalar()
		if !ok {
			return nil, &DefinitionError{Field: fmt.Sprintf("additional_fields.%d.value", index)}
		}
		additional[key] = value
	}
	if size, err := jsonSize(additional); err != nil || size > maxStaticFieldsBytes {
		return nil, &DefinitionError{Field: "additional_fields"}
	}
	mappings, err := compileMappings(catalog, definition.OutputMappings)
	if err != nil {
		return nil, err
	}
	program, err := runner.Compile(ctx, definition.Parser.Source, messageLimit)
	if err != nil {
		return nil, err
	}
	return &Rule{catalog: catalog, program: program, additional: additional, mappings: mappings}, nil
}

func compileMappings(catalog *event.Catalog, mappings []OutputMapping) (map[int64][]compiledField, error) {
	if len(mappings) > 32 {
		return nil, &DefinitionError{Field: "output_mappings"}
	}
	compiled := make(map[int64][]compiledField, len(mappings))
	for index, mapping := range mappings {
		_, duplicate := compiled[mapping.ClassUID]
		if duplicate || !catalog.SupportsClass(mapping.ClassUID) {
			return nil, &DefinitionError{Field: fmt.Sprintf("output_mappings.%d.class_uid", index)}
		}
		if len(mapping.Fields) > 256 {
			return nil, &DefinitionError{Field: fmt.Sprintf("output_mappings.%d.fields", index)}
		}
		seen := make([]string, 0, len(mapping.Fields))
		fields := make([]compiledField, 0, len(mapping.Fields))
		for fieldIndex, field := range mapping.Fields {
			position := fmt.Sprintf("output_mappings.%d.fields.%d.", index, fieldIndex)
			if !catalog.AllowsMapping(mapping.ClassUID, field.TargetPath) {
				return nil, &DefinitionError{Field: position + "target_path"}
			}
			for _, previous := range seen {
				if previous == field.TargetPath || strings.HasPrefix(previous, field.TargetPath+".") || strings.HasPrefix(field.TargetPath, previous+".") {
					return nil, &DefinitionError{Field: position + "target_path"}
				}
			}
			seen = append(seen, field.TargetPath)
			entry := compiledField{target: strings.Split(field.TargetPath, ".")}
			if field.SourcePath != nil {
				pointer, ok := parsePointer(*field.SourcePath)
				if !ok {
					return nil, &DefinitionError{Field: position + "source_path"}
				}
				entry.source = pointer
			} else if field.Default == nil {
				return nil, &DefinitionError{Field: position + "source_path"}
			}
			if field.Default != nil {
				if field.Default.Type == "received_at" {
					if field.TargetPath != "time" || len(field.Default.Value) != 0 {
						return nil, &DefinitionError{Field: position + "default"}
					}
					entry.receivedAt = true
				} else {
					value, ok := field.Default.scalar()
					if !ok || !catalog.ValidMapping(mapping.ClassUID, field.TargetPath, value) {
						return nil, &DefinitionError{Field: position + "default"}
					}
					entry.fallback = value
				}
			}
			fields = append(fields, entry)
		}
		compiled[mapping.ClassUID] = fields
	}
	return compiled, nil
}

func jsonSize(value any) (int, error) {
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return 0, err
	}
	// 编码器附加的换行不属于 JSON 文档本身，按原有预算扣除。
	return encoded.Len() - 1, nil
}
