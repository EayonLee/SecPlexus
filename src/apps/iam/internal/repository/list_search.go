package repository

import (
	"strings"
)

// likePattern 把用户输入转成字面量模糊匹配：% 与 _ 不再被当作通配符。
func likePattern(value string) string {
	escaped := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(value)
	return "%" + escaped + "%"
}
