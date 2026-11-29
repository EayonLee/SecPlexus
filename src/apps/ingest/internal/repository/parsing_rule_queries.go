package repository

import (
	"context"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
)

// ParsingRuleListFilter 是解析规则列表的已校验筛选条件。
type ParsingRuleListFilter struct {
	Limit, Offset    int32
	Query, ParseType string
	Builtin          *bool
	ClassUID         *int32
	IDs              []string
}

// ReadParsingRule 按 ID 获取规则和定义，供详情或编辑使用。
func (s *AdminStore) ReadParsingRule(ctx context.Context, id string) (ParsingRule, error) {
	return ReadParsingRule(ctx, s.pool, id)
}

// ListParsingRulePage 读取一页规则摘要，不传输完整定义。
func (s *AdminStore) ListParsingRulePage(ctx context.Context, filter ParsingRuleListFilter) (Page[ParsingRule], error) {
	q := sqlcgen.New(s.pool)
	params := sqlcgen.ListParsingRulePageParams{
		Q: filter.Query, ParseType: filter.ParseType, Builtin: filter.Builtin, Ids: filter.IDs, ClassUid: filter.ClassUID,
		PageLimit: filter.Limit, PageOffset: filter.Offset,
	}
	rows, err := q.ListParsingRulePage(ctx, params)
	if err == nil && len(rows) == 0 && params.PageOffset > 0 {
		params.PageOffset = 0
		rows, err = q.ListParsingRulePage(ctx, params)
	}
	if err != nil {
		return Page[ParsingRule]{}, err
	}
	page := Page[ParsingRule]{Items: make([]ParsingRule, 0, len(rows)), Offset: params.PageOffset}
	for _, row := range rows {
		page.Items = append(page.Items, ParsingRule{
			ID: row.ID, Name: row.Name, Vendor: row.Vendor, Product: row.Product, Version: int(row.Version),
			Builtin: row.Builtin, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
			Description: row.Description, ParseType: row.ParseType, ClassUIDs: row.ClassUids,
		})
		page.Total = row.Total
	}
	return page, nil
}
