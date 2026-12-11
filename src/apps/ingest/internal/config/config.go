// Package config 加载并校验 Ingest 的部署配置。
package config

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/connection/kafka"
	"github.com/EayonLee/SecPlexus/src/packages/go/configuration"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/postgresql"
	redisconn "github.com/EayonLee/SecPlexus/src/packages/go/redis"
)

// Config 对应 Ingest 的 YAML 部署契约。
type Config struct {
	App        Endpoint          `yaml:"app"`
	IAM        IAM               `yaml:"iam"`
	PostgreSQL postgresql.Config `yaml:"postgresql"`
	Redis      redisconn.Config  `yaml:"redis"`
	Kafka      Kafka             `yaml:"kafka"`
	ClickHouse ClickHouse        `yaml:"clickhouse"`
	Input      Input             `yaml:"input"`
	Pipeline   Pipeline          `yaml:"pipeline"`
	Events     Archive           `yaml:"events"`
	Preview    Preview           `yaml:"preview"`
	Logging    logging.Config    `yaml:"logging"`
}

// Endpoint 描述服务监听或拨号的地址。
type Endpoint struct {
	Host string `yaml:"host" validate:"required,hostname_rfc1123|ip"`
	Port int    `yaml:"port" validate:"gte=1,lte=65535"`
}

// Address 拼接主机和端口，并为 IPv6 地址添加方括号。
func (endpoint Endpoint) Address() string {
	return net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port))
}

// IAM 保存鉴权与审计所需的 IAM 地址及服务凭据。
type IAM struct {
	Endpoint `yaml:",squash"`
	Token    string `yaml:"token" validate:"required"`
}

// Kafka 定义平台 Kafka 传输和事件资源命名空间。
type Kafka struct {
	Brokers        []string `yaml:"brokers" validate:"required,dive,hostname_port"`
	Namespace      string   `yaml:"namespace" validate:"required,max=100"`
	RetentionDays  int      `yaml:"retention_days" validate:"gte=1,lte=3650"`
	kafka.Security `yaml:",squash"`
}

// ClickHouse 定义归档存储的 HTTP 或 HTTPS 连接。
type ClickHouse struct {
	Endpoint `yaml:",squash"`
	Database string        `yaml:"database" validate:"required"`
	Username string        `yaml:"username"`
	Password string        `yaml:"password"`
	TLS      bool          `yaml:"tls"`
	Timeout  time.Duration `yaml:"timeout" validate:"gt=0"`
}

// Input 聚合 HTTP、Syslog 和外部 Kafka 的接入设置。
type Input struct {
	HTTP   HTTP          `yaml:"http"`
	Syslog Syslog        `yaml:"syslog"`
	Kafka  ExternalKafka `yaml:"kafka"`
}

// HTTP 限制设备推送的报文容量、并发和单接入请求速率。
type HTTP struct {
	BodyBytes   int     `yaml:"max_body_bytes" validate:"gte=1,lte=134217728"`     // 分帧前单个 HTTP 请求允许的最大字节数。
	Concurrency int     `yaml:"max_concurrent_requests" validate:"gte=1,lte=1024"` // 配置上限，实际并发还受全局在途字节预算限制。
	Rate        float64 `yaml:"rate_per_sec" validate:"gte=0.001,lte=1000000"`     // 每个接入每秒补充的请求令牌数。
	Burst       int     `yaml:"rate_burst" validate:"gte=1,lte=1000000"`           // 令牌桶容量，决定短时间可连续接收的请求数。
}

// Syslog 定义监听及分帧设置，Host 为空时沿用 App.Host。
type Syslog struct {
	Host           string        `yaml:"host" validate:"omitempty,hostname_rfc1123|ip"`
	FrameBytes     int           `yaml:"frame_max_bytes" validate:"gte=1,lte=4194304"`
	ReloadInterval time.Duration `yaml:"reload_interval" validate:"gt=0"`
}

// ExternalKafka 保存由部署维护且受 Broker 范围约束的命名凭据。
type ExternalKafka struct {
	ReloadInterval time.Duration                     `yaml:"reload_interval" validate:"gt=0"`
	Credentials    map[string]kafka.SourceCredential `yaml:"credentials" validate:"dive"`
}

// Pipeline 定义全局解析预算，Workers 为零时采用运行时 CPU 数量。
type Pipeline struct {
	Workers          int   `yaml:"workers" validate:"gte=0,lte=256"`
	MaxInFlightBytes int64 `yaml:"max_in_flight_bytes" validate:"gte=1,lte=4294967295"` // 已接收且尚未结束处理的报文总字节预算。
}

// Archive 定义归档批次预算和就绪探针。
type Archive struct {
	HealthPort    int           `yaml:"health_port" validate:"gte=1,lte=65535"`
	BatchRecords  int           `yaml:"batch_records" validate:"gt=0"`
	BatchBytes    int           `yaml:"batch_bytes" validate:"gt=0"`
	CheckInterval time.Duration `yaml:"check_interval" validate:"gt=0"`
}

// Preview 限制单条 UTF-8 日志样例的字节数。
type Preview struct {
	SampleBytes int `yaml:"sample_bytes" validate:"gte=1,lte=4194304"`
}

// Load 通过平台共享加载器读取 YAML 并展开环境变量。
func Load(filename string) (Config, error) {
	var config Config
	if filename == "" {
		filename = "config.yaml"
	}
	values, err := configuration.Read(filename)
	if err != nil {
		return config, err
	}
	if err := configuration.Decode(values, &config); err != nil {
		return config, err
	}
	return config, config.Logging.Validate()
}

// HTTPBodySlots 在配置校验后计算同时读取完整 HTTP 请求体的数量。接收器取得逐条报文配额前，请求体已经驻留内存。
func (config Config) HTTPBodySlots() int {
	return int(min(int64(config.Input.HTTP.Concurrency), config.Pipeline.MaxInFlightBytes/int64(config.Input.HTTP.BodyBytes)))
}

// ValidateReceive 在连接依赖前验证全部接入设置。
func (config Config) ValidateReceive() error {
	if err := configuration.Validate(config); err != nil {
		return err
	}
	if err := config.PostgreSQL.Validate(); err != nil {
		return err
	}
	if len(config.IAM.Token) < 32 || len(config.IAM.Token) > 512 {
		return errors.New("iam.token must be 32–512 bytes")
	}
	if int64(config.Input.Syslog.FrameBytes) > config.Pipeline.MaxInFlightBytes {
		return errors.New("syslog frame limit exceeds the Ingest input budget")
	}
	if int64(config.Input.HTTP.BodyBytes) > config.Pipeline.MaxInFlightBytes {
		return errors.New("HTTP body limit exceeds the Ingest input budget")
	}
	if _, err := kafka.Options(config.Kafka.Security); err != nil {
		return fmt.Errorf("invalid platform Kafka settings: %w", err)
	}
	for name, credential := range config.Input.Kafka.Credentials {
		if !kafka.ValidCredentialName(name) {
			return errors.New("invalid external Kafka credential name")
		}
		if _, err := kafka.Options(credential.Security); err != nil {
			return fmt.Errorf("invalid external Kafka credential: %w", err)
		}
	}
	for _, value := range config.Kafka.Namespace {
		valid := value >= 'a' && value <= 'z' || value >= 'A' && value <= 'Z' || value >= '0' && value <= '9' || value == '-' || value == '_' || value == '.'
		if !valid {
			return errors.New("kafka.namespace contains invalid characters")
		}
	}
	return nil
}
