package handler

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/postgresql"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

func writeParsingRuleInputError(c *gin.Context, err error) {
	var wrongType *json.UnmarshalTypeError
	if errors.As(err, &wrongType) && (wrongType.Field == "name" || wrongType.Field == "vendor" || wrongType.Field == "product") {
		result.FailFields(c.Writer, result.CodeInvalidRequest, result.FieldError{Field: wrongType.Field, Code: "invalid_type"})
		return
	}
	result.Fail(c.Writer, result.CodeInvalidRequest)
}

func writeParsingRuleError(c *gin.Context, err error) {
	w := c.Writer
	var issue *parsingrule.Issue
	switch {
	case errors.As(err, &issue):
		result.FailFields(w, result.CodeInvalidRequest, result.FieldError{
			Field: string(issue.Field), Code: issue.Code, Limit: issue.Limit,
		})
	case errors.Is(err, repository.ErrDuplicateName):
		result.FailFields(w, result.CodeConflict, result.FieldError{Field: string(parsingrule.Name), Code: "duplicate_name"})
	case errors.Is(err, repository.ErrParsingRuleVersion):
		result.FailFields(w, result.CodeConflict, result.FieldError{Field: "expected_version", Code: "revision_conflict"})
	case errors.Is(err, service.ErrInvalidParsingRuleDefinition):
		result.Fail(w, result.CodeInvalidRequest)
	default:
		writeRepositoryError(c, err)
	}
}

// writeRepositoryError 把仓储错误映射成 HTTP 码。
// 已知输入及冲突走原有契约；失去存储连接与未预期的内部故障分别报告。
func writeRepositoryError(c *gin.Context, err error) {
	w := c.Writer
	switch {
	case errors.Is(err, repository.ErrAuditWrite):
		result.Fail(w, result.CodeServiceUnavailable)
	case errors.Is(err, repository.ErrNotFound):
		result.Fail(w, result.CodeNotFound)
	case errors.Is(err, repository.ErrParsingRuleVersion):
		result.FailFields(w, result.CodeConflict, result.FieldError{Field: "expected_parsing_rule_version", Code: "revision_conflict"})
	case errors.Is(err, repository.ErrDuplicateName), errors.Is(err, repository.ErrPortTaken),
		errors.Is(err, repository.ErrParsingRuleInUse):
		result.Fail(w, result.CodeConflict)
	case errors.Is(err, repository.ErrInvalidCombination), errors.Is(err, repository.ErrTransportImmutable):
		result.Fail(w, result.CodeInvalidRequest)
	default:
		code := result.CodeInternalError
		if postgresql.Unavailable(err) || errors.Is(err, context.Canceled) {
			code = result.CodeServiceUnavailable
		}
		ctx := c.Request.Context()
		if !errors.Is(err, context.Canceled) {
			logging.From(ctx).Error("Management request failed", "event", "ingest.management.request_failed", "route", c.FullPath(), "code", code, "error", logging.Error(err))
		}
		result.Fail(w, code)
	}
}
