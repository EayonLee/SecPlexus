package repository

// Page 是有界管理列表，返回同一查询快照中的条目及总量。
type Page[T any] struct {
	Items  []T
	Total  int64
	Offset int32
}
