// Command ldap-bridge runs the LDAP bridge server: it speaks LDAP to clients
// (e.g. Keycloak's User Federation) and delegates to a user repository.
package main

import (
	"flag"
	"log"
	"os"

	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
	"github.com/verdigado/icewarp-ldap-bridge/internal/ldapserver"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users/memory"
)

func main() {
	addr := flag.String("addr", ":3389", "address to listen on")
	useMemory := flag.Bool("use-in-memory-dummy", false, "use the in-memory dummy backend instead of IceWarp")
	flag.Parse()

	schema := ldapserver.Schema{
		BaseUserDN: getenv("LDAP_USER_BASE_DN", "ou=people,dc=icewarp,dc=local"),
	}

	srv, err := ldapserver.New(buildRepository(*useMemory), schema)
	if err != nil {
		log.Fatalf("create server: %v", err)
	}

	log.Printf("ldap-bridge listening on %s (users under %s)", *addr, schema.BaseUserDN)
	if err := srv.Run(*addr); err != nil {
		log.Fatalf("run server: %v", err)
	}
}

// buildRepository selects the backend. The default is IceWarp, configured from
// the ICEWARP_* env vars (defaulting to the dev stack). The
// --use-in-memory-dummy flag swaps in the in-memory backend with a dev admin.
func buildRepository(useMemory bool) users.Repository {
	if useMemory {
		repo := memory.New()
		seedDev(repo)
		log.Print("backend: in-memory dummy (dev admin seeded)")
		return repo
	}

	endpoint := getenv("ICEWARP_URL", "http://icewarp:80/icewarpapi/")
	domain := getenv("ICEWARP_DOMAIN", "icewarp.local")
	adminEmail := getenv("ICEWARP_ADMIN_EMAIL", "admin@"+domain)
	adminPassword := getenv("ICEWARP_ADMIN_PASSWORD", "IceWarpDev2026!")

	client := icewarp.NewClient(endpoint, adminEmail, adminPassword)
	log.Printf("backend: IceWarp (%s, domain %s)", endpoint, domain)
	return icewarp.NewRepository(client, domain)
}

// seedDev gives the in-memory backend a single admin user to bind as, so the
// bridge is usable without a real backend.
func seedDev(repo *memory.Repository) {
	repo.Seed(users.User{
		Username:    "admin",
		DisplayName: "Admin",
		Surname:     "Admin",
		Email:       "admin@icewarp.local",
		Password:    "password",
	})
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
