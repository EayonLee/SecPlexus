package model

// Page 是 Ingest 管理列表的分页响应，偏移量反映实际返回的页。
type Page[T any] struct {
	Items  []T   `json:"items"`
	Total  int64 `json:"total"`
	Limit  int32 `json:"limit"`
	Offset int32 `json:"offset"`
}

// ListQuery 限制管理列表的翻页深度和搜索字符串。
type ListQuery struct {
	Limit  int32  `form:"limit,default=20" binding:"min=1,max=100"`
	Offset int32  `form:"offset,default=0" binding:"min=0,max=100000"`
	Q      string `form:"q" binding:"max=255"`
}
