package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"
)

// RuleWrite 保存经验证的规则快照和有序样例。
type RuleWrite struct {
	ID          uuid.UUID
	Name        string
	VendorName  string
	ProductName string
	Description *string
	Definition  json.RawMessage
	Samples     json.RawMessage
}

// BuiltinRule 保存固定 UUID 的内置规则及可选接入协议。
type BuiltinRule struct {
	RuleWrite
	Protocol *string
}

func builtinParams(rule BuiltinRule) sqlcgen.InstallBuiltinRuleParams {
	return sqlcgen.InstallBuiltinRuleParams{
		ID: rule.ID, Name: rule.Name, VendorName: rule.VendorName, ProductName: rule.ProductName,
		Description: optionalString(rule.Description), RuleDefinition: rule.Definition, Samples: rule.Samples,
		InputProtocol: optionalString(rule.Protocol),
	}
}

// ErrRuleConflict 表示名称、绑定或编辑版本与数据库当前状态冲突。
var ErrRuleConflict = errors.New("parsing rule conflict")

// RuleFilter 限定有界的规则管理分页查询。空 ID 集合表示全部。
type RuleFilter struct {
	Search        string
	Templates     bool
	IDs           string
	Limit, Offset int32
}

// ListRules 返回不包含样例与脚本的摘要，避免列表传输原始报文。
func (s *Store) ListRules(ctx context.Context, f RuleFilter) ([]sqlcgen.ListRulesRow, int64, error) {

	rows, err := s.queries.ListRules(ctx, sqlcgen.ListRulesParams{Search: f.Search, Templates: f.Templates, Ids: f.IDs, PageLimit: f.Limit, PageOffset: f.Offset})
	if err != nil {
		return nil, 0, err
	}
	count, err := s.queries.CountRules(ctx, sqlcgen.CountRulesParams{Search: f.Search, Templates: f.Templates, Ids: f.IDs})
	return rows, count, err
}

// Rule 读取管理详情的完整快照。
func (s *Store) Rule(ctx context.Context, id uuid.UUID) (sqlcgen.GetRuleRow, error) {
	return s.queries.GetRule(ctx, id)
}

// SaveRule 在同一事务内读取写入结果并记录审计。新建使用版本零，更新必须匹配当前版本。
func (s *Store) SaveRule(ctx context.Context, w RuleWrite, version int64, audit json.RawMessage) (row sqlcgen.GetRuleRow, err error) {
	err = s.transact(ctx, func(q *sqlcgen.Queries) error {
		if version == 0 {
			err := q.CreateRule(ctx, sqlcgen.CreateRuleParams{ID: w.ID, Name: w.Name, VendorName: w.VendorName, ProductName: w.ProductName, Description: optionalString(w.Description), RuleDefinition: w.Definition, Samples: w.Samples})
			if err != nil {
				return err
			}
		} else {
			n, err := q.UpdateRule(ctx, sqlcgen.UpdateRuleParams{ID: w.ID, Version: version, Name: w.Name, VendorName: w.VendorName, ProductName: w.ProductName, Description: optionalString(w.Description), RuleDefinition: w.Definition, Samples: w.Samples})
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrRuleConflict
			}
		}
		var err error
		row, err = q.GetRule(ctx, w.ID)
		if err != nil {
			return err
		}
		return q.QueueAudit(ctx, sqlcgen.QueueAuditParams{ID: uuid.New(), Event: audit})
	})
	return row, ruleConflict(err)
}

// DeleteRule 原子检查内置保护、编辑版本和数据接入外键。
func (s *Store) DeleteRule(ctx context.Context, id uuid.UUID, version int64, audit json.RawMessage) error {
	return ruleConflict(s.transact(ctx, func(q *sqlcgen.Queries) error {
		n, err := q.DeleteRule(ctx, sqlcgen.DeleteRuleParams{ID: id, Version: version})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrRuleConflict
		}
		return q.QueueAudit(ctx, sqlcgen.QueueAuditParams{ID: uuid.New(), Event: audit})
	}))
}

func ruleConflict(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (pg.Code == "23503" || pg.Code == "23505") {
		return ErrRuleConflict
	}
	return err
}

func optionalString(value *string) sql.NullString {
	if value == nil {
		return sql.NullString{}
	}
	return sql.NullString{String: *value, Valid: true}
}
