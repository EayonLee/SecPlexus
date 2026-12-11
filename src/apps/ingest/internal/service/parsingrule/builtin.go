package parsingrule

import (
	"encoding/json"
	"fmt"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	parserassets "github.com/EayonLee/SecPlexus/src/apps/ingest/schema/parsing_rules"
)

// Builtin 描述按固定标识安装的内置规则。
type Builtin struct {
	ID          string
	Name        string
	VendorName  string
	ProductName string
	Description string
	Protocol    string
	Definition  Definition
	Samples     []string
}

// BuiltinRules 从权威目录加载内置规则及按序排列的样例。
func BuiltinRules() ([]Builtin, error) {
	data, err := parserassets.Files.ReadFile("builtin.json")
	if err != nil {
		return nil, err
	}
	var entries []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		VendorName  string `json:"vendor_name"`
		ProductName string `json:"product_name"`
		Description string `json:"description"`
		Protocol    string `json:"protocol"`
		Parser      struct {
			Type       enum.ParserType `json:"type"`
			SourceFile string          `json:"source_file"`
		} `json:"parser"`
		OutputMappings []OutputMapping `json:"output_mappings"`
		Samples        []string        `json:"samples"`
	}
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, fmt.Errorf("decode built-in rules: %w", err)
	}
	rules := make([]Builtin, 0, len(entries))
	for _, entry := range entries {
		source, err := parserassets.Files.ReadFile(entry.Parser.SourceFile)
		if err != nil {
			return nil, fmt.Errorf("read built-in rule %s: %w", entry.ID, err)
		}
		rule := Builtin{
			ID: entry.ID, Name: entry.Name, VendorName: entry.VendorName, ProductName: entry.ProductName,
			Description: entry.Description, Protocol: entry.Protocol, Samples: make([]string, 0, len(entry.Samples)),
			Definition: Definition{
				Parser:           Parser{Type: entry.Parser.Type, Source: string(source)},
				AdditionalFields: []Additional{}, EventContractVersion: "v1", OutputMappings: entry.OutputMappings,
			},
		}
		for _, path := range entry.Samples {
			sample, err := parserassets.Files.ReadFile(path)
			if err != nil {
				return nil, fmt.Errorf("read built-in sample for %s: %w", entry.ID, err)
			}
			rule.Samples = append(rule.Samples, string(sample))
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
