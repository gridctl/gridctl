# 🧪 Mock Servers

Test MCP servers for development purposes.

## 🚀 Quick Start

Build and run all mock servers with a single command:

```bash
task mock:servers
```

This builds both servers and starts `mock-mcp-server` on ports 9001 (HTTP) and 9002 (SSE).

To use custom ports:

```bash
task mock:servers PORT=3000
```

This starts HTTP on port 3000 and SSE on port 3001.

To stop and clean up:

```bash
task mock:clean
```

## 📂 Servers

| Directory | Transport | Description |
|-----------|-----------|-------------|
| `local-stdio-server/` | stdio | Mock MCP server for local process examples |
| `mock-mcp-server/` | http, sse | Mock MCP server for external connection examples |

## 🖥️ local-stdio-server

A Go-based MCP server that communicates via stdio (stdin/stdout JSON-RPC).

### Build

```bash
cd examples/_mock-servers/local-stdio-server
go build -o mock-stdio-server .
```

### Usage

Used by `examples/transports/local-mcp.yaml`.

By default the server speaks the legacy handshake generation
(`initialize`, `ping`). Pass `-protocol 2026-07-28` to speak the
stateless generation instead: `server/discover` replaces the handshake
and ping, results carry `resultType` and cache metadata, and the removed
legacy methods answer `-32601`.

Pass `-echo-params` to add an `echo_params` tool that returns the raw
`params` of its own `tools/call` request as text, in either generation.
Integration tests use it to read the `_meta` and arguments the server
received. Without the flag the tool list is unchanged.

Pass `-echo-description-file <path>` to use the file's exact contents as
the `echo` description. Each process reads it once at startup, so changing
the file between spawns tests schema drift without changing a running
replica. A read error goes to stderr and the process exits with status 1.

## 🌐 mock-mcp-server

A Go-based MCP server that supports HTTP and SSE transports.

### Run

```bash
cd examples/_mock-servers/mock-mcp-server

# HTTP mode (defaults to port 8080 when -port is omitted)
go run . -port 9001

# SSE mode
go run . -port 9002 -sse

# Stateless generation (2026-07-28: server/discover, no handshake)
go run . -port 9001 -protocol 2026-07-28

# Same generation, with tools.listChanged and subscriptions/listen
go run . -port 9001 -protocol 2026-07-28 -list-changed
```

With `-protocol 2026-07-28 -list-changed`, `server/discover` declares `tools.listChanged` and `subscriptions/listen` stays open until the client disconnects. `mutate_tools` emits a tagged `notifications/tools/list_changed` to each parked listener. Without `-list-changed`, that method is `-32601`. Handshake mode is unchanged: `-list-changed` still emits the notification on the POST SSE stream.

Schema-pinning tests change the `echo` tool between connects with environment variables. `MOCK_ECHO_DESC` replaces its description, `MOCK_ECHO_OUTPUT_SCHEMA` sets its `outputSchema` from raw JSON, and `MOCK_ECHO_DESTRUCTIVE=true|false` sets `annotations.destructiveHint`. With `-list-changed`, `mutate_tools` also changes a running server: `action: "add"` adds a tool (pass `destructive: true` or `false` to declare that hint on it), `"modify"` rewrites the first tool's description, `"rename"` renames it, and `"annotate"` flips `echo`'s `destructiveHint` (undeclared or `false` becomes `true`, and `true` becomes `false`). `MOCK_ECHO_DESTRUCTIVE`, the `destructive` argument, and `annotate` have no effect under `-differential`. By default the mock's tools are unchanged.

`-tasks` is stateless-only. `server/discover` then declares `extensions["io.modelcontextprotocol/tasks"]`, and `tools/call` returns a SEP-2663 task result (`resultType: "task"`, `taskId`, `status: "working"`, `createdAt`, `lastUpdatedAt`, `ttlMs`, `pollIntervalMs`) when the request's client capabilities declare that extension. Otherwise the ordinary result is returned. `tasks/get` for `taskId` `task-1` returns that task with `resultType: "complete"` when the request declares the extension, `-32021` when it does not, and `-32602` for any other task id. Without `-tasks`, `tasks/get` is an unknown method. Tool counts are unchanged. `GET /debug/last-capabilities` returns the raw `clientCapabilities` object from the most recent `tools/call` or `tasks/get`, or `{}` before any call. Handshake mode ignores `-tasks`.

`-differential` adds the differential-suite surface on both generations and does not change tool counts when it is off. It serves extra tools (`diff_structured`, `diff_extra_keys`, `diff_is_error`, `diff_rpc_error`, `diff_json_text`, `diff_large_text`, `diff_no_args`, and `diff_rich`), one prompt (`greet`), and two resources, and it sets an `instructions` string on handshake `initialize` and stateless `server/discover`. While the flag is set, `initialize`, `server/discover`, and `tools/list` come from that surface, so `MOCK_ECHO_DESC`, `-destructive-tool`, and the `mutate_tools` tool from `-list-changed` do not appear in the list. `-tasks` still adds `extensions["io.modelcontextprotocol/tasks"]` to stateless `server/discover`, and `-list-changed` still sets `tools.listChanged` on those capabilities. `GET /debug/last-request?method=<method>` returns the raw `params` of the most recent request for that method, or `null` before any request. The response header `X-Differential-Request-Seq` is the per-method count of recorded requests, or `0` before any request. The route is registered only when the flag is set.

### OAuth Flags

The server can simulate an OAuth 2.1 protected resource for exercising `auth.type: oauth` brokering:

| Flag | Default | Description |
|------|---------|-------------|
| `-oauth` | off | Require OAuth 2.1 authorization |
| `-oauth-no-dcr` | off | Refuse dynamic client registration (501) |
| `-oauth-access-ttl` | 3600 | Access token lifetime in seconds |
| `-base-url` | `http://127.0.0.1:<port>` | Externally visible base URL |

With `-oauth`, `POST /debug/oauth/invalidate` clears all access tokens and returns `204` without changing refresh tokens or counters. After login, read `GET /debug/oauth`, invalidate the access tokens, then call a tool through the gateway. A second `GET /debug/oauth` should show that `refreshes` increased by one. These unauthenticated endpoints are for isolated test fixtures only.

### Usage

Used by `examples/transports/external-mcp.yaml`.
