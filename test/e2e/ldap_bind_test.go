//go:build e2e

// Package e2e holds end-to-end tests that run against a live LDAP server.
//
// Run them against the dev stack (docker-compose up ldap) with:
//
//	go test -tags e2e ./test/e2e/...
//
// Connection details default to the local dev stack and can be overridden
// via the LDAP_URL, LDAP_ADMIN_DN and LDAP_ADMIN_PASSWORD env vars.
package e2e

import (
	"testing"

	"github.com/go-ldap/ldap/v3"
)

// TestBind exercises the most basic LDAP operation: binding (authenticating)
// to the directory. A successful bind proves the server is reachable and the
// admin credentials are valid.
func TestBind(t *testing.T) {
	cfg := loadConfig()

	conn, err := ldap.DialURL(cfg.URL)
	if err != nil {
		t.Fatalf("dial %s: %v", cfg.URL, err)
	}
	defer conn.Close()

	if err := conn.Bind(cfg.AdminDN, cfg.AdminPassword); err != nil {
		t.Fatalf("bind as %s: %v", cfg.AdminDN, err)
	}
}
