# Gateway service

A high-performance HTTP perimeter gateway written in Go using the Fiber framework.

[![Go Version](https://img.shields.io/badge/Go-%3E%3D1.27.5-00add8?style=flat-square&logo=go)](https://go.dev/)
[![Fiber](https://img.shields.io/badge/Fiber-Framework-244c5a?style=flat-square)](https://gofiber.io/)
[![Redis](https://img.shields.io/badge/Database-Redis-DC382D?style=flat-square&logo=redis)](https://redis.io/)

## Overview

The gateway service acts as the public-facing RESTful perimeter for the platform. Built on the Fiber framework, it aggregates incoming HTTP requests from the frontend UIs and forwards them to the internal gRPC microservices (`auth`, `manager`, `wallet`, `tools`). It provides a centralized layer for security, CORS handling, and sliding-window rate-limiting.

## Architecture

This section explains the technologies and physical layout of the gateway.

- **Framework**: `github.com/gofiber/fiber/v3` for HTTP routing
- **Middlewares**: panic recovery, CORS, security headers, rate limiting, authentication with an Origin check for cookie sessions, and request validation
- **Storage**: Connects to Redis for cookie sessions (`session:{u<id>}:<sid>`, 15-minute idle timeout, 12-hour maximum lifetime), cached identities (`session:{u<id>}:authz`, 10 minutes), cached API keys (`apikey:<hash>`, 5 minutes; least privilege: only the user id, a tenant role, the `manager` project when the owner can open it, and the key's origins, never the email, permissions or administrator role), the set of users with cached entries (`authz:users`, 15 minutes, refreshed on every write), API key origins (`cors:key-origins`, 5 minutes), and the sliding-window rate limiter (`ratelimit:*`). The connection pool keeps 5 to 10 idle connections and uses the oldest first, so the health check that runs every 5 seconds keeps them all open and a burst of requests does not wait for new TLS connections. Keep the minimum below the maximum, and the maximum times 5 seconds below the 60-second idle limit
- **gRPC clients**: Maintains persistent connections to internal services
- **Logging**: Idiomatic structured logging via `log/slog`

### Project structure

- `db/`: Database and cache connection logic
  - `db/scripts/`: Redis Lua scripts, embedded into the binary at build time by `db/scripts.go`. `types/redis.lua` and `.luarc.json` only help the editor (Lua 5.1, `redis`, `KEYS`, `ARGV`)
- `grpc/`: Setup and clients for communicating with backend gRPC services
- `mcpserver/`: The MCP core (token checks, tool registration, logging and error handling) and the apps built on it, currently Folio; `apps.go` lists each app's host, permissions and access rule
- `middlewares/`: Custom Fiber HTTP interceptors
- `oauth/`: OAuth 2.1 sign-in for MCP clients
- `routes/`: HTTP route definitions mapping to internal clients
- `schema/`: Data validation and structuring schemas
- `internal/`: Config loading, crypto helpers, protobuf JSON encoding, and Prometheus metrics
- `main.go`: Gateway entrypoint and middleware orchestration
- `go.mod`: Dependency management

## Features

This section outlines the capabilities of the gateway.

- **High-performance routing**: Exposes an HTTP API built on top of Fiber.
- **Rate limiting**: Uses a sliding-window rate limiter backed by Redis.
  - Session and anonymous requests: 60 per minute per client IP. `/mcp` has its own limit instead (see [MCP](#mcp)).
  - API-key requests skip the IP bucket and count against their key owner instead: 600 per minute. A key that is not cached yet costs an auth-service lookup, so lookups are also capped at 30 per minute per client IP.
  - `/login` and `/reset-password`: 5 per minute per IP, plus 10 per 15 minutes per account (keyed by the SHA-256 of the lower-cased email). Other credential routes keep the per-IP limit.
  - OAuth: `/oauth/register` 20 per hour and `/oauth/authorize` 20 per minute, both per client IP and on top of the per-IP limit.
  - `POST /message/add`: 5 per hour per visitor and 100 per hour per key owner.
  - Tools: Folio routes 120 per minute and Stencil routes 60 per minute per user, on top of the per-IP limit. `POST /folio/publish` is also limited to 30 per hour per user (limiter `folio-publish`).
  - `POST /chat/allow` lets the Portfolio check its chat limits: 30 questions per visitor and 300 per key owner, each per hour.
  - 404 quotes: 10 per minute per visitor. The UIs read them from `/random` on the auth host, the Portfolio from `/quote` on the manager host with its API key. Both answer `404` with the quote, or `429` once the limit is reached.
  - Any other unknown route: 30 per minute per client IP, with or without an `X-API-KEY` header.
  - The visitor is the client IP (IPv6 grouped by /64). A portfolio server can pass the real visitor in `X-Visitor-IP`, but the gateway honours it only for a server-only key (one with no origins) on a request without an `Origin` header.
- **Security middlewares**: Uses strict CORS policies.
- **Perimeter security**: Cookie sessions (backed by Redis, `__Secure-session` scoped to `API_DOMAIN`) for the UIs, per-user API keys for portfolios, and access tokens (personal or issued through OAuth) for `/mcp`. An `X-API-KEY` header always takes the key path and never falls back to the cookie. Keys only reach Manager's portfolio routes (`/user/details`, `/technology/list`, `/project/list`, `/experience/list`, `/message/add` and `/chat/allow`); every other route except `/mcp` requires a session. Disabling or deleting a user also drops their cached API key, so the key stops working at once. Ending a session deletes `session:{u<id>}:authz` only when it was the user's last live session, so other devices keep it.
- **Two CORS lanes**: `CORS_ALLOWED_ORIGINS` (first-party UIs) get credentialed CORS. Any other origin is considered only on the portfolio routes of the Manager host, without credentials, if some key lists it (per-key origins live in the database and are cached in the Redis set `cors:key-origins`, rebuilt from the auth service); the request is then rejected unless the presented key lists that origin. A third-party page therefore never receives a cookie-backed response.
- **Request validation**: Rejects malformed REST payloads early using custom middleware. Request strings are trimmed, except fields ending in `password` and fields named `content`, `pattern` or `delimiter`, which arrive verbatim.
- **Per-tool permissions**: The session identity carries `permissions` (`<project>.<permission>`, for example `tools.folio`). `RequirePermission` guards routes by permission; the administrator passes every check. Cached identities written before permissions existed are refetched.
- **MCP endpoint**: `POST /mcp` on the Tools host lets AI clients work with Folio notes over MCP (Streamable HTTP, stateless, built with the official `github.com/modelcontextprotocol/go-sdk`). Clients sign in through OAuth or use a personal access token. More apps plug into the same core; see [MCP](#mcp) below.
- **gRPC proxying**: Translates REST payloads to internal gRPC contracts.
- **Health check**: `GET /healthz` returns `200` when Redis answers a ping within one second, otherwise `503`. It answers only the exact path `/healthz` (other spellings such as `/healthz/` or `/HEALTHZ` get the normal 404), skips logging and rate limiting, and HAProxy blocks it from the internet.
- **Panic recovery**: A handler panic is logged with its stack trace and answered with `500`; the process keeps running.
- **Graceful shutdown**: Drains active HTTP requests and closes gRPC client connections upon OS interrupts.

## MCP

`mcpserver/` holds one MCP core and the apps built on it. The core handles the token check, which tools a token gets, logging, timeouts and error messages; an app only brings its tools.

| App | URL | Permissions | Account needs |
| :--- | :--- | :--- | :--- |
| Folio | `https://tools.<API_DOMAIN>/mcp` | `folio.read`, `folio.create`, `folio.edit`, `folio.organise`, `folio.publish` | `tools` with `tools.folio` (`tools.folio-publish` to publish) |

- **Authentication**: `Authorization: Bearer mcp_…`, either a personal access token created in Console > MCP Access or an access token from the OAuth flow below. Every request is checked with Auth and nothing is cached, so revoking or editing a token applies to the next request. Tokens work on MCP endpoints only, which accept neither sessions nor API keys.
- **Permissions**: Only the tools matching the token's permissions are registered for the request. A token without any of an app's permissions gets `403` with `WWW-Authenticate: Bearer error="insufficient_scope"`, so OAuth clients can ask again.
- **Limits**: 120 requests per minute per IP before authentication (instead of the global limit), then the app's own per-user limits. For Folio these are the Folio and publish limits the UI uses.
- **Logs**: Each call logs the app, tool, user id, token id and duration. Content and tokens are never logged.

### Folio

- **Folder limit**: A token can be limited to chosen folders and their subfolders. Notes elsewhere answer "note not found".
- **Encrypted notes**: Never listed, and refused by every tool.
- **Context**: `get_context` returns the user's `Start Here` notes and the 10 most recently changed notes. A `Start Here` note tells assistants what they should know; it is read-only for them. A token limited to folders only gets the ones inside those folders.
- **Search**: `search_notes` searches titles and content and returns a short extract per match.
- **History**: Every content edit made over MCP asks the Tools service to keep the previous text, labelled with the token's name. Saves from the Tools UI never do: `/folio/save` clears those fields.
- **Edits**: Take the normal edit lock with the label `MCP` and never take over. If the note is open in the Tools UI the call fails and names the device; parallel MCP edits wait for each other for up to 4 seconds.

### Adding an MCP app

Only the gateway changes; Contracts, Auth and the Console pick a new app up on their own.

1. Add an `App` to `mcpserver/apps.go`: name, title, the host (lane) it lives on, the project and permission an account needs, whether it has a folder limit, and its permissions (`<app>.<action>`, each with a label and description for the Console).
2. Write the tools in `mcpserver/<app>.go` and return `toolset{...}.handler()` from a constructor, as `folio.go` does.
3. In the app's routes, call `mcp.serve(r, mcpserver.<App>, <per-user limit>, <handler>)`. This registers `/mcp`, its OAuth metadata and the token checks.

Contracts only checks the shape of permission names, so new ones need no release. The gateway refuses names no app defines. The Console reads the apps from `GET /tokens/apps`, and the session's `mcp_apps` decides whether it shows MCP Access.

### OAuth for MCP clients

Clients that support MCP authorization only need the server URL. One authorization server on the Tools host signs clients in for every MCP app. The flow is OAuth 2.1: authorization code with PKCE (`S256`) and rotating refresh tokens. The tokens are random strings that Auth stores as hashes.

| Path | Purpose |
| :--- | :--- |
| `/.well-known/oauth-protected-resource` and `/.well-known/oauth-protected-resource/mcp` on each MCP host | Resource metadata; a `401` from `/mcp` points to it |
| `/.well-known/oauth-authorization-server` (also with `/mcp`) on each MCP host | Server metadata |
| `POST /oauth/register` on the Tools host | Dynamic client registration (20 per hour per IP) |
| `GET /oauth/authorize` | Checks the request and sends the browser to Console's `/connect` page |
| `POST /oauth/token` | Exchanges a code or a refresh token |
| `POST /oauth/revoke` | Ends the connection |

- **Clients**: They can register themselves (with `none`, `client_secret_post` or `client_secret_basic`) or use a Client ID Metadata Document, an `https` URL used as the `client_id`. The gateway fetches that document from public addresses only, on port 443, without following redirects, and caches it for 10 minutes.
- **Redirects**: `https`, app-specific schemes such as `cursor://`, and `http` on the local machine, where the port may differ from the registered one. Everything else must match exactly.
- **Resource**: The `resource` a client sends picks the app, and only that app's permissions can be granted. Without it, the requested permissions decide, and the first app is the default.
- **Consent**: The user chooses permissions, folders (for apps that have them) and an expiry of at most a year in Console (`/connect/details`, `/connect/approve` and `/connect/deny` on the auth host, session only). A request waits in Redis for 10 minutes and can be answered once.

## API summary

The gateway implements a unified REST interface that orchestrates interactions for the platform:

- **Auth routes**: Login, first login, logout, session check and revocation, password change, recovery codes, password reset, admin user and project management (`/admin/*`), cross-service user deletion and the orphaned-data report (below), API key management (`/key`, `/rotate-key`, `/key/revoke`, `/key/origins`), MCP access tokens (`/tokens`, `/tokens/add`, `/tokens/edit`, `/tokens/revoke`, and `/tokens/apps`, which lists the MCP apps the account can use with their URLs and permissions), and the OAuth consent page (`/connect/details`, `/connect/approve`, `/connect/deny`)
- **Portfolio routes**: Endpoints for managing user profiles, experiences, projects, messages, and technologies, plus the chatbot's model list (`/chat/models`) and visitor limit check (`/chat/allow`)
- **Wallet routes**: Endpoints for managing financial transactions and balances. `/transaction/list` returns a `next_cursor` when there are more rows; send it back as `after` for the next page. `/transaction/export` streams the file as Wallet writes it, and a failure midway breaks the download instead of ending it early
- **Tools routes** (`tools.<API_DOMAIN>`, session only apart from `/mcp` and the [OAuth endpoints](#oauth-for-mcp-clients), `tools` project access): Folio notes (`/folio/*`, needs `tools.folio`; includes the encrypted-notes vault: `GET /folio/vault` answers `{"vault": {...}}` or `{}`, and `POST /folio/vault/setup`, `/folio/vault/update` and `/folio/vault/reset`; search: `QUERY /folio/search` `{"query"}` answers `{"matches": [{"note", "snippet"}]}`; earlier versions: `QUERY /folio/versions` `{"id"}`, `QUERY /folio/version` `{"id", "version_id"}` and `POST /folio/version/restore` `{"id", "version_id", "version", "editor_id"}`; and publishing: `POST /folio/publish` `{"id"}` answers `{"public_id", "url"}` and `POST /folio/unpublish` `{"id"}`, both also needing `tools.folio-publish`, and `GET /folio/published` answers `{"publishing_enabled", "notes": [{"id", "public_id", "url", "title", "folder", "published_at", "outdated"}]}`), Stencil patterns (`/stencil/*`, needs `tools.stencil`), and the administrator's note quotas (`/admin/folio/quota`, `/admin/folio/quota/edit`, which also takes an optional `max_published`) and published notes (`QUERY /admin/folio/published` `{"target_user_id"}`, `GET /admin/folio/published/all` answers `{"publishing_enabled", "notes": [{"user_id", "id", "public_id", "url", "title", "folder", "published_at", "outdated"}]}` for every user, newest first, `POST /admin/folio/unpublish` `{"target_user_id", "id"}`)
- **User purge** (auth host, admin session only):
  - `POST /admin/users/delete` `{"target_user_id": N}` disables the user in Auth and revokes their sessions, API key and cached identity, then calls `PurgeUser` on Manager, Wallet and Tools in parallel. Only when all three succeed does it delete the Auth account and answer `{"message": "User deleted"}`. If any fail it answers `502` with `{"message": "...", "failed": ["wallet"]}` and the user stays disabled; repeating the request is safe and finishes the job. Deleting yourself or the administrator is refused with `400`. A user already gone from Auth still gets their service data purged.
  - `GET /admin/orphans` answers `{"services": [{"service": "manager", "user_ids": [5, 900]}, {"service": "wallet", "user_ids": [], "error": "..."}, ...]}`: per service, the sorted ids that hold data but have no Auth account. A service that can't be reached gets `error` instead of failing the whole report.
  - `POST /admin/orphans/purge` `{"service": "manager|wallet|tools", "target_user_id": N}` re-checks that N is not an Auth account (`409` if it is), then calls that service's `PurgeUser` and answers `{"message": "Orphaned data purged"}`.
- **API key vs session**: The six portfolio routes accept an API key or a session; everything else requires a session, except login, password reset, the OAuth endpoints, and `/mcp`, which takes only an access token

## Getting started

This section explains how to run the gateway locally.

### Prerequisites

- [Go](https://golang.org/dl/) 1.27.5 or higher
- A running [Redis](https://redis.io/download/) server
- Running instances of internal gRPC services (`auth`, `manager`, `wallet`, `tools`)

### Configuration

Export these variables directly in your shell environment (see `.env.sample`; production passes the same keys with `--env-file`):

| Variable | Description | Required |
| :--- | :--- | :---: |
| `REDIS_URL` | Redis connection string (sessions, API key cache, rate limits) | **Yes** |
| `DOMAIN` | Apex domain | **Yes** (except dev) |
| `API_DOMAIN` | Parent of the API hosts, defaults to `api.<DOMAIN>`. Services are served on `<service>.<API_DOMAIN>` and the `__Secure-session` cookie is scoped to it, so UI and Portfolio hosts never receive it | No |
| `CONSOLE_URL` | Base URL of the Console, where MCP clients are approved. Defaults to `https://console.<DOMAIN>` | No |
| `CORS_ALLOWED_ORIGINS` | Comma-separated `https://` origins of the UIs (Console, Manager, Wallet and `https://tools.adityapunmiya.com`). Also the allowlist for the CSRF `Origin` check | **Yes** (except dev) |
| `AUTH_SERVICE_ADDR` | `host:port` of the auth service | **Yes** |
| `MANAGER_SERVICE_ADDR` | `host:port` of the manager service | **Yes** |
| `WALLET_SERVICE_ADDR` | `host:port` of the wallet service | **Yes** |
| `TOOLS_SERVICE_ADDR` | `host:port` of the tools service (port `7298`) | **Yes** |
| `INTERNAL_AUTH_TOKEN` | Shared secret (32+ chars) sent to every service as a bearer token | **Yes** |
| `INTERNAL_TLS_CA` | PEM CA bundle; enables TLS to the services when set. The service certificates must then match the host in `*_SERVICE_ADDR`: with `<APP_IP>:<port>` they need `APP_IP` as an IP SAN, or set `INTERNAL_TLS_SERVER_NAME` | No |
| `INTERNAL_TLS_SERVER_NAME` | Name to verify the service certificates against instead of the address host (for example a DNS SAN shared by all services) | No |
| `DEVELOPMENT` | `true` serves all routes on any host, relaxes cookie `Secure` and uses localhost CORS defaults | No |
| `BIND_ADDR` | Address to listen on. Defaults to `127.0.0.1` in production (HAProxy runs on the same host) and to all interfaces in development | No |
| `PORT` | HTTP port (default `3000`) | No |
| `METRICS_ADDR` | `host:port` of the separate plain-HTTP Prometheus `/metrics` listener (requests and latency by service lane and route pattern, rate-limit rejections by limiter, Redis errors, Go runtime and process metrics), scraped by the local Alloy. The main port never serves `/metrics`. Default `127.0.0.1:9300`; keep it on loopback, it has no authentication | No |

### Running locally

Run the service using the Go CLI:

```bash
go run main.go
```

To watch for file changes and automatically rebuild and restart the server, use [air](https://github.com/air-verse/air):

```bash
go install github.com/air-verse/air@latest
air
```

## Testing

`go test ./...` runs the unit tests. The tests for sessions, API keys, rate limits, OAuth and routes need a disposable Redis and are skipped without it:

```bash
GATEWAY_TEST_REDIS_URL="redis://127.0.0.1:6379/0" go test ./...
```

Never point them at a real Redis. Use an empty one: several runs within a minute reach the gateway's own rate limits and fail with 429.

## Deployment

The deploy workflow first runs the tests (`.github/workflows/test.yml`) against a fresh Redis and stops if they fail. They don't run on pushes.

The service is containerized and deployed by a manually triggered GitHub Actions workflow (`.github/workflows/main.yml`, `workflow_dispatch`), which builds the image and runs it with Podman on the edge box, where HAProxy terminates TLS in front of it. The deploy step asks [SIDS](https://github.com/Aditya-0011/SIDS) on the server to start the new image, using a token GitHub creates for that run, so there are no deploy secrets. SIDS checks that `/version` reports the new commit and puts the old container back if it doesn't. To go back to an older version, run the workflow with its full commit in the version field. The container runs with `--restart always`, so the rootless `podman-restart` user service brings it back after a reboot. That needs a one-time setup on the box: `sudo loginctl enable-linger <user>` and `systemctl --user enable --now podman-restart.service`.
