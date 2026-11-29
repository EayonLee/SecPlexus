package service

import (
	"context"
	"errors"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
)

// InputWriter 在同一事务中写接入配置及审计记录。
type InputWriter interface {
	CreateInput(context.Context, repository.CreateInputParams) (repository.Input, string, error)
	UpdateInput(context.Context, string, repository.UpdateInputParams) (repository.Input, string, error)
}

// ErrUnknownKafkaCredential 表示选定凭据不能用于请求中的 Kafka 集群。
var ErrUnknownKafkaCredential = errors.New("unknown Kafka credential")

// CreateInput 校验所选凭据的适用集群，再交由仓储创建接入。
func CreateInput(ctx context.Context, store InputWriter, credentialAllowed func(string, []string) bool, params repository.CreateInputParams) (repository.Input, string, error) {
	if params.KafkaCredential != "" && (credentialAllowed == nil || !credentialAllowed(params.KafkaCredential, params.KafkaBrokers)) {
		return repository.Input{}, "", ErrUnknownKafkaCredential
	}
	return store.CreateInput(ctx, params)
}

// InputUpdate 保存部分更新意图，区分省略、停用、解绑与重新绑定。
type InputUpdate struct {
	Name, Vendor, Product      *string
	Enabled                    *bool
	RotateToken                bool
	UnbindParsingRule          bool
	ParsingRuleID              *string
	ExpectedParsingRuleVersion *int32
}

// UpdateInput 将接入变更映射为一次仓储写入，规则版本在写事务内复核。
func UpdateInput(ctx context.Context, store InputWriter, id string, update InputUpdate) (repository.Input, string, error) {
	params := repository.UpdateInputParams{Name: update.Name, Vendor: update.Vendor, Product: update.Product, Enabled: update.Enabled, RotateToken: update.RotateToken}
	switch {
	case update.ParsingRuleID != nil:
		if update.UnbindParsingRule || update.ExpectedParsingRuleVersion == nil || *update.ExpectedParsingRuleVersion <= 0 {
			return repository.Input{}, "", repository.ErrInvalidCombination
		}
		params.ParsingRuleID = &update.ParsingRuleID
		params.ExpectedParsingRuleVersion = *update.ExpectedParsingRuleVersion
	case update.ExpectedParsingRuleVersion != nil:
		return repository.Input{}, "", repository.ErrInvalidCombination
	case update.UnbindParsingRule:
		params.ParsingRuleID = &update.ParsingRuleID
	case update.Name == nil && update.Vendor == nil && update.Product == nil && update.Enabled == nil && !update.RotateToken:
		return repository.Input{}, "", repository.ErrInvalidCombination
	}
	return store.UpdateInput(ctx, id, params)
}
