package repository

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
)

// ActiveInput 保存当前启用接入的配置及已绑定规则的执行快照。
type ActiveInput struct {
	ID             uuid.UUID
	Name           string
	Revision       int64
	Configuration  json.RawMessage
	RuleID         uuid.UUID
	RuleVersion    int64
	RuleName       string
	VendorName     string
	ProductName    string
	RuleDefinition json.RawMessage
}

// ActiveHTTPInput 在同一条查询里读取启用的 HTTP 接入及当前规则。
func (store *Store) ActiveHTTPInput(ctx context.Context, id uuid.UUID) (ActiveInput, error) {
	row, err := store.queries.ActiveHTTPInput(ctx, id)
	if err != nil {
		return ActiveInput{}, err
	}
	return ActiveInput(row), nil
}
