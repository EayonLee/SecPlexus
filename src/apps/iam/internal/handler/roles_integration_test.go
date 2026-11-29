//go:build integration

package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/authorization"
)

func TestFlatAuthorizationRoleAndUserLifecycle(t *testing.T) {
	f := newFixture(t, nil)
	public, initial, credential := f.public, f.initial, f.credential

	admin := newAPIClient(t, public.URL, public.URL)
	admin.request("POST", "/api/v1/iam/auth/login", map[string]string{"username": f.admin, "password": initial}, 403)
	admin.login(f.admin, initial)
	me := admin.request("GET", "/api/v1/iam/me", nil, 200)
	principal := me["principal"].(map[string]any)
	userID := principal["user_id"].(string)
	for _, gone := range []string{"organizations", "org_id", "capabilities", "platform_capabilities"} {
		if _, exists := me[gone]; exists {
			t.Fatalf("/me still exposes %q", gone)
		}
	}

	if principal["configured"] != true || principal["username"] != f.admin || principal["session_id"] == "" || principal["auth_epoch"] == "" {
		t.Fatalf("unexpected principal %v", principal)
	}

	roles := me["roles"].([]any)
	if len(roles) != 1 || roles[0].(map[string]any)["name"] != "超级管理员" {
		t.Fatalf("configured administrator roles = %v", roles)
	}

	// 内置角色持有目录里的全部权限：与目录逐一对比，而不是记一个数字。
	permissions := me["permissions"].([]any)
	assertCatalogPermissions(t, permissions)

	// 内置角色由启动同步写入：可查看、不可改、不可删。
	builtin := admin.builtinRole()
	if builtin["name"] != "超级管理员" || builtin["description"] != "" || builtin["version"] != nil {
		t.Fatalf("unexpected builtin role %v", builtin)
	}
	assertCatalogPermissions(t, builtin["permissions"].([]any))

	builtinID := builtin["id"].(string)
	admin.code("PATCH", "/api/v1/iam/roles/"+builtinID, map[string]any{"name": "改名"}, 409, "iam.builtin_role_immutable")
	admin.code("PUT", "/api/v1/iam/roles/"+builtinID+"/permissions", map[string]any{"permissions": []string{"iam.audit.read"}}, 409, "iam.builtin_role_immutable")
	admin.code("DELETE", "/api/v1/iam/roles/"+builtinID, nil, 409, "iam.builtin_role_immutable")

	// 配置托管账号不可删除、停用、重置密码；本人验证旧密码后可修改。
	admin.code("PATCH", "/api/v1/iam/users/"+userID, map[string]any{"display_name": f.admin, "status": "disabled"}, 409, "iam.configured_user_immutable")
	admin.code("DELETE", "/api/v1/iam/users/"+userID, nil, 409, "iam.configured_user_immutable")
	admin.code("POST", "/api/v1/iam/users/"+userID+"/reset-password", map[string]any{"password": "another reset password"}, 409, "iam.configured_user_immutable")
	admin.change(initial, "another changed password")
	admin.login(f.admin, "another changed password")
	admin.change("another changed password", initial)
	admin.login(f.admin, initial)

	// 权限目录来自数据库投影，超级管理员可委派目录里的全部权限。
	// 与目录常量比对而不是记数字：新增权限点时这里应自动跟随。
	catalog := admin.request("GET", "/api/v1/iam/permissions", nil, 200)["items"].([]any)
	if len(catalog) != len(authorization.Catalog()) {
		t.Fatalf("permission catalog has %d items, catalog defines %d", len(catalog), len(authorization.Catalog()))
	}

	for _, item := range catalog {
		entry := item.(map[string]any)
		permission := entry["permission"].(map[string]any)
		if permission["scope"] != nil {
			t.Fatal("permission catalog still exposes a scope field")
		}

		// 可委派性来自目录：不可委派的权限（例如只允许服务写入审计事实的动作）
		// 内置角色本身持有，但不能转授给其他角色。
		wantDelegable := catalogDelegable(permission["key"].(string))
		if entry["can_delegate"] != wantDelegable {
			t.Fatalf("can_delegate(%v) = %v, catalog says %v", permission["key"], entry["can_delegate"], wantDelegable)
		}
	}

	// 全局角色名唯一：与内置角色同名、与已有角色同名都必须冲突。
	admin.code("POST", "/api/v1/iam/roles", map[string]any{"name": "超级管理员", "permissions": []string{}}, 409, "iam.role_name_taken")
	roleID := admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": "审计员", "permissions": []string{"iam.audit.read"}}, 201)["id"].(string)
	admin.code("POST", "/api/v1/iam/roles", map[string]any{"name": "审计员", "permissions": []string{}}, 409, "iam.role_name_taken")

	filteredRoles := admin.request("GET", "/api/v1/iam/roles?q="+url.QueryEscape("审计员")+"&limit=1", nil, 200)
	filteredItems := filteredRoles["items"].([]any)
	if filteredRoles["total"] != float64(1) || len(filteredItems) != 1 || filteredItems[0].(map[string]any)["id"] != roleID {
		t.Fatalf("unexpected filtered role page: %v", filteredRoles)
	}

	noRoles := admin.request("GET", "/api/v1/iam/roles?q="+url.QueryEscape("%"), nil, 200)
	if noRoles["total"] != float64(0) || len(noRoles["items"].([]any)) != 0 {
		t.Fatalf("percent must match literally: %v", noRoles)
	}

	// 创建用户并在同一事务内授予角色。
	memberPassword := "isolated member password"
	memberID := admin.request("POST", "/api/v1/iam/users", map[string]any{"username": f.member, "display_name": "审计用户", "password": memberPassword, "role_ids": []string{roleID}}, 201)["id"].(string)
	user := admin.request("GET", "/api/v1/iam/users/"+memberID, nil, 200)
	if _, err := time.Parse(time.RFC3339Nano, fmt.Sprint(user["created_at"])); err != nil {
		t.Fatal("user creation date is missing or invalid")
	}
	roleMatches := admin.request("GET", "/api/v1/iam/users?role_id="+roleID+"&status=active", nil, 200)
	if roleMatches["total"] != float64(1) {
		t.Fatalf("unexpected role filter count: %v", roleMatches["total"])
	}
	disabledMatches := admin.request("GET", "/api/v1/iam/users?role_id="+roleID+"&status=disabled", nil, 200)
	if disabledMatches["total"] != float64(0) {
		t.Fatalf("unexpected status filter count: %v", disabledMatches["total"])
	}
	customRoles := admin.request("GET", "/api/v1/iam/roles?type=custom", nil, 200)["items"].([]any)
	for _, item := range customRoles {
		if item.(map[string]any)["builtin"] != false {
			t.Fatal("custom roles filter returned a built-in role")
		}
	}
	if user["username"] != f.member || user["configured"] != false || len(user["roles"].([]any)) != 1 {
		t.Fatalf("unexpected user projection %v", user)
	}

	// 角色仍被持有：删除必须返回专门的冲突码。
	admin.code("DELETE", "/api/v1/iam/roles/"+roleID, nil, 409, "iam.role_in_use")

	// PUT /users/:id/roles 生效后，成员自身 /me 的权限随之变化。
	member := newAPIClient(t, public.URL, public.URL)
	member.login(f.member, memberPassword)
	if got := member.request("GET", "/api/v1/iam/me", nil, 200)["permissions"].([]any); !slices.Equal(got, []any{"console.context.read", "iam.audit.read", "ingest.input.read", "ingest.parsing_rule.read"}) {
		t.Fatalf("member permissions = %v", got)
	}
	member.request("GET", "/api/v1/iam/audit-events", nil, 200)
	member.request("GET", "/api/v1/iam/users", nil, 403)
	member.request("GET", "/api/v1/iam/roles?q="+url.QueryEscape("审计员"), nil, 403)

	// 抽屉里的「保存」正是这条路径：给已存在用户追加角色，列表行必须立刻反映。
	admin.request("PUT", "/api/v1/iam/users/"+memberID+"/roles", map[string]any{"role_ids": []string{roleID}}, 204)
	granted := admin.request("GET", "/api/v1/iam/users?q="+f.member, nil, 200)["items"].([]any)[0].(map[string]any)
	grantedRoles := granted["roles"].([]any)
	if len(grantedRoles) != 1 || grantedRoles[0].(map[string]any)["name"] != "审计员" {
		t.Fatalf("user list roles after assignment = %v", grantedRoles)
	}

	admin.request("PUT", "/api/v1/iam/users/"+memberID+"/roles", map[string]any{"role_ids": []string{}}, 204)
	if got := member.request("GET", "/api/v1/iam/me", nil, 200); !slices.Equal(got["permissions"].([]any), []any{"console.context.read", "ingest.input.read", "ingest.parsing_rule.read"}) || len(got["roles"].([]any)) != 0 {
		t.Fatalf("member grants survived role removal: %v", got)
	}
	member.request("GET", "/api/v1/iam/audit-events", nil, 403)

	// 角色不再被持有后可以删除，且版本正确时才允许。
	admin.request("DELETE", "/api/v1/iam/roles/"+roleID, nil, 204)

	// 列表投影包含角色与总数，搜索按用户名、显示名或邮箱模糊匹配。
	list := admin.request("GET", "/api/v1/iam/users?q="+f.member, nil, 200)
	if list["total"] != float64(1) {
		t.Fatalf("user search total = %v", list["total"])
	}

	row := list["items"].([]any)[0].(map[string]any)
	if row["id"] != memberID || row["roles"] == nil || row["auth_epoch"] == "" {
		t.Fatalf("unexpected user list row %v", row)
	}

	// 这两个字段集合是前端消费的契约：缺一项或多一项都要在测试里暴露出来。
	for _, key := range []string{"items", "total", "limit", "offset"} {
		if _, exists := list[key]; !exists {
			t.Fatalf("user list is missing %s: %v", key, list)
		}
	}

	for _, key := range []string{"id", "username", "display_name", "email", "status", "configured", "auth_epoch", "roles"} {
		if _, exists := row[key]; !exists {
			t.Fatalf("user row is missing %s: %v", key, row)
		}
	}

	rolePage := admin.request("GET", "/api/v1/iam/roles?limit=50", nil, 200)
	for _, key := range []string{"items", "total", "limit", "offset"} {
		if _, exists := rolePage[key]; !exists {
			t.Fatalf("role list is missing %s: %v", key, rolePage)
		}
	}

	roleItems := rolePage["items"].([]any)
	if len(roleItems) == 0 {
		t.Fatal("role list is empty; the contract assertions below would not run")
	}

	firstRole := roleItems[0].(map[string]any)
	for _, key := range []string{"id", "name", "description", "builtin", "permissions", "user_count"} {
		if _, exists := firstRole[key]; !exists {
			t.Fatalf("role row is missing %s: %v", key, firstRole)
		}
	}

	// 删除普通用户不影响调用者会话。
	admin.request("DELETE", "/api/v1/iam/users/"+memberID, nil, 204)
	admin.request("GET", "/api/v1/iam/users/"+memberID, nil, 404)
	admin.request("GET", "/api/v1/iam/me", nil, 200)

	// 服务间授权只接收 action；返回固定 platform 范围。
	request, _ := http.NewRequest("GET", public.URL, nil)
	cookieHeader := ""
	for _, cookie := range admin.client.Jar.Cookies(request.URL) {
		if cookieHeader != "" {
			cookieHeader += "; "
		}

		cookieHeader += cookie.Name + "=" + cookie.Value
	}

	call := func(input map[string]any, want int) {
		t.Helper()
		body, _ := json.Marshal(input)
		req, _ := http.NewRequest("POST", public.URL+"/api/v1/iam/authorize", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+credential)
		req.Header.Set("Content-Type", "application/json")
		response, err := public.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}

		defer response.Body.Close()

		if len(response.Cookies()) != 0 {
			t.Fatal("service authorization must not set browser cookies")
		}

		if response.StatusCode != want {
			t.Fatalf("service authorization expected %d, got %d", want, response.StatusCode)
		}
	}

	base := map[string]any{"cookie": cookieHeader, "method": "GET", "path": "/api/v1/console/context", "action": "iam.users.read", "origin": public.URL, "csrf_token": admin.csrf}
	call(base, 200)
	withScope := map[string]any{}
	for key, value := range base {
		withScope[key] = value
	}

	withScope["org_id"] = uuid.NewString()
	call(withScope, 400)
	withoutCookie := map[string]any{}
	for key, value := range base {
		withoutCookie[key] = value
	}

	withoutCookie["cookie"] = ""
	call(withoutCookie, 401)

	// 可信服务转交的写请求仍须通过 Origin 和 CSRF 校验。
	write := map[string]any{}
	for key, value := range base {
		write[key] = value
	}

	write["method"], write["csrf_token"] = "POST", "invalid"
	call(write, 403)

	// 服务凭证不能代替用户会话访问用户 API，也不能以用户 Cookie 代替服务凭证。
	req, _ := http.NewRequest("GET", public.URL+"/api/v1/iam/me", nil)
	req.Header.Set("Authorization", "Bearer "+credential)
	response, err := public.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != 401 {
		t.Fatal("service credential authenticated a user route")
	}

	req, _ = http.NewRequest("POST", public.URL+"/api/v1/iam/authorize", bytes.NewReader([]byte(`{"action":"iam.users.read","method":"GET","path":"/","cookie":"x"}`)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", cookieHeader)
	response, err = public.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != 403 {
		t.Fatal("user cookie crossed the service authentication boundary")
	}

	// 组织路由与旧的授权入口都不再存在。
	for _, gone := range []string{"/api/v1/iam/organizations", "/api/v1/iam/orgs/" + uuid.NewString() + "/users", "/api/v1/iam/me/sessions", "/internal/v1/iam/authorize"} {
		admin.request("GET", gone, nil, 404)
	}

	// 审计列表的字段是前端消费的契约：时间字段必须叫 occurred_at，且没有范围维度。
	audit := admin.request("GET", "/api/v1/iam/audit-events?limit=50", nil, 200)
	items := audit["items"].([]any)
	if len(items) == 0 {
		t.Fatal("audit list is empty; the contract assertions below would not run")
	}

	for _, item := range items {
		row := item.(map[string]any)
		if _, exists := row["org_id"]; exists {
			t.Fatal("audit event still exposes org_id")
		}

		if _, exists := row["time"]; exists {
			t.Fatal("audit event renamed occurred_at to time")
		}

		if _, err := time.Parse(time.RFC3339Nano, row["occurred_at"].(string)); err != nil {
			t.Fatalf("audit occurred_at is not RFC3339: %v", err)
		}

		for _, key := range []string{"id", "occurred_at", "actor_type", "actor_name", "action", "target_type", "target_id", "outcome", "reason_code", "request_id", "metadata"} {
			if _, exists := row[key]; !exists {
				t.Fatalf("audit event is missing %s: %v", key, row)
			}
		}
	}

	var orgColumns int
	if err := f.server.Service.Store.Pool.QueryRow(context.Background(), "SELECT count(*) FROM information_schema.columns WHERE table_schema='iam' AND table_name='audit_events' AND column_name LIKE '%org%'").Scan(&orgColumns); err != nil {
		t.Fatal(err)
	}

	if orgColumns != 0 {
		t.Fatalf("audit_events still has %d organization columns", orgColumns)
	}

	admin.request("POST", "/api/v1/iam/auth/logout", nil, 204)
	admin.request("GET", "/api/v1/iam/me", nil, 401)
	t.Log(fmt.Sprintf("flat accounts, builtin protections, role conflicts and internal authorization verified for %s", f.admin))
}

// TestDelegationLimitsAndPreview 固定委派上限：只能授予自己持有且 delegable 的权限。
func TestDelegationLimitsAndPreview(t *testing.T) {
	f := newFixture(t, nil)
	admin := newAPIClient(t, f.public.URL, f.public.URL)
	admin.login(f.admin, f.initial)
	admin.login(f.admin, f.password)

	readRole := admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": "用户只读", "permissions": []string{"iam.users.read"}}, 201)["id"].(string)
	auditRole := admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": "审计员", "permissions": []string{"iam.audit.read"}}, 201)["id"].(string)
	delegatorRole := admin.request("POST", "/api/v1/iam/roles", map[string]any{"name": "用户管理员", "permissions": []string{"iam.users.read", "iam.users.manage", "iam.users.roles"}}, 201)["id"].(string)

	delegatorPassword := "delegated manager password"
	delegatorUsername := "delegate" + uuid.NewString()[:6]
	delegatorID := admin.request("POST", "/api/v1/iam/users", map[string]any{"username": delegatorUsername, "display_name": "委派管理员", "password": delegatorPassword, "role_ids": []string{delegatorRole}}, 201)["id"].(string)

	delegator := newAPIClient(t, f.public.URL, f.public.URL)
	delegator.login(delegatorUsername, delegatorPassword)
	// 没有 iam.roles.manage，不能创建或修改角色。
	delegator.request("POST", "/api/v1/iam/roles", map[string]any{"name": "偷建角色", "permissions": []string{"iam.users.read"}}, 403)
	delegator.request("PUT", "/api/v1/iam/roles/"+delegatorRole+"/permissions", map[string]any{"permissions": []string{"iam.users.read"}}, 403)

	// 可以授予自己持有的只读角色，但不能授予未持有的审计角色。
	memberPassword := "delegated member password"
	delegator.request("POST", "/api/v1/iam/users", map[string]any{"username": "sub" + uuid.NewString()[:8], "display_name": "下属用户", "password": memberPassword, "role_ids": []string{auditRole}}, 403)
	memberUsername := "sub" + uuid.NewString()[:8]
	delegator.request("POST", "/api/v1/iam/users", map[string]any{"username": memberUsername, "display_name": "下属用户", "password": memberPassword, "role_ids": []string{readRole}}, 201)

	// 不能把自己的账号提升到内置超级管理员角色。
	builtin := admin.builtinRole()
	delegator.request("PUT", "/api/v1/iam/users/"+delegatorID+"/roles", map[string]any{"role_ids": []string{builtin["id"].(string)}}, 403)

	// 预览与写入共享委派边界，且不落库。
	if got := delegator.request("GET", "/api/v1/iam/me", nil, 200)["permissions"].([]any); !slices.Equal(got, []any{"console.context.read", "iam.users.manage", "iam.users.read", "iam.users.roles", "ingest.input.read", "ingest.parsing_rule.read"}) {
		t.Fatalf("delegator permissions = %v", got)
	}

	sub := newAPIClient(t, f.public.URL, f.public.URL)
	sub.login(memberUsername, memberPassword)
	if got := sub.request("GET", "/api/v1/iam/me", nil, 200)["permissions"].([]any); !slices.Equal(got, []any{"console.context.read", "iam.users.read", "ingest.input.read", "ingest.parsing_rule.read"}) {
		t.Fatalf("subordinate permissions = %v", got)
	}
	sub.request("GET", "/api/v1/iam/users", nil, 200)
	sub.request("GET", "/api/v1/iam/audit-events", nil, 403)
}

// assertCatalogPermissions 断言给定权限集合与权限目录完全一致。
// 用目录而不是固定数字：新增权限点时，内置角色必须自动包含它。
func assertCatalogPermissions(t *testing.T, actual []any) {
	t.Helper()

	catalog := authorization.Catalog()
	expected := make(map[string]bool, len(catalog))
	for _, permission := range catalog {
		expected[permission.Key] = true
	}

	seen := make(map[string]bool, len(actual))
	for _, item := range actual {
		key, ok := item.(string)
		if !ok {
			t.Fatalf("permission entry is not a key: %v", item)
		}
		if !expected[key] {
			t.Fatalf("permission %q is not in the catalog", key)
		}
		seen[key] = true
	}

	for key := range expected {
		if !seen[key] {
			t.Fatalf("catalog permission %q is missing from the builtin role: %v", key, actual)
		}
	}
}

// catalogDelegable 返回权限在目录里是否可委派。
func catalogDelegable(key string) bool {
	for _, permission := range authorization.Catalog() {
		if permission.Key == key {
			return permission.Delegable
		}
	}

	return false
}
