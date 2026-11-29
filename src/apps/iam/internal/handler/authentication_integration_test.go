//go:build integration

package handler_test

import (
	"context"
	"testing"
)

// 密码确认失败不累计登录失败：否则一次输错的 sudo 确认会把账号锁在门外。
func TestReauthenticateFailureDoesNotLockAccount(t *testing.T) {
	f := newFixture(t, nil)
	admin := newAPIClient(t, f.public.URL, f.public.URL)
	admin.login(f.admin, f.initial)
	admin.login(f.admin, f.password)

	for range 3 {
		admin.request("POST", "/api/v1/iam/auth/reauthenticate", map[string]any{"password": "wrong confirmation"}, 400)
	}

	var failed int32
	if err := f.server.Service.Store.Pool.QueryRow(context.Background(),
		`SELECT c.failed_attempts FROM iam.password_credentials c JOIN iam.users u ON u.id=c.user_id WHERE u.configured`).Scan(&failed); err != nil {
		t.Fatal(err)
	}

	if failed != 0 {
		t.Fatalf("failed_attempts = %d after password confirmation, want 0", failed)
	}

	// 正确密码仍可完成确认，说明账号没有被锁。
	admin.request("POST", "/api/v1/iam/auth/reauthenticate", map[string]any{"password": f.password}, 200)
}
