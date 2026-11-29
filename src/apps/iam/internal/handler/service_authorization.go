package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/gin-gonic/gin"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	iammiddleware "github.com/EayonLee/SecPlexus/src/apps/iam/internal/router/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// AuthorizeRequest 先确认服务调用方凭证，再按转发的原始会话执行权限检查。
func (s *Server) AuthorizeRequest(c *gin.Context) {
	r := c.Request
	var input iamclient.AuthorizeRequest
	if err := httpx.Bind(c, &input); err != nil {
		httpx.Reject(c, repository.ErrInvalid)
		return
	}
	if !s.Security.ServiceClient(r, input.Action) {
		httpx.Reject(c, authorization.ErrDenied)
		return
	}
	parsed, err := url.ParseRequestURI(input.Path)
	if err != nil || parsed.IsAbs() || parsed.Host != "" || parsed.Path == "" || input.Method == "" || len(input.Cookie) > 8192 {
		httpx.Reject(c, repository.ErrInvalid)
		return
	}
	original := (&http.Request{Method: input.Method, URL: parsed, Header: make(http.Header), RemoteAddr: r.RemoteAddr}).WithContext(r.Context())
	original.Header.Set("Cookie", input.Cookie)
	original.Header.Set("Origin", input.Origin)
	original.Header.Set("X-CSRF-Token", input.CSRFToken)

	// 状态变更必须带有效的 CSRF 令牌：服务凭证证明"哪个服务在问"，
	// 但真正被借用的是浏览器会话，跨站请求必须在这里被挡住。
	if !s.Security.VerifyCSRF(original) {
		logging.From(r.Context()).Warn("CSRF check rejected authorization", "event", "security.csrf_rejected", "action", input.Action)
		result.Fail(c.Writer, result.CodeCSRFInvalid)

		return
	}
	var decision iamclient.CapabilityDecision
	var failure error
	buffer := iammiddleware.NewBuffer()
	s.Security.Protect(http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
		var token string
		if cookie, err := req.Cookie(s.Service.Sessions.Manager.Cookie.Name); err == nil {
			token = cookie.Value
		}
		loaded, err := s.Service.Sessions.Manager.Load(req.Context(), token)
		if err != nil {
			failure = authentication.ErrUnavailable
			return
		}
		decision, failure = s.Service.Authorize(loaded, input.Action)
	})).ServeHTTP(buffer, original)
	if failure != nil {
		httpx.Reject(c, failure)
		return
	}
	if buffer.Status >= 400 {
		// 保留成熟CSRF组件的公开错误码；仅此HTTP适配边界解开它自己的错误响应。
		var rejected result.Result[any]
		if buffer.Status != http.StatusForbidden || json.Unmarshal(buffer.Body.Bytes(), &rejected) != nil {
			httpx.Reject(c, errors.New("invalid security component response"))
			return
		}
		result.Fail(c.Writer, rejected.Code)
		return
	}
	result.Success(c.Writer, decision)
}
