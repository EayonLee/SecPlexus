//go:build integration

package repository_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/repository"
	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/testutil"
)

// 数据库只允许一个配置托管账号；内置角色也必须是唯一的。
func TestConfiguredAdministratorAndBuiltinRoleAreUnique(t *testing.T) {
	store := testutil.Database(t)
	ctx := context.Background()
	if err := store.InitializeAdministrator(ctx, "admin", "first configured password"); err != nil {
		t.Fatal(err)
	}
	if err := repository.InsertUser(ctx, store.DB, uuid.New(), "regular", "regular", "Regular", "", true); err == nil {
		t.Fatal("database permitted a second configured administrator")
	}
	var configured []string
	rows, err := store.Pool.Query(ctx, `SELECT username_normalized FROM iam.users WHERE configured`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var username string
		if err = rows.Scan(&username); err != nil {
			t.Fatal(err)
		}
		configured = append(configured, username)
	}
	if err = rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(configured) != 1 || configured[0] != "admin" {
		t.Fatalf("unexpected configured identities: %v", configured)
	}

	var builtin int
	if err := store.Pool.QueryRow(ctx, `SELECT count(*) FROM iam.roles WHERE builtin`).Scan(&builtin); err != nil {
		t.Fatal(err)
	}
	if builtin != 1 {
		t.Fatalf("builtin roles = %d, want 1", builtin)
	}
	if _, err := store.Pool.Exec(ctx, `INSERT INTO iam.roles(id,name,builtin) VALUES($1,'第二个内置角色',true)`, uuid.New()); err == nil {
		t.Fatal("database permitted a second builtin role")
	}
}

func TestStartupDoesNotChangeAdministratorCredentialsOrClaimAccounts(t *testing.T) {
	store := testutil.Database(t)
	ctx := context.Background()
	var permissionsBefore time.Time
	if err := store.Pool.QueryRow(ctx, "SELECT max(updated_at) FROM iam.permissions").Scan(&permissionsBefore); err != nil {
		t.Fatal(err)
	}
	regularID := uuid.New()
	if err := repository.InsertUser(ctx, store.DB, regularID, "regular", "regular", "Regular", "", false); err != nil {
		t.Fatal(err)
	}
	if err := store.InitializeAdministrator(ctx, "regular", "initial setup password"); err == nil {
		t.Fatal("first initialization took over an existing account")
	}
	if err := store.InitializeAdministrator(ctx, "admin", "initial setup password"); err != nil {
		t.Fatal(err)
	}
	before, err := repository.GetLoginUser(ctx, store.DB, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InitializeAdministrator(ctx, "admin", "different startup password"); err != nil {
		t.Fatal(err)
	}
	var permissionsAfter time.Time
	if err := store.Pool.QueryRow(ctx, "SELECT max(updated_at) FROM iam.permissions").Scan(&permissionsAfter); err != nil {
		t.Fatal(err)
	}
	if !permissionsAfter.Equal(permissionsBefore) {
		t.Fatal("administrator initialization changed the permission catalog")
	}
	if err := store.InitializeAdministrator(ctx, "regular", "different startup password"); err != nil {
		t.Fatal(err)
	}
	after, err := repository.GetLoginUser(ctx, store.DB, "admin")
	if err != nil {
		t.Fatal(err)
	}
	if before.ID != after.ID || before.PasswordHash != after.PasswordHash || before.AuthEpoch != after.AuthEpoch {
		t.Fatal("repeated initialization or conflicting maintenance changed the administrator")
	}
}
