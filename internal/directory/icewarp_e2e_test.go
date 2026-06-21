//go:build e2e

package directory_test

import (
	"errors"
	"os"
	"testing"

	"github.com/verdigado/icewarp-ldap-bridge/internal/directory"
	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
)

// End-to-end test for the IceWarp-backed Directory, run against the live dev
// instance:
//
//	go test -tags e2e ./internal/directory/...
//
// It drives the Directory interface (Add/Search/Bind/Modify/Delete) and checks
// the LDAP<->IceWarp mapping end to end. Overridable via the same ICEWARP_E2E_*
// env vars as the client test. The tarpitted wrong-password path is not
// exercised.

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func TestIceWarpDirectoryE2E(t *testing.T) {
	endpoint := env("ICEWARP_E2E_URL", "http://icewarp:80/icewarpapi/")
	adminEmail := env("ICEWARP_E2E_ADMIN_EMAIL", "admin@icewarp.local")
	adminPass := env("ICEWARP_E2E_ADMIN_PASSWORD", "IceWarpDev2026!")
	domain := env("ICEWARP_E2E_DOMAIN", "icewarp.local")
	const baseDN = "ou=people,dc=icewarp,dc=local"

	client := icewarp.NewClient(endpoint, adminEmail, adminPass)
	dir := directory.NewIceWarp(client, directory.IceWarpConfig{
		Domain:     domain,
		UserBaseDN: baseDN,
	})

	const uid = "e2edir"
	dn := "uid=" + uid + "," + baseDN
	const password, newPassword = "Bridge#9Probe!", "Change#9Word!"

	_ = dir.Delete(dn) // start clean
	t.Cleanup(func() { _ = dir.Delete(dn) })

	// Add (createaccount + password).
	err := dir.Add(directory.Entry{DN: dn, Attributes: map[string][]string{
		"objectClass":  {"top", "person", "organizationalPerson", "inetOrgPerson"},
		"uid":          {uid},
		"cn":           {"E2E Dir"},
		"givenName":    {"E2E"},
		"sn":           {"Dir"},
		"userPassword": {password},
	}})
	if err != nil {
		t.Fatalf("add %s: %v", dn, err)
	}

	// Search (list + scope + filter + enrich) maps the account back to an entry.
	entries, err := dir.Search(baseDN, directory.ScopeWholeSubtree, "(&(objectClass=inetOrgPerson)(uid="+uid+"))")
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("search: got %d entries, want 1", len(entries))
	}
	e := entries[0]
	assertAttr(t, e, "uid", uid)
	assertAttr(t, e, "mail", uid+"@"+domain)
	assertAttr(t, e, "cn", "E2E Dir")
	assertAttr(t, e, "givenname", "E2E") // enriched from a_name
	assertAttr(t, e, "sn", "Dir")

	// Bind with the password set at creation.
	if err := dir.Bind(dn, password); err != nil {
		t.Fatalf("bind with initial password: %v", err)
	}

	// Modify: change the password and the display name.
	if err := dir.Modify(dn, []directory.Modification{
		{Op: directory.ModReplace, Attr: "userPassword", Values: []string{newPassword}},
		{Op: directory.ModReplace, Attr: "cn", Values: []string{"E2E Renamed"}},
	}); err != nil {
		t.Fatalf("modify: %v", err)
	}
	if err := dir.Bind(dn, newPassword); err != nil {
		t.Fatalf("bind with new password: %v", err)
	}
	entries, err = dir.Search(baseDN, directory.ScopeWholeSubtree, "(uid="+uid+")")
	if err != nil || len(entries) != 1 {
		t.Fatalf("re-search: got %d entries, err %v", len(entries), err)
	}
	assertAttr(t, entries[0], "cn", "E2E Renamed")

	// Delete and confirm it's gone.
	if err := dir.Delete(dn); err != nil {
		t.Fatalf("delete: %v", err)
	}
	entries, err = dir.Search(baseDN, directory.ScopeWholeSubtree, "(uid="+uid+")")
	if err != nil {
		t.Fatalf("search after delete: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("search after delete: got %d entries, want 0", len(entries))
	}

	// A missing account maps to ErrNoSuchObject on modify.
	if err := dir.Modify(dn, []directory.Modification{
		{Op: directory.ModReplace, Attr: "cn", Values: []string{"ghost"}},
	}); !errors.Is(err, directory.ErrNoSuchObject) {
		t.Fatalf("modify missing: got %v, want ErrNoSuchObject", err)
	}
}

func assertAttr(t *testing.T, e directory.Entry, attr, want string) {
	t.Helper()
	vals := e.Attributes[attr]
	if len(vals) != 1 || vals[0] != want {
		t.Fatalf("attr %q: got %v, want [%q]", attr, vals, want)
	}
}
