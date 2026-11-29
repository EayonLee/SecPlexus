package middleware

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/csrf"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Security 管理公开接口的 CSRF 防护及服务服务认证。
type Security struct {
	host    string                          // 安全读取请求使用的配置主机。
	scheme  string                          // 公开入口协议，决定 CSRF 与 Cookie 的 TLS 策略。
	protect func(http.Handler) http.Handler // 真实 CSRF Cookie 和令牌校验器。
	origins map[string]string               // 允许的完整来源及其主机，不接受任意转发地址。
	secure  bool                            // 公开入口是否要求 HTTPS。
	clients []ServiceClient                 // 服务调用方的凭证摘要与权限。
}

// ServiceClient 保存服务调用方的凭证摘要和允许的操作。
type ServiceClient struct {
	ID        string
	TokenHash string
	Actions   []string
}

// NewSecurity 根据配置初始化安全检查和服务调用方。
func NewSecurity(cfg config.Config) (*Security, error) {
	if err := cfg.ValidateSecurity(true); err != nil {
		return nil, err
	}
	key := cfg.Auth.CSRFKey

	origin := strings.TrimSuffix(cfg.Auth.WebOrigin, "/")
	parsed, err := url.Parse(origin)
	if err != nil {
		return nil, err
	}

	security := &Security{
		origins: map[string]string{origin: parsed.Host},
		secure:  parsed.Scheme == "https",
		host:    parsed.Host,
		scheme:  parsed.Scheme,
	}
	// 本机入口接受明确的回环别名，但协议和端口仍来自同一公开配置。
	switch strings.ToLower(parsed.Hostname()) {
	case "localhost", "127.0.0.1", "::1":
		for _, host := range []string{"localhost", "127.0.0.1", "[::1]"} {
			if port := parsed.Port(); port != "" {
				host += ":" + port
			}
			security.origins[parsed.Scheme+"://"+host] = host
		}
	}

	security.protect = csrf.Protect(
		[]byte(key),
		csrf.Secure(security.secure),
		csrf.HttpOnly(true),
		csrf.SameSite(csrf.SameSiteLaxMode),
		csrf.Path("/"),
		csrf.CookieName("spx_csrf"),
		csrf.RequestHeader("X-CSRF-Token"),
		csrf.ErrorHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			logging.From(r.Context()).Warn("CSRF check rejected the request", "event", "security.csrf_rejected")
			result.Fail(w, result.CodeCSRFInvalid)
		})),
	)
	for id, client := range cfg.ServiceClients {

		digest := sha256.Sum256([]byte(client.Token))
		security.clients = append(security.clients, ServiceClient{
			ID:        id,
			TokenHash: hex.EncodeToString(digest[:]),
			Actions:   client.Actions,
		})
	}

	return security, nil
}

// Protect 校验请求来源并应用 CSRF 防护。
func (s *Security) Protect(next http.Handler) http.Handler {
	protected := s.protect(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := s.host
		if !safeMethod(r.Method) {
			allowedHost, ok := s.origins[r.Header.Get("Origin")]
			if !ok {
				logging.From(r.Context()).Warn("Request origin is not allowed", "event", "security.origin_rejected")
				result.Fail(w, result.CodeOriginInvalid)
				return
			}
			host = allowedHost
		}

		// CSRF 按本次已允许的来源校验；不能改写 Origin 或信任代理转发头来绕过。
		r = r.Clone(r.Context())
		r.Host = host
		r.URL.Scheme = s.scheme
		r.URL.Host = host
		// Cookie 的 TLS 策略依据公开访问地址，不依赖代理到服务的本地链路。
		if !s.secure {
			r = csrf.PlaintextHTTPRequest(r)
		}

		protected.ServeHTTP(w, r)
	})
}

// ServiceClient 验证调用凭证和调用方允许的操作。
func (s *Security) ServiceClient(r *http.Request, action string) bool {
	_, ok := s.AllowedActions(r, action)
	return ok
}

// AllowedActions 验证调用凭据及所需权限，返回该服务可执行的动作。
func (s *Security) AllowedActions(r *http.Request, action string) ([]string, bool) {

	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || len(token) < 32 || len(token) > 512 {
		logging.From(r.Context()).Warn("Service credential format is invalid", "event", "security.client_rejected", "reason", "credential_invalid")
		return nil, false
	}

	digest := sha256.Sum256([]byte(token))
	for _, client := range s.clients {
		expected, err := hex.DecodeString(client.TokenHash)
		if err == nil && subtle.ConstantTimeCompare(digest[:], expected) == 1 {
			allowed := slices.Contains(client.Actions, action)
			if !allowed {
				logging.From(r.Context()).Warn("Service client is not allowed to run this action", "event", "security.client_action_rejected", "client_id", client.ID, "action", action)
			}
			return client.Actions, allowed
		}
	}

	logging.From(r.Context()).Warn("Service credential did not match", "event", "security.client_rejected", "reason", "credential_unknown")
	return nil, false
}

// ClearCSRF 清除浏览器中的 CSRF Cookie。
func (s *Security) ClearCSRF(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     "spx_csrf",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// safeMethod 判断不应产生业务写入的 HTTP 方法。
func safeMethod(method string) bool {
	return method == "GET" || method == "HEAD" || method == "OPTIONS"
}

// GinProtect 只适配成熟 CSRF 组件，业务处理保持原生 Gin 调用链。
func (s *Security) GinProtect() gin.HandlerFunc {
	return func(c *gin.Context) {
		invoked := false
		s.Protect(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			invoked = true
			c.Request = r
			c.Next()
		})).ServeHTTP(c.Writer, c.Request)
		if !invoked {
			c.Abort()
		}
	}
}

// discardWriter 丢弃校验器的响应体，只关心校验是否通过。
type discardWriter struct{ header http.Header }

func (d *discardWriter) Header() http.Header {
	if d.header == nil {
		d.header = make(http.Header)
	}

	return d.header
}

func (d *discardWriter) Write(data []byte) (int, error) { return len(data), nil }
func (d *discardWriter) WriteHeader(int)                {}

// VerifyCSRF 用与 Protect 完全相同的规则校验一次请求，不写响应。
//
// 服务间授权入口（/authorize）原本绕过了 CSRF 中间件：调用方是受信服务，
// 但请求里携带的是**浏览器的用户会话**，因此状态变更必须同样校验来源与令牌。
// 把校验放在这里而不是各业务服务，是为了让控制面只有一处实现。
func (s *Security) VerifyCSRF(r *http.Request) bool {
	if safeMethod(r.Method) {
		return true
	}

	host, ok := s.origins[r.Header.Get("Origin")]
	if !ok {
		return false
	}

	request := r.Clone(r.Context())
	request.Host = host
	request.URL.Scheme = s.scheme
	request.URL.Host = host
	if !s.secure {
		request = csrf.PlaintextHTTPRequest(request)
	}

	verified := false
	s.protect(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { verified = true })).
		ServeHTTP(&discardWriter{}, request)

	return verified
}
