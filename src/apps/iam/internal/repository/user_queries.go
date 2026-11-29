package repository

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/enum"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// UserSummary 是账号的公开投影：凭据不在其中，角色是直接持有的绑定。
type UserSummary struct {
	ID          uuid.UUID       // 资源标识。
	Username    string          // 登录账号。
	DisplayName string          // 界面显示名称。
	Email       *string         // 邮箱；空表示未设置。
	Status      enum.UserStatus // 当前启用状态，取值见 enum.UserStatus。
	Configured  bool            // 是否为配置托管的内置管理员。
	AuthEpoch   int64           // 账号版本。
	CreatedAt   time.Time       // 创建时间。
	Roles       []RoleRef       // 直接持有的角色，按名称排序。
}

// UserListFilter 按名称、状态和直接分配角色筛选用户。
type UserListFilter struct {
	Query  string
	Status enum.UserStatus
	RoleID string
}

// UserPage 是一页用户；Total 是同一筛选条件下的总行数。
type UserPage struct {
	Items  []UserSummary // 当前页，顺序与查询一致。
	Total  int64         // 满足筛选条件的总行数。
	Limit  int           // 请求的页大小。
	Offset int           // 请求的偏移量。
}

// ListUsers 按用户名、显示名或邮箱模糊搜索用户，并附带角色投影。
func ListUsers(ctx context.Context, db DB, limit, offset int, filter UserListFilter) (UserPage, error) {
	pattern := ""
	if filter.Query != "" {
		pattern = likePattern(filter.Query)
	}

	rows, err := queries(db).ListUsers(ctx, sqlcgen.ListUsersParams{
		Query:      pattern,
		Status:     string(filter.Status),
		RoleID:     filter.RoleID,
		PageLimit:  int32(limit),
		PageOffset: int32(offset),
	})
	if err != nil {
		return UserPage{}, err
	}

	page := UserPage{Items: make([]UserSummary, 0, len(rows)), Limit: limit, Offset: offset}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		page.Total = row.Total
		item := UserSummary{
			ID:          row.ID,
			Username:    row.Username,
			DisplayName: row.DisplayName,
			Status:      row.Status,
			Configured:  row.Configured,
			AuthEpoch:   row.AuthEpoch,
			CreatedAt:   row.CreatedAt.UTC(),
		}

		if row.Email.Valid {
			item.Email = &row.Email.String
		}

		page.Items = append(page.Items, item)
		ids = append(ids, row.ID)
	}

	roles, err := rolesByUserIDs(ctx, db, ids)
	if err != nil {
		return UserPage{}, err
	}

	for i := range page.Items {
		page.Items[i].Roles = roles[page.Items[i].ID]
	}

	return page, nil
}

// GetUser 读取单个用户的公开投影；不存在时返回 sql.ErrNoRows。
func GetUser(ctx context.Context, db DB, id uuid.UUID) (UserSummary, error) {
	row, err := queries(db).GetUserSummary(ctx, id)
	if err != nil {
		return UserSummary{}, err
	}

	user := UserSummary{
		ID:          row.ID,
		Username:    row.Username,
		DisplayName: row.DisplayName,
		Status:      row.Status,
		Configured:  row.Configured,
		AuthEpoch:   row.AuthEpoch,
		CreatedAt:   row.CreatedAt.UTC(),
	}

	if row.Email.Valid {
		user.Email = &row.Email.String
	}

	roles, err := rolesByUserIDs(ctx, db, []uuid.UUID{id})
	if err != nil {
		return UserSummary{}, err
	}

	user.Roles = roles[id]

	return user, nil
}

// rolesByUserIDs 批量读取页内用户的角色绑定，避免逐行查询。
func rolesByUserIDs(ctx context.Context, db DB, ids []uuid.UUID) (map[uuid.UUID][]RoleRef, error) {
	grouped := make(map[uuid.UUID][]RoleRef, len(ids))
	if len(ids) == 0 {
		return grouped, nil
	}

	values, err := uuidArray(ids)
	if err != nil {
		return nil, err
	}

	rows, err := queries(db).UserRolesByUserIDs(ctx, values)
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		grouped[row.UserID] = append(grouped[row.UserID], RoleRef{ID: row.RoleID.String(), Name: row.RoleName})
	}

	return grouped, nil
}
