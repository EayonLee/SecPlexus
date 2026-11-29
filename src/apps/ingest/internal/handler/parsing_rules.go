package handler

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/parsingrule"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// ParsingRuleStore 读取解析规则及修订，提交经过验证的定义。
type ParsingRuleStore interface {
	service.ParsingRuleStore
	ListParsingRulePage(context.Context, repository.ParsingRuleListFilter) (repository.Page[repository.ParsingRule], error)
	ListParsingRuleRevisions(context.Context, string, *int32, int32) ([]repository.ParsingRuleRevision, error)
	ReadParsingRuleRevision(context.Context, string, int32) (repository.ParsingRuleRevision, error)
	DeleteParsingRule(ctx context.Context, id string) error
}

// ParsingRules 处理解析规则及其修订。
type ParsingRules struct{ Store ParsingRuleStore }

// CreateParsingRule 绑定解析规则请求并返回已保存的配置。
func (a *ParsingRules) CreateParsingRule(c *gin.Context) {
	a.saveParsingRule(c, "", http.StatusCreated)
}

// UpdateParsingRule 绑定规则修订请求，使用路径中的规则 ID。
func (a *ParsingRules) UpdateParsingRule(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeNotFound)
		return
	}
	a.saveParsingRule(c, id.String(), http.StatusOK)
}

func (a *ParsingRules) saveParsingRule(c *gin.Context, id string, status int) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, parsingrule.MaxSampleRequestBytes)
	var request model.ParsingRuleRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		writeParsingRuleInputError(c, err)
		return
	}

	saved, err := service.SaveParsingRule(c.Request.Context(), a.Store, service.SaveParsingRuleInput{
		ID: id, Name: request.Name, Vendor: request.Vendor, Product: request.Product, Definition: request.Definition,
		Samples: request.Samples, ExpectedVersion: request.ExpectedVersion, AuthorID: ruleAuthor(c),
	})
	if err != nil {
		writeParsingRuleError(c, err)
		return
	}
	if status == http.StatusCreated {
		result.Created(c.Writer, toParsingRule(saved))
		return
	}
	result.Success(c.Writer, toParsingRule(saved))
}

func ruleAuthor(c *gin.Context) *string {
	value, found := c.Get(iamclient.PrincipalKey)
	if !found {
		return nil
	}
	decision, ok := value.(iamclient.CapabilityDecision)
	if !ok {
		return nil
	}
	id, err := uuid.Parse(decision.Principal.UserID)
	if err != nil {
		return nil
	}
	author := id.String()
	return &author
}

// DeleteParsingRule 删除解析规则；仍被引用时返回 409。
func (a *ParsingRules) DeleteParsingRule(c *gin.Context) {
	parsedID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	if err := a.Store.DeleteParsingRule(c.Request.Context(), parsedID.String()); err != nil {
		writeRepositoryError(c, err)

		return
	}

	c.Status(http.StatusNoContent)
}

// ListParsingRules 返回解析规则摘要的一页及筛选结果总数。
func (a *ParsingRules) ListParsingRules(c *gin.Context) {
	ctx := c.Request.Context()
	var query model.ParsingRuleListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	filter := repository.ParsingRuleListFilter{
		Limit: query.Limit, Offset: query.Offset, Query: strings.TrimSpace(query.Q),
		ParseType: query.ParseType, IDs: query.IDs, ClassUID: query.ClassUID,
	}
	if query.Origin != "" {
		builtin := query.Origin == "builtin"
		filter.Builtin = &builtin
	}
	page, err := a.Store.ListParsingRulePage(ctx, filter)
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	result.Success(c.Writer, model.Page[model.ParsingRule]{
		Items: parsingRuleModels(page.Items), Total: page.Total, Limit: query.Limit, Offset: page.Offset,
	})
}

// ReadParsingRule 返回编辑和试算使用的完整规则。
func (a *ParsingRules) ReadParsingRule(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeNotFound)
		return
	}
	item, err := a.Store.ReadParsingRule(c.Request.Context(), id.String())
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	result.Success(c.Writer, toParsingRule(item))
}

func parsingRuleModels(items []repository.ParsingRule) []model.ParsingRule {
	out := make([]model.ParsingRule, 0, len(items))
	for _, item := range items {
		out = append(out, toParsingRule(item))
	}
	return out
}

func toParsingRule(item repository.ParsingRule) model.ParsingRule {
	return model.ParsingRule{
		ID: item.ID, Name: item.Name, Vendor: item.Vendor, Product: item.Product, Definition: item.Definition,
		Description: item.Description, ParseType: item.ParseType, Verification: item.Verification, Version: item.Version, Builtin: item.Builtin, ClassUIDs: item.ClassUIDs,
		CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}
