# IceWarp LDAP Bridge

Bridges Keycloak's LDAP User Federation to the IceWarp admin RPC API, so Keycloak
can use IceWarp as its identity source. The bridge speaks LDAP to clients
(bind/search/add/modify/delete) and translates each request into IceWarp account
operations.

## Setup

`cmd/ldap-bridge` is the server. By default it uses the **IceWarp** backend
(talking to the IceWarp admin RPC API); `--use-in-memory-dummy` swaps in an
in-memory backend seeded with a dev admin, for running without a live IceWarp.

```bash
go build -o bin/ldap-bridge ./cmd/ldap-bridge
./bin/ldap-bridge                                # IceWarp backend, listens on :3389

# or run directly
go run ./cmd/ldap-bridge --use-in-memory-dummy   # in-memory dummy backend
go run ./cmd/ldap-bridge -addr :3391             # custom listen address
```

`scripts/run-bridge.sh` wraps this: it loads `.env`, prints the effective
(non-secret) config, and starts the bridge.

### Configuration

The IceWarp backend is configured via environment variables (defaults target the
dev stack):

| Variable                 | Default                         | Notes                                                              |
| ------------------------ | ------------------------------- | ------------------------------------------------------------------ |
| `ICEWARP_URL`            | `http://icewarp:80/icewarpapi/` | admin RPC endpoint                                                 |
| `ICEWARP_DOMAIN`         | `icewarp.local`                 | mail domain                                                        |
| `ICEWARP_ADMIN_EMAIL`    | `admin@<ICEWARP_DOMAIN>`        | service account; must be an IceWarp **admin**                      |
| `ICEWARP_ADMIN_PASSWORD` | `IceWarpDev2026!`               |                                                                    |
| `LDAP_USER_BASE_DN`      | `ou=people,dc=icewarp,dc=local` | DN users are exposed under                                         |
| `LOG_LEVEL`              | `info`                          | `debug` \| `info` \| `warn` \| `error`                             |
| `INTROSPECT_ICEWARP`     | *(off)*                         | a dir (or truthy) dumps raw IceWarp request/response bodies to disk |

Logging is `log/slog` to stderr. At `debug` the server logs one line per incoming
LDAP request and one per outgoing IceWarp RPC call.

### Attribute mapping

The bridge serves a fixed, **users-only** schema (no groups, no container
entries): each account is one entry at `uid=<username>,<LDAP_USER_BASE_DN>` (e.g.
`uid=jdoe,ou=people,dc=icewarp,dc=local`) with objectClasses `top`, `person`,
`organizationalPerson`, `inetOrgPerson`. The `uid` RDN is the key — on the IceWarp
backend it is the mailbox local part.

Each entry carries these attributes (lower-cased on the wire). The name parts come
from the IceWarp `a_vcard` contact card and are **read/write** — in Keycloak, add
a *User Attribute LDAP mapper* for whichever you want; the rest are ignored.
Optional attributes appear only when the source field is non-empty.

| LDAP attribute        | IceWarp source                | notes                                       |
| --------------------- | ----------------------------- | ------------------------------------------- |
| `uid`                 | mailbox local part            | username; the RDN                           |
| `cn`                  | card `fileas` (→ `u_name`)    | display name; mandatory                     |
| `givenName`           | card `firstname`              | first name                                  |
| `sn`                  | card `lastname`               | last name                                   |
| `initials`            | card `middlename`             | middle name (optional)                      |
| `displayName`         | card `nickname`               | nickname (optional)                         |
| `generationQualifier` | card `suffix`                 | name suffix, e.g. Jr/III (optional)         |
| `personalTitle`       | card `title`                  | honorific, e.g. Herr/Dr (optional)          |
| `mail`                | primary address               | **rejected on modify** (rename unsupported) |
| `userPassword`        | `getauthtoken` / `setaccountpassword` | write-only (bind / password set)    |
| `entryUUID`           | derived from username         | stable federation link                      |

The standard LDAP attribute names are a convention, not enforced — rename them in
`ldapserver` if your Keycloak mappers expect different ones.

**Operations:** bind (validate a password by binding as the user's DN), search
(RFC 4515 filters — boolean, equality, presence, substring — post-filtered in Go),
add/modify/delete, and a Root DSE advertising paged results. ModifyDN/rename and
Compare are not supported (the underlying `gldap` server has no routes for them).

See [docs/keycloak.md](docs/keycloak.md) for Keycloak-specific federation notes
(sync modes, the missing create/modify timestamps).

## Development

Local dev stack via Docker Compose: Postgres, Keycloak, IceWarp, and OpenLDAP.

1. Copy the env template:

   ```bash
   cp .env.example .env
   ```

2. Set `ICEWARP_IMAGE` in `.env` to the official IceWarp Server image (licensed
   product — the placeholder default will not pull).

3. Start the stack:

   ```bash
   docker compose up -d
   ```

### Services

| Service  | URL / Port            | Credentials                               |
| -------- | --------------------- | ----------------------------------------- |
| Keycloak | http://localhost:8080 | admin / password                          |
| IceWarp  | http://localhost:8081 | —                                         |
| Postgres | localhost:5432        | postgres / password                       |
| OpenLDAP | localhost:1389        | uid=admin,dc=icewarp,dc=local / password  |

OpenLDAP is seeded on first start from `docker/ldap/ldifs/` with a small org tree
(`ou=people`, `ou=groups`) and two test users (`jdoe`, `asmith`, both with
password `password`) using the stock LDAP schema. Keycloak stores its data in the
`keycloak` database, created automatically on first Postgres start.

### Devcontainer

A VS Code devcontainer is committed at `.devcontainer/devcontainer.json`. It adds
a `devcontainer` service to the same compose project (via
`docker-compose.devcontainer.yaml`) and ships Go plus the Claude Code CLI, so you
can develop the bridge inside the stack. "Reopen in Container" brings up the other
services automatically.

Inside the container, reach the services by name on their **container** ports, not
`localhost`:

| Service  | From the devcontainer  | From the host         |
| -------- | ---------------------- | --------------------- |
| Keycloak | `http://keycloak:8080` | http://localhost:8080 |
| IceWarp  | `http://icewarp:80`    | http://localhost:8081 |
| Postgres | `postgres:5432`        | localhost:5432        |

### Keycloak realm

A `dev` realm is committed at `docker/keycloak/realms/dev-realm.json` and is
imported automatically the first time the stack starts (`start-dev
--import-realm`). On later starts the realm already exists in the database, so the
import is skipped and your admin-console changes are kept.

The realms directory is mounted into the container at
`/opt/keycloak/data/import`. After changing the realm in the admin console, export
it to persist the change back into the repo (`--users skip` leaves user accounts
out):

```bash
docker compose run --rm keycloak export \
  --dir /opt/keycloak/data/import --realm dev --users skip
```

This runs the export in a throwaway container against the same database, so it
doesn't collide with the running server (`exec` into the live container fails on
the management port). The file lands in `docker/keycloak/realms/dev-realm.json`.

To re-import an updated export, delete the realm first (or reset the Keycloak
database) — startup import never overwrites an existing realm.

### Tests

End-to-end tests live in `test/e2e/` and run against a live LDAP server. They are
gated behind the `e2e` build tag, so plain `go test ./...` skips them.

Start a server, then run the suite via the wrapper:

```bash
docker compose up -d ldap            # or: go run ./cmd/ldap-bridge
scripts/e2e-test.sh                 # whole suite
scripts/e2e-test.sh -run TestBind   # a single test (extra args pass through)
```

They default to the dev stack (real OpenLDAP) and read `LDAP_E2E_*` overrides from
`.env`; see `test/e2e/config_test.go` for the variables.

Because all LDAP behaviour lives in the server, the **same suite runs against the
bridge with either backend** — point `LDAP_E2E_URL` at the running bridge. The
bind account must be a user DN under the base DN (`uid=admin,ou=people,…`, not at
the root):

```bash
# against the bridge using the in-memory backend (seeded admin / "password")
go run ./cmd/ldap-bridge --use-in-memory-dummy &
LDAP_E2E_URL=ldap://localhost:3389 \
  LDAP_E2E_ADMIN_DN=uid=admin,ou=people,dc=icewarp,dc=local \
  LDAP_E2E_ADMIN_PASSWORD=password \
  go test -tags e2e -count=1 ./test/e2e/...

# against the bridge using the IceWarp backend (live IceWarp; bind as a real
# account — the wrong-password test hits IceWarp's ~25-30s tarpit)
go run ./cmd/ldap-bridge &
LDAP_E2E_URL=ldap://localhost:3389 \
  LDAP_E2E_ADMIN_DN=uid=admin,ou=people,dc=icewarp,dc=local \
  LDAP_E2E_ADMIN_PASSWORD=IceWarpDev2026! \
  go test -tags e2e -count=1 -timeout 300s ./test/e2e/...
```

The IceWarp client and repository have their own e2e tests under
`internal/icewarp/`, run against the live instance via `ICEWARP_E2E_*` vars.
