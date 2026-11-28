package config

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// testBootstrapPassword 供全部配置用例使用。R1 之后 YAML 不再内置默认密码，
// 缺失时校验会失败，因此这里显式注入。
const testBootstrapPassword = "test-bootstrap-password"

func configFile(t *testing.T) string {
	t.Helper()
	t.Setenv("SPX_IAM_BOOTSTRAP_PASSWORD", testBootstrapPassword)

	data, err := os.ReadFile("../../config.yaml")
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "config.yaml")
	if err = os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}

	return file
}

func TestConfigurationPrecedence(t *testing.T) {
	file := configFile(t)
	data, _ := os.ReadFile(file)
	data = []byte(strings.Replace(string(data), "SPX_IAM_PORT-8081", "SPX_IAM_PORT-9081", 1))
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SPX_IAM_PORT", "9082")
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}

	if cfg.App.Port != 9082 || cfg.Auth.SessionIdleTimeout != 30*time.Minute || cfg.Auth.ReauthWindow != 30*time.Minute || cfg.Auth.SessionAbsoluteTimeout != 8*time.Hour {
		t.Fatal("incorrect configuration precedence")
	}

	if cfg.Bootstrap.Username != "admin" || cfg.Bootstrap.Password != testBootstrapPassword || cfg.Redis.Password != "secplexus" || cfg.Redis.User != "secplexus" {
		t.Fatal("incorrect authentication defaults")
	}

	if cfg.PostgreSQL.DSN() != "postgresql://secplexus:secplexus@127.0.0.1:5432/secplexus?sslmode=disable" {
		t.Fatal("incorrect local database defaults")
	}
}

func TestConfigurationRejectsUnknownFields(t *testing.T) {
	file := configFile(t)
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0600)
	if _, err := f.WriteString("\ntypo: true\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("unknown field accepted")
	}
}

func TestConfigurationRejectsInvalidPort(t *testing.T) {
	for _, port := range []string{"0", "65536", "secret-invalid"} {
		t.Run(port, func(t *testing.T) {
			t.Setenv("SPX_IAM_PORT", port)
			if _, err := Load(configFile(t)); err == nil {
				t.Fatal("invalid port accepted")
			}
		})
	}
}

func TestPasswordsRemainLiteralInConnectionURLs(t *testing.T) {
	password := "space @:/?#${VALUE}"
	t.Setenv("SPX_POSTGRESQL_PASSWORD", password)
	c, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := url.Parse(c.PostgreSQL.DSN())
	if err != nil {
		t.Fatal("invalid database URL")
	}

	actual, _ := parsed.User.Password()
	if actual != password || strings.Contains(c.PostgreSQL.DSN(), password) {
		t.Fatal("password must round-trip without interpolation or URL corruption")
	}
}

func TestSharedDatabaseConnection(t *testing.T) {
	t.Setenv("SPX_POSTGRESQL_HOST", "shared-database")
	t.Setenv("SPX_POSTGRESQL_DATABASE", "platform")
	t.Setenv("SPX_POSTGRESQL_USER", "platform_user")
	t.Setenv("SPX_POSTGRESQL_PASSWORD", "platform password")
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.PostgreSQL.Host != "shared-database" || cfg.PostgreSQL.Database != "platform" || cfg.PostgreSQL.User != "platform_user" {
		t.Fatal("数据库连接未从全局 PostgreSQL 设置读取")
	}
}

func TestGlobalRedisConnection(t *testing.T) {
	t.Setenv("SPX_REDIS_HOST", "shared-cache")
	t.Setenv("SPX_REDIS_PORT", "6380")
	t.Setenv("SPX_REDIS_DB", "7")
	t.Setenv("SPX_REDIS_PASSWORD", "cache @?# password")
	t.Setenv("SPX_REDIS_USER", "analyst:@/cache")
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := url.Parse(cfg.Redis.URL)
	if err != nil {
		t.Fatal(err)
	}

	password, _ := parsed.User.Password()
	if parsed.Host != "shared-cache:6380" || parsed.Path != "/7" || password != "cache @?# password" || parsed.User.Username() != "analyst:@/cache" {
		t.Fatal("invalid shared Redis configuration")
	}
}

func TestPostgreSQLTLSModeFromExternalURL(t *testing.T) {
	t.Setenv("SPX_POSTGRESQL_URL", "postgresql://database.example/platform?sslmode=require")
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	parsed, err := url.Parse(cfg.PostgreSQL.DSN())
	if err != nil {
		t.Fatal(err)
	}

	if parsed.Query().Get("sslmode") != "require" {
		t.Fatal("数据库 TLS 模式未从 外部连接 URL 传递")
	}
}

// TestRedisURLOverride 保留完整连接地址的优先级，不混入其他连接字段。
func TestRedisURLOverride(t *testing.T) {
	t.Setenv("SPX_REDIS_USER", "ignored-user")
	t.Setenv("SPX_REDIS_PASSWORD", "ignored-password")
	t.Setenv("SPX_REDIS_URL", "redis://acl-user:encoded%40password@cache.example:6380/3")
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.Redis.URL != "redis://acl-user:encoded%40password@cache.example:6380/3" {
		t.Fatal("完整 Redis URL 不应被结构化连接字段覆盖")
	}
}

// TestInvalidRedisURLRejectedAtLoading 让连接格式错误在配置加载时明确失败。
func TestInvalidRedisURLRejectedAtLoading(t *testing.T) {
	for _, value := range []string{"http://cache", "redis://cache/not-a-database", "redis://cache:wrong"} {
		t.Run(value, func(t *testing.T) {
			t.Setenv("SPX_REDIS_URL", value)
			if _, err := Load(configFile(t)); err == nil {
				t.Fatal("错误连接格式未在配置加载时拒绝")
			}
		})
	}
}

func TestProvidedSecurityConfigurationIsValidatedDuringLoad(t *testing.T) {
	for _, name := range []string{"SPX_IAM_CSRF_KEY", "SPX_CONSOLE_IAM_TOKEN"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, "invalid")
			if _, err := Load(configFile(t)); err == nil {
				t.Fatal("invalid supplied security configuration accepted")
			}
		})
	}
}

func TestServiceClientActionsMustExistInTheContract(t *testing.T) {
	file := configFile(t)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	data = []byte(strings.Replace(string(data), "console.context.read", "iam.unknown.action", 1))
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("unknown internal action accepted")
	}
}

// TestDefaultHTTPNeedsNoCertificates 默认服务在凭证齐全时无需证书。
func TestDefaultHTTPNeedsNoCertificates(t *testing.T) {
	t.Setenv("SPX_IAM_CSRF_KEY", strings.Repeat("k", 32))
	t.Setenv("SPX_CONSOLE_IAM_TOKEN", strings.Repeat("t", 32))
	t.Setenv("SPX_INGEST_IAM_TOKEN", strings.Repeat("i", 32))
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.ValidateServe(); err != nil {
		t.Fatal("default HTTP must not require certificates", err)
	}
}

func TestConnectionHostDoesNotBindListener(t *testing.T) {
	t.Setenv("SPX_IAM_HOST", "iam.corp")
	t.Setenv("SPX_IAM_BIND_HOST", "0.0.0.0")
	t.Setenv("SPX_IAM_PORT", "18081")

	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}

	if cfg.App.Host != "0.0.0.0" {
		t.Fatalf("监听地址 = %q，期望来自 SPX_IAM_BIND_HOST", cfg.App.Host)
	}
	if cfg.App.Port != 18081 {
		t.Fatalf("监听端口 = %d，期望来自 SPX_IAM_PORT", cfg.App.Port)
	}
}

func TestDefaultAdministratorCredentials(t *testing.T) {
	file := configFile(t)
	if err := os.Unsetenv("SPX_IAM_BOOTSTRAP_PASSWORD"); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateAdministrator(); err != nil || cfg.Bootstrap.Password != "secplexus123456" || cfg.Bootstrap.Username != "admin" {
		t.Fatal("invalid initial administrator defaults")
	}
}

func TestMissingIngestCredentialNamesItsConfiguration(t *testing.T) {
	t.Setenv("SPX_IAM_CSRF_KEY", strings.Repeat("c", 32))
	t.Setenv("SPX_CONSOLE_IAM_TOKEN", strings.Repeat("t", 32))
	t.Setenv("SPX_INGEST_IAM_TOKEN", "")
	cfg, err := Load(configFile(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.ValidateServe(); err == nil || !strings.Contains(err.Error(), "SPX_INGEST_IAM_TOKEN") {
		t.Fatalf("expected a diagnostic for the missing Ingest credential, got %v", err)
	}
}

func TestValidateAdministratorReportsPasswordLength(t *testing.T) {
	t.Parallel()

	c := Config{}
	c.Bootstrap.Username = "admin"
	c.Bootstrap.Password = "SecPlexus"

	err := c.ValidateAdministrator()
	if err == nil {
		t.Fatal("ValidateAdministrator() accepted a 9-character password")
	}

	if !strings.Contains(err.Error(), "got 9") {
		t.Fatalf("error does not report the received length: %v", err)
	}

	if strings.Contains(err.Error(), c.Bootstrap.Password) {
		t.Fatalf("error leaks the password value: %v", err)
	}
}

func TestTrustedProxiesRejectEverySource(t *testing.T) {
	for _, cidr := range []string{"0.0.0.0/0", "::/0"} {
		cfg := Config{App: App{TrustedProxyCIDRs: []string{cidr}}}
		if err := cfg.ValidateTrustedProxies(); err == nil {
			t.Fatalf("%s must be rejected: trusting every source lets any client forge X-Forwarded-For", cidr)
		}
	}

	for _, cidr := range []string{"10.0.0.0/8", "192.168.1.10/32", "fd00::/8"} {
		cfg := Config{App: App{TrustedProxyCIDRs: []string{cidr}}}
		if err := cfg.ValidateTrustedProxies(); err != nil {
			t.Fatalf("%s must be accepted: %v", cidr, err)
		}
	}
}

func TestConfigurationRejectsTrustAllProxies(t *testing.T) {
	file := configFile(t)
	t.Setenv("SPX_IAM_TRUSTED_PROXY_CIDRS", "0.0.0.0/0")

	if _, err := Load(file); err == nil {
		t.Fatal("loading a configuration that trusts every proxy must fail")
	}
}

// 两个服务共用同一凭证会让授权身份取决于遍历顺序，必须启动即拒绝。
func TestSecurityRejectsSharedServiceToken(t *testing.T) {
	shared := strings.Repeat("x", 32)
	cfg := Config{
		Auth: Auth{CSRFKey: strings.Repeat("k", 32)},
		ServiceClients: map[string]ServiceClient{
			"console": {Token: shared, Actions: []string{"iam.users.read"}},
			"ingest":  {Token: shared, Actions: []string{"ingest.input.read"}},
		},
	}

	if err := cfg.ValidateSecurity(true); err == nil {
		t.Fatal("shared service token accepted")
	}
}

// 这些用例断言 YAML 里的默认值，必须与调用者的 shell 环境隔离：
// 本地 source 过 .env 时 SPX_* 会覆盖默认值，断言就变成与环境相关的假失败。
func TestMain(m *testing.M) {
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "SPX_") {
			_ = os.Unsetenv(key)
		}
	}

	os.Exit(m.Run())
}
