package model

import (
	"time"

	"github.com/aarondl/opt/omit"
)

// APIPermissions 表示一次授权配置中的权限键集合。
type APIPermissions = []string

// APIRoleIDs 表示一次用户授权中的角色标识集合。
type APIRoleIDs = []string

// APIGrantsInput 绑定角色权限的全量替换。
type APIGrantsInput struct {
	Permissions APIPermissions `json:"permissions" binding:"iam_permissions"`
}

// APIRoleRef 是角色在用户投影中的最小引用。
type APIRoleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// APIRole 是角色的公开投影，包含是否内置与权限键。
type APIRole struct {
	Builtin     bool      `json:"builtin"`
	Description string    `json:"description"`
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Permissions []string  `json:"permissions"`
	UserCount   int64     `json:"user_count"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// APIRoleCreate 绑定角色创建：名称、说明与初始权限在创建时一次提交。
type APIRoleCreate struct {
	Description omit.Val[string] `json:"description,omitempty,omitzero" binding:"omitempty,max=1000"`
	Name        string           `json:"name" binding:"required,min=1,max=100"`
	Permissions APIPermissions   `json:"permissions" binding:"iam_permissions"`
}

// APIRoleInput 绑定角色更新；描述缺省保留、空值清空、null 拒绝。
type APIRoleInput struct {
	Description omit.Val[string] `json:"description,omitempty,omitzero" binding:"omitempty,max=1000"`
	Name        string           `json:"name" binding:"required,min=1,max=100"`
}

// RoleListQuery 扩展角色搜索，可按内置或自定义角色筛选。
type RoleListQuery struct {
	ListQuery
	Type string `form:"type" binding:"omitempty,oneof=builtin custom"`
}
