// Command ldap-bridge runs the LDAP bridge server: it speaks LDAP to clients
// (e.g. Keycloak's User Federation) and delegates to a user repository.
package main

import (
	"flag"
	"log/slog"
	"os"
	"strings"

	"github.com/verdigado/icewarp-ldap-bridge/internal/icewarp"
	"github.com/verdigado/icewarp-ldap-bridge/internal/ldapserver"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users"
	"github.com/verdigado/icewarp-ldap-bridge/internal/users/memory"
)

func main() {
	addr := flag.String("addr", ":3389", "address to listen on")
	useMemory := flag.Bool("use-in-memory-dummy", false, "use the in-memory dummy backend instead of IceWarp")
	flag.Parse()

	logger := newLogger(getenv("LOG_LEVEL", "info"))

	schema := ldapserver.Schema{
		BaseUserDN: getenv("LDAP_USER_BASE_DN", "ou=people,dc=icewarp,dc=local"),
	}

	srv, err := ldapserver.New(buildRepository(*useMemory, logger), schema, logger)
	if err != nil {
		logger.Error("create server", "err", err)
		os.Exit(1)
	}

	logger.Info("ldap-bridge listening", "addr", *addr, "base_dn", schema.BaseUserDN)
	if err := srv.Run(*addr); err != nil {
		logger.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

// buildRepository selects the backend. The default is IceWarp, configured from
// the ICEWARP_* env vars (defaulting to the dev stack). The
// --use-in-memory-dummy flag swaps in the in-memory backend with a dev admin.
func buildRepository(useMemory bool, logger *slog.Logger) users.Repository {
	if useMemory {
		repo := memory.New()
		seedDev(repo)
		logger.Info("backend: in-memory dummy (dev admin seeded)")
		return repo
	}

	endpoint := getenv("ICEWARP_URL", "http://icewarp:80/icewarpapi/")
	domain := getenv("ICEWARP_DOMAIN", "icewarp.local")
	adminEmail := getenv("ICEWARP_ADMIN_EMAIL", "admin@"+domain)
	adminPassword := getenv("ICEWARP_ADMIN_PASSWORD", "IceWarpDev2026!")

	opts := []icewarp.Option{icewarp.WithLogger(logger)}
	if dir := introspectDir(); dir != "" {
		opts = append(opts, icewarp.WithIntrospection(dir))
		logger.Info("icewarp introspection enabled", "dir", dir)
	}
	client := icewarp.NewClient(endpoint, adminEmail, adminPassword, opts...)
	logger.Info("backend: IceWarp", "url", endpoint, "domain", domain)
	return icewarp.NewRepository(client, domain)
}

// seedDev gives the in-memory backend a single admin user to bind as, so the
// bridge is usable without a real backend.
func seedDev(repo *memory.Repository) {
	repo.Seed(users.User{
		Username:    "admin",
		DisplayName: "Admin",
		LastName:    "Admin",
		Email:       "admin@icewarp.local",
		Password:    "password",
	})
}

// newLogger builds a text logger at the given level (debug|info|warn|error).
func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
}

// introspectDir reads INTROSPECT_ICEWARP: unset or a falsy value (0/false/no/
// off) disables IceWarp request/response body dumps; a truthy value (1/true/
// yes/on) uses a default folder; any other value is the target directory.
func introspectDir() string {
	switch v := os.Getenv("INTROSPECT_ICEWARP"); strings.ToLower(v) {
	case "", "0", "false", "no", "off":
		return ""
	case "1", "true", "yes", "on":
		return "icewarp-introspect"
	default:
		return v
	}
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
