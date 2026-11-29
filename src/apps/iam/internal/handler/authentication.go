package handler

import (
	"github.com/gin-gonic/gin"
	"github.com/gorilla/csrf"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Login 将原生绑定后的凭据传入认证用例。
func (s *Server) Login(c *gin.Context) {
	var input model.APILoginInput
	if err := httpx.Bind(c, &input); err != nil {
		httpx.Reject(c, repository.ErrInvalid)
		return
	}
	p, err := s.Auth.Login(c.Request.Context(), authentication.Credentials{Username: input.Username, Password: input.Password}, s.metadata(c))
	if err != nil {
		httpx.Reject(c, err)
		return
	}
	s.authenticated(c, p, false)
}

// Reauthenticate 仅校验当前账号，不重新构造 HTTP 登录请求。
func (s *Server) Reauthenticate(c *gin.Context) {
	var input model.APIReauthenticateInput
	if err := httpx.Bind(c, &input); err != nil {
		httpx.Reject(c, repository.ErrInvalid)
		return
	}
	p, err := s.Auth.Reauthenticate(c.Request.Context(), input.Password, s.metadata(c))
	if err != nil {
		httpx.Reject(c, err)
		return
	}
	s.authenticated(c, p, true)
}

func (s *Server) metadata(c *gin.Context) authentication.RequestMetadata {
	return authentication.RequestMetadata{RequestID: requestID(c.Request), ClientIP: c.ClientIP()}
}

func (s *Server) authenticated(c *gin.Context, p iamclient.Principal, reauth bool) {
	if a := authentication.AttemptFrom(c.Request.Context()); a != nil {
		a.SetPrincipal(p, reauth)
	}

	s.Security.ClearCSRF(c.Writer)
	result.Success(c.Writer, model.APILoginResponse{Principal: p})
}

// AuthContext 返回当前浏览器的 CSRF 令牌。
func (s *Server) AuthContext(c *gin.Context) {
	result.Success(c.Writer, map[string]string{"csrf_token": csrf.Token(c.Request)})
}
