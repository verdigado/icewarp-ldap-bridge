package main

import (
	"os"
	"slices"
	"testing"
)

// TestServiceAccounts covers the LDAP_SERVICE_ACCOUNTS defaulting rules: unset
// falls back to the backend's admin, an explicit empty value means nobody.
func TestServiceAccounts(t *testing.T) {
	for name, tc := range map[string]struct {
		value     *string
		useMemory bool
		want      []string
	}{
		"unset, icewarp":       {nil, false, []string{"bridge@example.org"}},
		"unset, memory":        {nil, true, []string{"admin"}},
		"empty, icewarp":       {ptr(""), false, nil},
		"empty, memory":        {ptr(""), true, nil},
		"blank":                {ptr("  "), false, nil},
		"explicit list":        {ptr("keycloak,sync@example.org"), false, []string{"keycloak", "sync@example.org"}},
		"explicit list memory": {ptr("keycloak"), true, []string{"keycloak"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("ICEWARP_ADMIN_EMAIL", "bridge@example.org")
			// t.Setenv registers the restore; Unsetenv then covers the unset case.
			t.Setenv("LDAP_SERVICE_ACCOUNTS", "")
			if tc.value == nil {
				os.Unsetenv("LDAP_SERVICE_ACCOUNTS")
			} else {
				os.Setenv("LDAP_SERVICE_ACCOUNTS", *tc.value)
			}
			if got := serviceAccounts(tc.useMemory); !slices.Equal(got, tc.want) {
				t.Fatalf("serviceAccounts(%v) = %q, want %q", tc.useMemory, got, tc.want)
			}
		})
	}
}

func ptr(s string) *string { return &s }
