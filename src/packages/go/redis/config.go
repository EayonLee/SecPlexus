// Package redis 提供全平台共用的 Redis 连接配置。
package redis

import (
	"crypto/tls"
	"fmt"
	"net"
	"strconv"

	"github.com/EayonLee/SecPlexus/src/packages/go/configuration"
	"github.com/redis/go-redis/v9"
)

// Config 描述 Redis 连接、ACL 身份和逻辑库。
type Config struct {
	Host     string `yaml:"host" validate:"required,hostname_rfc1123|ip"`
	Port     int    `yaml:"port" validate:"gte=1,lte=65535"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db" validate:"gte=0"`
	TLS      bool   `yaml:"tls"`
}

// Options 将配置传给驱动，启用 TLS 时校验证书和连接目标。
func (c Config) Options() *redis.Options {
	options := &redis.Options{Addr: net.JoinHostPort(c.Host, strconv.Itoa(c.Port)), Username: c.User, Password: c.Password, DB: c.DB}
	if c.TLS {
		options.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, ServerName: c.Host}
	}
	return options
}

// Validate 检查连接字段，错误中省略实际配置值。
func (c Config) Validate() error {
	if err := configuration.Validate(c); err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	return nil
}
