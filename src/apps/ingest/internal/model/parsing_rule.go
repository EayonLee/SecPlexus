package model

import (
	"encoding/json"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/validation"
)

// ParsingRule 是管理面返回的解析规则。
type ParsingRule struct {
	Verification *validation.ParsingRuleVerification `json:"verification,omitempty"`
	ClassUIDs    []int32                             `json:"class_uids,omitempty"`
	Description  string                              `json:"description,omitempty"`
	ParseType    string                              `json:"parse_type,omitempty"`
	Vendor       string                              `json:"vendor"`
	Product      string                              `json:"product"`
	ID           string                              `json:"id"`
	Name         string                              `json:"name"`
	Definition   json.RawMessage                     `json:"definition,omitempty"`
	Version      int                                 `json:"version"`
	Builtin      bool                                `json:"builtin"`
	CreatedAt    time.Time                           `json:"created_at"`
	UpdatedAt    time.Time                           `json:"updated_at"`
}

// ParsingRuleRequest 是创建或修改规则的请求体。
type ParsingRuleRequest struct {
	ExpectedVersion int32           `json:"expected_version" binding:"omitempty,gt=0"`
	Vendor          string          `json:"vendor"`
	Product         string          `json:"product"`
	Name            string          `json:"name"`
	Definition      json.RawMessage `json:"definition" binding:"required"`
	Samples         []string        `json:"samples"`
}

// ParsingRuleRevision 是发布历史的只读投影。列表省略定义。
type ParsingRuleRevision struct {
	ParsingRuleID string                              `json:"parsing_rule_id"`
	Version       int32                               `json:"version"`
	Name          string                              `json:"name"`
	Vendor        string                              `json:"vendor"`
	Product       string                              `json:"product"`
	AuthorID      *string                             `json:"author_id,omitempty"`
	RecordedAt    time.Time                           `json:"recorded_at"`
	Verification  *validation.ParsingRuleVerification `json:"verification,omitempty"`
	Definition    json.RawMessage                     `json:"definition,omitempty"`
}
