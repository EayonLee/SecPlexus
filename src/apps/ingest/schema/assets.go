// Package schema 嵌入 Ingest 的中间件资源定义。
package schema

import "embed"

// Files 保存 Kafka 主题及消费组定义和限流脚本。
//
//go:embed kafka-resources.json rate-limit.lua
var Files embed.FS
