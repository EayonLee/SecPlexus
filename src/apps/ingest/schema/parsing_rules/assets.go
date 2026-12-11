// Package parserassets 嵌入内置规则及对应日志样例。
package parserassets

import "embed"

// Files 保存内置规则目录及其引用的脚本和样例。
//
//go:embed builtin.json *.vrl testdata/*/*/*.input.log
var Files embed.FS
