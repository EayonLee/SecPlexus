// Package handler 处理 IAM 的原生 Gin 协议边界。
package handler

import (
	"context"

	iammiddleware "github.com/EayonLee/SecPlexus/src/apps/iam/internal/router/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
)

// Server 显式装配 IAM 用例与 HTTP 安全边界。
type Server struct {
	HashSlots  chan struct{}
	Service    *service.Service
	Auth       *authentication.Authenticator
	Security   *iammiddleware.Security
	Limiter    *authentication.Limiter
	ReadyCheck func(context.Context) error
}
