// Package service 负责 Ingest 的用例编排与业务校验。
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/normalizer"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/pipeline"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/validation"
)

// ErrInvalidParsingRuleDefinition 表示提交的规则定义无法通过解析器校验。
var ErrInvalidParsingRuleDefinition = errors.New("invalid parsing rule definition")

// ParsingRuleStore 提供保存解析规则及检查当前修订所需的存储能力。
type ParsingRuleStore interface {
	ReadParsingRule(context.Context, string) (repository.ParsingRule, error)
	CreateParsingRule(context.Context, repository.SaveParsingRuleParams) (repository.ParsingRule, error)
	UpdateParsingRule(context.Context, string, int32, repository.SaveParsingRuleParams) (repository.ParsingRule, error)
}

// SaveParsingRule 核对当前修订与样本覆盖，然后提交规则和验证记录。
func SaveParsingRule(ctx context.Context, store ParsingRuleStore, request SaveParsingRuleInput) (repository.ParsingRule, error) {
	var current repository.ParsingRule
	if request.ID != "" {
		var err error
		current, err = store.ReadParsingRule(ctx, request.ID)
		if err != nil {
			return repository.ParsingRule{}, err
		}
		if current.Builtin {
			return repository.ParsingRule{}, repository.ErrNotFound
		}
		if int(request.ExpectedVersion) != current.Version {
			return repository.ParsingRule{}, repository.ErrParsingRuleVersion
		}
	}

	params, engine, err := PrepareParsingRuleWrite(request)
	if err != nil {
		return repository.ParsingRule{}, err
	}
	params.Verification, err = verifyParsingRuleWrite(ctx, params, engine, current, request.Samples)
	if err != nil {
		return repository.ParsingRule{}, err
	}
	if request.ID == "" {
		return store.CreateParsingRule(ctx, params)
	}
	return store.UpdateParsingRule(ctx, request.ID, request.ExpectedVersion, params)
}

// PrepareParsingRuleWrite 校验并归一化待保存的规则，供新建、编辑与恢复使用。
func PrepareParsingRuleWrite(request SaveParsingRuleInput) (repository.SaveParsingRuleParams, *normalizer.CompiledParsingRule, error) {
	params := repository.SaveParsingRuleParams{
		Name: request.Name, Vendor: request.Vendor, Product: request.Product,
		AuthorID: request.AuthorID,
	}
	for _, item := range []struct {
		field validation.Field
		value *string
	}{{validation.Name, &params.Name}, {validation.Vendor, &params.Vendor}, {validation.Product, &params.Product}} {
		value, err := validation.ParsingRuleText(item.field, *item.value)
		if err != nil {
			return params, nil, err
		}
		*item.value = value
	}
	definition, engine, err := normalizer.PrepareDefinition(request.Definition)
	if err != nil {
		return params, nil, errors.Join(ErrInvalidParsingRuleDefinition, err)
	}
	if len(definition) > 4<<20 {
		return params, nil, &validation.Issue{Field: "definition", Code: "too_long", Limit: 4 << 20}
	}
	params.Definition = definition
	return params, engine, nil
}

func verifyParsingRuleWrite(ctx context.Context, params repository.SaveParsingRuleParams, engine *normalizer.CompiledParsingRule, current repository.ParsingRule, samples []string) (*validation.ParsingRuleVerification, error) {
	definition, vendor, product := params.Definition, params.Vendor, params.Product
	required, err := ParsingRuleBranchesToVerify(current, definition, vendor, product)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 && len(required) == 0 {
		return current.Verification, nil
	}
	if err := validation.CheckSamples(samples); err != nil {
		return nil, err
	}
	verified, err := VerifyParsingRuleSamples(ctx, input.Entry{ParsingRule: engine, Vendor: vendor, Product: product}, samples, required, nil)
	if err != nil {
		return nil, err
	}
	if len(required) == 0 {
		return current.Verification, nil
	}
	verified.Digest, err = normalizer.ExecutionDigest(definition, vendor, product)
	return &verified, err
}

// VerifyParsingRuleSamples 使用实际解析链路逐条验证，预览和保存共用样本通过及分支覆盖条件。
// 预览调用方可接收每条样本的诊断。保存只保留验证摘要。
func VerifyParsingRuleSamples(ctx context.Context, source input.Entry, samples, required []string, observe func(int, pipeline.Event, map[string]any, error)) (validation.ParsingRuleVerification, error) {
	verified := validation.ParsingRuleVerification{VerifiedAt: time.Now().UTC(), SampleCount: len(samples)}
	var firstInvalid *validation.Issue
	for index, sample := range samples {
		if err := ctx.Err(); err != nil {
			return verified, err
		}
		event, fields, err := pipeline.PreviewSource(source, sample, verified.VerifiedAt)
		if observe != nil {
			observe(index, event, fields, err)
		}
		if err != nil || event.Outcome.Status != pipeline.StatusOK {
			if firstInvalid == nil {
				firstInvalid = &validation.Issue{Field: validation.Field(fmt.Sprintf("samples.%d", index)), Code: "sample_not_verified"}
			}
			continue
		}
		verified.Passed++
		if !slices.Contains(verified.CoveredBranches, event.BranchID) {
			verified.CoveredBranches = append(verified.CoveredBranches, event.BranchID)
		}
	}
	if !source.ParsingRule.Classifies() {
		return verified, &validation.Issue{Field: "class_uid", Code: "required"}
	}
	if firstInvalid != nil {
		return verified, firstInvalid
	}
	for _, branch := range required {
		if !slices.Contains(verified.CoveredBranches, branch) {
			return verified, &validation.Issue{Field: "samples", Code: "insufficient_coverage"}
		}
	}
	slices.Sort(verified.CoveredBranches)
	return verified, nil
}

// ParsingRuleBranchesToVerify 确定当前来源条件下需要重新试算的分支。
func ParsingRuleBranchesToVerify(current repository.ParsingRule, definition []byte, vendor, product string) ([]string, error) {
	prior := current.Definition
	if current.Verification == nil || current.Vendor != vendor || current.Product != product {
		prior = nil
	}
	return normalizer.BranchesToVerify(prior, definition)
}
