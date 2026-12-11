package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

// Input 为管理面读取的接入记录。Configuration 含摘要，禁止直接作为 HTTP 响应。
type Input sqlcgen.ReadInputRow

// InputFilter 限制管理列表的搜索范围和分页。
type InputFilter sqlcgen.ListInputsParams

// InputWrite 表示已校验的配置和接入状态。
type InputWrite struct {
	Name            string
	RuleID          *uuid.UUID
	Configuration   json.RawMessage
	Enabled, Rotate bool
}

// ErrRuleBindingChanged 表示选择的规则已变化或不适用于该协议。
var ErrRuleBindingChanged = errors.New("parsing rule binding changed")

// ReadInput 在同一快照下返回接入和绑定规则的展示字段。
func (s *Store) ReadInput(ctx context.Context, id uuid.UUID) (Input, error) {
	r, err := s.queries.ReadInput(ctx, id)
	return Input(r), err
}

// ListInputs 返回有界管理页和匹配记录总数。
func (s *Store) ListInputs(ctx context.Context, f InputFilter) ([]Input, int64, error) {
	rows, err := s.queries.ListInputs(ctx, sqlcgen.ListInputsParams(f))
	if err != nil {
		return nil, 0, err
	}
	total, err := s.queries.CountInputs(ctx, sqlcgen.CountInputsParams{RuleID: f.RuleID, Search: f.Search, Protocol: f.Protocol, Enabled: f.Enabled, ExactName: f.ExactName, Port: f.Port})
	if err != nil {
		return nil, 0, err
	}
	page := make([]Input, len(rows))
	for i, r := range rows {
		page[i] = Input(r)
	}
	return page, total, nil
}

// InputCounts 按规则返回绑定数量，避免逐行查询。
func (s *Store) InputCounts(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]int64, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.queries.CountInputsByRule(ctx, list)
	if err != nil {
		return nil, err
	}
	counts := make(map[uuid.UUID]int64, len(rows))
	for _, r := range rows {
		if r.RuleID != nil {
			counts[*r.RuleID] = r.Count
		}
	}
	return counts, nil
}

func lockBinding(ctx context.Context, q *sqlcgen.Queries, protocol enum.InputProtocol, id *uuid.UUID, version *int64) error {
	if id == nil {
		return nil
	}
	p := string(protocol)
	current, err := q.LockInputRuleVersion(ctx, sqlcgen.LockInputRuleVersionParams{ID: *id, Protocol: optionalString(&p)})
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (version == nil || current != *version)) {
		return ErrRuleBindingChanged
	}
	return err
}

func queueManagementAudit(ctx context.Context, q *sqlcgen.Queries, id uuid.UUID) error {
	fact, ok := iamclient.AuditFromContext(ctx)
	if !ok || fact.RequestID == "" {
		return errors.New("authorized management audit is required")
	}
	fact.TargetID = id.String()
	data, err := json.Marshal(fact)
	if err != nil {
		return err
	}
	return q.QueueAudit(ctx, sqlcgen.QueueAuditParams{ID: uuid.New(), Event: data})
}

// CreateInput 同事务验证规则版本、保存接入和登记审计。
func (s *Store) CreateInput(ctx context.Context, id uuid.UUID, protocol enum.InputProtocol, w InputWrite, version *int64) (Input, error) {
	var saved Input
	err := s.transact(ctx, func(q *sqlcgen.Queries) error {
		if err := lockBinding(ctx, q, protocol, w.RuleID, version); err != nil {
			return err
		}
		if err := q.InsertInput(ctx, sqlcgen.InsertInputParams{ID: id, Name: w.Name, Protocol: protocol, RuleID: w.RuleID, Enabled: w.Enabled, Configuration: w.Configuration}); err != nil {
			return err
		}
		row, err := q.ReadInput(ctx, id)
		if err != nil {
			return err
		}
		saved = Input(row)
		return queueManagementAudit(ctx, q, id)
	})
	return saved, err
}

// ChangeInput 在持有接入行锁期间应用状态变更；无效变更和审计失败均回滚。
func (s *Store) ChangeInput(ctx context.Context, id uuid.UUID, bindID *uuid.UUID, version *int64, change func(Input) (InputWrite, error)) (Input, error) {
	var saved Input
	err := s.transact(ctx, func(q *sqlcgen.Queries) error {
		row, err := q.LockInput(ctx, id)
		if err != nil {
			return err
		}
		w, err := change(Input(row))
		if err != nil {
			return err
		}
		if err := lockBinding(ctx, q, row.Protocol, bindID, version); err != nil {
			return err
		}
		var rotation int64
		if w.Rotate {
			rotation = 1
		}
		if err := q.UpdateInput(ctx, sqlcgen.UpdateInputParams{ID: id, Name: w.Name, RuleID: w.RuleID, Configuration: w.Configuration, Enabled: w.Enabled, Rotation: rotation}); err != nil {
			return err
		}
		updated, err := q.ReadInput(ctx, id)
		if err != nil {
			return err
		}
		saved = Input(updated)
		return queueManagementAudit(ctx, q, id)
	})
	return saved, err
}

// DeleteInput 只对确实存在的接入记录删除审计。
func (s *Store) DeleteInput(ctx context.Context, id uuid.UUID) error {
	return s.transact(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.DeleteInput(ctx, id)
		if err != nil {
			return fmt.Errorf("delete input: %w", err)
		}
		if n == 0 {
			return sql.ErrNoRows
		}
		return queueManagementAudit(ctx, q, id)
	})
}
