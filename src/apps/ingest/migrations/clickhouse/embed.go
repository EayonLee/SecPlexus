// Package clickhouse 保存 ClickHouse 迁移版本的不可变输入。
package clickhouse

import _ "embed"

// EventTable 是首版标准事件建表模板。
//
//go:embed 00001_events.sql.tmpl
var EventTable string

// Columns 是首版物理投影快照，与已安装的校验和绑定。
//
//go:embed 00001_columns.json
var Columns string

// Ledger 定义归档结构的版本账本。
//
//go:embed ledger.sql
var Ledger string

// SourceTable 定义到期删除的来源原文表。
//
//go:embed 00001_source_records.sql
var SourceTable string
