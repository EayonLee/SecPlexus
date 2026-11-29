package repository

import (
	"context"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
)

// InputListFilter 是接入点列表的已校验筛选条件。
type InputListFilter struct {
	Limit, Offset              int32
	Query, Protocol, ExactName string
	Enabled                    *bool
	ParsingRuleID, SyslogPort  *string
}

// ReadInput 按 ID 获取接入点配置。
func (s *AdminStore) ReadInput(ctx context.Context, id string) (Input, error) {
	row, err := sqlcgen.New(s.pool).ReadInput(ctx, id)
	if err != nil {
		return Input{}, classify(err)
	}
	item, _ := decodeInput(row.IngestInput)
	item.ParsingRuleVersion = int(row.ParsingRuleVersion)
	return item, nil
}

// ListInputPage 查询接入点的一页。删除最后一页时返回第一页，以及实际偏移量。
func (s *AdminStore) ListInputPage(ctx context.Context, filter InputListFilter) (Page[Input], error) {
	q := sqlcgen.New(s.pool)
	params := sqlcgen.ListInputPageParams{
		Q: filter.Query, Protocol: filter.Protocol, ExactName: filter.ExactName, Enabled: filter.Enabled,
		ParsingRuleID: filter.ParsingRuleID, SyslogPort: filter.SyslogPort, PageLimit: filter.Limit, PageOffset: filter.Offset,
	}
	rows, err := q.ListInputPage(ctx, params)
	if err == nil && len(rows) == 0 && params.PageOffset > 0 {
		params.PageOffset = 0
		rows, err = q.ListInputPage(ctx, params)
	}
	if err != nil {
		return Page[Input]{}, err
	}
	page := Page[Input]{Items: make([]Input, 0, len(rows)), Offset: params.PageOffset}
	for _, row := range rows {
		// 无效的协议配置留给运行状态报告，管理面仍能定位该接入。
		item, _ := decodeInput(row.IngestInput)
		item.ParsingRuleVersion = int(row.ParsingRuleVersion)
		page.Items = append(page.Items, item)
		page.Total = row.Total
	}
	return page, nil
}

// ParsingRuleInputCounts 按解析规则统计数据接入，只返回有绑定接入的规则。
func (s *AdminStore) ParsingRuleInputCounts(ctx context.Context, ids []string) (map[string]int64, error) {
	rows, err := sqlcgen.New(s.pool).ParsingRuleInputCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int64, len(rows))
	for _, row := range rows {
		counts[*row.ParsingRuleID] = row.InputCount
	}
	return counts, nil
}
