package iamclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// AuditEvent 是一条要写入 IAM 审计的既有事实。
//
// 字段刻意最小：谁、对什么、做了什么、结果如何。
// 业务方不提交操作者身份——服务凭证证明的是"哪个服务在写"，
// 操作者由服务在 metadata 里注明并由 IAM 侧策略决定是否采信。
type AuditEvent struct {
	OccurredAt *time.Time     `json:"occurred_at,omitempty"` // 异步重投保留事实发生时间；省略时使用 IAM 数据库时钟。
	EventID    string         `json:"event_id,omitempty"`
	Action     string         `json:"action"`
	TargetType string         `json:"target_type"`
	TargetID   string         `json:"target_id,omitempty"`
	Outcome    string         `json:"outcome"`
	Reason     string         `json:"reason,omitempty"`
	RequestID  string         `json:"request_id"`
	DecisionID string         `json:"decision_id,omitempty"`
	Metadata   map[string]any `json:"metadata,omitempty"`
}

type auditContextKey struct{}

// ContextWithAudit 保存当前已授权管理操作的审计事实，不保存用户凭据。
func ContextWithAudit(ctx context.Context, event AuditEvent) context.Context {
	return context.WithValue(ctx, auditContextKey{}, event)
}

// AuditFromContext 从当前请求读取待随变更一起提交的审计事实。
func AuditFromContext(ctx context.Context) (AuditEvent, bool) {
	event, ok := ctx.Value(auditContextKey{}).(AuditEvent)
	return event, ok
}

// ErrInvalidAuditEvent 表示 IAM 因事件内容无效而拒绝了投递。
var ErrInvalidAuditEvent = errors.New("IAM rejected the audit event content")

// RecordAudit 把一条审计事实交给 IAM。
//
// 审计写入失败不静默：返回错误，由调用方决定是降级记录还是让请求失败。
func (c *Client) RecordAudit(ctx context.Context, event AuditEvent) error {
	body, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("could not encode audit event: %w", err)
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.origin+"/api/v1/iam/audit-events", bytes.NewReader(body))
	if err != nil {
		return errors.New("could not build audit request")
	}

	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+c.credential)

	response, err := c.http.Do(request)
	if err != nil {
		return rpcFailure("transport", nil, err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode == http.StatusBadRequest || response.StatusCode == http.StatusRequestEntityTooLarge ||
		response.StatusCode == http.StatusUnprocessableEntity {
		return rpcFailure("invalid_event", response, ErrInvalidAuditEvent)
	}
	if response.StatusCode != http.StatusNoContent && response.StatusCode != http.StatusOK {
		return rpcFailure("upstream_rejected", response, nil)
	}

	return nil
}

// ErrServicePermissions 表示 IAM 拒绝服务凭据，或该凭据缺少所需动作。启动时应报告配置错误。
var ErrServicePermissions = errors.New("IAM service permissions are not configured")

// ValidateActions 核对服务凭据和所需动作，保留 IAM 返回的状态以区别配置错误和暂时不可用。
func (c *Client) ValidateActions(ctx context.Context, actions ...string) error {
	if len(actions) == 0 {
		return nil
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.origin+"/api/v1/iam/permission-catalog", nil)
	if err != nil {
		return errors.New("could not build permission catalog request")
	}

	request.Header.Set("Authorization", "Bearer "+c.credential)

	response, err := c.http.Do(request)
	if err != nil {
		return rpcFailure("transport", nil, err)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return rpcFailure("upstream_rejected", response, fmt.Errorf("%w: permission catalog returned HTTP %d", ErrServicePermissions, response.StatusCode))
		}
		if response.StatusCode >= http.StatusInternalServerError {
			return rpcFailure("upstream_unavailable", response, nil)
		}
		return rpcFailure("upstream_rejected", response, nil)
	}

	var payload struct {
		Data struct {
			Keys []string `json:"keys"`
		} `json:"data"`
	}
	if err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&payload); err != nil || payload.Data.Keys == nil {
		return rpcFailure("decode_result", response, err)
	}

	known := make(map[string]bool, len(payload.Data.Keys))
	for _, key := range payload.Data.Keys {
		known[key] = true
	}

	var missing []string
	for _, action := range actions {
		if !known[action] {
			missing = append(missing, action)
		}
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return rpcFailure("catalog_drift", response, fmt.Errorf("%w: missing actions %s", ErrServicePermissions, strings.Join(missing, ", ")))
	}
	return nil
}

// rpcFailure 记录实际收到的上游状态和合法请求号；连接失败时二者均为空。
func rpcFailure(reason string, response *http.Response, cause error) *Error {
	e := &Error{Reason: reason, Cause: cause}
	if response != nil {
		e.Status = response.StatusCode
		if id, err := uuid.Parse(response.Header.Get("X-Request-ID")); err == nil {
			e.RequestID = id.String()
		}
	}
	return e
}

// DiagnosticFields 仅公开服务调用的受控字段。
func (e *Error) DiagnosticFields() []slog.Attr {
	attrs := []slog.Attr{slog.String("rpc_phase", e.Reason)}
	if e.Status != 0 {
		attrs = append(attrs, slog.Int("status", e.Status))
	}
	if e.RequestID != "" {
		attrs = append(attrs, slog.String("upstream_request_id", e.RequestID))
	}
	return attrs
}
