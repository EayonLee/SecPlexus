package parsingrule

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/vrl"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/event"
)

var (
	// ErrInvalidDraft 表示样例数量、非空校验或规则元信息不符合预览范围。
	ErrInvalidDraft = errors.New("invalid Ingest preview draft")
	// ErrScriptTooLarge 表示脚本超过解析引擎接受的字节上限。
	ErrScriptTooLarge = errors.New("ingest parser script too large")
	// ErrPreviewBusy 表示当前预览并发预算已用完。
	ErrPreviewBusy = errors.New("ingest preview capacity exhausted")
)

// Draft 是一次只读预览所使用的规则和样例。
type Draft struct {
	Definition  Definition
	Samples     []string
	FieldsOnly  bool
	Name        string
	Vendor      string
	Product     string
	RuleID      string
	RuleVersion *int64
}

// DraftPreview 汇总编译诊断、样例结果和未覆盖的事件类。
type DraftPreview struct {
	Verified           bool             `json:"verified"`
	CompileDiagnostics []vrl.Diagnostic `json:"compile_diagnostics"`
	InvalidField       *string          `json:"invalid_field"`
	Samples            []SamplePreview  `json:"samples"`
	UncoveredClassUIDs []int64          `json:"uncovered_class_uids"`
}

// Previews 为工作台和保存前复核提供独立并发预算。
type Previews struct {
	client      *vrl.Client
	catalog     *event.Catalog
	slots       chan struct{}
	sampleBytes int
}

// NewPreviews 准备共享执行器和独立于设备接入的预览限额。
func NewPreviews(client *vrl.Client, catalog *event.Catalog, sampleBytes, slots int) *Previews {
	return &Previews{client: client, catalog: catalog, slots: make(chan struct{}, slots), sampleBytes: sampleBytes}
}

// Evaluate 执行工作台草稿，按声明顺序报告未覆盖的事件类。
func (service *Previews) Evaluate(ctx context.Context, input Draft) (DraftPreview, error) {
	result := DraftPreview{
		CompileDiagnostics: []vrl.Diagnostic{}, Samples: []SamplePreview{}, UncoveredClassUIDs: []int64{},
	}
	if len(input.Samples) < 1 || len(input.Samples) > 50 {
		return result, ErrInvalidDraft
	}
	for _, sample := range input.Samples {
		if strings.TrimSpace(sample) == "" {
			return result, ErrInvalidDraft
		}
	}
	definition := input.Definition
	name, vendor, product := strings.TrimSpace(input.Name), strings.TrimSpace(input.Vendor), strings.TrimSpace(input.Product)
	if input.FieldsOnly {
		definition.EventContractVersion = service.catalog.ContractVersion
		definition.OutputMappings = nil
	} else if utf8.RuneCountInString(name) > 100 || utf8.RuneCountInString(vendor) > 120 || utf8.RuneCountInString(product) > 120 {
		return result, ErrInvalidDraft
	}
	select {
	case service.slots <- struct{}{}:
		defer func() { <-service.slots }()
	default:
		return result, ErrPreviewBusy
	}

	rule, err := Compile(ctx, service.client, service.catalog, definition, service.sampleBytes)
	if err != nil {
		var definitionErr *DefinitionError
		var compileErr *vrl.CompileError
		switch {
		case errors.As(err, &definitionErr):
			path := definitionErr.Field
			if !input.FieldsOnly {
				path = "definition." + path
			}
			result.InvalidField = &path
			return result, nil
		case errors.As(err, &compileErr):
			switch compileErr.Code {
			case "invalid_script":
				result.CompileDiagnostics = compileErr.Diagnostics
				return result, nil
			case "script_too_large":
				return result, ErrScriptTooLarge
			default:
				return result, err
			}
		default:
			return result, err
		}
	}
	source := event.Context{
		InputID: "preview", Vendor: vendor, Product: product, ReceivedAtMS: time.Now().UnixMilli(),
		Rule: &event.RuleProvenance{Name: name, ID: input.RuleID, Version: input.RuleVersion},
	}
	covered := make(map[int64]bool, len(definition.OutputMappings))
	hasOutput := false
	allValid := true
	for index, sample := range input.Samples {
		var preview SamplePreview
		if len(sample) > service.sampleBytes {
			actual, limit := len(sample), service.sampleBytes
			preview = SamplePreview{
				Events: []map[string]any{}, Candidates: []SampleCandidate{},
				Diagnostics: []SampleDiagnostic{{Code: "message_too_large", Actual: &actual, Limit: &limit}},
			}
		} else {
			preview, err = rule.Preview(ctx, []byte(sample), source, index, input.FieldsOnly)
			if err != nil {
				return result, err
			}
		}
		allValid = allValid && len(preview.Diagnostics) == 0
		if input.FieldsOnly {
			hasOutput = hasOutput || len(preview.Candidates) > 0
		} else {
			for _, document := range preview.Events {
				if class, ok := event.Integer(document["class_uid"]); ok {
					covered[class] = true
				}
			}
		}
		result.Samples = append(result.Samples, preview)
	}
	if !input.FieldsOnly {
		hasOutput = len(covered) > 0
		for _, mapping := range definition.OutputMappings {
			if !covered[mapping.ClassUID] {
				result.UncoveredClassUIDs = append(result.UncoveredClassUIDs, mapping.ClassUID)
			}
		}
	}
	result.Verified = allValid && hasOutput
	return result, nil
}
