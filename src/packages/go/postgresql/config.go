// Package postgresql 提供各模块共同使用的 PostgreSQL 连接配置。
package postgresql

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/EayonLee/SecPlexus/src/packages/go/configuration"
)

// Config 保存 PostgreSQL 的连接参数。
type Config struct {
	Host     string `yaml:"host" validate:"required,hostname_rfc1123|ip"`
	Port     int    `yaml:"port" validate:"gte=1,lte=65535"`
	Database string `yaml:"database" validate:"required"`
	User     string `yaml:"user" validate:"required"`
	Password string `yaml:"password"`
	SSLMode  string `yaml:"sslmode" validate:"oneof=disable allow prefer require verify-ca verify-full"`
}

// DSN 返回生效的连接地址，对凭据执行 URL 转义。
func (c Config) DSN() string {
	return (&url.URL{
		Scheme: "postgresql", User: url.UserPassword(c.User, c.Password),
		Host: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), Path: "/" + c.Database,
		RawQuery: url.Values{"sslmode": {c.SSLMode}}.Encode(),
	}).String()
}

// Validate 校验生效的连接参数，错误不包含凭据。
func (c Config) Validate() error {
	if err := configuration.Validate(c); err != nil {
		return fmt.Errorf("postgresql: %w", err)
	}
	if _, err := pgx.ParseConfig(c.DSN()); err != nil {
		return errors.New("invalid PostgreSQL connection settings")
	}
	return nil
}
