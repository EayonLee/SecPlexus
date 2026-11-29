package model

// APIPage 是分页列表的公共外壳：页大小与偏移量回显请求值。
type APIPage[T any] struct {
	Items  []T   `json:"items"`  // 当前页。
	Total  int64 `json:"total"`  // 满足条件的总行数。
	Limit  int   `json:"limit"`  // 请求的页大小。
	Offset int   `json:"offset"` // 请求的偏移量。
}

// ListQuery 绑定分页与搜索条件。
type ListQuery struct {
	Limit  int    `form:"limit,default=10" binding:"min=1,max=100"`
	Offset int    `form:"offset,default=0" binding:"min=0,max=100000"`
	Q      string `form:"q"`
}
