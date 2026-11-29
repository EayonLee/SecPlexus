package repository

import (
	"context"
	"database/sql"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository/sqlcgen"
)

// RolePage 是一页角色；Total 是角色总数。
type RolePage struct {
	Items  []Role // 当前页，内置角色排在前面。
	Total  int64  // 角色总数。
	Limit  int    // 请求的页大小。
	Offset int    // 请求的偏移量。
}

// ListRoles 按名称模糊搜索全局角色，内置角色排在自定义角色前。
func ListRoles(ctx context.Context, db DB, limit, offset int, query string, builtin *bool) (RolePage, error) {
	pattern := ""
	if query != "" {
		pattern = likePattern(query)
	}

	var scope sql.NullBool
	if builtin != nil {
		scope = sql.NullBool{Bool: *builtin, Valid: true}
	}

	rows, err := queries(db).ListRoles(ctx, sqlcgen.ListRolesParams{
		Builtin:    scope,
		Query:      pattern,
		PageLimit:  int32(limit),
		PageOffset: int32(offset),
	})
	if err != nil {
		return RolePage{}, err
	}

	page := RolePage{Items: make([]Role, 0, len(rows)), Limit: limit, Offset: offset}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, row := range rows {
		page.Total = row.Total
		page.Items = append(page.Items, Role{
			ID:          row.ID.String(),
			Name:        row.Name,
			Description: row.Description,
			Builtin:     row.Builtin,
			UserCount:   row.UserCount,
			UpdatedAt:   row.UpdatedAt.UTC(),
		})
		ids = append(ids, row.ID)
	}

	granted, err := permissionsByRoleIDs(ctx, db, ids)
	if err != nil {
		return RolePage{}, err
	}

	for i := range page.Items {
		page.Items[i].Permissions = granted[ids[i]]
	}

	return page, nil
}

// GetRole 读取单个角色的公开投影；不存在时返回 sql.ErrNoRows。
func GetRole(ctx context.Context, db DB, id uuid.UUID) (Role, error) {
	row, err := queries(db).GetRoleSummary(ctx, id)
	if err != nil {
		return Role{}, err
	}

	role := Role{
		ID:          row.ID.String(),
		Name:        row.Name,
		Description: row.Description,
		Builtin:     row.Builtin,
		UserCount:   row.UserCount,
		UpdatedAt:   row.UpdatedAt.UTC(),
	}

	granted, err := permissionsByRoleIDs(ctx, db, []uuid.UUID{id})
	if err != nil {
		return Role{}, err
	}

	role.Permissions = granted[id]

	return role, nil
}

// permissionsByRoleIDs 批量读取页内角色的权限键。
func permissionsByRoleIDs(ctx context.Context, db DB, ids []uuid.UUID) (map[uuid.UUID][]string, error) {
	grouped := make(map[uuid.UUID][]string, len(ids))
	if len(ids) == 0 {
		return grouped, nil
	}

	values, err := uuidArray(ids)
	if err != nil {
		return nil, err
	}

	rows, err := queries(db).RolePermissionsByRoleIDs(ctx, values)
	if err != nil {
		return nil, err
	}

	for _, row := range rows {
		grouped[row.RoleID] = append(grouped[row.RoleID], row.PermissionKey)
	}

	return grouped, nil
}
