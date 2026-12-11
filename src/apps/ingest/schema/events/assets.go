// Package eventschema 随二进制发布 Ingest 的版本化 OCSF 目录。
package eventschema

import "embed"

// Files 是归一化校验和 API 目录共用的权威文件。
//
//go:embed catalog.json projection.json
var Files embed.FS
