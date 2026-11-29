//go:build integration

package handler_test

import (
	"testing"
)

func TestPatchPreservesOmittedFieldsAndClearsExplicitEmptyValues(t *testing.T) {
	f := newFixture(t, nil)
	admin := newAPIClient(t, f.public.URL, f.public.URL)
	admin.login(f.admin, f.initial)
	admin.login(f.admin, f.password)
	roleID := admin.request("POST", "/api/v1/iam/roles",
		map[string]any{"name": "只读用户", "permissions": []string{"iam.users.read"}}, 201)["id"].(string)

	user := admin.request("POST", "/api/v1/iam/users", map[string]any{"username": "patch_member", "display_name": "Before", "email": "patch@example.com", "password": f.password, "role_ids": []string{roleID}}, 201)
	userPath := "/api/v1/iam/users/" + user["id"].(string)
	// 改显示名称不改变账号版本，因此不打断该用户已有的会话。
	beforeEpoch := admin.request("GET", userPath, nil, 200)["auth_epoch"]
	admin.request("PATCH", userPath, map[string]any{"display_name": "After", "status": "active"}, 204)
	if got := admin.request("GET", userPath, nil, 200)["auth_epoch"]; got != beforeEpoch {
		t.Fatalf("profile change bumped auth_epoch: %v -> %v", beforeEpoch, got)
	}
	if got := admin.request("GET", userPath, nil, 200)["email"]; got != "patch@example.com" {
		t.Fatalf("omitted email changed stored value: %v", got)
	}
	admin.request("PATCH", userPath, map[string]any{"display_name": "After", "status": "active", "email": ""}, 204)
	if got := admin.request("GET", userPath, nil, 200)["email"]; got != nil {
		t.Fatalf("explicit empty email was not cleared: %v", got)
	}
	admin.request("PATCH", userPath, map[string]any{"display_name": "After", "status": "active", "email": nil}, 400)
	role := admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": "Before", "description": "Preserve me", "permissions": []string{"iam.roles.read"}}, 201)
	rolePath := "/api/v1/iam/roles/" + role["id"].(string)
	admin.request("PATCH", rolePath, map[string]any{"name": "After"}, 204)
	if got := admin.request("GET", rolePath, nil, 200)["description"]; got != "Preserve me" {
		t.Fatalf("omitted description changed stored value: %v", got)
	}
	admin.request("PATCH", rolePath, map[string]any{"name": "After", "description": ""}, 204)
	if got := admin.request("GET", rolePath, nil, 200)["description"]; got != "" {
		t.Fatalf("explicit empty description was not cleared: %v", got)
	}
	admin.request("PATCH", rolePath, map[string]any{"name": "After", "description": nil}, 400)
}

// TestManagementBindingRejectsInvalidInputBeforeService 固定管理接口的输入边界：
// 非法 body 与越界分页必须在触达业务用例之前被拒绝，返回 invalid_request 而不是 500。
func TestManagementBindingRejectsInvalidInputBeforeService(t *testing.T) {
	f := newFixture(t, nil)
	admin := newAPIClient(t, f.public.URL, f.public.URL)
	admin.login(f.admin, f.initial)
	admin.login(f.admin, f.password)

	admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": ""}, 400)
	admin.request("PATCH", "/api/v1/iam/roles/00000000-0000-4000-8000-000000000000", map[string]any{"description": "缺名称"}, 400)
	admin.request("PUT", "/api/v1/iam/roles/00000000-0000-4000-8000-000000000000/permissions", map[string]any{"permissions": []string{}, "version": "abc"}, 400)
	admin.request("GET", "/api/v1/iam/users?limit=1000", nil, 400)
	admin.request("POST", "/api/v1/iam/users/00000000-0000-4000-8000-000000000000/reset-password", map[string]any{"password": "short"}, 400)
	// 审计列表使用游标分页，offset 不是它的参数；改断言真实的绑定边界。
	admin.request("GET", "/api/v1/iam/audit-events?limit=1000", nil, 400)
	admin.request("GET", "/api/v1/iam/audit-events?from=2026-13-01", nil, 400)
	admin.request("GET", "/api/v1/iam/audit-events?from=2026-03-07T05:00:00Z&to=2026-03-08T05:00:00Z", nil, 200)
	admin.request("GET", "/api/v1/iam/audit-events?from=2026-03-08T05:00:00Z&to=2026-03-07T05:00:00Z", nil, 400)
	admin.request("GET", "/api/v1/iam/roles/not-a-uuid", nil, 400)
}
