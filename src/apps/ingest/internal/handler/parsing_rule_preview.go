package handler

import (
	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Preview 按请求阶段返回解析字段或标准事件。
func (h ParsingRules) Preview(c *gin.Context) {
	var form model.RulePreview
	if !bindRule(c, &form) {
		return
	}
	d := parsingrule.Draft{Samples: form.Samples, FieldsOnly: form.Phase == "fields"}
	if d.FieldsOnly {
		if form.Parser == nil || form.AdditionalFields == nil || form.Definition != nil || form.Name != nil || form.Vendor != nil || form.Product != nil {
			result.Fail(c.Writer, result.CodeInvalidRequest)
			return
		}
		d.Definition.Parser = *form.Parser
		d.Definition.AdditionalFields = *form.AdditionalFields
	} else {
		if form.Definition == nil || form.Parser != nil || form.AdditionalFields != nil {
			result.Fail(c.Writer, result.CodeInvalidRequest)
			return
		}
		d.Definition = *form.Definition
		if form.Name != nil {
			d.Name = *form.Name
		}
		if form.Vendor != nil {
			d.Vendor = *form.Vendor
		}
		if form.Product != nil {
			d.Product = *form.Product
		}
	}
	p, err := h.Previews.Evaluate(c.Request.Context(), d)
	if err != nil {
		ruleFailure(c, err)
		return
	}
	result.Success(c.Writer, p)
}

// StoredPreview 对指定保存版本进行只读复算。
func (h ParsingRules) StoredPreview(c *gin.Context) {
	id, v, ok := ruleRevision(c)
	if !ok {
		return
	}
	p, err := service.PreviewStoredRule(c.Request.Context(), h.Store, h.Previews, id, v)
	if err != nil {
		ruleFailure(c, err)
		return
	}
	result.Success(c.Writer, p)
}
