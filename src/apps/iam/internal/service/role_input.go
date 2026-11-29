package service

import (
	"github.com/aarondl/opt/omit"
)

// 用例输入只表达业务需要的字段与已解析的取值。
// HTTP 结构留在 handler/model：service 不依赖任何传输协议类型，
// 因此换一种入口（CLI、消息队列）不需要改动业务代码。

// RoleCreate 是创建角色的输入。
type RoleCreate struct {
	Name        string           // 角色名称。
	Description omit.Val[string] // 可选说明；未提交时为空。
	Permissions []string         // 初始权限键集合。
}

// RoleUpdate 是更新角色资料的输入。
type RoleUpdate struct {
	Name        string           // 角色名称。
	Description omit.Val[string] // 未提交时保留原说明。
}

// RoleGrants 是全量替换角色权限的输入。
type RoleGrants struct {
	Permissions []string // 目标权限键集合。
}
