package repository

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/repository/sqlcgen"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/EayonLee/SecPlexus/src/apps/ingest/internal/validation"
)

// ParsingRule 是管理面看到的解析规则。
type ParsingRule struct {
	Verification *validation.ParsingRuleVerification
	AuthorID     *string
	ClassUIDs    []int32
	Description  string
	ParseType    string
	Vendor       string
	Product      string
	ID           string          `json:"id"`
	Name         string          `json:"name"`
	Definition   json.RawMessage `json:"definition"`
	Version      int             `json:"version"`
	Builtin      bool            `json:"builtin"`
	CreatedAt    time.Time       `json:"created_at"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

// SaveParsingRuleParams 保存用例已校验、归一化的规则及版本信息。
type SaveParsingRuleParams struct {
	Verification *validation.ParsingRuleVerification
	AuthorID     *string
	Vendor       string
	Product      string
	Name         string          `json:"name"`
	Definition   json.RawMessage `json:"definition"`
}

// CreateParsingRule 持久化已通过用例校验的规则和首个修订。
func CreateParsingRule(ctx context.Context, pool writer, input SaveParsingRuleParams) (ParsingRule, error) {

	verification, err := encodeVerification(input.Verification)
	if err != nil {
		return ParsingRule{}, err
	}
	row, err := sqlcgen.New(pool).CreateParsingRule(ctx, sqlcgen.CreateParsingRuleParams{
		Name: input.Name, Vendor: input.Vendor, Product: input.Product, Definition: input.Definition,
		Verification: verification, AuthorID: input.AuthorID,
	})
	if err != nil {
		return ParsingRule{}, classify(err)
	}
	return parsingRuleFromRow(row), nil
}

func encodeVerification(value *validation.ParsingRuleVerification) ([]byte, error) {
	if value == nil {
		return nil, nil
	}
	return json.Marshal(value)
}

func parsingRuleFromRow(row sqlcgen.IngestParsingRule) ParsingRule {
	var definition struct {
		Branches []struct {
			Class int32 `json:"class_uid"`
		}
		Constants struct {
			Class int32 `json:"class_uid"`
		}
		Parse       struct{ Mode string }
		Description string
	}
	_ = json.Unmarshal(row.Definition, &definition)
	classes := make([]int32, 0, len(definition.Branches))
	for _, branch := range definition.Branches {
		if branch.Class > 0 && !slices.Contains(classes, branch.Class) {
			classes = append(classes, branch.Class)
		}
	}
	if len(classes) == 0 {
		classes = append(classes, 0)
	}
	slices.Sort(classes)
	var verification *validation.ParsingRuleVerification
	_ = json.Unmarshal(row.Verification, &verification)
	return ParsingRule{Verification: verification, AuthorID: row.AuthorID, ID: row.ID, Name: row.Name, Definition: row.Definition, Vendor: row.Vendor, Product: row.Product,
		Version: int(row.Version), Builtin: row.Builtin, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
		ClassUIDs: classes, ParseType: definition.Parse.Mode, Description: definition.Description}
}

// UpdateParsingRule 按预期版本更新规则并记录新修订。
func UpdateParsingRule(ctx context.Context, pool writer, id string, expectedVersion int32, input SaveParsingRuleParams) (ParsingRule, error) {
	if expectedVersion <= 0 {
		return ParsingRule{}, ErrParsingRuleVersion
	}
	verification, err := encodeVerification(input.Verification)
	if err != nil {
		return ParsingRule{}, err
	}
	queries := sqlcgen.New(pool)
	row, err := queries.UpdateParsingRule(ctx, sqlcgen.UpdateParsingRuleParams{
		ID: id, Name: input.Name, Vendor: input.Vendor, Product: input.Product, Definition: input.Definition,
		ExpectedVersion: expectedVersion, Verification: verification, AuthorID: input.AuthorID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		current, readErr := queries.ReadParsingRule(ctx, id)
		if readErr == nil && !current.Builtin {
			return ParsingRule{}, ErrParsingRuleVersion
		}
		if readErr != nil && !errors.Is(readErr, pgx.ErrNoRows) {
			return ParsingRule{}, classify(readErr)
		}
	}
	if err != nil {
		return ParsingRule{}, classify(err)
	}
	return parsingRuleFromRow(row), nil
}

// ErrParsingRuleVersion 表示规则修订缺失或已被其他请求更新。
var ErrParsingRuleVersion = errors.New("parsing rule revision conflict")

// DeleteParsingRule 删除规则；仍被接入点引用时返回 ErrParsingRuleInUse，上层转 409。
func DeleteParsingRule(ctx context.Context, pool writer, id string) error {
	rows, err := sqlcgen.New(pool).DeleteParsingRule(ctx, id)
	if err != nil {
		return classify(err)
	}

	if rows == 0 {
		return ErrNotFound
	}

	return nil
}

// ReadParsingRule 按 ID 读取解析规则及其定义。
//
// 不缓存：拉取间隔最小 5 秒，编译成本相对可忽略，
// 而缓存会引入"规则改了但拉取还在用旧版本"的隐蔽偏差。
func ReadParsingRule(ctx context.Context, pool *pgxpool.Pool, id string) (ParsingRule, error) {
	row, err := sqlcgen.New(pool).ReadParsingRule(ctx, id)
	if err != nil {
		return ParsingRule{}, classify(err)
	}
	return parsingRuleFromRow(row), nil
}

// CreateParsingRule 创建解析规则。
func (s *AdminStore) CreateParsingRule(ctx context.Context, params SaveParsingRuleParams) (parsingRule ParsingRule, err error) {
	err = s.write(ctx, func(tx pgx.Tx) (string, error) {
		var writeErr error
		parsingRule, writeErr = CreateParsingRule(ctx, tx, params)
		return parsingRule.ID, writeErr
	})
	return
}

// UpdateParsingRule 修改解析规则。
func (s *AdminStore) UpdateParsingRule(ctx context.Context, id string, expectedVersion int32, params SaveParsingRuleParams) (parsingRule ParsingRule, err error) {
	err = s.write(ctx, func(tx pgx.Tx) (string, error) {
		var writeErr error
		parsingRule, writeErr = UpdateParsingRule(ctx, tx, id, expectedVersion, params)
		return parsingRule.ID, writeErr
	})
	return
}

// DeleteParsingRule 删除解析规则。
func (s *AdminStore) DeleteParsingRule(ctx context.Context, id string) error {
	return s.write(ctx, func(tx pgx.Tx) (string, error) { return id, DeleteParsingRule(ctx, tx, id) })
}
