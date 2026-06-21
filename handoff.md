# IceWarp LDAP Bridge — Implementation Handoff

You are implementing the IceWarp↔Keycloak **LDAP bridge** (GitHub issue #3,
"Option B"). This document is self-contained; read it plus
[docs/icewarp.md](docs/icewarp.md) before writing code. All IceWarp protocol
details below were verified against a running server — trust them over any
public IceWarp docs.

## 1. What you're building

A tiny LDAP server that lets Keycloak federate IceWarp users via its standard
**LDAP User Federation**. It is not a real directory — it translates the three
LDAP operations Keycloak issues into IceWarp HTTP admin-RPC calls:

```
Keycloak  ──LDAP(bind/search/modify)──▶  bridge  ──HTTP POST /icewarpapi/──▶  IceWarp
```

IceWarp has **no** usable REST or OIDC API on-prem (the public Swagger is the
cloud product; `/oauth/*` returns 501). The only programmatic surface is the XML
admin RPC the web console uses, and it is fully sufficient — see issue #2 for why
OIDC brokering (Option A) was ruled out.

## 2. Repo state

- Branch: `icewarp-ldap-bridge-go-impl` (already created — work here).
- Reference docs already in the repo: `docs/icewarp.md` (IceWarp image + API),
  this file.
- No Go code yet — you start from an empty module.
- Commit style: **Conventional Commits** (`<type>(<scope>): <subject>`), one
  logical change per commit. A suggested sequence is in §9. Do not push unless
  asked.

## 3. Dev environment

- **Go 1.24** (static binaries are the whole point — see §7).
- Network: the Go module proxy and the IceWarp dev server must both be
  reachable from the container.
- **Reaching IceWarp:** the dev stack (`docker compose` in this repo) exposes
  IceWarp on the host at `http://localhost:8081`. From inside a devcontainer
  that is usually `http://host.docker.internal:8081` (ensure the host gateway is
  mapped, or attach the container to the compose network and use
  `http://icewarp:80`). Make the base URL a config value (§8) — never hard-code
  it.
- **No Docker access from the devcontainer.** You cannot run `docker compose` /
  `docker exec` against the IceWarp container from here — the *only* way to reach
  or mutate IceWarp is the admin RPC over HTTP (§4). Anything you'd reach for
  `tool.sh` to do (disable/enable, create/delete accounts) goes through an RPC
  command instead. A read-only snapshot of the IceWarp PHP source is mounted at
  `.icewarp-ref/` for offline exploration (the admin RPC dispatch itself is in
  the compiled server, not in that snapshot).
- **Credentials (dev only):**
  - Admin / service account: `admin@icewarp.local` / `IceWarpDev2026!`
  - Non-admin test user: `oidctest@icewarp.local` / `Br1dge-Feasible-2026!`
  - Primary domain: `icewarp.local`

## 4. IceWarp admin RPC — the API you'll call

Transport: `POST {base}/icewarpapi/`, `Content-Type: text/xml`, body is one
`<iq>` stanza. Namespace is always `admin:iq:rpc`. Responses are XML; errors come
back as `<iq type="error">…<error uid="CODE"/>`.

### Session model

Most commands need a session. `authenticate` returns the session id as the
`sid` **attribute on the response `<iq>`**; put `sid="…"` on every later stanza.
Re-authenticate when you get `<error uid="session_invalid"/>`.

```xml
<!-- request -->
<iq><query xmlns="admin:iq:rpc"><commandname>authenticate</commandname>
  <commandparams>
    <authtype>0</authtype>
    <email>admin@icewarp.local</email>
    <password>IceWarpDev2026!</password>
  </commandparams></query></iq>

<!-- response -->
<iq type="result" sid="88b3...e8f"><query xmlns="admin:iq:rpc">
  <result>1</result>
</query></iq>
```

### Bind primitive — verify a user's credentials (no session needed)

`getauthtoken` with the *user's own* email+password. This is how you implement
LDAP user bind.

```xml
<iq><query xmlns="admin:iq:rpc"><commandname>getauthtoken</commandname>
  <commandparams>
    <email>oidctest@icewarp.local</email>
    <password>…</password>
    <digest></digest>
    <authtype>0</authtype>
    <persistentlogin>0</persistentlogin>
  </commandparams></query></iq>
```

- Correct password → `<iq type="result">` containing `<authtoken>…</authtoken>`.
- Wrong password → `<iq type="error">` with `<error uid="auth_login_invalid"/>`.

### Search — list/lookup accounts (session required)

`getaccountsinfolist`. Params: `domainstr` (required), `filter` (search mask),
`offset`, `count` (pagination).

```xml
<iq sid="…"><query xmlns="admin:iq:rpc"><commandname>getaccountsinfolist</commandname>
  <commandparams>
    <domainstr>icewarp.local</domainstr>
    <filter></filter>
    <offset>0</offset>
    <count>50</count>
  </commandparams></query></iq>
```

Each result `<item>` includes:

```xml
<item>
  <name>OIDC Test</name>                 <!-- display name (flat) -->
  <email>oidctest@icewarp.local</email>
  <displayemail>oidctest@icewarp.local</displayemail>
  <accounttype>0</accounttype>
  <accountstate><state>0</state></accountstate>   <!-- 0 = enabled -->
  <admintype>0</admintype>
</item>
```

**To verify when you get there** (shape inferred from the admin client, not yet
exercised):
- `getaccountproperties` reads arbitrary `u_*` properties for one account
  (params include the account email + a property list; paired writer is
  `accountpropertyset`). Use this to get a proper **givenName/surname split** —
  `getaccountsinfolist` only gives a flat display name, but IceWarp stores a
  `TAccountName{ name, surname }` (visible in the `getauthtoken` result). Confirm
  the exact property name (likely `U_Name` / first+last fields).
- The `filter` mask syntax. If it's awkward, fall back to fetching the page set
  and filtering in Go.

### Password write-back — `setaccountpassword` (session required)

```xml
<iq sid="…"><query xmlns="admin:iq:rpc"><commandname>setaccountpassword</commandname>
  <commandparams>
    <accountemail>oidctest@icewarp.local</accountemail>
    <ignorepolicy>0</ignorepolicy>
    <password>NewPass-2026!</password>
  </commandparams></query></iq>
```

Returns `<result>1</result>`. Verified end-to-end (changed → re-bound with the
new password → restored). `ignorepolicy=0` enforces IceWarp's password policy;
set `1` only if you want Keycloak to be the sole policy authority (decide and
document).

### Lifecycle / create-delete

`createaccount` and `deleteaccounts` exist for completeness; the bridge probably
only needs read + auth + password. Newly created / disabled accounts must reflect
through search and bind with no extra sync step — that's a test, not code (§11).

## 5. The LDAP side (what Keycloak expects)

Keycloak's LDAP User Federation only issues **bind**, **search**, and **modify
(userPassword)**. Implement just those; reject everything else cleanly.

Suggested attribute mapping (a *starting proposal* — validate against Keycloak's
connection test and adjust):

| LDAP attribute | Source from IceWarp |
| --- | --- |
| `uid` | local part of email (Keycloak username) |
| `mail` | `email` |
| `cn` | display `name` |
| `givenName` / `sn` | `TAccountName` name/surname (via `getaccountproperties`) |
| `objectClass` | static `inetOrgPerson` (+ `top`) |
| enabled/disabled | `accountstate.state` (0 = enabled) → fail bind / mark disabled |

DN scheme: pick a configurable base DN (e.g. `dc=icewarp,dc=local`) and use the
**full email as the RDN value** to avoid multi-domain ambiguity, e.g.
`mail=oidctest@icewarp.local,ou=people,dc=icewarp,dc=local`. The bridge parses
the bind/search DN to recover the email it sends to IceWarp.

Two bind paths to handle:
1. **Service/manager bind** — the Bind DN + credential configured in Keycloak.
   Validate against a configured bridge credential (can be the IceWarp admin, or
   a separate shared secret); searches are allowed only after this succeeds.
2. **User bind** — validate the password via `getauthtoken` (§4).

Keycloak's "Test connection / Test authentication" buttons do a manager bind and
may query the Root DSE (base `""`, scope base, `objectClass=*`). Answer those so
the connection test passes — that's milestone one.

## 6. Testing strategy (write these FIRST)

Before any bridge code, stand up an e2e test suite that drives the bridge
through a real LDAP client and asserts the behaviour Keycloak depends on. **The
tests are the spec:** write each one so it fails, then make it pass with the
matching implementation commit in §9 (red → green). Two layers, both in Go
(`go test ./test/e2e`), LDAP client = `github.com/go-ldap/ldap/v3`.

### Layer A — LDAP semantics, hermetic (no infra)

The bridge under test talks to a **fake IceWarp backend**: an `httptest.Server`
that speaks the `/icewarpapi/` `<iq>` protocol from §4 with canned responses
(valid/invalid `getauthtoken`, a fixed `getaccountsinfolist` page,
`setaccountpassword` → `<result>1</result>`, and a `session_invalid` error to
exercise re-auth). Fast, deterministic, runs in CI with no docker. It pins down
all of the bridge's own logic:

- manager bind succeeds with the configured `BRIDGE_BIND_DN` / password and
  fails with a wrong one (`LDAPResultInvalidCredentials`);
- Root DSE query (base `""`, scope base, `objectClass=*`) returns a result so
  Keycloak's connection test passes;
- search maps an IceWarp account to `uid` / `mail` / `cn` / `givenName` / `sn` /
  `objectClass` per §5, using the full-email RDN DN scheme;
- user bind: correct password → success, wrong → invalid-credentials, disabled
  account (`accountstate.state != 0`) → bind fails;
- DN/email parsing round-trips (bind & search DN → the email sent to IceWarp);
- unsupported operations (add/delete/compare/…) are rejected cleanly;
- a `session_invalid` response triggers transparent re-auth.

The fake also lets you assert the *outgoing* RPC (correct command name, params,
and `sid` on session calls) via table-driven request/response fixtures.

### Layer B — full e2e against the live dev IceWarp (DoD §11)

The same Go suite, gated behind a build tag (`-tags e2e_live`) or env flag
(`E2E_LIVE=1`) so it only runs when the dev stack is up. The bridge points at
the real IceWarp (§3 base URL + creds); the suite uses the live `oidctest` user.

**Setup/teardown is admin-RPC only — there is no `tool.sh`.** The devcontainer
has no Docker access (it cannot `docker compose exec icewarp …`), so the test
mutates IceWarp state the same way the bridge does: admin RPC over
`/icewarpapi/`. Reuse the bridge's own `icewarp` client for fixtures —
`createaccount` / `deleteaccounts` for lifecycle, and `accountpropertyset` (the
`getaccountproperties` writer, §4) with `U_AccountDisabled` = `1`/`0` to
toggle the disabled flag. Keep each case self-cleaning. One test per DoD §11
bullet:

- end-to-end user auth (real `getauthtoken`);
- search returns the real account with attributes populated;
- disable `oidctest` (`accountpropertyset U_AccountDisabled=1`) → bind fails,
  restore (`… =0`) → bind succeeds again;
- create a fresh account → it appears in search with no extra step → delete it;
- password change writes back: modify via LDAP → re-bind with the new password →
  restore the old one.

(Using the code-under-test to build its own fixtures is a deliberate trade for
having no out-of-band control plane; these client calls are themselves verified
by the auth/search/password cases above. The exact `U_AccountDisabled` property
name and the `accountpropertyset` params are **not** in the `.icewarp-ref` PHP
snapshot — the admin RPC dispatch lives in the compiled server — so confirm them
against the live server with `curl` (§4) before relying on them.)

Layer B is the literal acceptance check; keep each case self-cleaning so reruns
are idempotent.

### Harness mechanics

- A small `test/e2e` helper starts the bridge (in-process via an exported
  `Run(ctx, cfg)` if cheap, otherwise as a built subprocess on a random port)
  and returns a connected `*ldap.Conn`.
- Wire the fake-backend address / live base URL through the **same config (§8)**
  the real binary uses — no test-only branches in production code.
- `make test` runs Layer A; `make test-e2e` (with the stack up) runs both.

## 7. Tech stack (decided)

- **Language: Go.** Build a fully static x86_64 binary, which *is* the issue's
  "standalone binary, no external runtime" requirement:
  ```bash
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o icewarp-ldap-bridge ./cmd/bridge
  ```
  Keep the dependency tree cgo-free.
- **LDAP server library:** start with `github.com/jimlambrt/gldap` (purpose-built
  for *building* LDAP servers; has bind/search/modify routing). The
  `glauth`/`nmcclain` lineage is the fallback / reference (glauth is a production
  Go LDAP server with swappable backends — same "LDAP front, foreign backend"
  shape). Confirm the chosen lib's current maintenance before committing to it.
- **IceWarp client:** standard library only — `net/http` + `encoding/xml`. Model
  the `<iq>`/`<query>`/`<commandparams>` envelope as Go structs.
- **Config:** `flag` + env (stdlib). No config-framework dependency needed.

## 8. Configuration (env / flags)

Injectable per the deployment requirement:

- `BRIDGE_LISTEN` — listen address, e.g. `:1389`.
- `ICEWARP_BASE_URL` — e.g. `http://host.docker.internal:8081` (bridge appends
  `/icewarpapi/`).
- `ICEWARP_ADMIN_EMAIL`, `ICEWARP_ADMIN_PASSWORD` — service account for search +
  password writes.
- `ICEWARP_DOMAIN` — e.g. `icewarp.local` (LDAP↔email mapping).
- `LDAP_BASE_DN` — e.g. `dc=icewarp,dc=local`.
- `BRIDGE_BIND_DN`, `BRIDGE_BIND_PASSWORD` — the manager credential Keycloak uses
  to bind to the bridge (validate against these).

## 9. Suggested commit sequence

Each is a logical, buildable step (Conventional Commits). **Tests come first**
(§6): the harness + failing Layer A specs land before the code, then each
`feat` commit turns its tests green.

1. `chore: init go module and project layout` — `go.mod`, `cmd/bridge/main.go`
   stub, `.gitignore` for the binary. Fold in env/flag config (§8) so tests can
   wire the bridge the same way the binary does.
2. `test(e2e): bridge harness + fake IceWarp backend` — `test/e2e` helper that
   starts the bridge and returns an `*ldap.Conn`, plus the `httptest` fake from
   §6 Layer A.
3. `test(e2e): failing LDAP-behaviour specs` — write the full Layer A suite
   (manager bind, Root DSE, search mapping, user bind, disabled-account,
   DN parsing, unsupported-op rejection, re-auth). All red — this is the spec.
4. `feat(icewarp): add admin RPC client with session auth` — `authenticate`
   (sid handling, re-auth on `session_invalid`) and `getauthtoken`.
5. `feat(icewarp): add account search and password-change calls` —
   `getaccountsinfolist`, `setaccountpassword` (+ `getaccountproperties` once
   verified). Also add the calls the live suite (step 10) needs for fixtures:
   `createaccount`, `deleteaccounts`, and `accountpropertyset`
   (`U_AccountDisabled`).
6. `feat(ldap): minimal listener answering manager bind + Root DSE` — greens the
   connection-test specs.
7. `feat(ldap): map IceWarp accounts to LDAP search results` — attribute/DN
   mapping from §5; greens the search specs.
8. `feat(ldap): user bind via IceWarp credential check` — greens the bind /
   disabled-account specs.
9. `feat(ldap): password modify write-back via setaccountpassword`.
10. `test(e2e): live IceWarp acceptance suite` — §6 Layer B behind `-tags
    e2e_live`; one case per DoD §11 bullet, run against the dev stack.
11. `docs: usage and Keycloak federation setup`.
12. `build: static binary build (Makefile, CGO_ENABLED=0)` — plus `make test` /
    `make test-e2e` targets.

## 10. Gotchas & dead ends (don't rediscover these)

- **Dead ends, all confirmed:** cloud REST (`/v2`, `/api/v2`, `/api/v1`) → 404;
  `/.well-known/openid-configuration` → 404; `/oauth/*` → 501; `GET /rpc/` → 404
  (the `/rpc`→`/rpc/` is just a redirect); `admin/server/proxy.php?com=` is only
  a debug tunnel. The real endpoint is `/icewarpapi/`.
- **Password policy** is enforced on writes unless `ignorepolicy=1`. IceWarp also
  rejects passwords containing the account name.
- **Session reuse:** cache the `sid`; expect `session_invalid` and re-auth
  transparently. User credential checks (`getauthtoken`) need no session, so do
  per-user binds without touching the shared admin session.
- Build must stay **cgo-free** or the "no external runtime" guarantee breaks.
- Error `uid`s seen so far: `auth_login_invalid`, `session_invalid`,
  `domain_parameter_empty`, `iq_query_xmlns_invalid`. Map them to sensible LDAP
  result codes (e.g. invalid creds → `LDAPResultInvalidCredentials`).

## 11. Definition of done

From issue #3 + parent #2 acceptance criteria. Every bullet below (except the
two Keycloak-UI ones, which are manual) is encoded as a §6 Layer B e2e case —
"done" means green:

- [ ] Keycloak LDAP User Federation points at the bridge and passes **Test
      connection** and **Test authentication**.
- [ ] A user can authenticate end-to-end (Keycloak → bridge → IceWarp).
- [ ] Search returns `uid`, `mail`, `givenName`, `sn`, `cn` populated correctly.
- [ ] A **disabled** IceWarp account fails bind; verify by disabling the test
      user via admin RPC (`accountpropertyset` `U_AccountDisabled=1`, then `=0`
      to restore). No `tool.sh` — the devcontainer has no Docker access (§3).
- [ ] A **newly created** IceWarp account appears in search with no manual step.
- [ ] Password change from Keycloak writes back to IceWarp.
- [ ] Ships as a single static x86_64 binary that runs with no installed runtime.

When in doubt about IceWarp behaviour, probe the live dev server with `curl`
exactly as shown in §4 before coding around it.
