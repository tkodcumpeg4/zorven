<p align="center">
  <a href="https://zorven.app/en/"><img src="docs/logo.svg" alt="Zorven" width="96" height="96"></a>
</p>

<h1 align="center">Zorven</h1>

<p align="center">
  <strong>Publish a service running on your computer or server at a secure public HTTPS address with one command.</strong><br>
  Self-hostable, open-source tunnels with a built-in security layer, private networking and remote access.
</p>

<p align="center">
  <a href="https://github.com/tkodcumpeg4/zorven/releases/latest"><img src="https://img.shields.io/github/v/release/tkodcumpeg4/zorven?label=release&color=059669" alt="Latest release"></a>
  <a href="https://github.com/tkodcumpeg4/zorven/actions/workflows/test.yml"><img src="https://github.com/tkodcumpeg4/zorven/actions/workflows/test.yml/badge.svg?branch=main" alt="Tests"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-AGPL--3.0-blue.svg" alt="License: AGPL-3.0"></a>
  <a href="https://go.dev"><img src="https://img.shields.io/badge/Go-1.26+-00ADD8.svg" alt="Go 1.26+"></a>
</p>

<p align="center">
  <a href="https://zorven.app/en/">Website</a> ·
  <a href="https://zorven.app/en/docs">Docs</a> ·
  <a href="https://github.com/tkodcumpeg4/zorven/releases/latest">Downloads</a> ·
  <a href="#self-host">Self-host</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

Zorven is an alternative to ngrok, Cloudflare Tunnel and Pangolin that you can run on your own server.
No port forwarding, no static IP, no firewall changes: the client only makes an
outbound connection, so it works behind CGNAT, home routers and corporate firewalls.

## Quick start

You need a Zorven server: [host your own](#self-host), or use the hosted service at
[zorven.app](https://zorven.app/en/), which has a free plan. Then, on the machine that runs your app:

```bash
# 1. Download the client (Linux x86-64 here; other platforms are under "Clients")
curl -fsSL -o zorven https://github.com/tkodcumpeg4/zorven/releases/latest/download/zorven-linux-amd64
sudo install -m 755 zorven /usr/local/bin/zorven

# 2. Point it at your own server (skip this for the hosted service, it is the default)
zorven config set-server yourdomain.com:443

# 3. Save your client token once (create it in the dashboard)
zorven authtoken zrv_live_...

# 4. Publish the app running on port 3000
zorven 3000
```

The client prints the public address, for example:

```text
Public URL:   https://laptop-3000--acme.yourdomain.com
```

**Always on.** To keep tunnels running after a reboot, install the client as a background service
instead. The installer asks for your token, and you add tunnels from the dashboard:

```bash
curl -fsSL https://<your-server>/install.sh | sudo bash
```

Other shapes of the same idea:

```bash
# Raw TCP (database, game server, SSH): define a TCP tunnel in the dashboard, then
zorven --local localhost:25565
# Share a port privately with one person, end-to-end encrypted (no public address)
zorven share 5432 --to ali@company.com --name db     # recipient: zorven access db --local 5432
```

A temporary tunnel that removes itself: `zorven ephemeral 3000`.

## How it works

```mermaid
flowchart LR
    V[Visitors] -->|HTTPS / TCP / UDP| S
    subgraph srv [Your Zorven server]
      S[Ingress: TLS, policies, WAF, bot protection] --> H[Tunnel hub]
    end
    H <-->|"one outbound encrypted tunnel"| C[zorven client]
    C --> L[localhost:3000]
```

The client dials the server (`wss://<server>/_tunnel/v1/connect`), authenticates with
a token and keeps one multiplexed connection open. The server terminates public TLS,
maps the hostname to a tunnel, applies your security rules, and sends the request down
that connection to your local service. Because the connection is always opened from
the inside, nothing needs to be forwarded or opened on your router or firewall.

## What you can use it for

- **Demo and preview URLs.** Show a work-in-progress app to a client with a real HTTPS link.
- **Webhook testing.** Receive Stripe, GitHub or Slack callbacks on your laptop, inspect and replay them, and drop forged ones with signature verification.
- **Self-hosting from home.** Serve a site or API from a machine behind CGNAT or a dynamic IP, on your own domain.
- **Remote support.** Open a browser terminal or share a screen (with file transfer) on a machine you are helping.
- **Team private network.** Give colleagues access to a database or internal service without exposing it to the internet (`zorven share`, `zorven connect`, Zorven Net).
- **MCP servers and AI agents.** Publish your own MCP server, or run `zorven mcp` so an AI assistant gets controlled access to your tunnels.
- **Protecting a public app.** Put a WAF, bot protection, rate limits, geo rules and CAPTCHA in front of an app that has none.
- **Game servers and raw ports.** Reserved TCP/UDP ports and SNI passthrough for non-HTTP traffic.

## Features

**Tunneling**
- HTTP, WebSocket and SSE with streaming bodies; raw TCP and UDP tunnels; SNI-based TLS passthrough on :443
- Automatic hostnames and custom domains with ACME TLS and authoritative DNS verification
- Path-based routing, load balancing with health checks, ephemeral tunnels

**Security at the edge**
- Policy engine (deny, redirect, set header, rate limit, require mTLS) with path, method, geo and IP-list conditions
- Visitor login (Basic, Google, GitHub) with branded sign-in pages; per-tunnel IP allow-lists
- WAF (OWASP-lite rules, log or block), country (Geo) rules from a local database
- Bot protection (challenge page, TLS fingerprint scoring, verified-bot allowlist) and per-tunnel rate limiting
- Zorven CAPTCHA: an embeddable, Turnstile-style widget with proof-of-work and a compatible `siteverify`
- Mutual TLS, webhook signature verification (GitHub, Stripe, GitLab, Shopify, Slack), Secret Vault (AES-256-GCM)
- Web door: visitors sign in on a web page to temporarily unlock a raw TCP/UDP port

**Private network (Zorven Net)**
- WireGuard-based port sharing with chosen users, groups or devices (`zorven share` / `zorven access`)
- Direct peer-to-peer paths (STUN and hole punching) with relay fallback
- Full network layer (OS TUN device: `zorven net up`), SOCKS5 gateway (`zorven connect`), `zorven forward`

**Remote access**
- Browser terminal (PTY) and screen sharing with multi-viewer sessions, H.264 video mode, clipboard and file transfer
- Off by default; enabled per client with `--enable-terminal` / `--enable-screen`

**AI / MCP**
- MCP server (remote endpoint and `zorven mcp` over stdio), OAuth 2.1 for custom connectors, per-tunnel MCP mode with keys and call log

**Observability**
- Live request log, request inspector with replay and replay diff, per-tunnel and TCP/UDP metrics
- Rejected-request log with reasons, access statistics, error-rate alerts, abuse reports

**Teams and mail**
- Organizations, projects, members, e-mail invitations, scoped API tokens
- Self-hosted webmail (inbound and outbound, DKIM/SPF/DMARC) plus IMAP/SMTP access for Gmail, Outlook, Apple Mail and Thunderbird

**Clients**
- CLI with background service, self-update and an interactive `zorven settings` screen; desktop app (Windows, macOS, Linux)
- Dashboard in English and Turkish; REST API with OpenAPI spec; SDKs for Go, Node.js and Python (`sdk/`)

## Self-host

You need a VPS with a public IP, a domain, and Docker with the Compose plugin.

**1. DNS.** Point two A records at the server: `yourdomain.com` and `*.yourdomain.com`.
For webmail also add an MX record for `mail.yourdomain.com` plus SPF, DKIM and DMARC TXT records.

**2. Ports.** Open 80 and 443. Optional: 25 (inbound mail), 993/587/465 (mail apps),
10000-10099 TCP and UDP (reserved ports for raw tunnels), 3478/udp (STUN for direct P2P).

**3. Configure and start.**

```bash
git clone https://github.com/tkodcumpeg4/zorven.git
cd zorven/deploy
cp .env.example .env

# generate the secrets
sed -i \
  -e "s|^ADMIN_KEY=.*|ADMIN_KEY=zrv_admin_$(openssl rand -hex 8)_$(openssl rand -hex 32)|" \
  -e "s|^POSTGRES_PASSWORD=.*|POSTGRES_PASSWORD=$(openssl rand -hex 24)|" \
  -e "s|^BETTER_AUTH_SECRET=.*|BETTER_AUTH_SECRET=$(openssl rand -hex 32)|" .env

# then set PLATFORM_DOMAIN, ACME_EMAIL and SMTP_FROM to your own values
nano .env

# temporary self-signed certificate, replaced in step 4
mkdir -p certs
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj "/CN=yourdomain.com" \
  -keyout certs/server.key -out certs/server.crt

docker compose up -d
```

The first start builds the images, so it takes a few minutes.

**4. TLS certificate.** The dashboard and all `*.yourdomain.com` tunnel addresses use the certificate
in `deploy/certs`, and clients refuse to connect until it is a trusted one. Get a wildcard certificate
with any ACME client that supports the DNS challenge, for example [acme.sh](https://github.com/acmesh-official/acme.sh)
(shown with Cloudflare DNS; other providers have their own `--dns` name):

```bash
export CF_Token="..."
acme.sh --issue --server letsencrypt --dns dns_cf -d yourdomain.com -d '*.yourdomain.com'
acme.sh --install-cert -d yourdomain.com \
  --fullchain-file "$PWD/certs/server.crt" --key-file "$PWD/certs/server.key"
```

The server picks up the new files without a restart, also on renewal. Custom domains you add in the
dashboard get their own certificates automatically.

**5. Add the client files.** Your server hands out the client through `install.sh`, but a fresh
install has no client files yet. Copy them from the latest release:

```bash
mkdir -p clients && cd clients
base=https://github.com/tkodcumpeg4/zorven/releases/latest/download
for f in SHA256SUMS manifest.json manifest.json.sig \
  zorven-linux-amd64 zorven-linux-arm64 zorven-linux-arm \
  zorven-darwin-amd64 zorven-darwin-arm64 \
  zorven-windows-amd64.exe zorven-windows-arm64.exe \
  wintun-amd64.dll wintun-arm64.dll wintun-LICENSE.txt; do
  curl -fsSLO "$base/$f"
done
sha256sum -c --ignore-missing SHA256SUMS
cd ..
bash ../scripts/ops/upload-client-bins.sh clients
```

Repeat this step after a new release to update your clients.

**6. First account and first tunnel.** Open `https://panel.yourdomain.com`, sign up (each new
account gets its own organization), confirm your e-mail address and create a client token. The
confirmation mail is sent by the bundled mail service, so outbound port 25 must be open at your
provider. Then connect a client as shown in
[Quick start](#quick-start).

Platform administration (the Platform page, all tenants) uses the `ADMIN_KEY` from your `.env`.

Optional settings (Secret Vault key `ZORVEN_SECRET_KEY`, OAuth logins, Geo database via
`scripts/geo-update.sh`, IP lists) are documented inline in
[deploy/.env.example](deploy/.env.example). Back up the database with `deploy/backup.sh`.
Protocol and transport details: [docs/protokol-uyumluluk.md](docs/protokol-uyumluluk.md),
[docs/zorven-network-transport.md](docs/zorven-network-transport.md).

## Clients

| Platform | Install |
|---|---|
| Linux, macOS (background service) | `curl -fsSL https://<your-server>/install.sh \| sudo bash` |
| Windows (PowerShell, background service) | `irm https://<your-server>/install.ps1 \| iex` |
| Manual download | [Latest release](https://github.com/tkodcumpeg4/zorven/releases/latest): CLI for Linux, macOS and Windows, Windows installer, Linux desktop app |

The attached files are the official builds, the same ones served at
[zorven.app/en/download](https://zorven.app/en/download). Check them against `SHA256SUMS`. The Windows
and macOS files are not code-signed yet, so the operating system may show a warning.

Handy commands: `zorven status`, `zorven up` (run as a background service, start at boot),
`zorven update`, `zorven settings`. The desktop app (Wails) lives in `desktop/` and offers
the same tunnels, private network and remote access with a graphical interface.
Build the client yourself with `cd client && go build -o zorven .`

## Comparison

How the self-hosted editions differ. Checked against each project's documentation on 2026-12-28.

| | Zorven | Pangolin | NetBird |
|---|---|---|---|
| Main focus | Publishing services | Publishing services | Device-to-device network |
| License | AGPL-3.0 open core | AGPL-3.0 community edition, commercial enterprise edition | BSD-3-Clause; server components AGPL-3.0 |
| Raw TCP / UDP | Yes, from the dashboard | Yes, needs a config flag, a Traefik entry point and a restart | Yes (reverse proxy, beta) |
| Private network | WireGuard, direct or relayed | WireGuard, peer to peer | WireGuard mesh, with exit nodes and IPv6 |
| WAF and bot protection | Built in | See their docs | Not in the reverse proxy docs |
| Request inspector with replay | Yes | Not verified | Access logs only |
| Remote access in the browser | Terminal, screen sharing, file transfer | SSH, RDP, VNC | SSH, RDP, VNC |
| Mobile apps | No | See their docs | Android, iOS |
| Maturity | New, small community | 24,000+ GitHub stars | 32,000+ GitHub stars |

If your main need is a mesh between many devices, or phones, NetBird is the better fit. ngrok and
Cloudflare Tunnel solve the same publishing problem, but their public endpoint is their own service
and you can't host it yourself. Longer comparisons:
[ngrok](https://zorven.app/en/ngrok-alternative),
[Cloudflare Tunnel](https://zorven.app/en/cloudflare-tunnel-alternative),
[Pangolin](https://zorven.app/en/compare/zorven-vs-pangolin).

**Current limits:** request bodies through clients older than 0.3.8 are limited to 32 MB, the private network is IPv4 only, and
there is no mobile app.

## Build from source

Zorven is a Go workspace (`go.work`) with a Nuxt dashboard and SDKs under `sdk/`.

```bash
cd server && go build ./...
cd ../client && go build -o zorven .
cd ../web && npm install && cd .. && bash scripts/build-dashboard.sh   # runs `nuxt generate` and embeds the result in server/webdist
```

| Path | What |
|------|------|
| `server/` | Tunnel server, ingress proxy, policy/WAF engine, HTTP API, webmail, Postgres store |
| `client/` | CLI tunnel agent (`zorven`) |
| `desktop/` | Desktop app (Wails) |
| `shared/` | Wire protocol shared by client and server |
| `sdk/` | Go, Node.js and Python SDKs |
| `web/` | Nuxt dashboard (embedded into the server) |
| `deploy/` | Docker Compose self-hosting stack |

## Open core

This repository is the complete tunneling product under **AGPL-3.0**: server, clients, SDKs,
dashboard, webmail and remote access, with no feature gates or quotas when you host it yourself.

A few extras for running Zorven as a paid multi-tenant service are **not** in this repository and are
licensed commercially. The main ones:

- Billing, plans and subscriptions
- Multi-node high availability
- Enterprise sign-in (OIDC and SAML) with group mapping
- Audit log and log export to external systems
- Zero-trust conditions, device certificates and device posture
- Service accounts
- Zorven Apps (deploying Docker apps to your own machine through the client)

[docs/OPEN-CORE.md](docs/OPEN-CORE.md) has the exact split.

## Third-party data

Country-level geolocation (tunnel Geo rules) reads a local MMDB file; no IP is
sent to any third party. Fetch it with `scripts/geo-update.sh`, which downloads
the free DB-IP Lite Country database (a monthly cron is enough).

IP Geolocation by DB-IP (https://db-ip.com), licensed under CC BY 4.0.

## Contributing

Issues and pull requests are welcome. By contributing you agree that your
contributions are licensed under the AGPL-3.0. Please open an issue to discuss
substantial changes before starting.

## Security

Please report vulnerabilities privately; see [SECURITY.md](SECURITY.md).

## License

Copyright (C) 2026 the Zorven authors.

This program is free software: you can redistribute it and/or modify it under
the terms of the **GNU Affero General Public License, version 3**, as published
by the Free Software Foundation. See [LICENSE](LICENSE) for the full text.

The AGPL requires that if you run a modified version of Zorven as a network
service, you must make the corresponding source of your modified version
available to its users.
