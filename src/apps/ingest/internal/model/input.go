// Package model 定义 Ingest 的 HTTP 数据契约。
package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
)

// CreateInputRequest 同时携带来源协议设置与可选的规则版本。
type CreateInputRequest struct {
	Name          string                  `json:"name" binding:"required"`
	Protocol      enum.InputProtocol      `json:"protocol" binding:"required"`
	RuleID        *uuid.UUID              `json:"parsing_rule_id"`
	Version       *int64                  `json:"expected_parsing_rule_version"`
	Port          uint16                  `json:"syslog_port"`
	Brokers       []string                `json:"kafka_brokers"`
	Topic         string                  `json:"kafka_topic"`
	Credential    string                  `json:"kafka_credential"`
	StartPosition enum.KafkaStartPosition `json:"kafka_start_position"`
	Retention     *input.RawRetention     `json:"raw_retention"`
}

// UpdateInputRequest 将未传字段与显式禁用或解绑区分开。
type UpdateInputRequest struct {
	Name      *string             `json:"name"`
	RuleID    *uuid.UUID          `json:"parsing_rule_id"`
	Version   *int64              `json:"expected_parsing_rule_version"`
	Enabled   *bool               `json:"enabled"`
	Unbind    bool                `json:"unbind_parsing_rule"`
	Rotate    bool                `json:"rotate_token"`
	Retention *input.RawRetention `json:"raw_retention"`
}

// InputResponse 只公开接入的配置摘要，永远不返回令牌摘要和服务端凭据。
type InputResponse struct {
	ID            uuid.UUID                `json:"id"`
	Name          string                   `json:"name"`
	Vendor        *string                  `json:"vendor_name"`
	Product       *string                  `json:"product_name"`
	Protocol      enum.InputProtocol       `json:"protocol"`
	RuleID        *uuid.UUID               `json:"parsing_rule_id"`
	Enabled       bool                     `json:"enabled"`
	Revision      int64                    `json:"revision"`
	Generation    int64                    `json:"credential_generation"`
	CreatedAt     time.Time                `json:"created_at"`
	UpdatedAt     time.Time                `json:"updated_at"`
	Port          *uint16                  `json:"syslog_port"`
	Brokers       []string                 `json:"kafka_brokers"`
	Topic         *string                  `json:"kafka_topic"`
	StartPosition *enum.KafkaStartPosition `json:"kafka_start_position"`
	Credential    *string                  `json:"kafka_credential"`
	Retention     *input.RawRetention      `json:"raw_retention"`
	Observed      bool                     `json:"observations_ready"`
	Stats         map[string]any           `json:"stats,omitempty"`
	Diagnostics   json.RawMessage          `json:"recent_diagnostics,omitempty"`
}
