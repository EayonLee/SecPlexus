package handler

import (
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule/normalizer"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// ListParsingRuleRevisions 分页返回同一个解析规则的修订，不返回规则定义和样本原文。
func (a *ParsingRules) ListParsingRuleRevisions(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeNotFound)
		return
	}
	var query struct {
		Before *int32 `form:"before_version" binding:"omitempty,gt=0"`
	}
	if err := c.ShouldBindQuery(&query); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	const pageSize = 20
	rows, err := a.Store.ListParsingRuleRevisions(c.Request.Context(), id.String(), query.Before, pageSize+1)
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	var next *int32
	if len(rows) > pageSize {
		rows = rows[:pageSize]
		next = &rows[pageSize-1].Version
	}
	items := make([]model.ParsingRuleRevision, 0, len(rows))
	for _, row := range rows {
		items = append(items, parsingRuleRevisionModel(row))
	}
	result.Success(c.Writer, struct {
		Items  []model.ParsingRuleRevision `json:"items"`
		Before *int32                      `json:"next_before_version,omitempty"`
	}{Items: items, Before: next})
}

// ReadParsingRuleRevision 返回可比较的指定修订。
func (a *ParsingRules) ReadParsingRuleRevision(c *gin.Context) {
	item, ok := a.readRevision(c)
	if !ok {
		return
	}
	result.Success(c.Writer, parsingRuleRevisionModel(item))
}

// RestoreParsingRuleRevision 将可信历史定义采用为新修订，并以当前版本防止覆盖并发编辑。
func (a *ParsingRules) RestoreParsingRuleRevision(c *gin.Context) {
	var request struct {
		ExpectedVersion int32 `json:"expected_version" binding:"required,gt=0"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		writeParsingRuleInputError(c, err)
		return
	}
	item, ok := a.readRevision(c)
	if !ok {
		return
	}
	digest, err := normalizer.ExecutionDigest(item.Definition, item.Vendor, item.Product)
	if err != nil || item.Verification == nil || digest != item.Verification.Digest {
		writeParsingRuleError(c, &parsingrule.Issue{Field: "version", Code: "revision_requires_verification"})
		return
	}

	ctx := c.Request.Context()
	if audit, ok := iamclient.AuditFromContext(ctx); ok {
		audit.Metadata = map[string]any{"restored_from_version": item.Version}
		ctx = iamclient.ContextWithAudit(ctx, audit)
	}
	params, _, err := service.PrepareParsingRuleWrite(service.SaveParsingRuleInput{
		Name: item.Name, Vendor: item.Vendor, Product: item.Product, Definition: item.Definition,
		AuthorID: ruleAuthor(c), ExpectedVersion: request.ExpectedVersion,
	})
	if err != nil {
		writeParsingRuleError(c, err)
		return
	}
	params.Verification = item.Verification
	restored, err := a.Store.UpdateParsingRule(ctx, item.ParsingRuleID, request.ExpectedVersion, params)
	if err != nil {
		writeParsingRuleError(c, err)
		return
	}
	result.Success(c.Writer, toParsingRule(restored))
}

func (a *ParsingRules) readRevision(c *gin.Context) (repository.ParsingRuleRevision, bool) {
	version, err := strconv.ParseInt(c.Param("version"), 10, 32)
	if err != nil || version <= 0 {
		result.Fail(c.Writer, result.CodeNotFound)
		return repository.ParsingRuleRevision{}, false
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeNotFound)
		return repository.ParsingRuleRevision{}, false
	}
	item, err := a.Store.ReadParsingRuleRevision(c.Request.Context(), id.String(), int32(version))
	if err != nil {
		writeRepositoryError(c, err)
		return repository.ParsingRuleRevision{}, false
	}
	return item, true
}

func parsingRuleRevisionModel(row repository.ParsingRuleRevision) model.ParsingRuleRevision {
	return model.ParsingRuleRevision{
		ParsingRuleID: row.ParsingRuleID, Version: row.Version, Name: row.Name, Vendor: row.Vendor, Product: row.Product,
		RecordedAt: row.RecordedAt, Verification: row.Verification, AuthorID: row.AuthorID, Definition: row.Definition,
	}
}
