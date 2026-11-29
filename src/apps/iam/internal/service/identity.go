package service

import (
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// 用例输入只表达业务需要的字段与已解析的取值。
// HTTP 结构留在 handler/model：service 不依赖任何传输协议类型，
// 因此换一种入口（CLI、消息队列）不需要改动业务代码。

// Identity 是当前账号的授权投影：账号、直接角色、有效权限与展示时区。
type Identity struct {
	Email       *string
	CreatedAt   time.Time
	Permissions []string
	Principal   iamclient.Principal
	Roles       []repository.RoleRef
	TimeZone    string
}
