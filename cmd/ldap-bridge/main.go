// Command ldap-bridge runs the LDAP bridge server: it speaks LDAP to clients
// (e.g. Keycloak's User Federation) and delegates to a directory backend.
package main

import (
	"flag"
	"log"

	"github.com/verdigado/icewarp-ldap-bridge/internal/directory"
	"github.com/verdigado/icewarp-ldap-bridge/internal/ldapserver"
)

func main() {
	addr := flag.String("addr", ":3389", "address to listen on")
	flag.Parse()

	// The backend is the only piece that will change: today an in-memory
	// directory, later one backed by the IceWarp REST API. Swapping it is the
	// only edit needed here.
	dir := directory.NewMemory()
	seedDev(dir)

	srv, err := ldapserver.New(dir)
	if err != nil {
		log.Fatalf("create server: %v", err)
	}

	log.Printf("ldap-bridge listening on %s", *addr)
	if err := srv.Run(*addr); err != nil {
		log.Fatalf("run server: %v", err)
	}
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
