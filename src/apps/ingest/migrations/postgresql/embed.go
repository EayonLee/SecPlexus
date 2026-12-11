// Package postgresql 嵌入由 Goose 执行的 PostgreSQL 迁移。
package postgresql

import "embed"

// Files 是 Goose 按版本执行的迁移文件集合。
//
//go:embed *.sql
var Files embed.FS
