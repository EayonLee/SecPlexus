package model

import (
	"time"

	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// APIChangePasswordInput 绑定当前账号修改密码请求。
type APIChangePasswordInput struct {
	NewPassword string `json:"new_password" binding:"required,min=12,max=128"`
	OldPassword string `json:"old_password" binding:"required"`
}

// APIMe 是 /me 的响应：当前账号、直接持有的角色、有效权限与展示时区偏好。
type APIMe struct {
	Email       *string             `json:"email"`
	CreatedAt   time.Time           `json:"created_at"`
	Permissions []string            `json:"permissions"`        // 有效权限键，来自角色并集。
	Principal   iamclient.Principal `json:"principal"`          // 已验证的登录用户与版本。
	Roles       []APIRoleRef        `json:"roles"`              // 直接持有的角色，不含继承。
	TimeZone    string              `json:"timezone,omitempty"` // 展示时区偏好；空表示跟随浏览器。
}

// APIProfileUpdate 绑定本人资料更新；时区留空表示清除偏好。
// 指针用于区分“未提交该字段”和“显式清空”，未提交时保留原值。
type APIProfileUpdate struct {
	TimeZone *string `json:"timezone,omitempty" binding:"omitempty,max=64"`
}

// APIProfileUpdateResponse 返回保存后的展示时区偏好；空表示跟随浏览器。
type APIProfileUpdateResponse struct {
	TimeZone string `json:"timezone"`
}
