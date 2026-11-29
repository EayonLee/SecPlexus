package handler

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/normalizer"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/pipeline"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// sampleRequest 是样本验证的请求体。',
type sampleRequest struct {
	Vendor                     string          `json:"vendor"`
	Product                    string          `json:"product"`
	ParsingRuleID              string          `json:"parsing_rule_id" binding:"required_with=ExpectedParsingRuleVersion,omitempty,uuid"`
	ExpectedParsingRuleVersion int32           `json:"expected_parsing_rule_version" binding:"required_with=ParsingRuleID,omitempty,gt=0"`
	Definition                 json.RawMessage `json:"definition"`
	Samples                    []string        `json:"samples"`
}

// sampleFailure 描述单条样本为何没通过。',
type sampleFailure struct {
	Index  int    `json:"index"`
	Reason string `json:"reason"`
}

type samplePreview struct {
	AppliedDefaults []string           `json:"applied_defaults,omitempty"`
	BranchID        string             `json:"branch_id,omitempty"`
	CandidateClass  int                `json:"candidate_class_uid,omitempty"`
	Status          pipeline.Status    `json:"status,omitempty"`
	Issues          []normalizer.Issue `json:"issues,omitempty"`
	Fields          map[string]any     `json:"fields"`
	Index           int                `json:"index"`
	Event           json.RawMessage    `json:"event"`
	PartitionKey    string             `json:"partition_key"`
}

// sampleResponse 区分规则编译成功、分支命中和整批样本通过验证。
type sampleResponse struct {
	Verified         bool              `json:"verified"`
	CompileIssue     *normalizer.Issue `json:"compile_issue,omitempty"`
	Compiled         bool              `json:"compiled"`
	Total            int               `json:"total"`
	Matched          int               `json:"matched"`
	CompileErr       string            `json:"compile_error,omitempty"`
	Failures         []sampleFailure   `json:"failures,omitempty"`
	Previews         []samplePreview   `json:"previews,omitempty"`
	RequiredBranches []string          `json:"required_branches"`
}

func sampleCompileError(err error, count int) sampleResponse {
	response := sampleResponse{Total: count, CompileErr: err.Error(), RequiredBranches: []string{}}
	var issue *parsingrule.Issue
	if errors.As(err, &issue) {
		response.CompileErr = ""
		response.CompileIssue = &normalizer.Issue{Path: string(issue.Field), Code: issue.Code}
	}
	return response
}

// ValidateParsingRule 返回每条样本的诊断，以及整批样本和待验证分支的验收结果。
func (a *ParsingRules) ValidateParsingRule(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, parsingrule.MaxSampleRequestBytes)
	var request sampleRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		writeParsingRuleInputError(c, err)

		return
	}

	if err := parsingrule.CheckSamples(request.Samples); err != nil {
		writeParsingRuleError(c, err)

		return
	}

	for _, item := range []struct {
		field parsingrule.Field
		value *string
	}{{parsingrule.Vendor, &request.Vendor}, {parsingrule.Product, &request.Product}} {
		if *item.value == "" {
			continue
		}
		value, err := parsingrule.ParsingRuleText(item.field, *item.value)
		if err != nil {
			writeParsingRuleError(c, err)
			return
		}
		*item.value = value
	}

	engine, err := normalizer.CompileDraft(request.Definition)
	if err != nil {
		result.Success(c.Writer, sampleCompileError(err, len(request.Samples)))

		return
	}

	ctx := c.Request.Context()
	var current repository.ParsingRule
	if request.ParsingRuleID != "" {
		current, err = a.Store.ReadParsingRule(ctx, request.ParsingRuleID)
		if err != nil {
			writeRepositoryError(c, err)
			return
		}
		if int(request.ExpectedParsingRuleVersion) != current.Version {
			writeRepositoryError(c, repository.ErrParsingRuleVersion)
			return
		}
	}
	required, err := service.ParsingRuleBranchesToVerify(current, request.Definition, request.Vendor, request.Product)
	if err != nil {
		writeParsingRuleError(c, err)
		return
	}
	source := input.Entry{ParsingRule: engine, Vendor: request.Vendor, Product: request.Product}
	response := sampleResponse{Compiled: true, Total: len(request.Samples), RequiredBranches: append([]string{}, required...)}
	_, err = service.VerifyParsingRuleSamples(ctx, source, request.Samples, required, func(index int, preview pipeline.Event, fields map[string]any, applyErr error) {
		if applyErr != nil {
			response.Failures = append(response.Failures, sampleFailure{
				Index: index, Reason: "Could not construct event preview",
			})

			return
		}

		if preview.BranchID != "" || (!source.ParsingRule.Classifies() && preview.Outcome.Status != pipeline.StatusError) {
			response.Matched++
		}
		item := samplePreview{Index: index, Fields: fields, Event: preview.Body, PartitionKey: preview.PartitionKey}
		item.AppliedDefaults = preview.AppliedDefaults
		item.BranchID, item.CandidateClass, item.Status, item.Issues = preview.BranchID, preview.CandidateClass, preview.Outcome.Status, preview.Issues
		response.Previews = append(response.Previews, item)
	})
	var issue *parsingrule.Issue
	if err != nil && !errors.As(err, &issue) {
		writeParsingRuleError(c, err)
		return
	}
	response.Verified = err == nil
	result.Success(c.Writer, response)
}
