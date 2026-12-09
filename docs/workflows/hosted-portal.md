# Hosted Portal: one account, one private meept instance

Status: DESIGN (brainstorm resolved 2026-12-07, not implemented)

## Problem statement

Make meept available as a hosted web service. A user creates one web account;
the portal provisions a dedicated meept daemon (its own container, its own
`MEEPT_HOME`, its own SQLite files, its own provider keys) and routes that
user's Flutter web session to exactly that daemon. No meept instance ever
serves two tenants. The portal is the only public-facing surface; every
daemon binds to a private address.

## Non-goals

- In-process multi-tenancy (one daemon hosting many tenants). Rejected: meept
  stores are per-instance SQLite files; ownership today covers only
  `sessions.owner_id` (`internal/session/owner_store.go`); session-less WS
  events broadcast to every connection on a hub. In-process tenancy would
  touch every store and every bus topic for no benefit while a process
  boundary exists.
- Hosting the TUI. It is hardcoded to the unix RPC socket
  (`internal/tui/app.go` → `net.DialTimeout` on `meept.sock`). The hosted
  surface is the Flutter GUI (web build) and anything that speaks HTTPS to
  `transport.http`.
- Changing the local single-user install story. Everything here is additive;
  `make gui-connect-setup` and the dev-key flow are untouched.

## Current-state analysis (verified against tree)

| Concern | Today | Verdict for hosting |
|---|---|---|
| Auth store | `internal/auth`: users, hashed keys, expiry, `human`/`api` roles; `multiuser.enabled` default false | Reuse per-instance as the portal-provisioned credential target |
| HTTP auth | `internal/comm/http/identity.go` middleware (Bearer + WS subprotocol) | Works as-is; portal injects the tenant's key per request OR passes the user's key through |
| Session ownership | `sessions.owner_id` + `VisibleTo` | Irrelevant per-tenant (single-user daemons); leave off |
| Loopback guards | `isLoopbackRequest` (`main_config_handlers.go:145`) on config read/write, pairing | Correct behavior behind a proxy: proxied requests are non-loopback → 403. Keep; the GUI already shows the 403 message gracefully |
| Flutter endpoint | Compiled in via `--dart-define` (`lib/core/constants.dart`) | Needs a runtime-override path for hosted mode |
| TLS | Daemon always terminates TLS, self-signed; Flutter pins sha256 to `~/.meept/tls/cert.pem` | Hosted TLS terminates at the portal with a real CA cert; Flutter web trusts it natively; native app needs a hosted-mode branch |
| WebSocket | `wss://` hardcoded; proxy must forward upgrade headers or live updates silently die | Portal proxy must implement the upgrade block |
| Web build | Supported (dart-define, conditional imports, `pairing_http_web.dart`) | Portal can serve the Flutter web bundle directly |
| LLM runtime / voice sidecar | Per-instance (llama-swap, haru sidecar) | Move into the tenant container unchanged; cost/GPU model is per tenant |

## Architecture

```
Browser ── https ──> Portal (Go service)
                       ├─ login/SSO ──> Accounts DB (SQLite)
                       ├─ tenant registry: account_id → instance (addr, state)
                       ├─ instance supervisor (provision/start/stop/reap)
                       └─ reverse proxy (HTTP + WS upgrade) ──> tenant daemon
                                                                  (container,
                                                                   private net,
                                                                   MEEPT_HOME
                                                                   volume)
```

One web account maps to exactly one tenant daemon for its whole lifetime.
The portal never multiplexes two users onto one daemon.

### Portal data model

```sql
CREATE TABLE accounts (
    id            TEXT PRIMARY KEY,   -- portal-side user id
    email         TEXT UNIQUE NOT NULL,
    password_hash TEXT NOT NULL,      -- argon2id; or SSO subject instead
    created_at    TEXT NOT NULL
);

CREATE TABLE instances (
    account_id   TEXT PRIMARY KEY REFERENCES accounts(id), -- 1:1, hard
    host         TEXT NOT NULL,       -- container host / node
    private_addr TEXT NOT NULL,       -- 10.x.y.z:8081, never public
    meept_key_id TEXT NOT NULL,       -- id of the key in the daemon's users.json5
    state        TEXT NOT NULL,       -- provisioning|running|stopped|failed
    created_at   TEXT NOT NULL
);
```

Provisioning one instance means:

1. Start the meept container image with a fresh `MEEPT_HOME` volume and a
   private address.
2. Write the tenant's `users.json5` with one user + one `human`-role key
   (portal generates the raw key, stores only the id + its own copy of the
   raw key encrypted at rest, or re-derives per session).
3. Write the tenant's `meept.json5`: `transport.http.addr` private,
   `transport.http.enabled` true, TLS on, provider API keys if the tenant
   supplied them at signup.
4. Health-check `/api/v1/health` through the private address, then mark
   `running`.

### Auth flow

1. User logs in at the portal (email+password or SSO).
2. Portal looks up the account's instance; starts it if stopped (with an
   idle-stop policy later).
3. Portal sets an httpOnly session cookie for the portal origin.
4. Portal serves the Flutter web bundle; the bundle discovers its endpoint at
   RUNTIME (see Flutter changes) — same origin, so `/api/v1/...` just works.
5. Portal proxy injects `Authorization: Bearer <tenant key>` on every
   proxied request. The browser never sees the meept key. The meept key is
   the `human` role so ACP permission gates still work for the tenant user.
   Alternative (open question 1): hand the raw key to the client and let it
   send it; simpler but puts a bearer credential in the browser.

WebSocket upgrade rides the same proxy with the injected subprotocol
header (`Sec-WebSocket-Protocol: bearer.<key>`), rewritten by the portal.

## Proposed changes

### meept daemon: NONE required

No schema changes, no new config sections, no code. Everything the daemon
needs already exists: TLS-always HTTP, Bearer auth, health endpoint, WS,
loopback guards that fail safe behind a proxy.

Optional later hardening (not in phase 1):
- `transport.http.trusted_proxy_cidrs` so `X-Forwarded-For` is honored for
  rate limiting only (never for the loopback guards).
- A bind flag restricting the HTTP listener to a specific private interface.

### Portal: new service (repo placement RESOLVED: in-tree nested private repo, see "Repo placement")

New top-level component, Go, no dependency on `internal/daemon`:

- `portal/` at the meept checkout root (see Repo placement below)
- Accounts + instances stores (SQLite, single file)
- Supervisor: container runtime interface (Docker API first), per-tenant
  `MEEPT_HOME` volume, resource limits
- Proxy: `httputil.ReverseProxy` + manual WS upgrade pass-through
  (`proxy_http_version 1.1` equivalent; the #1 miss documented in
  `references/http-auth-and-multiuser-patterns.md` is a proxy that drops
  the upgrade)
- Signup: create account → provision instance async → show progress

### Flutter: contained changes

1. **Runtime endpoint discovery.** `AppConstants` gains a hosted-mode
   override: first read `--dart-define` (unchanged for local installs), then
   a `GET /portal/config` JSON blob served next to the web bundle (same
   origin, no CORS). Native builds get the portal URL from a login screen
   instead.
2. **Hosted-mode feature flag.** From the same config blob:
   `hosted: true` hides the pairing flow, the main-config editor save path
   (it 403s behind a proxy anyway — hide it instead), and any
   loopback-only surface. Layout/theme/storage behavior unchanged.
3. **Cert handling.** Web: nothing to do (browser TLS). Native hosted mode:
   trust the portal's CA / system trust store instead of
   `DaemonCertPinner`'s local file pin.
4. **Login handoff (native only).** Web users authenticate at the portal in
   the browser; native app users get a login screen that exchanges
   credentials for a portal session token.

### Request flow (hosted, web)

```
Flutter web ── /api/v1/sessions ──> Portal ──(inject tenant Bearer)──> daemon
Flutter web ── /ws (upgrade)    ──> Portal ──(rewrite subprotocol)──> daemon
Flutter web ── /api/v1/config/main (POST) ──> Portal ──> daemon ──403 loopback
```

## Security analysis

- **Tenant isolation is the container boundary, not meept code.** Meept
  agents execute arbitrary shell inside their instance. The fence and the
  permission stack govern ONE instance's filesystem; they are not tenant
  separation. Each tenant gets its own container + `MEEPT_HOME` volume.
- **Private addresses only.** Daemon listeners bind private network or
  container-internal addresses; the portal is the sole ingress. The
  loopback-only endpoints (config write, pairing) 403 for all proxied
  traffic — correct fail-safe, keep them.
- **Credential hygiene.** Meept tenant keys never appear in portal logs.
  Portal stores only key hashes for verification plus its encrypted copy of
  the raw key needed for injection. Provider API keys live only in the
  tenant's own `MEEPT_HOME` config.
- **No cross-tenant surface exists by construction** — separate daemons,
  separate SQLite files, separate buses. The known broadcast behaviors
  inside one daemon (session-less WS events) stay contained because one
  daemon = one tenant.
- **Banned-key check** (`bannedPublicAPIKeys`) already prevents the legacy
  public keys from ever authenticating on tenant daemons.

## Implementation phases

Phase 1 — prove the path (days, not weeks):
- Run two meept containers locally with distinct `MEEPT_HOME`s and private
  addrs.
- Stand up a minimal Go proxy with WS upgrade + injected Bearer.
- Serve the Flutter web bundle with a `portal/config` blob (hosted: true).
- Proof: two browser sessions, two accounts, fully independent daemons;
  chat + WS live updates work through the portal; config-write 403s.

Phase 2 — portal as a product:
- Accounts DB, login, signup, instance supervisor (Docker), idle
  start/stop, health/restart policy.

Phase 3 — hardening:
- Key rotation (portal re-provisions tenant key), cert management, rate
  limits per account, audit log at the portal, billing hooks if any.

## Repo placement (resolved 2026-12-07)

The portal lives in a NESTED git repo at `portal/` inside the meept working
tree — an in-tree sibling repo that meept's git never sees:

1. `cd /Users/caimlas/git/meept && mkdir portal && cd portal && git init`
   — its own history, its own remote (private GitHub/GitLab), pushed
   independently of meept.
2. Meept's `.gitignore` gains one line: `/portal/`. Meept commits, gates,
   and pushes are completely blind to it; a stray file in `portal/` can
   never enter a meept commit, and vice versa (meept files are invisible
   to the nested repo except via relative paths, which neither build uses).
3. Compile-time coupling WITHOUT repo coupling: the portal's `go.mod`
   declares meept as a local `replace` directive, so it imports real
   `internal/auth` and `internal/config` types from the working tree
   while keeping its own module path, versioning, and release cadence:

   ```
   // portal/go.mod
   module github.com/<owner>/meept-portal
   require github.com/caimlas/meept v0.0.0
   replace github.com/caimlas/meept => ../
   ```

   Caveat: `internal/` packages are import-restricted to the parent
   module. The portal either (a) places its Go files inside the meept
   module's import reach by declaring the same module path prefix, or
   (b) imports only the non-internal surface (`pkg/...`) and duplicates
   the few small shapes it needs. Decide at first build; (b) keeps the
   repos fully decoupled and the duplicated surface is small (key
   validation shape, constants).
4. Precedent: the upstreamer/sibling-repo pattern already used in this
   workspace (see `meept-development` skill, `uptractor-sibling-repo.md`)
   — siblings share a checkout without sharing history.
5. CI/build: the portal has its own Makefile; meept's Makefile gains
   nothing. meept's pre-commit gauntlet never runs on `portal/` paths.
   The one shared artifact is the daemon container image, built from
   meept's tree by the portal's build (or a shared `deploy/` script
   inside the nested repo referencing the meept checkout path).

This keeps the portal private (its remote is a separate private repo),
keeps meept's public repo clean of hosting code, and preserves the
compile-together benefit that motivated the monorepo option.

## Remaining open questions

3. Container runtime: Docker API first; Podman/containerd later.
4. Instance density: one container per tenant per host, sized by RAM
   (daemon + optional local LLM). Tenants who want local models need GPU
   hosts; everyone else can run provider-key-only instances cheaply.
5. Idle policy: stop after N days inactive? Session persistence is SQLite
   on a volume, so stop/start is safe; voice legs and llama-swap children
   must shut down cleanly with the daemon.
