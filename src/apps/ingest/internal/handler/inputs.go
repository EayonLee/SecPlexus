package handler

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/input"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// InputStore 读取和修改数据接入。
type InputStore interface {
	CreateInput(ctx context.Context, input repository.CreateInputParams) (repository.Input, string, error)
	ListInputPage(context.Context, repository.InputListFilter) (repository.Page[repository.Input], error)
	ReadInput(context.Context, string) (repository.Input, error)
	ParsingRuleInputCounts(context.Context, []string) (map[string]int64, error)
	UpdateInput(ctx context.Context, id string, input repository.UpdateInputParams) (repository.Input, string, error)
	DeleteInput(ctx context.Context, id string) error
}

// Inputs 处理数据接入的配置和运行状态。
type Inputs struct {
	KafkaCredentialAllowed func(string, []string) bool
	Store                  InputStore
	Observations           *observation.Store
}

// CreateInput 创建接入点并返回一次性令牌。
func (a *Inputs) CreateInput(c *gin.Context) {
	var request model.CreateInputRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)

		return
	}

	if request.KafkaCredential != "" &&
		(a.KafkaCredentialAllowed == nil || !a.KafkaCredentialAllowed(request.KafkaCredential, request.KafkaBrokers)) {
		result.FailFields(c.Writer, result.CodeInvalidRequest, result.FieldError{Field: "kafka_credential", Code: "unknown_credential"})
		return
	}

	created, token, err := a.Store.CreateInput(c.Request.Context(), repository.CreateInputParams{
		Name: request.Name, Vendor: request.Vendor, Product: request.Product,
		Protocol:                   request.Protocol,
		ParsingRuleID:              request.ParsingRuleID,
		ExpectedParsingRuleVersion: request.ExpectedParsingRuleVersion,
		SyslogPort:                 request.SyslogPort,
		KafkaBrokers:               request.KafkaBrokers,
		KafkaCredential:            request.KafkaCredential,
		KafkaTopic:                 request.KafkaTopic,
		KafkaStartPosition:         request.KafkaStartPosition,
	})
	if err != nil {
		writeRepositoryError(c, err)

		return
	}

	result.Created(c.Writer, model.CreateInputResponse{Input: inputModel(created), Token: token})
}

// UpdateInput 修改接入点；换令牌时同样只返回一次明文。
func (a *Inputs) UpdateInput(c *gin.Context) {
	parsedID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	var request model.UpdateInputRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)

		return
	}

	if !request.HasChanges() || (request.ParsingRuleID != nil && request.UnbindParsingRule) ||
		(request.ParsingRuleID == nil && request.ExpectedParsingRuleVersion != nil) {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}

	input := repository.UpdateInputParams{
		Name: request.Name, Vendor: request.Vendor, Product: request.Product,
		Enabled:     request.Enabled,
		RotateToken: request.RotateToken,
	}

	// 解绑与换绑是两种意图，必须能区分：显式解绑才置空。
	if request.UnbindParsingRule {
		empty := (*string)(nil)
		input.ParsingRuleID = &empty
	} else if request.ParsingRuleID != nil {
		input.ExpectedParsingRuleVersion = *request.ExpectedParsingRuleVersion
		bound := request.ParsingRuleID
		input.ParsingRuleID = &bound
	}

	updated, token, err := a.Store.UpdateInput(c.Request.Context(), parsedID.String(), input)
	if err != nil {
		writeRepositoryError(c, err)

		return
	}

	result.Success(c.Writer, model.CreateInputResponse{Input: inputModel(updated), Token: token})
}

// DeleteInput 删除接入点。
func (a *Inputs) DeleteInput(c *gin.Context) {
	parsedID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	if err := a.Store.DeleteInput(c.Request.Context(), parsedID.String()); err != nil {
		writeRepositoryError(c, err)

		return
	}

	c.Status(http.StatusNoContent)
}

// toModel 把仓储类型转成 HTTP 形状。
func inputModel(item repository.Input) model.Input {
	return model.Input{
		ID: item.ID, Name: item.Name, Vendor: item.Vendor, Product: item.Product, Revision: item.Revision, CredentialGeneration: item.CredentialGeneration, Protocol: item.Protocol,
		ParsingRuleID: item.ParsingRuleID, SyslogPort: item.SyslogPort,
		KafkaBrokers: item.KafkaBrokers, KafkaTopic: item.KafkaTopic, KafkaStartPosition: item.KafkaStartPosition, KafkaCredential: item.KafkaCredential,
		Enabled: item.Enabled, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
	}
}

// ListInputs 返回数据接入列表的一页及筛选结果总数。
func (a *Inputs) ListInputs(c *gin.Context) {
	ctx := c.Request.Context()
	var query model.InputListQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	filter := repository.InputListFilter{
		Limit: query.Limit, Offset: query.Offset, Query: strings.TrimSpace(query.Q), Protocol: query.Protocol,
		ParsingRuleID: query.ParsingRuleID, ExactName: query.ExactName,
	}
	if query.Status != "" {
		enabled := query.Status == "enabled"
		filter.Enabled = &enabled
	}
	if query.SyslogPort != nil {
		port := strconv.Itoa(int(*query.SyslogPort))
		filter.SyslogPort = &port
	}
	page, err := a.Store.ListInputPage(ctx, filter)
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	result.Success(c.Writer, model.Page[model.Input]{
		Items: a.inputModels(ctx, page.Items), Total: page.Total, Limit: query.Limit, Offset: page.Offset,
	})
}

// ReadInput 返回单个接入点及本实例的诊断快照。
func (a *Inputs) ReadInput(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		result.Fail(c.Writer, result.CodeNotFound)
		return
	}
	item, err := a.Store.ReadInput(c.Request.Context(), id.String())
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	result.Success(c.Writer, a.inputModels(c.Request.Context(), []repository.Input{item})[0])
}

// ParsingRuleInputCounts 返回指定解析规则绑定的数据接入数量，使用数据接入读取权限。
func (a *Inputs) ParsingRuleInputCounts(c *gin.Context) {
	var query model.ParsingRuleInputCountsQuery
	if err := c.ShouldBindQuery(&query); err != nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return
	}
	counts, err := a.Store.ParsingRuleInputCounts(c.Request.Context(), query.IDs)
	if err != nil {
		writeRepositoryError(c, err)
		return
	}
	result.Success(c.Writer, counts)
}

func (a *Inputs) inputModels(ctx context.Context, items []repository.Input) []model.Input {
	out := make([]model.Input, 0, len(items))
	var stats map[string]observation.Counts
	var activations map[string]observation.Activation
	var ready bool
	now := time.Now()
	if a.Observations != nil && len(items) != 0 {
		ids := make([]string, 0, len(items))
		desired := make(map[string]input.Version, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
			desired[item.ID] = input.Version{Revision: item.Revision, CredentialGeneration: item.CredentialGeneration,
				ParsingRuleVersion: item.ParsingRuleVersion, Enabled: item.Enabled}
		}
		stats, ready = a.Observations.Read(ctx, ids, now)
		activations = a.Observations.Activations(ctx, ids, desired)
	}

	for _, item := range items {
		entry := inputModel(item)
		entry.ObservationsReady = ready
		activation, known := activations[item.ID]
		if !known {
			activation.State = "unknown"
		}
		entry.Activation = &activation
		entry.TrafficStatus = observation.TrafficStatus(ready, item.Enabled, stats[item.ID].LastConfirmed, now, item.CreatedAt)
		if observed, ok := stats[item.ID]; ok && observed.LastReceived != 0 {
			lastReceived := time.UnixMilli(observed.LastReceived).UTC()
			entry.Stats = &model.InputStats{
				Received: observed.Received, Parsed: observed.Parsed, Partial: observed.Partial, Unclassified: observed.Unclassified,
				ParseFailed: observed.Partial + observed.Unclassified, LastReceived: &lastReceived,
				Confirmed: observed.Confirmed,
			}
			if observed.LastConfirmed > 0 {
				lastConfirmed := time.UnixMilli(observed.LastConfirmed).UTC()
				entry.Stats.LastConfirmed = &lastConfirmed
			}
		}
		out = append(out, entry)
	}
	return out
}
