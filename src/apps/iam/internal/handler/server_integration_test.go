//go:build integration

package handler_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/handler"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/router"
	iammiddleware "github.com/EayonLee/SecPlexus/src/apps/iam/internal/router/middleware"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/service/authentication"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/testutil"
	rediskey "github.com/EayonLee/SecPlexus/src/packages/go/redis/key"
)

// apiClient 为单个测试保存独立 Cookie 和 CSRF 状态。
type apiClient struct {
	t                  *testing.T
	client             *http.Client
	base, origin, csrf string
	sourceIP           string
}

// exchange 发送请求并返回成功结果的 data 与结果码。
func (c *apiClient) exchange(method, path string, input any) (map[string]any, string, int) {
	c.t.Helper()
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			c.t.Fatal(err)
		}

		body = bytes.NewReader(data)
	}

	req, err := http.NewRequest(method, c.base+path, body)
	if err != nil {
		c.t.Fatal(err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", c.origin)
	req.Header.Set("X-Forwarded-For", c.sourceIP)
	if c.csrf != "" {
		req.Header.Set("X-CSRF-Token", c.csrf)
	}

	response, err := c.client.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}

	defer response.Body.Close()

	data := map[string]any{}
	code := ""
	if response.StatusCode != 204 {
		var result struct {
			Code      string         `json:"code"`
			Message   string         `json:"message"`
			Data      map[string]any `json:"data"`
			RequestID string         `json:"request_id"`
		}
		if err = json.NewDecoder(response.Body).Decode(&result); err != nil {
			c.t.Fatal(err)
		}

		if result.RequestID == "" || result.Code == "" || result.Message == "" {
			c.t.Fatal("incomplete Result")
		}

		if response.StatusCode < 400 && result.Code != "ok" {
			c.t.Fatalf("expected success Result, got %s", result.Code)
		}

		if response.StatusCode >= 400 && (result.Code == "ok" || result.Data != nil) {
			c.t.Fatal("invalid failure Result")
		}

		data, code = result.Data, result.Code
	}

	return data, code, response.StatusCode
}

func (c *apiClient) request(method, path string, input any, status int) map[string]any {
	c.t.Helper()
	data, _, got := c.exchange(method, path, input)
	if got != status {
		c.t.Fatalf("%s %s: expected %d, got %d", method, path, status, got)
	}

	return data
}

// code 断言失败响应使用稳定的业务结果码，而不只是 HTTP 状态。
func (c *apiClient) code(method, path string, input any, status int, want string) {
	c.t.Helper()
	_, got, actual := c.exchange(method, path, input)
	if actual != status || got != want {
		c.t.Fatalf("%s %s: expected %d %s, got %d %s", method, path, status, want, actual, got)
	}
}

func (c *apiClient) context() {
	c.csrf = c.request("GET", "/api/v1/iam/auth/context", nil, 200)["csrf_token"].(string)
}

func (c *apiClient) login(username, password string) {
	c.context()
	c.request("POST", "/api/v1/iam/auth/login", map[string]string{"username": username, "password": password}, 200)
	c.context()
}

func (c *apiClient) change(old, next string) {
	c.request("POST", "/api/v1/iam/me/password", map[string]string{"old_password": old, "new_password": next}, 204)
	c.context()
}

func newAPIClient(t *testing.T, base, origin string) *apiClient {
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	parsed, _ := url.Parse(base)
	port, _ := strconv.ParseUint(parsed.Port(), 10, 16)
	return &apiClient{t: t, base: base, origin: origin, sourceIP: "2001:db8::" + strconv.FormatUint(port, 16), client: &http.Client{Jar: jar, Timeout: 10 * time.Second}}
}

// builtinRole 从角色列表读取内置角色行。
func (c *apiClient) builtinRole() map[string]any {
	c.t.Helper()
	items := c.request("GET", "/api/v1/iam/roles?limit=100", nil, 200)["items"].([]any)
	for _, item := range items {
		row := item.(map[string]any)
		if row["builtin"] == true {
			return row
		}
	}

	c.t.Fatal("builtin role missing from role list")
	return nil
}

// httpFixture 持有本用例独占的服务、数据和调用凭证。
type httpFixture struct {
	redis                         *redis.Client
	server                        *handler.Server
	public                        *httptest.Server
	initial, password, credential string
	admin, member                 string
}

func newFixture(t *testing.T, configure func(*config.Config)) *httpFixture {
	store := testutil.Database(t)
	ctx := context.Background()
	adminUsername := "admin" + uuid.NewString()[:8]
	memberUsername := "auditor" + uuid.NewString()[:8]
	initial := "isolated initial password"
	password := initial
	if err := store.InitializeAdministrator(ctx, adminUsername, initial); err != nil {
		t.Fatal(err)
	}

	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}

	cfg, err := config.Load("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}

	public := httptest.NewUnstartedServer(nil)
	cfg.Auth.WebOrigin = "http://" + public.Listener.Addr().String()
	cfg.Auth.CSRFKey = hex.EncodeToString(key)
	cfg.Bootstrap.Username = adminUsername
	cfg.Bootstrap.Password = initial
	cfg.App.TrustedProxyCIDRs = []string{"127.0.0.1/32"}
	credential := hex.EncodeToString(key) + hex.EncodeToString(key)
	cfg.ServiceClients = map[string]config.ServiceClient{"console": {Token: credential, Actions: []string{"iam.users.read"}}}
	options, err := redis.ParseURL(os.Getenv("SPX_TEST_REDIS_URL"))
	if err != nil {
		t.Fatal(err)
	}

	redisClient := redis.NewClient(options)
	t.Cleanup(func() { redisClient.Close() })
	// 测试使用唯一账号和来源地址；只删除本用例会创建的精确 key。
	_, portText, _ := net.SplitHostPort(public.Listener.Addr().String())
	portNumber, _ := strconv.ParseUint(portText, 10, 16)
	sourceIP := "2001:db8::" + strconv.FormatUint(portNumber, 16)
	t.Cleanup(func() {
		cleanup := redis.NewClient(options)
		defer cleanup.Close()
		keys := []string{}
		digest := sha256.Sum256([]byte(sourceIP))
		keys = append(keys, rediskey.IAMLoginIP.Format(hex.EncodeToString(digest[:])))
		accounts := []string{adminUsername, memberUsername}
		connection, err := pgx.Connect(context.Background(), store.Pool.Config().ConnConfig.ConnString())
		if err != nil {
			t.Error("cannot connect for owned key cleanup")
			return
		}
		rows, err := connection.Query(context.Background(), "SELECT id::text FROM iam.user_sessions")
		if err != nil {
			connection.Close(context.Background())
			t.Error("cannot read owned sessions for cleanup")
			return
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				t.Error(err)
				break
			}
			accounts = append(accounts, "password:"+id)
		}
		rows.Close()
		connection.Close(context.Background())
		for _, account := range accounts {
			digest := sha256.Sum256([]byte(account))
			keys = append(keys, rediskey.IAMLoginAccount.Format(hex.EncodeToString(digest[:])))
		}
		if err := cleanup.Del(context.Background(), keys...).Err(); err != nil {
			t.Error("cannot clean owned rate-limit keys")
		}
	})

	if configure != nil {
		configure(&cfg)
	}

	security, err := iammiddleware.NewSecurity(cfg)
	if err != nil {
		t.Fatal(err)
	}

	service := &service.Service{Store: store, Sessions: authentication.NewSessions(store, cfg), Config: cfg}
	limiter, err := authentication.NewLimiter(redisClient, cfg.Auth.LoginIPRate, cfg.Auth.LoginAccountRate)
	if err != nil {
		t.Fatal(err)
	}
	slots := make(chan struct{}, 4)
	auth, err := authentication.NewAuthenticator(service.Sessions, limiter, slots)
	if err != nil {
		t.Fatal(err)
	}
	server := &handler.Server{
		Service:   service,
		Security:  security,
		Limiter:   limiter,
		HashSlots: slots,
		Auth:      auth,
		ReadyCheck: func(ctx context.Context) error {
			if err := store.Pool.Ping(ctx); err != nil {
				return err
			}

			return redisClient.Ping(ctx).Err()
		},
	}

	public.Config.Handler = router.Handler(server)
	public.Start()
	t.Cleanup(public.Close)
	return &httpFixture{redis: redisClient, admin: adminUsername, member: memberUsername,
		server:     server,
		public:     public,
		initial:    initial,
		password:   password,
		credential: credential,
	}
}
