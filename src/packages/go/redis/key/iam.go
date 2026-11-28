// Package key 定义 IAM 登录限流使用的 Redis 键模板。
package key

import (
	"fmt"
	"strings"
)

// Template 表示带固定 spx 前缀的 Redis 键模板。
type Template string

const (
	IAMLoginIP      Template = "spx:iam:ratelimit:ip:%s"      // 按来源地址限制登录。
	IAMLoginAccount Template = "spx:iam:ratelimit:account:%s" // 按账号限制登录。
)

// Format 将已摘要的业务标识代入模板，不接受可配置前缀。
func (t Template) Format(identifier string) string { return fmt.Sprintf(string(t), identifier) }

// Prefix 是限流组件拼接 Redis 键时使用的平台前缀。
const Prefix = "spx"

// ComponentKey 返回组件自行添加平台前缀时使用的局部键。
func (t Template) ComponentKey(identifier string) string {
	return strings.TrimPrefix(t.Format(identifier), Prefix+":")
}
