# IceWarp Admin RPC — Required API Description

To implement the bridge we need **one deliverable: a full, detailed description
of the IceWarp admin RPC API** for the operations below. With a complete
reference there is nothing to reverse-engineer — no console dump, no DevTools
sniffing, no blind XML shape-guessing. This file states exactly what that
description must contain.

The authoritative source is IceWarp's own admin RPC API reference **for the
build that is running** (the admin web console is generated from it). Version
match matters: command and property names differ across IceWarp releases, so a
description from the wrong version is worse than none. Capture the running
server's version (`authenticate`, then read `C_Version` / `C_Niceversion`) and
get the reference for that build.

## What the description must specify, per command

For **every** command in the next section, the description has to give all of:

1. **Exact `commandname`** (case-sensitive).
2. **Whether a session `sid` is required.**
3. **Every parameter:** exact element name, required vs optional, type/allowed
   values, default, and the **exact XML nesting** inside `<commandparams>` (flat
   element? wrapped in a list? attribute vs child?). This is the part guessing
   cannot recover — a malformed param block is silently accepted and returns
   `<result>1</result>` without doing anything.
4. **Success response shape** — exact elements/structure returned.
5. **Error responses** — the `<error uid="…"/>` values this command can return
   and what each means.

## Commands the bridge uses

| # | Command | Purpose in the bridge |
|---|---------|-----------------------|
| 1 | `authenticate` | service-account session login |
| 2 | `getauthtoken` | LDAP **user bind** — validate a user's password |
| 3 | `getaccountsinfolist` | LDAP **search** — list/lookup accounts + enabled state |
| 4 | `getaccountproperties` | read per-account properties (givenName/surname split) |
| 5 | `setaccountproperties` | write per-account properties (enable/disable, etc.) |
| 6 | `setaccountpassword` | LDAP password **modify** write-back |
| 7 | `createaccount` | e2e fixture — provision a test account |
| 8 | `deleteaccounts` | e2e fixture — tear down a test account |

## Cross-cutting details the description must also cover

- **Session lifecycle:** how long a `sid` stays valid, and the exact condition
  that produces `<error uid="session_invalid"/>` (so re-auth is correct).
- **Failed-bind behaviour of `getauthtoken`:** the response for a wrong
  password, the response for a *disabled* account with the correct password
  (same `auth_login_invalid` or a distinct uid?), **and the response latency** —
  see the tarpit note below.
- **`accountstate` semantics in `getaccountsinfolist`:** the `<state>` value for
  enabled vs disabled accounts, and which property toggles it.
- **`filter` semantics in `getaccountsinfolist`:** whether it filters
  server-side and the mask syntax, or whether the bridge must filter in Go.
- **Full error-uid catalogue** for the commands above, with enough meaning to
  map each to an LDAP result code (e.g. invalid creds →
  `LDAPResultInvalidCredentials`).

---

## Known-good facts (verified live — fold into / cross-check the description)

These were confirmed by probing the dev server from the devcontainer
(`http://icewarp:80/icewarpapi/`, `Content-Type: text/xml`, namespace
`admin:iq:rpc`, `sid` is an attribute on the response `<iq>`). They are correct
for the running build; use them to sanity-check the reference.

**`authenticate`** — `authtype=0`, `email`, `password` → `<result>1</result>`,
`sid` on the response `<iq>`.

**`getauthtoken`** (no session) — `email`, `password`, empty `digest`,
`authtype=0`, `persistentlogin=0`. Correct password → `<authtoken>HEX</authtoken>`;
wrong password → `<error uid="auth_login_invalid"/>` **returned only after a
~21 s anti-brute-force tarpit** (measured 21.7 s). The client timeout must
exceed the worst-case tarpit — the description must state that worst case.

**`getaccountsinfolist`** (session) — `domainstr`, `filter`, `offset`, `count`.
Items carry `<name>`, `<email>`, `<displayemail>`, `<accounttype>`,
`<accountstate><state>…</state></accountstate>`, `<admintype>`. The `filter`
param appeared to be **ignored** in probing (returned all accounts) — the
description must confirm or refute this.

**`setaccountpassword`** (session) — `accountemail`, `ignorepolicy`, `password`
→ `<result>1</result>`. Verified end-to-end (change → re-bind with new → restore).

**Command-name corrections vs the handoff:**
- The property-write command is **`setaccountproperties`**, *not*
  `accountpropertyset` (which returns `<error uid="invoker_commandname_invalid"/>`).
  Fix this in `handoff.md`.
- `createaccount` requires a `domainstr` plus at least one mailbox property
  (returns `<error uid="account_mailbox_property_missing"/>` without it) — the
  exact required set is one of the things the description must give.

**Error uids observed so far:** `auth_login_invalid`, `session_invalid`,
`domain_parameter_empty`, `iq_query_xmlns_invalid`, `account_email_parameter_missing`,
`invoker_commandname_invalid`, `account_mailbox_property_missing`.

## Done when

The description fully specifies commands 1–8 (per the five points above) and the
cross-cutting details, all matching the running build's version — enough to
write the IceWarp client with no further probing.
