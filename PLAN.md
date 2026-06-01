# Wake-on-LAN Server — Implementation Plan

## Overview

A lightweight Go application that serves a password-protected web UI (templ +
htmx + Pico CSS) and a key-authenticated HTTP API to wake a machine via
Wake-on-LAN. All configuration is managed through the UI and persisted in
SQLite. Designed to run behind an nginx reverse proxy in Docker Compose.

## Architecture

```
┌──────────────────────────────────────────────────────────┐
│                      Go binary                            │
│                                                           │
│  Auth boundary:  session cookie (UI & wake) / API key (wake)      │
│                                                           │
│  Pages (templ SSR):                                       │
│    GET  /                  →  Setup or Dashboard          │
│    GET  /login             →  Login form                 │
│    GET  /settings          →  Config editor              │
│    GET  /apikey            →  API key management         │
│                                                           │
│  API (htmx targets + WOL):                                │
│    POST /api/setup         →  Create first admin (409 after)
    POST /api/login         →  Session cookie + redirect
    POST /api/logout        →  Clear session + redirect
    POST /api/wake          →  WOL magic packet (session or API key)
    GET  /api/config        →  Read config
    PUT  /api/config        →  Update config
    GET  /api/apikey        →  List keys (no values)
    POST /api/apikey        →  Generate new key
    DELETE /api/apikey/{id} →  Delete API key
    GET  /api/health        →  Health check (public)
│                                                           │
│  SQLite (file) ───── user, config, session, api_key       │
└──────────────────────────────────────────────────────────┘
```

**htmx** handles all dynamic interactions — form submissions, wake button, config
saves, API key rotations — by swapping HTML fragments returned by the server.
No hand-written JavaScript.

**Pico CSS** loaded via CDN `<link>` tag. Class-less — all styling via semantic HTML
element selectors. ~8 KB gzipped, dark mode, form validation, table styling. Zero
build step, zero JS.

**templ** compiles `.templ` files to Go code at build time. The binary embeds
nothing extra — templates are Go functions.

## Tech Decisions

| Decision        | Choice                                                  |
|-----------------|---------------------------------------------------------|
| Language        | Go 1.23+                                                |
| HTTP server     | `net/http` (stdlib)                                     |
| Router          | `net/http.ServeMux` with Go 1.22 method patterns        |
| Templates       | `github.com/a-h/templ` — type-safe, compiles to Go       |
| Interactivity   | `htmx` 2.x via CDN — no JS to write                     |
| Styling         | Pico CSS via CDN — class-less semantic styling           |
| Logging         | `log/slog` (stdlib, structured JSON or text)             |
| WOL packet      | `net` (raw UDP broadcast to port 9)                     |
| Database        | SQLite via `modernc.org/sqlite` (pure Go, no CGO)       |
| Password hash   | `golang.org/x/crypto/bcrypt`                            |
| API key hash    | `crypto/sha256` (stdlib)                                |
| Session ID      | `crypto/rand` hex token (stdlib)                        |
| Deployment      | Docker + Compose, single binary image + named volume    |
| Reverse proxy   | nginx (existing infrastructure, handles TLS + timeouts) |
| Build artifact  | Single statically-linked binary + SQLite file           |

### Dependencies (4 external packages + 1 dev tool)

| Package / Tool               | Purpose              | Type   |
|------------------------------|----------------------|--------|
| `modernc.org/sqlite`         | Pure-Go SQLite driver | Dep    |
| `golang.org/x/crypto/bcrypt` | Password hashing     | Dep    |
| `github.com/a-h/templ`       | Template engine      | Dep    |
| `github.com/stretchr/testify` | Test assertions      | Dep    |
| `github.com/a-h/templ/cmd/templ` | Code generation  | Tool   |

htmx and Pico CSS are loaded at runtime from CDN — no Go dependencies.

## Database Schema

```sql
CREATE TABLE config (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
-- Keys: mac_address, broadcast_addr, wol_port, session_ttl_hours, api_key_ttl_days

CREATE TABLE users (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    username      TEXT NOT NULL UNIQUE,
    password_hash BLOB NOT NULL,
    created_at    TEXT NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE sessions (
    token      TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT NOT NULL
);

CREATE TABLE api_keys (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    key_hash   TEXT NOT NULL UNIQUE,
    label      TEXT NOT NULL DEFAULT 'default',
    created_at TEXT NOT NULL DEFAULT (datetime('now')),
    expires_at TEXT
);
-- expires_at NULL = never expires
```

Raw API key shown **once** at creation. Only SHA-256 hash stored.

## Configuration

Startup env vars only — everything else in SQLite:

| Variable       | Required | Default      | Description               |
|----------------|----------|--------------|---------------------------|
| `WOL_DB_PATH`  | No       | `./wol.db`   | SQLite database file path |
| `SRV_PORT`     | No       | `8080`       | HTTP listen port          |

WOL config stored in `config` table with factory defaults:

| Config key         | Factory default     |
|--------------------|---------------------|
| `mac_address`      | _(empty)_           |
| `broadcast_addr`   | `255.255.255.255`   |
| `wol_port`         | `9`                 |
| `session_ttl_hours` | `168` (7 days)     |
| `api_key_ttl_days`  | `0` (never)        |

> `api_key_ttl_days=0` means API keys never expire by default. Set to e.g. `90`
> for quarterly rotation.

## First-Run / Setup Flow

1. **No user in DB** → `GET /` serves the setup page.
   - Username + password form (templ + htmx).
   - `POST /api/setup` creates the admin user, sets session cookie, redirects to `/`.
   - Dashboard shows: "Configure a MAC address to get started."

2. **User exists** → `GET /` redirects unauthenticated users to `/login`.

## Web UI — Pages & htmx Interactions

### Design Direction

Clean utility feel (Linear-inspired) with warm amber/gold accents (Mistral-inspired).
Pico CSS themed via CSS custom property overrides — no framework fork needed.

| Token | Source | Value |
|-------|--------|-------|
| Primary accent | Mistral | `#f7d046` (golden amber) |
| Structure / spacing | Linear | 6px radius, precise vertical rhythm |
| Typography | Linear | Inter Variable, tight display tracking |
| Surface | Custom warm | `#fafaf9` light / warm gray undertones |

### Layout template
Shared base with `<head>` (Pico CSS `<link>` + htmx `<script>` from CDN), nav
bar styled by Pico's `<nav>`, flash message area.

### `/login`
- Username + password form
- `hx-post="/api/login"` → on success: redirect (HX-Redirect header); on failure: swap form with error message

### `/` (Dashboard)
- Shows: PC name/label, MAC address, broadcast address, port
- "Wake PC" button: `hx-post="/api/wake"` — uses the existing session cookie,
  no extra header needed. Swaps status area with result banner (green checkmark
  or red error).
- Links to `/settings` and `/apikey`

### `/settings`
- Form pre-filled with current config values
- `hx-put="/api/config"` → swaps form with success/error message
- Fields: MAC address, broadcast address, WOL port, session TTL (hours), API key TTL (days)
- Validation: MAC format (6 hex byte pairs), port range (1–65535), broadcast
  (valid IPv4), TTLs (positive integers or 0). Returns `400 Bad Request` on
  invalid input.

### `/apikey`
- Table of existing keys (label, creation date, last 8 chars of hash)
- "Generate new key" button: `hx-post="/api/apikey"`
  → swaps in a one-time display of the raw key with a copy button
  → subsequent page loads show only the hash fingerprint, not the key
- Delete key button per row: `hx-delete="/api/apikey/{id}"`
- Clipboard copy button: uses the `navigator.clipboard.writeText()` API — the
  only line of custom JS in the entire application.

## Flash Messages

Flash messages (success/error banners) use two mechanisms:

1. **Full-page loads** (login, setup redirects): flash stored in the session,
   cleared on read, rendered by `layout.templ` in a Pico-styled alert.
2. **htmx partial responses** (wake, config save, key gen): the server returns
   the flash fragment as an `hx-swap-oob` element targeting `#flash`.

No JS polling or toast library needed.

## API Design

### Public

| Method | Path          | Auth         | Response        |
|--------|---------------|--------------|-----------------|
| GET    | `/api/health` | None         | `{"status":"ok"}` |

### UI — Session Cookie

| Method | Path              | Auth    | Description                      |
|--------|-------------------|---------|----------------------------------|
| POST   | `/api/setup`      | None    | Create first admin user          |
| POST   | `/api/login`      | None    | Login → set-cookie + redirect   |
| POST   | `/api/logout`     | Session | Clear session → redirect         |
| GET    | `/api/config`     | Session | Read WOL config                  |
| PUT    | `/api/config`     | Session | Update WOL config                |
| GET    | `/api/apikey`     | Session | List API keys (no raw values)    |
| POST   | `/api/apikey`     | Session | Generate new key → show raw once |
| DELETE | `/api/apikey/{id}`| Session | Delete an API key                |

### WOL — Session or API Key

| Method | Path         | Auth                   | Description       |
|--------|--------------|------------------------|-------------------|
| POST   | `/api/wake`  | Session cookie or API Key | Send magic packet |

Middleware tries session first. If absent, falls back to `X-API-Key` header.
If the session cookie is *present* but expired or invalid, it is treated the
same as absent — the middleware falls through to API key auth. This lets
scripts that accidentally attach a stale cookie still authenticate via key.
Scripts and automation use the API key; the dashboard button uses the
browser's existing session cookie with no extra header needed.

### Key Responses

**POST /api/wake (200):**
```json
{"status":"ok","message":"Magic packet sent to AA:BB:CC:DD:EE:FF"}
```
htmx swaps this into a green banner.

**POST /api/wake (401):**
```json
{"error":"unauthorized"}
```

**POST /api/apikey (201):**
```json
{"status":"ok","key":"wol_x1y2z3...","label":"default","message":"Copy this key now — it won't be shown again."}
```
htmx renders a one-time key display with a clipboard copy button.

## Project Structure

```
.
├── main.go              # Entry point, wiring, routes
├── config.go            # Env parsing, config defaults
├── db.go                # SQLite init, migrations, query helpers
├── db_test.go           # DB tests (in-memory SQLite)
├── wol.go               # Magic packet construction & send
├── wol_test.go          # Packet construction tests
├── auth.go              # Password hash, sessions, API key validation
├── auth_test.go         # Hash, session, API key tests
├── middleware.go         # Auth middleware (session + API key)
├── middleware_test.go   # Middleware integration tests (httptest)
├── handlers.go          # All HTTP handlers (thin — delegates)
├── handlers_test.go     # Handler integration tests (httptest)
├── views/
│   ├── layout.templ     # Base HTML shell (<head>, nav, flash)
│   ├── setup.templ      # First-run admin creation page
│   ├── login.templ      # Login form
│   ├── dashboard.templ  # Main dashboard with wake button
│   ├── settings.templ   # Config editor form
│   └── apikeys.templ    # API key list + generate
├── Dockerfile           # Multi-stage build (golang → alpine)
├── compose.yaml         # Service + named volume + healthcheck
├── .dockerignore
├── go.mod
├── go.sum
└── README.md
```

## Implementation Steps

1. **Init module, add dependencies** — `go mod init wol-server`, `go get` the 5 packages, `go install github.com/a-h/templ/cmd/templ@latest`
2. **`db.go`** — Open SQLite, run migrations (`PRAGMA journal_mode=WAL`, `PRAGMA busy_timeout=5000`, `PRAGMA foreign_keys=ON`), query helpers for all 4 tables
3. **`config.go`** — Env vars, config table read/write with factory defaults
4. **`auth.go`** — bcrypt, session CRUD, API key hash/generate/validate
5. **`wol.go`** — `WolSender` interface with `Send(mac string) error`. UDP implementation,
   magic packet construction, MAC parsing. Mockable for tests.
6. **`auth.go` additions** — API key generation: 32 random bytes, hex-encoded
   (64 chars / 256 bits entropy). SHA-256 without salt is safe because key
   entropy exceeds 128 bits.
7. **`middleware.go`** — Session cookie checker, API key checker, route enforcement,
   error recovery (`defer recover()` → log stack + return 500), structured
   `slog` logging (login attempts, key creation/deletion, config changes,
   wake events with source: session user or API key label).
8. **`views/layout.templ`** — Base template with Pico CSS + htmx CDN, flash area
9. **`views/*.templ`** — All page and fragment templates with htmx attributes
10. **`handlers.go`** — Route handlers, templ rendering, htmx-aware responses,
    config validation (MAC format: 6 hex byte pairs; port: 1–65535; broadcast:
    valid IPv4; TTLs: positive integer or 0 for never).
11. **`main.go`** — `slog` setup (JSON for production, text for dev). Graceful
    shutdown via `signal.NotifyContext` (SIGTERM/SIGINT →
    `srv.Shutdown(5s)` → `db.Close()`). Wire everything: DB init with PRAGMAs,
    auto-migrate, dependency injection (`NewHandlers(db, wolSender)`),
    routes, listen.
12. **`README.md`** — Build, configure, run, screenshot

### Build & Run (local)

```bash
# Generate Go code from .templ files
templ generate

# Run tests
go test ./... -cover

# Build
go build -o wol-server .

# Run
./wol-server
# or
SRV_PORT=9090 ./wol-server
```

### Docker

```bash
# Build and start
docker compose up -d

# Logs
docker compose logs -f

# Stop
docker compose down
```

Open `http://localhost:8080` → setup admin user → configure MAC → wake.

## Docker Setup

### Dockerfile — Multi-stage build

```dockerfile
# Stage 1: Build
FROM golang:1.23-alpine AS builder
RUN apk add --no-cache git
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
RUN go install github.com/a-h/templ/cmd/templ@latest
COPY . .
RUN templ generate
RUN CGO_ENABLED=0 go build -ldflags="-s -w" -o /wol-server .

# Stage 2: Runtime
FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata wget
COPY --from=builder /wol-server /usr/local/bin/wol-server
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://localhost:8080/api/health || exit 1
ENTRYPOINT ["wol-server"]
```

### compose.yaml

```yaml
services:
  wol-server:
    build: .
    container_name: wol-server
    ports:
      - "${SRV_PORT:-8080}:${SRV_PORT:-8080}"
    environment:
      - SRV_PORT=${SRV_PORT:-8080}
      - WOL_DB_PATH=/data/wol.db
    volumes:
      - wol-data:/data
    restart: unless-stopped

volumes:
  wol-data:
```

> **Port mapping:** The server listens on `SRV_PORT` (default 8080). The
> compose file maps the host port to the same container port. To change the
> port, set `SRV_PORT=9090` in `.env` or the environment — both the server
> and the port mapping use it.
>
> **Broadcast address:** The magic packet is a UDP broadcast. For Docker bridge
> networks, use your LAN's subnet broadcast address
> (e.g. `192.168.1.255`) in the settings page, not `255.255.255.255`.
> The all-nets broadcast (`255.255.255.255`) is trapped inside the Docker
> virtual network and never reaches physical LAN hosts. The subnet-directed
> broadcast is forwarded correctly by Docker's bridge.

## Testing Strategy

### Approach

Tests use Go's `testing` package with `github.com/stretchr/testify` for
assertions. Table-driven patterns where appropriate. Run with `go test ./... -cover`.

### What we test

| Package       | Test file         | Scope                                | DB      |
|---------------|-------------------|--------------------------------------|---------|
| `db.go`       | `db_test.go`      | Migrations, PRAGMAs, CRUD for all 4 tables, WAL mode verification | In-memory SQLite |
| `wol.go`      | `wol_test.go`     | MAC parsing, magic packet construction, WolSender mock verification | None    |
| `auth.go`     | `auth_test.go`    | bcrypt hash/verify, session lifecycle (expiry), API key hash/validate/generate, expiry enforcement | In-memory SQLite |
| `middleware.go` | `middleware_test.go` | Session + API key enforcement, public route passthrough, expired session rejection, expired API key rejection, error recovery panics | In-memory SQLite (httptest) |
| `handlers.go` | `handlers_test.go`| Full HTTP integration: setup flow (first-run + 409 rejection), login/logout, config CRUD with validation errors, API key CRUD, wake endpoint with both auth methods | In-memory SQLite (httptest) |

### In-memory SQLite pattern

Every test that needs a DB opens an `:memory:` SQLite connection and runs
migrations against it. No file on disk, no cleanup needed, fully isolated
between tests.

```go
func setupTestDB(t *testing.T) *sql.DB {
    t.Helper()
    db, err := sql.Open("sqlite", ":memory:")
    if err != nil {
        t.Fatal(err)
    }
    runMigrations(db)
    return db
}
```

### Handler tests (httptest)

Each handler test spins up an `httptest.Server` with the real router, seeded
DB, and a test user with session cookie. Tests exercise the full stack: route
→ middleware → handler → DB → response.

```go
func TestWakeWithValidAPIKey(t *testing.T) {
    db := setupTestDB(t)
    // Seed config with a MAC, create an API key
    // ...
    srv := httptest.NewServer(setupRouter(db))
    defer srv.Close()

    req, _ := http.NewRequest("POST", srv.URL+"/api/wake", nil)
    req.Header.Set("X-API-Key", rawKey)
    resp, _ := http.DefaultClient.Do(req)

    require.Equal(t, http.StatusOK, resp.StatusCode)
}
```

### What we don't test

- **Actual UDP broadcast** — requires root and a real network. The
  `WolSender` interface is mocked in handler tests. Packet construction is
  tested in unit tests (pure bytes, no network).
- **templ rendering output** — templates are type-checked at compile time.
  Handler tests verify HTTP status codes and response content where relevant.
- **Browser behaviour** — htmx interactions are standard HTTP. The handler
  tests cover the server side; client-side behaviour is trivial
  (attribute-based).

### CI-ready

```bash
go test ./... -cover -race -count=1
```

No external services needed. All tests pass with just `go test`.

## Security Considerations

- Passwords: bcrypt cost 12
- API keys: 32 random bytes (256 bits entropy), SHA-256 hashed in DB, raw key shown once
- SHA-256 without salt is safe here: key entropy (256 bits) far exceeds the
  brute-force threshold where rainbow tables become practical
- Constant-time comparison for password and key validation
- Session cookies: `HttpOnly`, `SameSite=Strict`, `Path=/`, 128-bit random token
- Sessions expire after the configured TTL (default 7 days). Middleware checks
  `expires_at` on every request and rejects expired sessions.
  A cleanup goroutine deletes expired sessions from the DB on server start
  and every 6 hours thereafter.
- API keys can optionally expire (configurable, default never). Expired keys are
  rejected by the API key middleware.
- SQLite DB file: created with `0600` permissions; WAL mode + busy timeout
  prevent "database is locked" under concurrent access
- `PRAGMA foreign_keys=ON` enforced at connection open — FK constraints are
  opt-in in SQLite and must be explicitly enabled
- `POST /api/setup` one-shot guard: returns 409 Conflict if any user already exists.
  (409 rather than 404 is acceptable for a LAN utility — a scanner confirming
  the endpoint exists is negligible in this threat model.)
- Error recovery middleware: panics in handlers are caught, logged, and return
  500 instead of crashing the server
- htmx: all state lives on server; no client-side secrets beyond session cookie
- WOL: fire-and-forget UDP broadcast, no data returned from target
- Reverse proxy (nginx): handles TLS termination, request size limits, read/write
  timeouts, and optional rate limiting
- CSRF: `SameSite=Strict` on session cookies is sufficient for this threat
  model (single-user LAN utility). CSRF tokens are deferred to v2.

## Future Enhancements (out of scope for v1)

- TLS (reverse proxy recommended — Caddy, Traefik, nginx)
- Multiple named machines with individual API keys
- Wake schedule / cron
- Wake history / audit log
- systemd unit file
