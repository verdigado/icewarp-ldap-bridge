// Command ldap-bridge runs the LDAP bridge server: it speaks LDAP to clients
// (e.g. Keycloak's User Federation) and delegates to a directory backend.
package main

import (
	"flag"
	"log"
	"os"

	"github.com/verdigado/icewarp-ldap-bridge/internal/directory"
	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
	"github.com/verdigado/icewarp-ldap-bridge/internal/ldapserver"
)

func main() {
	addr := flag.String("addr", ":3389", "address to listen on")
	useMemory := flag.Bool("use-in-memory-dummy", false, "use the in-memory dummy directory backend instead of IceWarp")
	flag.Parse()

	dir := buildDirectory(*useMemory)

	srv, err := ldapserver.New(dir)
	if err != nil {
		log.Fatalf("create server: %v", err)
	}

	log.Printf("ldap-bridge listening on %s", *addr)
	if err := srv.Run(*addr); err != nil {
		log.Fatalf("run server: %v", err)
	}
}

// buildDirectory selects the backend. The default is the IceWarp REST backend,
// configured from the ICEWARP_* / LDAP_USER_BASE_DN env vars (defaulting to the
// dev stack). The -memory flag swaps in the in-memory backend with dev fixtures.
func buildDirectory(useMemory bool) directory.Directory {
	if useMemory {
		mem := directory.NewMemory()
		seedDev(mem)
		log.Print("backend: in-memory (dev fixtures seeded)")
		return mem
	}

	endpoint := getenv("ICEWARP_URL", "http://icewarp:80/icewarpapi/")
	domain := getenv("ICEWARP_DOMAIN", "icewarp.local")
	adminEmail := getenv("ICEWARP_ADMIN_EMAIL", "admin@"+domain)
	adminPassword := getenv("ICEWARP_ADMIN_PASSWORD", "IceWarpDev2026!")
	userBaseDN := getenv("LDAP_USER_BASE_DN", "ou=people,dc=icewarp,dc=local")

	client := icewarp.NewClient(endpoint, adminEmail, adminPassword)
	log.Printf("backend: IceWarp (%s, domain %s)", endpoint, domain)
	return directory.NewIceWarp(client, directory.IceWarpConfig{
		Domain:     domain,
		UserBaseDN: userBaseDN,
	})
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// seedDev pre-populates the in-memory backend with the dev fixtures (the org
// tree, an admin account) so the bridge is usable before the real backend
// exists. It goes away once the IceWarp backend lands.
func seedDev(dir *directory.Memory) {
	const base = "dc=icewarp,dc=local"

	dir.Seed(directory.Entry{DN: base, Attributes: map[string][]string{
		"objectClass": {"top", "dcObject", "organization"},
		"dc":          {"icewarp"},
		"o":           {"IceWarp LDAP Bridge"},
	}})
	dir.Seed(directory.Entry{DN: "uid=admin," + base, Attributes: map[string][]string{
		"objectClass":  {"top", "person", "inetOrgPerson"},
		"uid":          {"admin"},
		"cn":           {"admin"},
		"sn":           {"admin"},
		"userPassword": {"password"},
	}})
	dir.Seed(directory.Entry{DN: "ou=people," + base, Attributes: map[string][]string{
		"objectClass": {"organizationalUnit"},
		"ou":          {"people"},
	}})
	dir.Seed(directory.Entry{DN: "ou=groups," + base, Attributes: map[string][]string{
		"objectClass": {"organizationalUnit"},
		"ou":          {"groups"},
	}})
}
