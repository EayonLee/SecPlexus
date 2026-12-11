package parsingrule

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestRuleStorageValidatesLiteralAndSampleText(t *testing.T) {
	d := Draft{Name: "n", Vendor: "v", Product: "p", Samples: []string{"x\x00"}, Definition: Definition{AdditionalFields: []Additional{{Name: "extra", Value: Literal{Type: "string", Value: json.RawMessage(`"a\u0000b"`)}}}}}
	if field := d.StorageIssue(nil); field != "samples.0" {
		t.Fatal(field)
	}
	d.Samples = []string{`{"encoded":"\u0000"}`}
	if field := d.StorageIssue(nil); field != "definition.additional_fields.0.value.value" {
		t.Fatal(field)
	}
	d.Definition.AdditionalFields = nil
	if field := d.StorageIssue(nil); field != "" {
		t.Fatal(field)
	}
}

func TestStoredDefinitionKeepsEmptyCollections(t *testing.T) {
	for _, tc := range []struct {
		def   Definition
		paths []string
	}{
		{Definition{}, []string{"additional_fields", "output_mappings"}},
		{Definition{OutputMappings: []OutputMapping{{ClassUID: 0}}}, []string{"additional_fields", "fields"}},
	} {
		b, err := tc.def.StorageJSON()
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range tc.paths {
			if !strings.Contains(string(b), `"`+key+`":[]`) {
				t.Errorf("%s has no empty %s", b, key)
			}
		}
	}
}

func TestDecodeDefinitionUsesOneStrictContract(t *testing.T) {
	for _, data := range []string{`{"unknown_setting":null}`, `{"parser":{"unknown":0}}`, `{} {}`, `null`} {
		if _, err := DecodeDefinition([]byte(data)); err == nil {
			t.Errorf("accepted invalid definition %s", data)
		}
	}
	seed, err := os.ReadFile("../../../../../../tests/integration/database/ingest-rule.json")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeDefinition(seed); err != nil {
		t.Fatalf("browser seed cannot reach live input: %v", err)
	}
}
