# WOL Server

A lightweight, self-hosted Wake-on-LAN server with a web UI and HTTP API. Wake
your PC from anywhere on your network with a single click — or integrate it into
scripts and automation via API keys.

## Features

- **Web UI** — Clean dashboard with one-click wake, config management, and API key administration
- **HTTP API** — Trigger wake via `POST /api/wake` with an API key header — use from scripts, shortcuts, or Home Assistant
- **API key auth** — Generate and manage keys through the UI; each key has an optional expiry
- **Database-backed** — SQLite stores users, sessions, API keys, and WOL configuration
- **Docker-native** — Multi-stage Dockerfile, compose file with named volume, healthcheck
- **Zero JavaScript** — UI built with htmx and Pico CSS; the only JS line is a clipboard copy button
- **Single binary** — Statically-linked Go binary with embedded templates, no runtime dependencies beyond SQLite

## Tech Stack

| Layer          | Technology                                              |
|----------------|---------------------------------------------------------|
| Backend        | Go 1.23, `net/http` (stdlib router)                     |
| Templates      | [templ](https://github.com/a-h/templ) — type-safe, compiles to Go |
| Interactivity  | [htmx](https://htmx.org) 2.x via CDN — no hand-written JS |
| Styling        | [Pico CSS](https://picocss.com) 2.x via CDN — class-less semantic CSS |
| Database       | SQLite via [modernc.org/sqlite](https://modernc.org/sqlite) (pure Go, no CGO) |
| Auth           | bcrypt (passwords), SHA-256 (API keys), random 128-bit session tokens |
| Deployment     | Docker + Compose, single binary image + named volume    |

## Prerequisites

- **Go 1.23+** (local development / build from source)
- **Docker & Docker Compose** (recommended deployment)
- **templ CLI** (template code generation — `go install github.com/a-h/templ/cmd/templ@latest`)
- The target PC must have Wake-on-LAN enabled in BIOS and OS network adapter settings

## Installation

### Docker (recommended)

```bash
# Clone the repo
git clone https://github.com/youruser/wol-server.git
cd wol-server

# Start the service
docker compose up -d

# View logs
docker compose logs -f
```

The server starts on `http://localhost:8080`. The SQLite database is persisted in
a Docker named volume (`wol-data`).

To change the port, set `SRV_PORT` in `.env` or pass it inline:

```bash
SRV_PORT=9090 docker compose up -d
```

### Build from source

```bash
git clone https://github.com/youruser/wol-server.git
cd wol-server

# Generate template code
templ generate

# Build
go build -o wol-server ./cmd/server

# Run
./wol-server
```

### Migration CLI

The Docker image and source build both include a `wol-migrate` binary for
managing database migrations:

```bash
# Run migrations (idempotent — safe to run on every deploy)
wol-migrate up

# Show current state
wol-migrate status

# Drop all tables (destructive!)
wol-migrate down
```

## Configuration

The server reads two environment variables at startup. All WOL-specific settings
are managed through the web UI and stored in SQLite.

| Variable      | Default    | Description             |
|---------------|------------|-------------------------|
| `SRV_PORT`    | `8080`     | HTTP listen port        |
| `WOL_DB_PATH` | `./wol.db` | SQLite database path    |

Docker Compose sets both automatically. In Docker, mount a volume at `/data` and
set `WOL_DB_PATH=/data/wol.db`.

## Usage

### First-run setup

1. Open `http://localhost:8080` in a browser.
2. You'll see a setup form — choose a username and password (at least 8 characters).
3. After creating your account, you're redirected to the dashboard.
4. Navigate to **Settings** and configure your target PC's MAC address.

### Dashboard

The dashboard shows your current WOL configuration and a **Wake PC** button. Click
it to send a magic packet to the configured MAC address. A green banner confirms
the packet was sent.

### Settings

Configure all WOL parameters:

| Setting            | Example               | Description                              |
|--------------------|-----------------------|------------------------------------------|
| MAC address        | `AA:BB:CC:DD:EE:FF`   | Target PC's MAC (colons or dashes)       |
| Broadcast address  | `192.168.1.255`        | LAN subnet broadcast (not `255.255.255.255` in Docker) |
| WOL port           | `9`                    | UDP port for magic packet                |
| Session TTL (hours) | `168`                 | How long login sessions last (7 days)    |
| API key TTL (days) | `0`                    | Days until new API keys expire (0 = never) |

> **Docker note:** Use your LAN's subnet broadcast address (e.g. `192.168.1.255`),
> not `255.255.255.255`. The all-nets broadcast is trapped inside Docker's virtual
> network and never reaches physical LAN hosts.

### API Keys

Navigate to **API Keys** to manage programmatic access:

1. Click **Generate New Key** to create an API key.
2. **Copy the key immediately** — it's shown only once and stored as a SHA-256 hash.
3. Use the key to call `/api/wake` from scripts or automation tools.
4. Delete keys you no longer need.

## API Reference

All API endpoints return JSON unless otherwise noted. The web UI pages return
HTML rendered server-side via templ + htmx.

### Public

**`GET /api/health`** — Health check, no auth required.

```
200 OK
{"status":"ok"}
```

### Session-authenticated (cookie-based, for the web UI)

**`POST /api/setup`** — Create the first admin user. Returns `409 Conflict` if a user already exists.

**`POST /api/login`** — Login with username and password. Sets session cookie, redirects to `/`.

**`POST /api/logout`** — Clears session cookie, redirects to `/login`.

**`GET /api/config`** — Read all WOL configuration.

```
200 OK
{
  "mac_address": "AA:BB:CC:DD:EE:FF",
  "broadcast_addr": "192.168.1.255",
  "wol_port": "9",
  "session_ttl_hours": "168",
  "api_key_ttl_days": "0"
}
```

**`PUT /api/config`** — Update WOL configuration. Accepts form-encoded body with any subset of keys.

**`GET /api/apikey`** — List API keys (fingerprints only — raw keys are never returned).

**`POST /api/apikey`** — Generate a new API key. Returns the raw key once.

```
201 Created
{"status":"ok","key":"a1b2c3d4...","label":"default","message":"Copy this key now — it won't be shown again."}
```

**`DELETE /api/apikey/{id}`** — Delete an API key by ID.

### Wake (session cookie or API key)

**`POST /api/wake`** — Send a WOL magic packet to the configured MAC address.
Accepts either a session cookie or an `X-API-Key` header.

```
# Using API key
curl -X POST http://localhost:8080/api/wake -H "X-API-Key: your-key-here"

200 OK
{"status":"ok","message":"Magic packet sent to AA:BB:CC:DD:EE:FF"}
```

The endpoint returns `400` if no MAC address is configured and `401` if
authentication fails.

## Security

- Passwords hashed with bcrypt (cost 12), verified with constant-time comparison
- API keys are 256-bit random values, stored as SHA-256 hashes — raw keys shown once at creation
- Session cookies: `HttpOnly`, `SameSite=Strict`, path-scoped, 128-bit random tokens
- Sessions and API keys support configurable expiry
- SQLite PRAGMAs: WAL mode, foreign keys enforced, busy timeout
- Error recovery middleware catches panics and returns 500
- Structured logging via `log/slog` — all auth events, config changes, and wake events are logged
- Designed to run behind a reverse proxy (nginx, Caddy, Traefik) for TLS termination and rate limiting
- `SameSite=Strict` on cookies is sufficient CSRF protection for a single-user LAN utility

## Development

### Project structure

```
.
├── cmd/
│   ├── migrate/main.go    # Migration CLI tool
│   └── server/main.go     # Server entry point
├── internal/
│   ├── db/                # SQLite init, migrations, queries
│   ├── config/            # Env vars, config table helpers
│   ├── auth/              # Password hashing, sessions, API keys
│   ├── wol/               # WOL magic packet sender
│   └── server/            # HTTP handlers + middleware
├── views/                 # templ templates (Pico CSS + htmx)
├── Dockerfile             # Multi-stage build
├── compose.yaml           # Docker Compose service definition
├── PLAN.md                # Full technical plan and architecture
└── README.md
```

### Commands

```bash
# Generate templ Go code (required after editing .templ files)
templ generate

# Run all tests with race detector
go test ./... -race -count=1

# Run tests with coverage
go test ./... -coverprofile=coverage.out
go tool cover -func=coverage.out

# Build
go build -o wol-server ./cmd/server

# Vet and lint
go vet ./...

# Format
go fmt ./...
```

## Future Roadmap

- Multiple named machines with individual API keys and MAC addresses
- Wake schedule / cron
- Wake history and audit log
- systemd unit file for bare-metal deployments
- TLS support (currently handled by reverse proxy)
- CSRF tokens for multi-user deployments

## License

Apache 2.0
