//go:build integration

package handler_test

import (
	"errors"
	"testing"

	"github.com/EayonLee/SecPlexus/src/apps/iam/internal/config"
	"github.com/EayonLee/SecPlexus/src/packages/go/iamclient"
)

func TestServiceActionCheckUsesCredentialGrants(t *testing.T) {
	f := newFixture(t, func(cfg *config.Config) {
		cl := cfg.ServiceClients["console"]
		cl.Actions = []string{iamclient.PermissionIAMPermissionsRead, iamclient.PermissionIAMAuditWrite}
		cfg.ServiceClients["console"] = cl
	})
	client, err := iamclient.New(f.public.URL, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if err = client.ValidateActions(t.Context(), iamclient.PermissionConsoleContextRead); !errors.Is(err, iamclient.ErrServicePermissions) {
		t.Fatalf("unexpected action check: %v", err)
	}
	if err = client.ValidateActions(t.Context(), iamclient.PermissionIAMAuditWrite); err != nil {
		t.Fatal(err)
	}
}

func TestServicePreflightRequiresPermissionToReadCatalog(t *testing.T) {
	f := newFixture(t, func(cfg *config.Config) {
		cl := cfg.ServiceClients["console"]
		cl.Actions = []string{iamclient.PermissionConsoleContextRead, iamclient.PermissionIAMAuditWrite}
		cfg.ServiceClients["console"] = cl
	})
	client, err := iamclient.New(f.public.URL, f.credential)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	err = client.ValidateActions(t.Context(), iamclient.PermissionConsoleContextRead)
	var refusal *iamclient.Error
	if !errors.As(err, &refusal) || refusal.Status != 403 || !errors.Is(err, iamclient.ErrServicePermissions) {
		t.Fatalf("expected a permanent catalog authorization failure, got %v", err)
	}
}
