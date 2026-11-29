// Package handler 处理 IAM 的原生 Gin 协议边界。
package handler

import (
	"context"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authentication"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/handler/management"
	iammiddleware "github.com/EayonLee/SecPlexus/src/apps/iam/internal/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service"
)

// Server 显式装配 IAM 用例与 HTTP 安全边界。
type Server struct {
	*management.Handler
	Service    *service.Service
	Auth       *authentication.Authenticator
	Security   *iammiddleware.Security
	Limiter    *authentication.Limiter
	ReadyCheck func(context.Context) error
}

// New 在启动时装配有界认证资源和显式 HTTP 依赖。
func New(svc *service.Service, security *iammiddleware.Security, limiter *authentication.Limiter, readyCheck func(context.Context) error) (*Server, error) {
	slots := make(chan struct{}, 4)
	auth, err := authentication.NewAuthenticator(svc.Sessions, limiter, slots)
	if err != nil {
		return nil, err
	}
	return &Server{Handler: &management.Handler{Service: svc, HashSlots: slots}, Service: svc, Auth: auth, Security: security, Limiter: limiter, ReadyCheck: readyCheck}, nil
}
