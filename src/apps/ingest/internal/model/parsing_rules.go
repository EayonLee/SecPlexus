// Package model 定义 Ingest 管理接口的传输契约。
package model

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/parsingrule"
)

// RuleForm 是管理者提交的新规则内容，不接受版本和内置标记。
type RuleForm struct {
	Name        string                 `json:"name" binding:"required"`
	Vendor      string                 `json:"vendor_name" binding:"required"`
	Product     string                 `json:"product_name" binding:"required"`
	Description *string                `json:"description"`
	Definition  parsingrule.Definition `json:"definition" binding:"required"`
	Samples     []string               `json:"samples" binding:"required,min=1,max=50"`
}

// RuleMeta 是列表与详情共用的版本及识别信息。
type RuleMeta struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Vendor        string    `json:"vendor_name"`
	Product       string    `json:"product_name"`
	Description   *string   `json:"description"`
	Version       int64     `json:"version"`
	Builtin       bool      `json:"builtin"`
	InputProtocol *string   `json:"input_protocol"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// RuleDetail 限在单条读取时返回脚本和日志样例。
type RuleDetail struct {
	RuleMeta
	Definition json.RawMessage `json:"definition"`
	Samples    json.RawMessage `json:"samples"`
}

// RuleSummary 返回摘要以及有序的 OCSF 事件类。
type RuleSummary struct {
	RuleMeta
	ClassUIDs []int64 `json:"event_class_uids"`
}

// RuleListQuery 限制管理列表页容量与最大偏移。
type RuleListQuery struct {
	IDs       string `form:"ids"`
	Templates bool   `form:"template"`
	Search    string `form:"q"`
	Limit     int32  `form:"limit,default=20" binding:"min=1,max=100"`
	Offset    int32  `form:"offset" binding:"min=0,max=100000"`
}

// RulePreview 是两个互斥的试算请求形态，由 phase 确定请求边界。
type RulePreview struct {
	Phase            string                    `json:"phase" binding:"required,oneof=fields events"`
	Parser           *parsingrule.Parser       `json:"parser"`
	AdditionalFields *[]parsingrule.Additional `json:"additional_fields"`
	Definition       *parsingrule.Definition   `json:"definition"`
	Name             *string                   `json:"name"`
	Vendor           *string                   `json:"vendor_name"`
	Product          *string                   `json:"product_name"`
	Samples          []string                  `json:"samples" binding:"required,min=1,max=50"`
}
