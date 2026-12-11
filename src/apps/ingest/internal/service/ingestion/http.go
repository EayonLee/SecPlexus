package ingestion

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository"
	inputconfig "github.com/EayonLee/SecPlexus/src/apps/ingest/internal/service/input"
)

var (
	// ErrInputMissing 表示接入不存在或未启用。
	ErrInputMissing = errors.New("enabled HTTP input not found")
	// ErrInvalidToken 表示设备令牌校验失败。
	ErrInvalidToken = errors.New("invalid device token")
)

type inputReader interface {
	ActiveHTTPInput(context.Context, uuid.UUID) (repository.ActiveInput, error)
}

// PushTarget 保存已认证接入及其当前规则定义。
type PushTarget struct {
	snapshot   Snapshot
	definition json.RawMessage
}

// HTTPReceiver 校验设备凭据，并复用规则版本对应的编译结果。
type HTTPReceiver struct {
	inputs   inputReader
	receiver *Receiver
	rules    *RuleCache
}

// NewHTTPReceiver 为已认证设备复用共享的接收和解析组件。
func NewHTTPReceiver(inputs inputReader, receiver *Receiver, rules *RuleCache) *HTTPReceiver {
	return &HTTPReceiver{
		inputs: inputs, receiver: receiver, rules: rules,
	}
}

// Authorize 查询当前启用的接入并以恒定时间比较 SHA-256 摘要。
func (service *HTTPReceiver) Authorize(ctx context.Context, id uuid.UUID, token string) (PushTarget, error) {
	input, err := service.inputs.ActiveHTTPInput(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return PushTarget{}, ErrInputMissing
	}
	if err != nil {
		return PushTarget{}, err
	}
	var config struct {
		Digest    string                   `json:"token_sha256"`
		Retention inputconfig.RawRetention `json:"raw_retention"`
	}
	if err := json.Unmarshal(input.Configuration, &config); err != nil {
		return PushTarget{}, err
	}
	digest := sha256.Sum256([]byte(token))
	if subtle.ConstantTimeCompare([]byte(hex.EncodeToString(digest[:])), []byte(config.Digest)) != 1 {
		return PushTarget{}, ErrInvalidToken
	}
	return PushTarget{
		snapshot: Snapshot{
			InputID: id, InputName: input.Name, SourceRevision: input.Revision,
			RuleID: input.RuleID, RuleName: input.RuleName, RuleVersion: input.RuleVersion,
			VendorName: input.VendorName, ProductName: input.ProductName, Retention: config.Retention,
		},
		definition: input.RuleDefinition,
	}, nil
}

// Accept 仅在该报文的全部输出得到发布确认后返回成功。
func (service *HTTPReceiver) Accept(ctx context.Context, target PushTarget, message []byte) error {
	rule, err := service.rules.program(ctx, target.snapshot, target.definition)
	if err != nil {
		return err
	}
	return service.receiver.Receive(ctx, target.snapshot, Incoming{
		Bytes: message, ReceivedAtMS: time.Now().UnixMilli(),
	}, rule)
}
