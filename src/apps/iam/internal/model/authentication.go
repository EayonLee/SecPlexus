package model

import (
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// APILoginInput 绑定用户名和密码，仅供凭证用例使用。
type APILoginInput struct {
	Password string `json:"password" binding:"required,max=128"`
	Username string `json:"username" binding:"required"`
}

// APILoginResponse 返回认证后的公开账号信息。
type APILoginResponse struct {
	Principal iamclient.Principal `json:"principal"`
}

// APIReauthenticateInput 绑定当前密码确认请求。
type APIReauthenticateInput struct {
	Password string `json:"password" binding:"required"`
}
