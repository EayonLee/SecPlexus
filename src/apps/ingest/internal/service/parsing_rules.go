// Package service 协调 Ingest 管理操作和事务边界。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// RuleValidation 指出管理者可在表单中更正的字段。
type RuleValidation struct{ Fields []string }

func (e *RuleValidation) Error() string { return "invalid parsing rule" }

// SaveRule 在创建或编辑前重新试算，确保入库定义与可执行结果一致。
func SaveRule(ctx context.Context, store *repository.Store, previews *parsingrule.Previews, id uuid.UUID, version int64, draft parsingrule.Draft, description *string, audit iamclient.AuditEvent) (sqlcgen.GetRuleRow, error) {
	var row sqlcgen.GetRuleRow
	if field := draft.StorageIssue(description); field != "" {
		return row, &RuleValidation{[]string{field}}
	}
	verified, err := previews.Evaluate(ctx, draft)
	if err != nil {
		return row, err
	}
	if !verified.Verified {
		var fields []string
		switch {
		case verified.InvalidField != nil:
			fields = []string{*verified.InvalidField}
		case len(verified.CompileDiagnostics) > 0:
			fields = []string{"definition.parser.source"}
		default:
			for i, sample := range verified.Samples {
				if len(fields) == 32 {
					break
				}
				if len(sample.Diagnostics) > 0 {
					fields = append(fields, "samples."+strconv.Itoa(i))
				}
			}
		}
		return row, &RuleValidation{fields}
	}
	definition, err := draft.Definition.StorageJSON()
	if err != nil {
		return row, err
	}
	samples, err := json.Marshal(draft.Samples)
	if err != nil {
		return row, err
	}
	if description != nil {
		t := strings.TrimSpace(*description)
		if t == "" {
			description = nil
		} else {
			description = &t
		}
	}
	payload, err := json.Marshal(audit)
	if err != nil {
		return row, err
	}
	return store.SaveRule(ctx, repository.RuleWrite{ID: id, Name: strings.TrimSpace(draft.Name), VendorName: strings.TrimSpace(draft.Vendor), ProductName: strings.TrimSpace(draft.Product), Description: description, Definition: definition, Samples: samples}, version, payload)
}

// PreviewStoredRule 核验编辑版本后按该次保存的样例、规则来源与元信息试算。
func PreviewStoredRule(ctx context.Context, store *repository.Store, previews *parsingrule.Previews, id uuid.UUID, version int64) (parsingrule.DraftPreview, error) {
	var result parsingrule.DraftPreview
	row, err := store.Rule(ctx, id)
	if err != nil {
		return result, err
	}
	if row.Version != version {
		return result, repository.ErrRuleConflict
	}
	d := parsingrule.Draft{RuleID: id.String(), RuleVersion: &version, Name: row.Name, Vendor: row.VendorName, Product: row.ProductName}
	d.Definition, err = parsingrule.DecodeDefinition(row.RuleDefinition)
	if err != nil || json.Unmarshal(row.Samples, &d.Samples) != nil {
		return result, errors.New("invalid stored parsing rule")
	}
	return previews.Evaluate(ctx, d)
}
