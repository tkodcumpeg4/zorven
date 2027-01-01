# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Changed
- The monthly traffic usage period is now per organization. It starts on the day of the month the subscription started (the organization's creation day when there is no subscription row), clamped to the last day in shorter months, and a plan change starts a new period. Existing counters for the current calendar month are carried over by the migration; older `YYYY-MM` rows remain as history. `GET /api/v1/subscription` now returns `quota_period_start` and `quota_period_end`, and the dashboard overview shows the period and the number of days until it resets.

## [0.5.9] - 2027-01-01

### Added
- Bug reporting. Dashboard: a "Report a bug" button on every page and a "Bug reports" page with a message thread and a status (open, in progress, closed). Platform admins see every report, with a summary tab in the platform console.
- `zorven bug` (alias `report-bug`) command and a bug report form in the desktop application, also reachable from the tray menu. Optional diagnostics are shown before sending and secrets are masked.
- Public `POST /api/v1/bug-reports` endpoint (rate limited, no authentication required), thread endpoints under `/api/v1/bug-reports`, and an admin list under `/api/v1/admin/bug-reports`.
- Notification e-mails for new reports and replies. Recipients are read from the file named by `ZORVEN_BUG_NOTIFY_FILE` (default `/app/state/bug-notify`, one address per line); without it they go to the platform owners, and otherwise to `support@<platform domain>`.

### Changed
- Desktop and CLI client version 0.5.9. Version 0.5.8 was not published separately in this repository; its changes (bug reporting in the client) are included here.
- Enabling request capture now requires acknowledging a notice. `POST /api/v1/requests/capture` needs `acknowledged` and `notice_version`, and otherwise answers with `acknowledgement_required`. Disabling needs neither.
- Replaying a request with a method other than GET, HEAD or OPTIONS now requires `confirm: true`, and otherwise answers with `confirmation_required`. The dashboard asks before replaying.
- Closed bug reports are deleted 365 days after they were closed. Deleting an account removes the reporter's identity from their bug reports.

## [0.5.7] - 2027-01-01

### Changed
- Desktop and CLI client version 0.5.7. The client code in this repository is otherwise the same as in 0.5.6.
- Webmail: extra system mailboxes can be listed in a file (`ZORVEN_SYSTEM_MAILBOXES_FILE`, default `/app/state/system-mailboxes`, one name per line, `#` starts a comment). Unlike the environment variable, the file is read again on an in-place update.
- MCP tool descriptions say more clearly what each tool does.

### Fixed
- MCP: the Claude connector could not connect. The server advertised the `mcp` scope but answered `invalid_scope` when a client asked for it. Requested scopes are now narrowed to the supported ones, and `offline_access` is ignored instead of rejected.

## [0.5.6] - 2026-12-30

### Changed
- Desktop and CLI client version 0.5.6. The client code in this repository is otherwise the same as in 0.5.5.
- Updates pages from the second page on carry their own canonical address and a page number in the title. Pages past the end are marked `noindex`.

### Fixed
- Replaying a request closed its detail panel when the new response matched the original one. The API returned `null` for empty difference lists; it now returns `[]`, and the dashboard accepts both.
- The remote screen page showed a missing text key while connecting.
- API reference: `PATCH /api/v1/clients/{id}` (rename a client) was not documented.

## [0.5.5] - 2026-12-28

### Changed
- Desktop and CLI client version 0.5.5.
- Request bodies are no longer limited to 32 MB when the client is 0.3.8 or newer. They are streamed with flow control, so server memory stays bounded. Older clients keep the 32 MB limit.
- Uploads follow the tenant's bandwidth limit, as downloads already did, and usage counts the bytes actually transferred instead of the declared `Content-Length`.
- DMARC and TLS aggregate reports sent to `postmaster@`, `dmarc*@` and `tls*@` are filed in a "DMARC" folder and marked as read.
- New logo and app icons.

### Fixed
- Desktop: with "hide to tray on close" enabled, Quit in the tray menu removed the icon but left the app running in the background. It now exits.
- Self-hosting instructions: the `ADMIN_KEY` format, the wildcard certificate step and the client files a fresh install needs were missing or wrong, so following the README did not produce a working server.

## [0.5.4] - 2026-12-27

### Changed
- Desktop and CLI client version 0.5.4.

### Fixed
- `zorven settings` said that only the machine's owner sees the machine details. They are shown to you and to members of your organization who can see that machine. The source was already correct in 0.5.3; the published 0.5.3 client binaries carried the old text.

## [0.5.3] - 2026-12-27

### Added
- Machine details, opt-in: the client can share a hardware summary (operating system, processor, memory, disk, graphics) that the client list shows and `GET /api/v1/clients` returns (migration 0165). Turning it off deletes the stored summary.
- Anonymous diagnostics, opt-in: `zorven telemetry` selects the level (`off`, `crash`, `all`), and `zorven telemetry show` prints the exact report. Reports carry no IDs, and `DO_NOT_TRACK` is honoured. Reports go to the server the client is connected to; this open-source server does not collect them.
- Both permission questions are asked at the start of installation.

### Changed
- Desktop and CLI client version 0.5.3.

### Fixed
- The last outgoing UDP datagram could be missing from usage totals when a tunnel closed.

## [0.5.2] - 2026-12-27

### Added
- Create TCP and UDP tunnels directly: the tunnel form and `POST /api/v1/tunnels` accept `proto` (`http`, `tcp`, `udp`) and `exposure` (`port`, `sni`). If no public port is free the tunnel is rolled back and the call returns `port_unavailable`.
- Give an unnamed tunnel a name from the tunnel list or its settings.
- Rename a client from the panel (`PATCH /api/v1/clients/{id}`). A client created without a name takes the computer's name on its first connection (migration 0157).
- Optional separate content domain for tunnel addresses (`--tunnel-domain`, `ZORVEN_TUNNEL_DOMAIN`), so visitor content does not share a domain with the panel. Off by default.
- Restart into a new server binary without recreating the container: send `SIGUSR2` with the binary mounted at `/app/bin`.
- Linux screen sharing on GNOME Wayland through Mutter screen casts.
- Running `zorven` while a client is already running shows a menu (settings, status, start another client) instead of starting a second agent.
- Visitor pages (warning page, suspended link, report result, error page) follow the browser language: English and Turkish. JSON error responses are unchanged.
- The request log records which client served a request (`request_logs.client_id`, migration 0160).

### Changed
- Remote desktop is smoother on slow links: a limit on unsent socket data, screen frames ahead of bulk data, and an early sharp refresh when the picture settles.
- Clients reconnect faster after a planned server restart.
- Panel menu grouped by topic, with one page width and heading style across pages.
- Desktop and CLI client version 0.5.2 (they are released together).

### Fixed
- Signing in to the desktop app through the browser opened a 404 page when the panel runs on its own host.
- Tooltips in the tunnel settings window made its content shift sideways.
- A viewer joining a screen session could lose the monitor list.

## [0.4.1] - 2026-11-18

### Added
- Panel on phones: compact top bar with larger touch targets, the organization switcher on its own row, horizontally scrollable tab bars, and a card layout for the tunnel and client lists on narrow screens.
- Request log entries carry an optional `worker` field (`request_logs.worker`, migration 0125); it is empty unless a response was produced by an add-on layer.

### Changed
- Desktop and CLI client version 0.4.1 (they are released together).
- The API token route check understands Go `ServeMux` trailing wildcard patterns (`{name...}`).
- `/web/node_modules` is ignored even when it is a symlink.

## [0.4.0] - 2026-11-18

### Added
- Remote desktop: image clipboard transfer in both directions (PNG up to 8 MB, a new `screen_clipboard_image` feature negotiated on top of text clipboard; Windows DIB/PNG, Linux and macOS through the system clipboard tools). Browsers without image clipboard access fall back to the Zorven folder file upload.
- Remote desktop: monitor picker for multi-monitor machines (`screen_info`), live latency badge with browser-server and server-client round trip (`screen_ping`/`screen_pong`), full screen mode with a keyboard lock hint and extra shortcuts (Ctrl+Shift+Esc, Print Screen), automatic reconnect with a countdown, and touch gestures (tap, double tap, long press, two-finger scroll, pinch zoom, drag lock) with an on-screen keyboard and sticky modifier keys.
- Search engine bots are now verified by their published IP ranges in addition to reverse+forward DNS (Google, Bing, Yandex, Apple, Baidu, Naver, Seznam, Yahoo, DuckDuckGo, ChatGPT and Perplexity search bots); `scripts/update-bot-ranges.py` refreshes `server/botguard/botranges.json`. Requests that only spoof a bot name still get the human check.

### Changed
- Desktop and CLI client version 0.4.0 (they are released together).

## [0.3.9] - 2026-11-14

### Added
- Server build version embedded in the binary (`-X main.buildVersion`, `scripts/build-server.sh`, `ZORVEN_BUILD_VERSION` build argument in `deploy/Dockerfile`); shown in `zorven_build_info`, authenticated health/status, MCP server info and the startup log.
- WebSocket tunnels carry `X-Zorven-Request-Id` on the handshake and in the live request log.
- Non-root, read-only container mode: the server image defaults to uid 65532; `deploy/docker-compose.nonroot.yml` / `docker-compose.nonroot-web.yml` overrides and `deploy/ops/migrate-nonroot.sh` (dry-run, apply, automatic rollback). The base compose file keeps `user: "0:0"` until you switch.
- Lightweight ops scripts: `scripts/ops/metrics-watch.sh` (reads `/metrics` and `/readyz`, threshold alerts, cron/systemd example), `scripts/ops/uptime-check.sh`, `scripts/ops/upload-client-bins.sh`; `scripts/govulncheck.sh` now uses a known-exception gate and also scans `desktop`.
- Optional sign-up funnel events in the panel; they are sent only if a Umami `window.umami` object is present (the open edition loads no analytics script).
- `security` is part of the default system mailbox list.

### Changed
- Structured log field names unified across server and client (`tenant`, `client`, `tunnel`, `fqdn`, `adres`, `hata`, ...), guarded by tests; remaining mail `log.Printf` calls moved to `slog`.
- A request that reaches an expired ephemeral tunnel wakes the sweeper, so the API and panel show it as expired without waiting for the next minute.
- `www.` hosts redirect to the root domain for every marketing path, including release notes.
- Panel: better-auth 1.7.20, Nuxt 4.6.4 and transitive security updates; the web image installs with `npm ci`; the loading screen icon spins.

### Fixed
- Panics in per-session, per-stream and short-lived API goroutines (tunnel sessions, stream pumps, raw TCP/UDP proxy, WebSocket pumps, mail inbound SMTP) are recovered and counted instead of crashing the process; the inbound SMTP listener restarts on the same socket.
- Removing a tunnel replica now verifies that the client belongs to the caller's tenant (it could previously trigger a config push to another tenant's agent).
- An invitation with an explicit but invalid role returns 422 instead of silently becoming a member.
- With old agents, a response body with `Content-Length` that stalls for 60 seconds is closed instead of hanging.
- Bandwidth counters: a partial database failure while flushing usage re-queues only the tenants that could not be written (`store.FlushError`) instead of losing or double-counting deltas.
- The API token list shows non-privileged members only their own tokens (owners and admins still see all).
- Expired pending invitations are reported with an `expired` flag and the invitation page explains it; invitation accept/create are serialized with the member quota lock hook.
- Sign-up CAPTCHA reports `missing_fields` precisely when the token or answer is absent.
- Remote MCP identity cache is dropped as soon as an API token is revoked or rotated, and its TTL is 10 seconds.
- Mail: delivery to a mailbox that does not exist is a permanent rejection (550, unknown recipient); a missing tenant lookup is no longer a temporary 451.
- Client configuration precedence: explicit `--server` / `--token` values are no longer overridden by a saved config file.
- Account deletion: the Bearer-token pre-check now applies, and the password is verified before any blocker information is revealed.
- Desktop 0.3.9: links to the website carry a `utm_source=desktop` tag; SDK READMEs and announcement e-mails carry source tags as well.

## [0.3.8] - 2026-11-11

### Added
- Zorven Net: WireGuard-based port sharing between devices (shares, nodes, `zorven up/down/autostart`, local control socket, panel Shares page).
- MCP server (remote endpoint and `zorven mcp` over stdio) and an OAuth 2.1 authorization server for custom connectors; connected-apps tab and connect card in the panel.
- TCP and UDP tunnel metrics (connections, rejections, bytes, durations, RTT/loss), monthly usage metering, tunnel connection-quality view.
- Authoritative DNS verification for custom domains, two-step tunnel picker, custom 404 pages, `/updates` path (old `/guncellemeler` redirects), Go SDK.
- Remote screen "screen2" mode: binary tile protocol (only changed 64x64 tiles, JPEG/PNG/solid per region, adaptive quality/fps), canvas compositing in the panel; legacy MJPEG/H.264 kept for old clients.
- Per-viewer screen settings: shared capture with a server-side tile store; each viewer gets its own fps and one of two quality layers without affecting others.
- Multi-viewer screen sessions, server-enforced view-only, remote cursor overlay, text clipboard sync (Windows), Ctrl+Alt+Del and shortcut menu, input status badge (applied / blocked by an elevated window / unsupported).
- File transfer inside a screen session (drag and drop upload, download from an allowed folder; size limits, safe names, no overwrite, sha256 check).
- Remote input on Linux (X11 XTEST) and macOS capture/input without cgo (purego; macOS 15+ capture needs ScreenCaptureKit, not included yet).
- Updates / changelog pages with RSS, admin editor, JSON import/export, and opt-in announcement emails (consent at signup, one-time banner, safe unsubscribe page, RFC 8058 one-click, resumable sending).
- MTA-STS mode and max_age configurable via env; the policy id is logged at startup.
- Reserved port pool across several public IPs (TCP_BIND_IP1/2, ZORVEN_TCP_BIND_IPS, ZORVEN_TCP_HOSTS in the compose file).
- Panel language selector is a dropdown.

- Tunnel bot protection: suspicious-traffic or always-on proof-of-work challenge page, verified-bot allowlist, TLS fingerprint scoring, per-tunnel rate limiting (block or challenge), path exclusions; new "Security" tab per tunnel.
- Tunnel WAF (log or block, optional body inspection, per-rule disable) and country (Geo) allow/deny rules from a local MMDB (`scripts/geo-update.sh` fetches DB-IP Lite); all plan gates resolve to "allowed" in the open edition.
- Zorven CAPTCHA: a Turnstile-style embeddable widget (`/captcha/v1/api.js`, proof-of-work in a Web Worker, light/dark), challenge/solve/renew and a Turnstile-compatible `siteverify`, tenant site keys with domain lists and difficulty, optional first-party pass cookie, panel page and OpenAPI entries.
- Sign-up protection: platform CAPTCHA on the email/password form.
- MCP: `full` OAuth scope (same authority as the dashboard session, with step-up and an excluded-endpoint list), connected-apps badges, and a per-tunnel MCP mode (keys, call log, stats, test, session revocation) behind the tunnel.
- Remote screen: H.264 video mode (Windows Media Foundation encoder, automatic switch on motion, bit-rate feedback, WebCodecs playback), viewer performance panel, DXGI desktop capture and a SYSTEM-service screen helper for the login screen.
- Full network layer (Zorven Net mode B): OS TUN device on the desktop app and CLI (`zorven net up/down`, wintun download on Windows), direct P2P paths via STUN + hole punching, virtual DNS, per-device filter rules.
- CLI: Turkish/English messages, `zorven settings` terminal UI, table output, privilege checks and a legacy service unit migration; desktop app language setting.
- Client posture and device-certificate request code (dormant: the open server does not negotiate these features).
- Live connection view and per-IP connection limits for raw TCP/UDP tunnels.

### Changed
- Remote screen control (input, clipboard, files, shortcuts) is limited to tenant owners and admins; members can only watch. The decision is made when the screen ticket is issued.
- Panel session cookie uses the `__Host-` prefix over HTTPS and a conflicting duplicate cookie is treated as signed-out (cookie-tossing protection).
- Go toolchain 1.27.4 (`go 1.26`), golang.org/x/net and x/crypto updated; server image `golang:1.27.4-alpine`.
- Tunnel data path: per-stream flow-control credit (agent and server), request credit for HTTP exchanges, batched agent writes and a bounded stream queue; slow visitors no longer stall other streams on the same agent connection. Tunnel requests carry `X-Zorven-Request-Id`.
- Authentication: concurrency gate and per-IP failure quota for argon2 checks, short-lived verification caches (API tokens, Basic access, mail app passwords).
- Graceful shutdown: in-flight requests drain before background jobs stop and final log batches are flushed before the database pool closes; `/readyz` returns 503 while draining.
- Observability: API metrics with request IDs and panic recovery, `--log-format json` (`ZORVEN_LOG_FORMAT`), goroutine supervisors (restart or controlled exit on panic), process and event metrics, startup memory-limit log; validated numeric env vars.
- Compose: log rotation, `no-new-privileges`, dropped capabilities, memory limits (`GOMEMLIMIT`, `ZORVEN_MEM_LIMIT`), health checks, 30 s stop grace period.
- Dashboard host serves `robots.txt` (disallow all) and `X-Robots-Tag: noindex` on HTML.

### Fixed
- An invalid `ZORVEN_SECRET_KEY` now stops startup instead of silently storing secrets in plain text; URL-safe keys are normalized.
- `null` JSON bodies are rejected with 400 (a `null` access setting reset it, a `null` token request created a full-scope token).
- Request logs survive short database outages (bounded buffer, retries, dropped counter); control characters in logged path/host/method are escaped.
- Expired ephemeral tunnels return 410 immediately; a tenant can reuse its own free scoped name; traffic-policy and policy headers/redirects are validated on save (422).
- Agent: aborted response bodies end with an error frame, local dial timeout, reconnect backoff with jitter after a clean server close; transient `Accept` errors (EMFILE) no longer stop listeners.
- Cancelling a browser/visitor request no longer drops the whole agent WebSocket connection (server and client, with regression tests).
- CSP blocked blob: images and media, which left MJPEG/H.264 screen sharing black.
- Markdown links with nested parentheses; a rejected link no longer leaks characters into the output.

### Added
- Request body capture (opt-in): stored in Postgres (`request_captures`), gzip + AES-GCM with `ZORVEN_SECRET_KEY`, body cap and cache size via env, optional tablespace (`ZORVEN_CAPTURE_TABLESPACE`), pruned by retention (`ZORVEN_CAPTURE_RETENTION_DAYS` upper bound).
- Reserved TCP/UDP port pool (`ZORVEN_TCP_PORT_MIN/MAX`, `ZORVEN_TCP_BIND_IPS`): allocations are (IP, port) pairs, one pool per IP, quarantine before a freed port is reused; port mode and SNI mode both remain.
- Visitor sessions for protected tunnels: per-tunnel TTL (15 min - 30 days), optional sliding renewal with a 7-day absolute cap, "end all sessions" / per-identity revocation, events in `tunnel_access_events`.
- Custom domains: apex domains get A-record instructions (CNAME is not allowed at the apex), subdomains get CNAME or A as alternatives, wildcard hint when a root domain is added; DNS check asks the authoritative name servers first (no stale resolver cache) and reports pointed / apex / wildcard.
- `GET /api/v1/my-ip` returns the caller's public IP.
- Second, offline recovery key for signed client updates, with a key loss / leak runbook.

### Changed
- Content-Security-Policy is enforced by default (`ZORVEN_CSP_MODE=report` to roll back); `unsafe-eval` only on the API reference page.
- Unauthenticated `/api/v1/status` no longer reveals the server version or the connected client count.

### Fixed
- TCP tunnels: the client registers a stream before acknowledging it, so the first data packet of a new connection is no longer dropped under concurrency.
- `scripts/build-clients.sh` no longer deletes `dist/desktop.json` before signing it.

### Added (earlier)
- Panel language defaults to the browser language on first visit (Turkish -> Turkish, anything else -> English); a saved choice always wins.
- Mail client auto-setup hosts (`autoconfig.mail.<platform>`, `autodiscover.mail.<platform>`) get their own ACME certificates, since the wildcard does not cover two-level names.
- Web door: IPv6 grants match the whole /64 prefix (privacy addresses rotate); IPv4 stays exact.
- Remote terminal: persistent sessions (the shell lives on the client for 30 minutes after a disconnect, 256 KB replay buffer, owner-bound), tabs that survive page changes and refreshes, search, links, WebGL rendering, copy/paste, automatic reconnect, and a shell picker (client-side shell discovery; Zorven zsh/bash profile with color and UTF-8 environment).
- Signed client updates: release manifests are verified with an embedded ed25519 public key, downgrades and same-version updates are refused; `keygen`/`sign` tools and a signing step in `scripts/build-clients.sh`.
- MTA-STS policy served at `mta-sts.<platform>/.well-known/mta-sts.txt` (`ZORVEN_MTA_STS_MODE`, default `testing`).
- Signed-session revocation: GitHub session cookies are re-evaluated against the database on every request (real member role, logout revokes older cookies).
- Branded visitor sign-in pages (Basic password form, OAuth) for protected tunnels; Zorven session cookies are stripped before requests reach the backend.
- Access statistics (`tunnel_access_events`, access-events API, per-tunnel stats tab in the panel).
- Web door for raw TCP/UDP tunnels (sign in on a web page to allow your IP for a limited time), with grant revocation and live disconnect.
- Mail apps: IMAP and authenticated SMTP submission, revocable app passwords, Thunderbird autoconfig / Outlook Autodiscover / Apple `.mobileconfig`, local delivery, raw message bytes, and mail folders (panel setup guide included).
- Rejected-request logging with a reason (`request_logs.reject_reason`), badge and filter in the panel.
- Clients report their real version; the panel shows an "update available" badge.
- Tenant-scoped names are the default hostname kind (`kind: scoped|short`); brand and reserved-name protection for short names and slugs.
- Policy engine (deny, redirect, set header, rate limit, require mTLS), WAF, and webhook signature verification.
- Secret Vault (AES-256-GCM) referenced from policies and webhook configs.
- Load balancing across replicas with health checks and failover.
- Raw TCP, UDP (advanced options), and SNI passthrough tunnels; per-tunnel mutual TLS; path-based routing.
- Private network: `zorven connect` / `zorven forward`, subnet routing.
- Request inspector with replay and replay diff, metrics, alerts, abuse reports.
- Projects, organizations, team invitations, scoped API tokens, REST conventions and OpenAPI.
- Ephemeral tunnels, Go / Node.js / Python SDKs, device settings and remote agent configuration.
- Configurable log retention via `ZORVEN_LOG_RETENTION_DAYS` (default 30).
- `docs/OPEN-CORE.md` describing the open/commercial split.

### Fixed
- Desktop: the embedded agent CLI no longer overwrites the desktop executable; desktop auto-update is disabled and the manifest only carries `windows/amd64` under the `+cli` key.
- Client: `zorven update` run by hand now loads the server settings and reports its result and errors.
- Hostnames: custom-domain duplicates of a verified or platform name return 409; FQDN lookup picks the authoritative row.
- Panel: a failed `nuxt generate` can no longer ship a stale build; `index.html` and `_nuxt` assets always come from the same build.

### Security
- CSRF: stricter Origin checks in production (loopback and plain-http origins rejected on a production platform domain); loopback trusted origins only outside production in the panel auth.
- Better Auth session cookies are signature-verified with `BETTER_AUTH_SECRET`; raw session tokens are no longer accepted as Bearer. Set the same secret for the server and the web service.
- A generated admin key is written to a 0600 file (`ZORVEN_ADMIN_KEY_FILE`, default `zorven-admin-key.txt`) instead of stdout/logs.
- TOTP codes cannot be replayed within their validity window; `get-session` no longer exposes the session token; `@nuxtjs/i18n` removed (vue-i18n 11 used directly), nodemailer 10.
- Content-Security-Policy no longer allows Google Fonts; the API reference page pins Scalar to a fixed version with SRI.
- Inspector: sensitive captured headers (Authorization, Cookie, Set-Cookie, X-Api-Key, ...) are masked for everyone except owners/admins; replay is restricted to owners/admins.
- Remote terminal and screen tickets are single-purpose (cross use refused), WebSocket exemption is limited to the real endpoints, and tickets are issued to owners/admins only.
- Members are read/create-only: security settings, deletions and token rotation require owner/admin; unknown roles are rejected.
- Install scripts validate token and server parameters; embedded values are single-quoted.
- Visitor and Basic-auth keys are derived with HKDF using purpose labels; production refuses to start without required secrets; open-redirect validator shared; visitor token purpose tag.
- Policy/WAF: rules that fail to compile fail closed (503), unknown secret references are rejected (422), WAF scans whole fields up to a 64 KB cap.
- Request-path validation and SSRF block list extended; `%00` in path parameters returns 404; failed device-approval attempts are rate limited; CSP (report-only) and Permissions-Policy headers on panel responses; Go toolchain pinned to 1.26.6 with a `govulncheck` CI step.

### Changed
- Entitlements remain a no-op (everything allowed, unlimited), extended with the new feature checks.
- Panel: billing, plan-upgrade, and throttle screens removed; dashboard shows unlimited usage.
- `deploy/docker-compose.yml` and `.env.example` simplified for self-hosting (no cluster or analytics services, placeholders only).
- Test fixtures no longer contain real hosts or addresses.
- Webmail: sending to external addresses is no longer limited to a paid plan.

### Removed
- Clustering flags and services, service accounts, SSO, audit log, log sinks, zero-trust conditions, add-on requests, Pro trial, device tags, platform plan-change endpoint and plan labels.
