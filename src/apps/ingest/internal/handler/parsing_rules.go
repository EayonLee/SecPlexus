package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// ParsingRules 将管理请求映射到规则事务和试算服务。
type ParsingRules struct {
	Store    *repository.Store
	Previews *parsingrule.Previews
}

func ruleFailure(c *gin.Context, err error) {
	var invalid *service.RuleValidation
	switch {
	case errors.As(err, &invalid):
		fields := make([]result.FieldError, 0, len(invalid.Fields))
		for _, p := range invalid.Fields {
			fields = append(fields, result.FieldError{Field: p, Code: "invalid_value"})
		}
		result.FailFields(c.Writer, result.CodeInvalidRequest, fields...)
	case errors.Is(err, sql.ErrNoRows):
		result.Fail(c.Writer, result.CodeNotFound)
	case errors.Is(err, repository.ErrRuleConflict):
		result.Fail(c.Writer, result.CodeConflict)
	case errors.Is(err, parsingrule.ErrScriptTooLarge):
		result.Fail(c.Writer, result.CodePayloadTooLarge)
	case errors.Is(err, parsingrule.ErrInvalidDraft):
		result.Fail(c.Writer, result.CodeInvalidRequest)
	default:
		result.Fail(c.Writer, result.CodeServiceUnavailable)
	}
}

func nullableText(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

func ruleDetail(r sqlcgen.GetRuleRow) model.RuleDetail {
	return model.RuleDetail{RuleMeta: model.RuleMeta{ID: r.ID, Name: r.Name, Vendor: r.VendorName, Product: r.ProductName, Description: nullableText(r.Description), Version: r.Version, Builtin: r.Builtin, InputProtocol: nullableText(r.InputProtocol), CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}, Definition: r.RuleDefinition, Samples: r.Samples}
}

// Read 返回单条规则详情。
func (h ParsingRules) Read(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	row, err := h.Store.Rule(c.Request.Context(), id)
	if err != nil {
		ruleFailure(c, err)
		return
	}
	result.Success(c.Writer, ruleDetail(row))
}

// List 返回受限管理页和匹配的总数。
func (h ParsingRules) List(c *gin.Context) {
	var q model.RuleListQuery
	if c.ShouldBindQuery(&q) != nil || len(q.Search) > 512 {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	for key := range c.Request.URL.Query() {
		switch key {
		case "ids", "template", "q", "limit", "offset":
		default:
			result.Fail(c.Writer, result.CodeInvalidRequest)
			return
		}
	}
	if c.Request.URL.Query().Has("ids") {
		ids := strings.Split(q.IDs, ",")
		if len(ids) > 100 {
			result.Fail(c.Writer, result.CodeInvalidRequest)
			return
		}
		for i, id := range ids {
			parsed, err := uuid.Parse(id)
			if err != nil {
				result.Fail(c.Writer, result.CodeInvalidRequest)
				return
			}
			ids[i] = parsed.String()
		}
		q.IDs = strings.Join(ids, ",")
	}
	rows, total, err := h.Store.ListRules(c.Request.Context(), repository.RuleFilter{Search: strings.TrimSpace(q.Search), Templates: q.Templates, IDs: q.IDs, Limit: q.Limit, Offset: q.Offset})
	if err != nil {
		ruleFailure(c, err)
		return
	}
	items := make([]model.RuleSummary, 0, len(rows))
	for _, r := range rows {
		var classes []int64
		if err = json.Unmarshal(r.EventClassUids, &classes); err != nil {
			ruleFailure(c, err)
			return
		}
		items = append(items, model.RuleSummary{RuleMeta: model.RuleMeta{ID: r.ID, Name: r.Name, Vendor: r.VendorName, Product: r.ProductName, Description: nullableText(r.Description), Version: r.Version, Builtin: r.Builtin, InputProtocol: nullableText(r.InputProtocol), CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}, ClassUIDs: classes})
	}
	result.Success(c.Writer, gin.H{"items": items, "total": total, "limit": q.Limit, "offset": q.Offset})
}

func ruleRevision(c *gin.Context) (uuid.UUID, int64, bool) {
	id, err := uuid.Parse(c.Param("id"))
	v, e := strconv.ParseInt(c.Query("version"), 10, 64)
	if err != nil || e != nil || v < 1 {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return uuid.Nil, 0, false
	}
	return id, v, true
}

func bindRule(c *gin.Context, v any) bool {
	if c.ContentType() != "application/json" {
		result.Fail(c.Writer, result.CodeUnsupportedMediaType)
		return false
	}
	if httpx.Bind(c, v) != nil {
		if !c.IsAborted() {
			result.Fail(c.Writer, result.CodeInvalidRequest)
		}
		return false
	}
	return true
}

func mutationAudit(c *gin.Context, id uuid.UUID) (iamclient.AuditEvent, bool) {
	event, ok := iamclient.AuditFromContext(c.Request.Context())
	if !ok {
		result.Fail(c.Writer, result.CodeServiceUnavailable)
		return event, false
	}
	event.TargetID = id.String()
	return event, true
}

func ruleCommitted(c *gin.Context, a iamclient.AuditEvent, op string) {
	logging.From(c.Request.Context()).Info("Parsing rule changed", "event", "ingest.management.completed", "action", a.Action, "operation", op, "user_id", a.Metadata["user_id"], "target_type", a.TargetType, "target_id", a.TargetID, "outcome", "success")
}

// Save 使用路径和期望版本区分创建及更新，成功后返回已提交版本。
func (h ParsingRules) Save(c *gin.Context) {
	var form model.RuleForm
	if !bindRule(c, &form) {
		return
	}
	var id uuid.UUID
	var version int64
	if c.Request.Method == "POST" {
		id = uuid.New()
	} else {
		var ok bool
		id, version, ok = ruleRevision(c)
		if !ok {
			return
		}
	}
	audit, ok := mutationAudit(c, id)
	if !ok {
		return
	}
	row, err := service.SaveRule(c.Request.Context(), h.Store, h.Previews, id, version, parsingrule.Draft{Name: form.Name, Vendor: form.Vendor, Product: form.Product, Definition: form.Definition, Samples: form.Samples}, form.Description, audit)
	if err != nil {
		ruleFailure(c, err)
		return
	}
	if version == 0 {
		ruleCommitted(c, audit, "create")
		result.Created(c.Writer, ruleDetail(row))
	} else {
		ruleCommitted(c, audit, "update")
		result.Success(c.Writer, ruleDetail(row))
	}
}

// Delete 仅删除当前版本且没有接入绑定的自定义规则。
func (h ParsingRules) Delete(c *gin.Context) {
	id, v, ok := ruleRevision(c)
	if !ok {
		return
	}
	audit, ok := mutationAudit(c, id)
	if !ok {
		return
	}
	payload, err := json.Marshal(audit)
	if err == nil {
		err = h.Store.DeleteRule(c.Request.Context(), id, v, payload)
	}
	if err != nil {
		ruleFailure(c, err)
		return
	}
	ruleCommitted(c, audit, "delete")
	result.NoContent(c.Writer)
}
