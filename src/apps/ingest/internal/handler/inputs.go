package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/model"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/observation"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
	"github.com/EayonLee/SecPlexus/src/packages/go/httpx"
	"github.com/EayonLee/SecPlexus/src/packages/go/logging"
	"github.com/EayonLee/SecPlexus/src/packages/go/result"
)

// Inputs 组织接入管理请求的持久化与短期观测视图。
type Inputs struct {
	Store        *repository.Store
	Observations *observation.Store
}

func presentInput(row repository.Input) (model.InputResponse, error) {
	var cfg input.Configuration
	if err := json.Unmarshal(row.Configuration, &cfg); err != nil {
		return model.InputResponse{}, err
	}
	m := model.InputResponse{ID: row.ID, Name: row.Name, RuleID: row.ParsingRuleID, Protocol: row.Protocol, Enabled: row.Enabled, Revision: row.Revision, Generation: row.CredentialGeneration, CreatedAt: row.CreatedAt.UTC(), UpdatedAt: row.UpdatedAt.UTC(), Brokers: cfg.Brokers, Retention: cfg.Retention}
	if m.Brokers == nil {
		m.Brokers = []string{}
	}
	if row.VendorName.Valid {
		m.Vendor = &row.VendorName.String
	}
	if row.ProductName.Valid {
		m.Product = &row.ProductName.String
	}
	if cfg.Port != 0 {
		m.Port = &cfg.Port
	}
	if cfg.Topic != "" {
		m.Topic = &cfg.Topic
	}
	if cfg.Credential != "" {
		m.Credential = &cfg.Credential
	}
	if cfg.StartPosition != "" {
		m.StartPosition = &cfg.StartPosition
	}
	return m, nil
}

func failInput(c *gin.Context, err error) {
	var pg *pgconn.PgError
	switch {
	case errors.Is(err, input.ErrInvalid):
		result.Fail(c.Writer, result.CodeInvalidRequest)
	case errors.Is(err, sql.ErrNoRows):
		result.Fail(c.Writer, result.CodeNotFound)
	case errors.Is(err, repository.ErrRuleBindingChanged) || errors.As(err, &pg) && (pg.Code == "23505" || pg.Code == "23503"):
		result.Fail(c.Writer, result.CodeConflict)
	default:
		result.Fail(c.Writer, result.CodeServiceUnavailable)
	}
}

func inputID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil || id == uuid.Nil {
		result.Fail(c.Writer, result.CodeInvalidRequest)
		return uuid.Nil, false
	}
	return id, true
}

func mutation(c *gin.Context, row repository.Input, token string, created bool) {
	m, err := presentInput(row)
	if err != nil {
		failInput(c, err)
		return
	}
	logging.From(c.Request.Context()).Info("Committed input change", "event", "ingest.management.completed", "target_type", "input", "target_id", row.ID, "method", c.Request.Method, "outcome", "success")
	body := gin.H{"input": m, "token": token}
	if created {
		result.Created(c.Writer, body)
	} else {
		result.Success(c.Writer, body)
	}
}

// Create 签发一次性令牌并返回已提交的配置。
func (h *Inputs) Create(c *gin.Context) {
	var b model.CreateInputRequest
	if err := httpx.Bind(c, &b); err != nil {
		if !c.IsAborted() {
			failInput(c, input.ErrInvalid)
		}
		return
	}
	row, t, err := input.Create(c.Request.Context(), h.Store, b.Name, input.Settings{Protocol: b.Protocol, Port: b.Port, Brokers: b.Brokers, Topic: b.Topic, Credential: b.Credential, StartPosition: b.StartPosition}, b.RuleID, b.Version, b.Retention)
	if err != nil {
		failInput(c, err)
		return
	}
	mutation(c, row, t, true)
}

// Update 应用局部更新并按需轮换设备令牌。
func (h *Inputs) Update(c *gin.Context) {
	id, ok := inputID(c)
	if !ok {
		return
	}
	var b model.UpdateInputRequest
	if err := httpx.Bind(c, &b); err != nil {
		if !c.IsAborted() {
			failInput(c, input.ErrInvalid)
		}
		return
	}
	row, t, err := (input.Change{Name: b.Name, RuleID: b.RuleID, Version: b.Version, Enabled: b.Enabled, Unbind: b.Unbind, Rotate: b.Rotate, Retention: b.Retention}).Update(c.Request.Context(), h.Store, id)
	if err != nil {
		failInput(c, err)
		return
	}
	mutation(c, row, t, false)
}

// Delete 删除接入，不删除已归档事件。
func (h *Inputs) Delete(c *gin.Context) {
	id, ok := inputID(c)
	if !ok {
		return
	}
	if err := h.Store.DeleteInput(c.Request.Context(), id); err != nil {
		failInput(c, err)
		return
	}
	logging.From(c.Request.Context()).Info("Deleted input", "event", "ingest.management.completed", "target_type", "input", "target_id", id, "outcome", "success")
	c.Status(http.StatusNoContent)
}

// Detail 读取接入与最近的观测；Redis 不可用时仍可查看管理配置。
func (h *Inputs) Detail(c *gin.Context) {
	id, ok := inputID(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	r, err := h.Store.ReadInput(ctx, id)
	if err != nil {
		failInput(c, err)
		return
	}
	m, err := presentInput(r)
	if err != nil {
		failInput(c, err)
		return
	}
	m.Diagnostics = json.RawMessage("[]")
	stats, recent, err := h.Observations.Details(ctx, id)
	if err == nil {
		m.Observed = true
		m.Stats = stats
		m.Diagnostics, err = json.Marshal(recent)
		if err != nil {
			failInput(c, err)
			return
		}
	}
	result.Success(c.Writer, m)
}

// Counts 返回请求的规则中实际有接入绑定的数量。
func (h *Inputs) Counts(c *gin.Context) {
	query := c.Request.URL.Query()
	values := query["id"]
	if len(values) > 100 || len(query) > 1 || len(query) == 1 && values == nil {
		failInput(c, input.ErrInvalid)
		return
	}
	ids := make([]uuid.UUID, 0, len(values))
	for _, v := range values {
		id, err := uuid.Parse(v)
		if err != nil {
			failInput(c, input.ErrInvalid)
			return
		}
		ids = append(ids, id)
	}
	counts, err := h.Store.InputCounts(c.Request.Context(), ids)
	if err != nil {
		failInput(c, err)
		return
	}
	result.Success(c.Writer, counts)
}

// List 返回受上限约束的接入管理分页，支持按规则、协议和状态过滤。
func (h *Inputs) List(c *gin.Context) {
	var q struct {
		Search   string             `form:"q" binding:"max=512"`
		Limit    int32              `form:"limit,default=20" binding:"min=1,max=100"`
		Offset   int32              `form:"offset" binding:"min=0,max=100000"`
		Rule     string             `form:"parsing_rule_id" binding:"omitempty,uuid"`
		Protocol enum.InputProtocol `form:"protocol" binding:"omitempty,oneof=http syslog kafka"`
		Status   string             `form:"status" binding:"omitempty,oneof=enabled disabled"`
		Name     *string            `form:"name"`
		Port     *uint16            `form:"syslog_port"`
	}
	if err := c.ShouldBindQuery(&q); err != nil {
		failInput(c, input.ErrInvalid)
		return
	}
	f := repository.InputFilter{Search: q.Search, PageSize: q.Limit, PageOffset: q.Offset, Protocol: sql.NullString{String: string(q.Protocol), Valid: q.Protocol != ""}, Enabled: sql.NullBool{Bool: q.Status == "enabled", Valid: q.Status != ""}}
	if q.Rule != "" {
		id, err := uuid.Parse(q.Rule)
		if err != nil {
			failInput(c, input.ErrInvalid)
			return
		}
		f.RuleID = &id
	}
	if q.Name != nil {
		f.ExactName = sql.NullString{String: *q.Name, Valid: true}
	}
	if q.Port != nil {
		f.Port = sql.NullString{String: strconv.Itoa(int(*q.Port)), Valid: true}
	}
	rows, total, err := h.Store.ListInputs(c.Request.Context(), f)
	if err != nil {
		failInput(c, err)
		return
	}
	items := make([]model.InputResponse, 0, len(rows))
	for _, r := range rows {
		m, err := presentInput(r)
		if err != nil {
			failInput(c, err)
			return
		}
		items = append(items, m)
	}
	result.Success(c.Writer, gin.H{"items": items, "total": total, "limit": q.Limit, "offset": q.Offset})
}
