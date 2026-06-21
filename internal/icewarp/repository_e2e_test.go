//go:build e2e

package icewarp_test

import (
	"context"
	"errors"
	"testing"

	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
)

// End-to-end test for the IceWarp users.Repository, run against the live dev
// instance. It drives the repository interface (Create/Get/List/Authenticate/
// Update/SetPassword/Delete) and checks the User<->account mapping. The
// tarpitted wrong-password path is not exercised.

func TestIceWarpRepositoryE2E(t *testing.T) {
	endpoint := env("ICEWARP_E2E_URL", "http://icewarp:80/icewarpapi/")
	adminEmail := env("ICEWARP_E2E_ADMIN_EMAIL", "admin@icewarp.local")
	adminPass := env("ICEWARP_E2E_ADMIN_PASSWORD", "IceWarpDev2026!")
	domain := env("ICEWARP_E2E_DOMAIN", "icewarp.local")

	client := icewarp.NewClient(endpoint, adminEmail, adminPass)
	repo := icewarp.NewRepository(client, domain)
	ctx := context.Background()

	const username = "e2erepo"
	const password, newPassword = "Bridge#9Probe!", "Change#9Word!"

	_ = repo.Delete(ctx, username) // start clean
	t.Cleanup(func() { _ = repo.Delete(ctx, username) })

	// Create.
	if err := repo.Create(ctx, users.User{
		Username:    username,
		DisplayName: "E2E Repo",
		GivenName:   "E2E",
		Surname:     "Repo",
		Password:    password,
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	// Get maps the account back to a User.
	got, err := repo.Get(ctx, username)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Username != username || got.GivenName != "E2E" || got.Surname != "Repo" ||
		got.Email != username+"@"+domain {
		t.Fatalf("get: unexpected user %+v", got)
	}
	if got.Password != "" {
		t.Fatal("get: password should never be returned")
	}

	// List by exact username and by prefix.
	if list, err := repo.List(ctx, users.Query{Username: username}); err != nil || len(list) != 1 {
		t.Fatalf("list by username: got %d (err %v), want 1", len(list), err)
	}
	if list, err := repo.List(ctx, users.Query{UsernamePrefix: "e2erepo"}); err != nil || !containsUser(list, username) {
		t.Fatalf("list by prefix: %s not found (err %v)", username, err)
	}

	// Authenticate with the created password.
	if err := repo.Authenticate(ctx, username, password); err != nil {
		t.Fatalf("authenticate: %v", err)
	}

	// Change password and re-authenticate.
	if err := repo.SetPassword(ctx, username, newPassword); err != nil {
		t.Fatalf("set password: %v", err)
	}
	if err := repo.Authenticate(ctx, username, newPassword); err != nil {
		t.Fatalf("authenticate after change: %v", err)
	}

	// Update a profile field.
	got.DisplayName = "E2E Renamed"
	if err := repo.Update(ctx, got); err != nil {
		t.Fatalf("update: %v", err)
	}
	if after, err := repo.Get(ctx, username); err != nil || after.DisplayName != "E2E Renamed" {
		t.Fatalf("get after update: %q (err %v)", after.DisplayName, err)
	}

	// Delete, then Get reports not found.
	if err := repo.Delete(ctx, username); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := repo.Get(ctx, username); !errors.Is(err, users.ErrNotFound) {
		t.Fatalf("get after delete: got %v, want ErrNotFound", err)
	}
}

func containsUser(list []users.User, username string) bool {
	for _, u := range list {
		if u.Username == username {
			return true
		}
	}
	return false
}
