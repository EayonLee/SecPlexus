// Package model 定义 Ingest 管理面的 HTTP 数据形状。
//
// 与仓储层类型分开：HTTP 契约一旦发布就不能随内部重构改动。
package model

import (
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/observation"
)

// Input 是管理面返回的数据接入点。
// 令牌永不出现：创建时只返回一次明文，之后无从取回。
type Input struct {
	Vendor               string                  `json:"vendor"`
	Product              string                  `json:"product"`
	ID                   string                  `json:"id"`
	Name                 string                  `json:"name"`
	Protocol             string                  `json:"protocol"`
	ParsingRuleID        *string                 `json:"parsing_rule_id"`
	SyslogPort           *int32                  `json:"syslog_port"`
	KafkaBrokers         []string                `json:"kafka_brokers"`
	KafkaCredential      string                  `json:"kafka_credential,omitempty"`
	KafkaTopic           *string                 `json:"kafka_topic"`
	KafkaStartPosition   enum.KafkaStartPosition `json:"kafka_start_position,omitempty"`
	Enabled              bool                    `json:"enabled"`
	CreatedAt            time.Time               `json:"created_at"`
	UpdatedAt            time.Time               `json:"updated_at"`
	ObservationsReady    bool                    `json:"observations_ready"`
	Activation           *observation.Activation `json:"activation,omitempty"`
	Revision             int64                   `json:"revision"`
	CredentialGeneration int64                   `json:"credential_generation"`
	TrafficStatus        string                  `json:"traffic_status,omitempty"`
	Stats                *InputStats             `json:"stats,omitempty"`
}

// InputStats 是多个 Ingest 实例最近五个分钟桶的接收、解析和发布统计。
type InputStats struct {
	Parsed        uint64     `json:"parsed"`
	Partial       uint64     `json:"partial"`
	Unclassified  uint64     `json:"unclassified"`
	Received      uint64     `json:"received"`
	ParseFailed   uint64     `json:"parse_failed"`
	Confirmed     uint64     `json:"confirmed"`
	LastReceived  *time.Time `json:"last_received,omitempty"`
	LastConfirmed *time.Time `json:"last_confirmed,omitempty"`
}

// CreateInputRequest 是创建接入点的请求体。
type CreateInputRequest struct {
	ExpectedParsingRuleVersion int32                   `json:"expected_parsing_rule_version" binding:"required_with=ParsingRuleID,omitempty,gt=0"`
	Vendor                     string                  `json:"vendor" binding:"omitempty,max=120,excludes=\x00"`
	Product                    string                  `json:"product" binding:"omitempty,max=120,excludes=\x00"`
	Name                       string                  `json:"name" binding:"required,min=1,max=100,excludes=\x00"`
	Protocol                   string                  `json:"protocol" binding:"required,oneof=http syslog kafka"`
	ParsingRuleID              *string                 `json:"parsing_rule_id" binding:"omitempty,uuid"`
	SyslogPort                 *int32                  `json:"syslog_port"`
	KafkaBrokers               []string                `json:"kafka_brokers" binding:"omitempty,max=16,dive,excludes=\x00"`
	KafkaCredential            string                  `json:"kafka_credential" binding:"omitempty,max=64,excludes=\x00"`
	KafkaTopic                 *string                 `json:"kafka_topic" binding:"omitempty,excludes=\x00"`
	KafkaStartPosition         enum.KafkaStartPosition `json:"kafka_start_position" binding:"omitempty,oneof=earliest since_created"`
}

// CreateInputResponse 创建成功后返回一次明文令牌。
type CreateInputResponse struct {
	Input Input `json:"input"`
	// Token 只在本次响应里出现；服务端只保存摘要。
	Token string `json:"token,omitempty"`
}

// UpdateInputRequest 是修改接入点的请求体。
// 没有 protocol：改协议意味着换一条接入点。
type UpdateInputRequest struct {
	ExpectedParsingRuleVersion *int32  `json:"expected_parsing_rule_version" binding:"required_with=ParsingRuleID,omitempty,gt=0"`
	Vendor                     *string `json:"vendor" binding:"omitempty,max=120,excludes=\x00"`
	Product                    *string `json:"product" binding:"omitempty,max=120,excludes=\x00"`
	Name                       *string `json:"name" binding:"omitempty,min=1,max=100,excludes=\x00"`
	ParsingRuleID              *string `json:"parsing_rule_id" binding:"omitempty,uuid"`
	UnbindParsingRule          bool    `json:"unbind_parsing_rule"`
	Enabled                    *bool   `json:"enabled"`
	RotateToken                bool    `json:"rotate_token"`
}

// HasChanges 判断 PATCH 是否包含至少一个实际的更新指令。
func (r UpdateInputRequest) HasChanges() bool {
	return r.Name != nil || r.Product != nil || r.Vendor != nil || r.Enabled != nil ||
		r.ParsingRuleID != nil || r.UnbindParsingRule || r.RotateToken
}
