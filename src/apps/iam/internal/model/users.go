package model

import (
	"time"

	"github.com/aarondl/opt/omit"
)

// APIResetPasswordInput 绑定管理员重置密码请求。
type APIResetPasswordInput struct {
	Password string `json:"password" binding:"required,min=12,max=128"`
}

// APIUser 是账号公开投影，不含密码凭据；角色让列表与服务调用方看到授权来源。
type APIUser struct {
	AuthEpoch   int64        `json:"auth_epoch,string"`
	CreatedAt   time.Time    `json:"created_at"`
	Configured  bool         `json:"configured"`
	DisplayName string       `json:"display_name"`
	Email       *string      `json:"email"`
	ID          string       `json:"id"`
	Roles       []APIRoleRef `json:"roles"`
	Status      string       `json:"status"`
	Username    string       `json:"username"`
}

// APIUserInput 绑定账号创建请求。角色可选：新账号可以先无角色，之后再分配。
type APIUserInput struct {
	DisplayName string   `json:"display_name" binding:"required,min=1,max=100"`
	Email       string   `json:"email,omitempty" binding:"omitempty"`
	Password    string   `json:"password" binding:"required,min=12,max=128"`
	RoleIDs     []string `json:"role_ids,omitempty" binding:"omitempty,dive,uuid"`
	Username    string   `json:"username" binding:"required"`
}

// APIUserUpdate 绑定账号更新；邮箱缺省保留、空值清空、null 拒绝。
// 会话失效由服务端在状态变更时推进 auth_epoch，不由客户端回传。
type APIUserUpdate struct {
	DisplayName string           `json:"display_name" binding:"required,min=1,max=100"`
	Email       omit.Val[string] `json:"email,omitempty,omitzero" binding:"omitempty"`
	Status      string           `json:"status" binding:"required,oneof=active disabled"`
}

// APIUserRolesInput 绑定用户角色全量替换。
type APIUserRolesInput struct {
	RoleIDs APIRoleIDs `json:"role_ids" binding:"iam_role_ids"`
}

// UserListQuery 扩展用户搜索，可按直接分配角色和账号状态筛选。
type UserListQuery struct {
	ListQuery
	Status string `form:"status" binding:"omitempty,oneof=active disabled"`
	RoleID string `form:"role_id" binding:"omitempty,uuid"`
}
