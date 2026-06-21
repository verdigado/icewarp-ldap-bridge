# IceWarp Admin RPC — API Spec Capture Requirements

What must be nailed down about the IceWarp admin RPC before the bridge can be
implemented against it. Each operation below is marked **CONFIRMED** (verified
live), **PARTIAL** (works, but something is unknown), or **UNKNOWN** (command
exists but the exact request/response shape is undiscovered).

The unknowns are all the same problem: the admin RPC dispatch and the param
structures live in the **compiled server + the admin-console JS**, neither of
which is in the `.icewarp-ref/` PHP snapshot. Blind XML shape-guessing from the
devcontainer is slow and unreliable (commands return `<result>1</result>` even
when they silently ignore a malformed param block). Capture the real shapes from
the **host**, where Docker + the console are available.

The goal of this doc: produce, for **every** operation, a verbatim
request stanza + verbatim success response + verbatim error response(s). Fill
those in below (or into `docs/icewarp-api.md`) as they're captured.

---

## Transport (CONFIRMED)

- `POST {base}/icewarpapi/`, `Content-Type: text/xml`, body is one `<iq>` stanza.
- Namespace always `admin:iq:rpc`.
- Reachable base URLs: host `http://localhost:8081`, devcontainer
  `http://icewarp:80` (compose network). `host.docker.internal:8081` did **not**
  resolve from the devcontainer.
- Session: `authenticate` returns the session id as the `sid` **attribute** on
  the response `<iq>`; echo `sid="…"` on every later stanza. Re-auth on
  `<error uid="session_invalid"/>`.

---

## How to capture the unknowns (host-side, in priority order)

1. **Browser DevTools network capture (fastest, authoritative).** Open the
   IceWarp WebAdmin console on the host, open DevTools → Network, and perform
   each action by hand (disable a test account, create one, delete one, edit
   first/last name). Copy the exact POST body sent to `/icewarpapi/` and the
   exact response. This yields the precise param XML for every UNKNOWN below in
   minutes.

2. **Grab the console JS into the snapshot.** The current dump only pulls
   `*.php`. Extend `scripts/dump-icewarp-reference.sh` to also copy `*.js`, then
   on the host:
   ```bash
   docker compose exec -T icewarp sh -c \
     "grep -rln 'setaccountproperties\|getaccountproperties\|createaccount\|deleteaccounts' \
      /opt/icewarp --include=*.js --include=*.php 2>/dev/null"
   ```
   The file(s) that build those stanzas define the exact param structure.

3. **`tool.sh` for property names + behaviour.** Confirms canonical property
   names (e.g. the disable flag) and lets you cross-check effects:
   ```bash
   docker compose exec icewarp /opt/icewarp/tool.sh   # usage
   docker compose exec icewarp /opt/icewarp/tool.sh get account oidctest@icewarp.local u_accountdisabled
   ```

For each operation, record: **request stanza**, **success response**, and **at
least one error response**. Verbatim wire dumps, not paraphrases.

---

## Operations the bridge needs

### 1. `authenticate` — session login — CONFIRMED ✅

Service-account login; required before search / property / lifecycle calls.

```xml
<iq><query xmlns="admin:iq:rpc"><commandname>authenticate</commandname>
  <commandparams>
    <authtype>0</authtype>
    <email>admin@icewarp.local</email>
    <password>IceWarpDev2026!</password>
  </commandparams></query></iq>
```
Success → `<iq type="result" sid="…"><query><result>1</result></query></iq>`.

- [ ] **Capture:** session idle timeout (how long a `sid` stays valid) and the
      exact stanza/condition that yields `session_invalid`, so re-auth logic is
      correct.

### 2. `getauthtoken` — user bind primitive — CONFIRMED ✅ (with a sharp caveat)

Validates a user's own email+password. No session needed. This is the LDAP user
bind.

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
- Correct password → `<iq type="result">…<authtoken>HEX…</authtoken></iq>`.
- Wrong password → `<iq type="error"><error uid="auth_login_invalid"/></iq>`,
  **but only after a ~21 s anti-brute-force tarpit delay** (measured: `http=200
  time=21.7s`). A 20 s client timeout cuts it off and looks like a hang.

- [ ] **Capture:** the worst-case / max tarpit delay and whether it escalates
      with repeated failures — drives the bridge's HTTP client timeout (must be
      well above the tarpit) and whether to fail-fast vs wait.
- [ ] **Capture:** what `getauthtoken` returns for a **disabled** account with
      the *correct* password — distinct error uid, or also `auth_login_invalid`?
      (Determines whether disabled-account detection rides on bind or on search.)

### 3. `getaccountsinfolist` — search / list — PARTIAL ⚠️

Lists accounts in a domain. Source for `uid`/`mail`/`cn` and enabled state.

```xml
<iq sid="…"><query xmlns="admin:iq:rpc"><commandname>getaccountsinfolist</commandname>
  <commandparams>
    <domainstr>icewarp.local</domainstr>
    <filter></filter>
    <offset>0</offset>
    <count>50</count>
  </commandparams></query></iq>
```
Each `<item>` seen: `<name>`, `<email>`, `<displayemail>`, `<accounttype>`,
`<accountstate><state>…</state></accountstate>`, `<admintype>`.

- [ ] **Capture:** does `filter` actually filter? In probing it appeared
      **ignored** (returned all accounts regardless). Confirm the mask syntax, or
      conclude we filter client-side in Go.
- [ ] **Capture:** the `accountstate.state` value for a **disabled** account
      (enabled = `0`; disabled = `?`). This is the enabled/disabled signal in §5
      of the handoff.
- [ ] **Capture:** the full `<item>` field set (dump one real item) and whether
      first/last name appear here or only via `getaccountproperties`.
- [ ] **Capture:** pagination limits — max `count`, behaviour past the last page.

### 4. `getaccountproperties` — read account properties — UNKNOWN ❓

Needed for the `givenName` / `sn` split (handoff §5 mapping). Param name
`<accountemail>` is confirmed (using `<email>` returns
`account_email_parameter_missing`), but **every property-list shape tried
returned an empty `<result/>`** — the request structure is undiscovered.

- [ ] **Capture:** exact request structure for the property list (how properties
      are named/listed in `<commandparams>`).
- [ ] **Capture:** exact success response structure (how name→value pairs come
      back).
- [ ] **Capture:** the canonical property names for first/last name
      (`U_Name` / `U_Surname`? the `TAccountName{name,surname}` fields?).

### 5. `setaccountproperties` — write account properties (disable/enable) — UNKNOWN ❓

The real command name is **`setaccountproperties`** — *not* `accountpropertyset`
(that returns `invoker_commandname_invalid`; the handoff's guess was wrong, fix
it there). The command exists and returns `<result>1</result>`, **but every
param shape tried was silently ignored** (e.g. setting `U_Name` did not change
the value seen in search). The write structure is undiscovered.

This is the mechanism for the disabled-account DoD test (set the disable flag),
and for any property write-back.

- [ ] **Capture:** exact request structure to set one (and multiple) properties.
- [ ] **Capture:** confirm the disable flag property name (`tool.sh` uses
      `u_accountdisabled`) and the on/off values.
- [ ] **Capture:** verify the write lands — re-read via `getaccountproperties`
      and/or observe `accountstate.state` flip in `getaccountsinfolist`.
- [ ] **Capture:** success + error response shapes.

### 6. `setaccountpassword` — password write-back — CONFIRMED ✅

```xml
<iq sid="…"><query xmlns="admin:iq:rpc"><commandname>setaccountpassword</commandname>
  <commandparams>
    <accountemail>oidctest@icewarp.local</accountemail>
    <ignorepolicy>0</ignorepolicy>
    <password>NewPass-2026!</password>
  </commandparams></query></iq>
```
Returns `<result>1</result>`. Verified end-to-end (changed → re-bound with the
new password via `getauthtoken` → restored).

- [ ] **Capture (minor):** the error uid when `ignorepolicy=0` and the password
      violates policy (so the bridge can map it to a sensible LDAP result).

### 7. `createaccount` — lifecycle (e2e fixture) — PARTIAL ⚠️

Needed only by the live e2e suite ("a newly created account appears in search").
Command exists. With `<domainstr>` + `<accountemail>` + `<password>` it gets past
`domain_parameter_empty` to `<error uid="account_mailbox_property_missing"/>` —
so at least one required property (a mailbox field) is still missing.

- [ ] **Capture:** the full required param set (which mailbox property, account
      type, name fields) and the exact request stanza.
- [ ] **Capture:** success response shape.

### 8. `deleteaccounts` — lifecycle (e2e fixture) — UNKNOWN ❓

Teardown for the create test. Command exists; returned `domain_parameter_empty`,
so it needs a domain param plus a list-of-emails param whose structure is
undiscovered.

- [ ] **Capture:** the domain param + the account-list param structure (single
      and multiple), and the exact request stanza.
- [ ] **Capture:** success response shape.

---

## Cross-cutting items to capture

- [ ] **Full error-uid catalogue + LDAP mapping.** Seen so far:
      `auth_login_invalid`, `session_invalid`, `domain_parameter_empty`,
      `iq_query_xmlns_invalid`, `account_email_parameter_missing`,
      `invoker_commandname_invalid`, `account_mailbox_property_missing`.
      Decide the LDAP result code each maps to (e.g. `auth_login_invalid` →
      `LDAPResultInvalidCredentials`).
- [ ] **Tarpit characterisation** (see §2) — the single most important number
      for client timeouts.
- [ ] **`filter` mask semantics** (see §3) — decides server-side vs Go-side
      search filtering.

## Done when

Every operation in §§1–8 has a verbatim request, success response, and error
response recorded, the three cross-cutting items are resolved, and the handoff's
incorrect `accountpropertyset` name is corrected to `setaccountproperties`.
