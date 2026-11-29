// Package handler 按 IAM 授权结果处理 Console 请求，不信任浏览器声明的身份。
package handler

import (
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
)

// Server 使用 IAM 的授权结果处理 Console 请求。
type Server struct {
	catalog logging.DependencyState
	IAM     *iamclient.Client // 用于查询 IAM 权限目录。
}
