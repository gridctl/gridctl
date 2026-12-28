# REST API Reference

The gridctl gateway exposes a REST API for managing stacks, secrets, skills, packs, schema, skill, and context pins, staged proposals, the global context (including rule fragments), agent projection and client wiring, usage telemetry, traces, run records, optimize findings, daemon reset, live tool invocation and discovery, and MCP protocol interactions. By default the gateway listens on port `8180`.

## Authentication

With `gateway.auth.type: oauth`, send an issuer-minted JWT as a Bearer token.
The 401 challenge advertises RFC 9728 resource metadata and includes
`error="invalid_token"` for rejected tokens. Missing required scopes return
403 `insufficient_scope`; both denials carry `Gridctl-Auth-Rejected: 1`.
Unavailable issuer discovery returns 503 `authorization server unavailable`
without a challenge or rejection marker. Validated claims select client scope;
the REST `client` field is display-only. CLI users supply
`GRIDCTL_GATEWAY_TOKEN`, which takes precedence over daemon state in every mode.

When `gateway.auth` is configured, authentication is required for `/api/`, `/groups/`, and `/.well-known/` namespaces, plus `/mcp`, `/sse`, and `/message`. This includes `/groups/{name}/mcp` and `/groups/{name}/sse`, as well as unknown paths within protected namespaces. Missing or incorrect credentials return HTTP `401` with a plain-text `Unauthorized` body before operational handling.

The UI shell, assets, and deep links, `/health`, and `/ready` do not require the gateway token. `OPTIONS` terminates in the CORS layer without dispatching an operation. When downstream OAuth brokering is enabled, the exact `GET /oauth/callback` route validates single-use OAuth state instead of the gateway token; `/api/auth/` and `/api/servers/{name}/auth/` remain protected. Host checks and MCP Origin checks apply independently of authentication; native clients may omit Origin.

Send the credential on every operational request, including initialization, discovery, stream reconnection or replay, and session deletion. Group names, client selectors, `Mcp-Session-Id`, and `Last-Event-ID` do not authenticate callers. Shared-token mode does not implement the full MCP OAuth authorization profile. Use HTTPS or an encrypted tunnel for remote access; see [gateway authentication](config-schema.md#auth) for configuration and transport requirements. Without configured auth, loopback use remains unchanged.

**Bearer token:**
```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/status
```

**API key** (with `gateway.auth.type: api_key` and `gateway.auth.header: X-API-Key`):
```bash
curl -H "X-API-Key: $TOKEN" http://localhost:8180/api/status
```

Set `TOKEN` in the shell running these curl examples. For API-key mode, replace the bearer header throughout with the raw token in your configured header (default `Authorization`). The CLI reads `GRIDCTL_GATEWAY_TOKEN` separately. Throughout this reference, **Auth: Yes** means required when `gateway.auth` is configured.

The authentication middleware marks its own credential denials with `Gridctl-Auth-Rejected: 1`, retaining the plain-text 401 body. Downstream 401 responses do not carry this marker. Browser verification uses protected `/api/status`; a current-credential gateway rejection pauses protected requests for re-entry. Other failures do not erase usable credentials, and mutations are not automatically replayed. This marker identifies rejection provenance; it is not authentication discovery or a login protocol.

---

## Endpoints

### Reload security results

Unsupported static-security changes return HTTP `409`, `success: false`, `code: "restart_required"`, a value-free `message`, and `changed_fields` containing field names only. This applies to `/api/reload`, `/api/stack/initialize`, and save-first tool-scope, client-scope, and telemetry mutations. A change to a restart-only gateway field (`gateway.code_mode`, `gateway.code_mode_timeout`, `gateway.name`, `gateway.description`, `gateway.public_url`, `gateway.tracing`, `gateway.metrics`, `gateway.tokenizer`, `gateway.tokenizer_api_key`, `gateway.security.schema_pinning.enabled`) returns the same envelope on `/api/reload` and on those save-first mutations, after security preflight passes. Stackless `POST /api/stack/initialize` does not apply that check. A daemon started with `--code-mode` ignores a `gateway.code_mode` edit and does not list that field; other restart-only fields still refuse the reload. `output_format`, `maxToolResultBytes`, and schema-pinning `action`, `scan`, and `scan_ignore` hot-reload on a reload that changes them. Stackless initialize does not apply those fields. All these preflight responses also carry the structured `error` envelope with the same code, message, and fields. The saved file is preserved; it may differ from active startup settings. No reload side effects occur on this rejection. Resolution or validation failure returns `invalid_candidate` with HTTP `400` and `changed_fields: null`, preserving active state. When the failure is a stack validation error, both the top-level body and the nested `error` object include `errors`, each entry `field: message`. A locked variable store is the one non-validation exception: both places carry `errors` with one entry, the locked-store message (`variable store is locked; could not resolve: <KEYS>` and its remedy lines), which names keys and no values. Other load failures omit `errors` so a resolved value is not echoed. Initialization's existing already-loaded conflict remains distinct from restart-required.

Security changed field names are `gateway.auth.enabled` (a diagnostic name, not a YAML key), `gateway.auth.type`, `gateway.auth.token`, `gateway.auth.header`, `gateway.auth.issuer`, `gateway.auth.audience`, `gateway.auth.jwks_url`, `gateway.auth.required_scopes`, `gateway.auth.identity_claim`, `gateway.bind`, `gateway.allowed_hosts`, `gateway.allowed_origins`, and `gateway.insecure_allow_unauthenticated`. Only differing security fields are listed, in that order. Restart-only gateway field names, listed only after security preflight passes, are the names in the paragraph above, in that order. Compare `code` and `changed_fields`, not message text. The gateway-field message says the settings are read at startup, that the gateway must be restarted to apply them, and that the saved file is retained and running workloads are unchanged. Recovery for a security change uses a [gateway process restart](troubleshooting.md#gateway-security-requires-a-restart) with the original startup options. A restart-only gateway field is applied by restarting the daemon on the saved stack.

### OAuth protected resource metadata

#### `GET /.well-known/oauth-protected-resource`
#### `GET /.well-known/oauth-protected-resource/mcp`
#### `GET /.well-known/oauth-protected-resource/groups/{name}/mcp`

**Auth:** No, only when OAuth resource-server mode is active. Other modes keep
these paths protected. Owned by the gateway authentication layer.

Returns RFC 9728 JSON with `resource`, `authorization_servers: [issuer]`,
`bearer_methods_supported: ["header"]`, and configured `scopes_supported`
(omitted when empty). The resource is the HTTP(S) audience, or the MCP endpoint
under `gateway.public_url` or the request's HTTP Host. No credential, session,
or user data is included. GET for unknown groups returns 404. GET and OPTIONS use
`Access-Control-Allow-Origin: *` regardless of the operational origin allowlist.
OPTIONS returns 200 with methods `GET, OPTIONS` and allowed header
`Content-Type`, without Authorization or credentials. Other methods return
405. Host checks still apply. Operational preflight retains its allowlist.

### Health & Readiness

#### `GET /health`

Liveness check. Returns `200 OK` immediately without checking MCP server status.

**Auth:** No

```bash
curl http://localhost:8180/health
```

```
OK
```

#### `GET /ready`

Returns `503 Service Unavailable` while no stack is loaded, a server is awaiting registration, or a registered server is still initializing. Two cases do not block readiness: an autoscaled server with zero replicas and a server with a recorded registration failure. A `200 OK` response therefore does not guarantee every server is usable. Check [`GET /api/status`](#get-apistatus) for individual failures.

**Auth:** No

```bash
curl http://localhost:8180/ready
```

```
OK
```

---

### Status & Monitoring

#### `GET /api/security-report`

Returns the passive security evidence report for the running gateway. The payload is the versioned `gridctl.security-report.v1` DTO shared with `gridctl doctor --security`. Collection is value-free: the handler reads in-memory pin/skill-pin snapshots, authored stack identity without expansion, and already-recorded execution/startup facts. It does not inspect containers, run scanners, resolve secrets, or mutate pins. Missing optional producers yield unknown checks. Refreshing this endpoint re-reads the same passive report; it does not re-observe downstream evidence. Exit-zero limitations and predicate inventory are documented in [Security Evidence Report](security-evidence.md).

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/security-report
```

The response includes `schema_version`, `generated_at`, `source`, `coverage`, `checks`, `limitations`, and outcome counts. There is no `ok` field and no trust score. Actions are allowlisted paths such as `/pins?server=<name>`.

#### `GET /api/status`

Returns the overall gateway status including servers, resources, sessions, and optional features.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/status
```

**Response:**
```json
{
  "gateway": {
    "name": "my-stack",
    "version": "0.1.0"
  },
  "mcp-servers": [
    {
      "name": "github",
      "transport": "stdio",
      "endpoint": "stdio://github",
      "initialized": true,
      "toolCount": 5,
      "promptCount": 0,
      "mcpResourceCount": 0,
      "resourceTemplateCount": 0,
      "capabilities": {"prompts": false, "resources": false, "resourcesSubscribe": false, "resourcesListChanged": false, "toolsListChanged": false},
      "resourceCollisions": 0,
      "tools": ["get_file_contents", "search_code", "list_commits", "get_issue", "get_pull_request"],
      "external": false,
      "localProcess": false,
      "ssh": false,
      "openapi": false,
      "healthy": true,
      "lastCheck": "2025-01-15T10:30:00Z",
      "autoscale": {
        "min": 0,
        "max": 8,
        "current": 1,
        "target": 1,
        "targetInFlight": 3,
        "medianInFlight": 0,
        "lastScaleUpAt": "2025-01-15T10:29:12Z",
        "lastDecision": "noop",
        "warmPool": 1,
        "idleToZero": true
      }
    }
  ],
  "resources": [
    {
      "name": "postgres",
      "image": "postgres:16",
      "status": "running"
    }
  ],
  "sessions": 3,
  "registry": {
    "total": 5,
    "active": 3,
    "draft": 1,
    "disabled": 1
  },
  "code_mode": "on",
  "tool_discovery": "deferred",
  "token_usage": {
    "session": {
      "input_tokens": 12400,
      "output_tokens": 8200,
      "total_tokens": 20600
    },
    "per_server": {
      "github": { "input_tokens": 8000, "output_tokens": 5000, "total_tokens": 13000 },
      "analytics": { "input_tokens": 4400, "output_tokens": 3200, "total_tokens": 7600 }
    },
    "format_savings": {
      "original_tokens": 25000,
      "formatted_tokens": 20600,
      "saved_tokens": 4400,
      "savings_percent": 17.6
    }
  }
}
```

| Field | Type | Description |
|-------|------|-------------|
| `gateway` | object | Gateway name, version, and active `tokenizer` (`embedded` or `api`, omitted when unset) |
| `mcp-servers` | []object | Status of each MCP server |
| `resources` | []object | Resource container status |
| `sessions` | int | Active Streamable HTTP session count (see [`/api/sessions`](#get-apisessions)) |
| `extensions` | []string | Sorted declared extension identifiers, including `io.modelcontextprotocol/skills` when the registry provider is available. `io.modelcontextprotocol/tasks` is listed when at least one connected stateless server declares it, with no caller scope and no replica condition. It says a connected server declares the extension; it does not promise that any caller is offered it. With two declaring servers, or one with more than one replica, it is still listed, and `server/discover` declares it to no caller. Omitted when none are declared |
| `stack_name` | string | Active stack name (omitted in stackless mode) |
| `home` | string | Resolved home directory this daemon runs under (omitted when unresolvable); lets CLI subcommands detect a `GRIDCTL_HOME` mismatch |
| `override` | string | Override file merged into the running stack (omitted when none) |
| `registry` | object | Registry skill counts (omitted if empty) |
| `code_mode` | string | Code mode status (omitted if `"off"`) |
| `tool_discovery` | string | Deferred tool discovery (`deferred`). Omitted when full |
| `token_usage` | object | Token usage metrics (omitted if no metrics accumulator) |

Server entries can include `containerId` for a managed container, `toolWhitelist` for the server's configured tool names, and `authIssuer` and `authExpiry` for downstream authorization. Empty `sshHost`, `openapiSpec`, and `healthError` strings are omitted.

**Token usage fields:**

| Field | Type | Description |
|-------|------|-------------|
| `session` | object | Aggregate token counts (`input_tokens`, `output_tokens`, `total_tokens`) |
| `per_server` | map | Token counts keyed by server name |
| `per_client` | map | Token counts keyed by normalized MCP client name (omitted when no per-client traffic has been observed) |
| `format_savings` | object | Savings from output format conversion (`original_tokens`, `formatted_tokens`, `saved_tokens`, `savings_percent`) |

**MCP server status** includes `outputFormat` (string, omitted when unset) showing the configured output format for each server and `autoscale` (object, omitted when the server has no autoscale block) described under [`/api/mcp-servers`](#get-apimcp-servers). Container servers also report `kind` and `image`. Generated Python sources use kind `Python container`, remain `localProcess: false`, and include a `source` object with the declared type, package or Git ref, and immutable commit or artifact provenance when the built image records it. `image` is the actual managed-container image tag, not a tag recomputed from the declaration:

```json
{
  "name": "fetch",
  "kind": "Python container",
  "image": "gridctl-demo-fetch:0.6.0-a1b2c3d4e5f6",
  "localProcess": false,
  "source": {
    "type": "pypi",
    "package": "mcp-server-fetch",
    "version": "0.6.0",
    "artifact": "mcp_server_fetch-0.6.0-py3-none-any.whl"
  }
}
```

The `source` object can contain `type`, redacted `url`, declared `ref`, `package`, resolved `version`, immutable Git `commit`, and selected PyPI `artifact`. Empty fields are omitted. When an older image has no provenance labels, the API falls back to the declared PyPI package and version but does not guess a commit or artifact.

A server includes `stderrTail` only when `healthy` is false: up to the last 10 redacted `server stderr` lines for that server from the gateway log ring, oldest first. A healthy server, or one with no health result yet, omits the field, as does an unhealthy server with no matching lines. The lines are the same ones `GET /api/logs` and `GET /api/mcp-servers/{name}/logs` return; gridctl does not keep a second raw buffer. A busy server can push older lines out of the 1000-entry ring. The ring does not replay output from before the gateway attached.

`replicas[]` on a managed stdio server that is not autoscaled includes `restartPolicy` (`always` when `restart:` is absent). An autoscaled server omits it, because this policy is not applied there. `restartExhausted` and `containerRestarts` are omitted when false or zero. `restartExhausted: true` forces `state` to `unhealthy` even when `restartAttempts` is non-zero, and replaces `lastError` with the refusal reason. `containerRestarts` counts monitor-initiated restart attempts since registration or the last manual restart, including attempts that fail, and is not reset by a successful handshake. The same three fields are copied onto multi-replica entries in [`/api/stack/health`](#get-apistackhealth) when set. Other server kinds omit them.

`replicas[]` may include `exit` after a failed health check inspects a stopped container. The object has `code` (int), `oomKilled` (bool), `finishedAt` (RFC3339, omitted when the runtime reports the zero timestamp), `status` (the runtime status string, passed through unchanged), and optional `error`. Docker and Podman compat inspection both reported `exited` for a process that exited 3. `stopped`, `dead`, and `created` are passed through when the runtime uses them. Reconnect does not attach unless the container is running, so a Podman compat attach cannot reset an exited container to `created` and replace the exit code with 0. A later inspect that reports `created` with the same finish time keeps the earlier exit record. A running container, a non-container replica, an inspect failure, or a later successful ping omits `exit`. `lastError` remains the ping error and is not replaced by the exit record, unless a terminal restart decision overwrites it. [`/api/stack/health`](#get-apistackhealth) does not copy `exit` or `stderrTail`.

Each registered server also reports `promptCount`, `mcpResourceCount`, and `resourceTemplateCount` from the last successful list. Computing status does not list downstream servers again. `mcpResourceCount` counts MCP resources, not the infrastructure `resources` array on this response. `capabilities` reports the booleans the downstream declared: `prompts`, `resources`, `resourcesSubscribe`, `resourcesListChanged`, and `toolsListChanged`. It has no prompts list-changed field. Resource subscribe is reported but not advertised upstream. Resource list-changed is the downstream declaration; the gateway advertises its own `resources.listChanged` on stateless `server/discover` whenever it advertises resources, and does not advertise it on handshake `initialize`. `toolsListChanged` is what the downstream declared. Handshake clients are told on the GET stream, and stateless clients on `subscriptions/listen`, that the gateway itself emits tool list changes. `resourceCollisions` counts resource URIs, identical templates, and `ui://` index entries this server lost to another server. `resourceListError` is omitted when the last resource list succeeded; otherwise it is `timeout`, `canceled`, `rpc`, or `transport`. It covers `resources/list` and `resources/templates/list` only. A `prompts/list` failure is logged with the server name and category and is not stored on this field. An upstream disconnect is not recorded as a server fault. The Stack sidebar labels the counts Prompts, MCP resources, and Templates, shows a tools list changed badge when `toolsListChanged` is true, shows a Listen stream row when `subscriptionStream` is set, and shows a warning row for a list error or a non-zero collision count.

Each registered server also reports `pinHeld` (`true`) while block mode is withholding that server's tools, prompts, and resources pending schema approval. The field is omitted when the server is not held. Each registered server also reports `strippedClientCapabilities`, a sorted list of client capabilities withheld from that server because the gateway cannot relay them. An extension is named `extensions/<identifier>`; a top-level key is named by itself. `extensions/io.modelcontextprotocol/tasks` means a caller's Tasks declaration was withheld from that server at least once: the server was not that caller's single visible Tasks server, or it has more than one replica. It does not mean every caller is refused Tasks there. A name longer than 128 bytes or outside printable ASCII is `(invalid name)`. At most 32 names are stored, and further names collapse into one `(more)` entry. The list is kept for a server with no live replica and removed when that server is unregistered. The field is omitted when empty. It is present on `GET /api/mcp-servers` and `GET /api/status`. `toolCount` and `tools` stay the full inventory. No endpoint reports the pin status `blocked`. Each registered server also reports `subscriptionStream` for a stateless HTTP downstream listen stream, including an SSE URL pinned with `protocol_generation: stateless`. `open` means the listen stream is acknowledged and reading. `closed` means a supported server's stream is down or reconnecting, including a schema-pin block that kept the server registered and opened no stream. `unsupported` means the server declares none of `tools.listChanged`, `prompts.listChanged`, or `resources.listChanged`. Handshake-era, OpenAPI, stdio, and process servers omit it. Stateless stdio and process servers are not consumed. Each registered server also reports `description` (string, omitted when unset) from the stack server's `description` field. Headers are not included. Each registered server also reports `protocolVersion` (string, omitted when the server did not report one or has no MCP handshake, as with OpenAPI adapters) carrying the MCP protocol version negotiated at initialize, and `protocolGeneration` (string, `"handshake"` or `"stateless"`, omitted for OpenAPI adapters) carrying the resolved MCP protocol generation. `/api/sessions` responses carry `entries`, one `{id, generation, protocolVersion}` object per active session, alongside the legacy bare `sessions` ID list. A disabled server is appended after registered servers, in stack order, with `enabled: false`, `initialized: false`, transport from config, and an empty `tools` array. `transport` is `http`, `stdio`, or `sse` when the config names one of those. An empty value on a URL or container server is `http`. Local, SSH, OpenAPI, and A2A rows leave `transport` empty, matching a registered row of that kind. Kind stays on the existing booleans. It is omitted when no reload handler is installed. `enabled` is omitted on an enabled server. `overrides` (string array, omitted when empty) names fields the active override set, such as `enabled` and `env`. A server that failed gateway registration (unreachable endpoint, initialize failure, or unsupported protocol version) still appears in the list with `registrationFailed: true`, `healthy: false`, the failure reason in `healthError`, `initialized: false`, and no replicas, so declared servers are never silently absent. A retryable failure (the server was not reachable) is not terminal: the gateway re-attempts registration on the health-monitor cadence with exponential backoff, `healthError` carries a `retrying in Ns` hint while the loop runs, and the row flips to a normal registered server once the backend becomes reachable. Authorization failures and configuration errors are not retried, so Restart on such a server returns 409 with a message naming the state, and `POST /api/mcp-servers/{name}/restart` on a retrying server forces an immediate attempt instead of returning 404. A declared server whose registration is still in progress also appears, with `initialized: false`, an empty `tools` array, the declared kind flags, and no `healthy` or `registrationFailed` value. That row is omitted once the attempt commits or is recorded. A server waiting on authorization remains in the list, with `authStatus` `needs_auth`, the declared kind flags, `transport`, and `endpoint`, `initialized: false`, an empty `tools` array, and no `healthy` or `registrationFailed` value. `endpoint` is the declared URL, and is empty for an A2A source.

Each registered server with a live client also reports `notCarried` when the gateway does not carry a known protocol feature for that server. The field is omitted when empty, including for OpenAPI adapters, unresolved servers, and servers with no live client. Each item has `id`, `label`, and `basis` (`declared`, `generation`, `protocol`, or `stripped`). An `extension` item with a printable identifier also has `extension`. An identifier is included only when it is one to 128 characters of ASCII letters, digits, `.`, `_`, `/`, and `-`. No instruction text is included. The list covers known gaps and is not exhaustive. It is present on `GET /api/mcp-servers` and `GET /api/status`.

A registration-failed row (`registrationFailed: true`, `healthy: false`, no replicas) carries the same kind fields as a needs-auth row when a registration record was retained: `external`, `localProcess`, `ssh`, `openapi`, `transport`, and `endpoint`. A failure before that record is written leaves those fields empty. `gridctl status` shows that kind in Type, and a dash only when the row has no kind flag and an empty transport.

**Experimental flag fields** appear at the top level when any experimental flag is enabled (via the stack's `experimental:` block or a `GRIDCTL_EXPERIMENTAL_*` env override), and are omitted otherwise:

| Field | Type | Description |
|-------|------|-------------|
| `features` | map | Each enabled flag name mapped to `true` — the capability-bit view for UI gating |
| `feature_details` | array | `{name, stage, description}` display metadata for the same flags, sorted by name. Read-only: flags are configured in `stack.yaml`, never toggled over the API |

#### Execution reports

`/api/mcp-servers` and `/api/status` server entries carry optional `execution` requested intent with an aggregate outcome; `replicas[].execution` carries the actual instance report. `/api/stack/health` retains the same report under `replicas[serverName][].execution`. Reports contain allowlisted metadata, not raw engine inspection, command arrays, environment values, or mount sources.

| Field | Type | Meaning |
|-------|------|---------|
| `mode` | string | Desired `hardened` or `local`; process replicas report `unsandboxed-local` or `external-ssh; remote cleanup unverified` |
| `revision` | string | Digest of normalized desired execution intent; empty for compatibility process launches |
| `instance` | string | Container ID or direct-child PID; empty when there is no current instance |
| `outcome` | string | `pending`, `configured`, `observed`, `mixed`, `unknown`, or `unsupported`, or a detected `mismatch` |
| `eligible` | bool | Required container evidence established; process reports do not claim container eligibility |
| `observed_at` | string | RFC3339 report timestamp; desired-only reports carry the zero timestamp, not an observation time |
| `runtime` | string | `docker-compatible`, `process`, or `unknown` for desired-only reports |
| `runtime_context` | string | Optional digest of daemon identity when available |
| `daemon_rootless`, `user_namespace` | string | Context metadata; `unknown` when unavailable and `not-applicable` for process reports. The container user-namespace summary remains `unknown` even when per-control ID mapping checks succeed |
| `endpoint_port` | integer | Optional inspected loopback publication for container HTTP/SSE |
| `controls` | []object | `field`, `requested`, optional `observed`, `outcome`, and `source`, all strings; when no controls are available, the array may be `null` |

The Execution details UI keeps the replica outcome and eligibility visible when controls are null or absent and displays "No per-control evidence available." Missing controls do not establish eligibility.

Control sources distinguish `normalized desired contract`, `engine-inspect`, and instance-bound kernel observations. The same field can appear more than once with different sources. The observation-only `memory_peak_bytes` control may be `unknown` without blocking eligibility; missing required evidence does block hardened routing. Seccomp profile identity can remain unknown while the required engine-default strategy and kernel filter state are verified.

A hardened aggregate is `observed` and eligible only when every active replica has eligible evidence. Otherwise active replicas yield `mixed`, even when none is eligible. No active replicas yields `pending` without current evidence. Aggregates retain requested controls and are not instance snapshots. Local requested reports stay `configured`; compatibility local/SSH reports appear on replicas even without a server-level execution block. External URL and OpenAPI sources do not acquire local enforcement reports. Resource entries on `/api/status` remain `{name, image, status}`; the UI labels them not covered.

MCP health is independent of these reports. A healthy status or saved draft is not enforcement evidence. Snapshots refresh at admission, health checks, and dispatch, with a residual post-start verification window; see [execution controls](execution.md#evidence-and-lifecycle).

#### `GET /api/sessions`

Returns the active Streamable HTTP MCP sessions. The count agrees with the `sessions` field of [`/api/status`](#get-apistatus) by construction: both surfaces report the gateway's session manager, and transport records for sessions the manager has expired (idle past the cleanup cutoff; clients that crash never send the graceful `DELETE /mcp`) are excluded and torn down rather than accumulating.

Each entry carries the session's client identity: `clientName` and `clientVersion` are the client-supplied `clientInfo` from initialize, and `accessId` is the normalized identifier that matches provisioner client slugs, so callers can attribute a session to a linked client by string equality.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/sessions
```

**Response:**
```json
{
  "count": 1,
  "sessions": ["sess-abc123"],
  "entries": [
    {
      "id": "sess-abc123",
      "generation": "handshake",
      "protocolVersion": "2025-11-25",
      "clientName": "claude-code",
      "clientVersion": "2.1.0",
      "accessId": "claude-code"
    }
  ]
}
```

#### `GET /api/mcp-servers`

Returns MCP server status details. Response fields match the `mcp-servers[]` entries under [`/api/status`](#get-apistatus). `notCarried` is omitted when the server has no known gap. See the server status fields above.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/mcp-servers
```

**Autoscale fields** - servers configured with an `autoscale` block (see [config-schema.md#autoscale](config-schema.md#autoscale)) include an `autoscale` object in their status:

| Field | Type | Description |
|-------|------|-------------|
| `min` | int | Configured minimum before adding `warmPool` |
| `max` | int | Configured ceiling |
| `current` | int | Healthy replica count at the time of the status check |
| `target` | int | Desired count at the current load, including `warmPool` and capped at `max` |
| `targetInFlight` | int | Configured per-replica in-flight target |
| `medianInFlight` | int | Current median in-flight request count across healthy replicas, rounded to an integer |
| `lastScaleUpAt` | string | RFC3339 timestamp of the most recent scale-up (omitted when none) |
| `lastScaleDownAt` | string | RFC3339 timestamp of the most recent scale-down (omitted when none) |
| `lastDecision` | string | `"up"`, `"down"`, or `"noop"` - what the controller just decided |
| `warmPool` | int | Extra replicas above the load target. Scale-down stops at `min + warmPool` (omitted when `warmPool` is 0) |
| `idleToZero` | bool | Permits a zero `min`. Scale-down to zero also requires both `min` and `warmPool` to be zero (omitted when false) |

Replica objects on this response match `/api/status`. `exit` and server-level `stderrTail` are described with the [server status fields](#get-apistatus).

#### `GET /api/tools`

Returns all aggregated tools from registered MCP servers, including a server held for schema-pin approval. Tool objects follow the same forwarding and title rules as [`tools/list`](#post-mcp). The client-facing list omits a held server; this endpoint does not.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/tools
```

#### `GET /api/tools/catalog`

Returns the full downstream tool inventory (each tool's raw description and input schema) for the web console, regardless of code mode or a schema-pin hold. Catalog entries also forward `_meta`, `icons`, `execution`, and unknown annotation keys, and keep the downstream title rather than the aggregated title rule. Read-only and informational: it does not change what MCP clients see from `tools/list`. The response shape matches [`/api/tools`](#get-apitools).

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/tools/catalog
```

**Response:**
```json
{
  "tools": [
    {
      "name": "github__get_file_contents",
      "description": "Get file contents from a repository",
      "inputSchema": { "type": "object", "properties": {} }
    }
  ]
}
```

#### `POST /api/tools/call`

Invoke one canonical live tool through the same dispatch core as MCP `tools/call`, with strict catalog admission. The body is a single JSON object: `name` (required `server__tool`), `arguments` (object; omitted becomes `{}`; null is invalid), and optional `client` (caller-declared label, default `cli`). Unknown fields, trailing documents, arrays, and non-objects are rejected. Envelope limit is 2 MiB. The handler does not accept group, approval, retry, or execution-bypass options. It does not accept `_meta`: that is an unknown field and returns `400`. No client `_meta` is sent downstream from this endpoint, only the gateway's own keys (the protocol keys on a stateless server, and trace keys when a sampled span is present).

`client` is a caller-declared label. In OAuth mode it is display-only: the verified identity claim selects the profile and attributes usage. In other modes it selects scope and accounting without authenticating a principal. Empty, whitespace, control characters, values over 128 bytes, and labels that normalize to empty are invalid. The selected profile and its gates always apply. `cli` has no scope exemption.

A valid dispatch returns HTTP `200` with a versioned envelope even when the outcome is a policy denial (`error.code` `policy_blocked`, `outcome.gate` `policy`) or tool error. Request validation is `400`, oversized bodies `413`, wrong content type `415`, and a missing gateway `503`. Authentication runs before this envelope: `401` credential rejection and OAuth `403` insufficient scope carry `Gridctl-Auth-Rejected: 1` and plain-text bodies; unavailable OAuth verification returns plain-text `503` without the marker. Endpoint errors use `schema_version`, typed `outcome`, `result: null`, and `error: {"code","message"}` rather than the legacy string-valued `{"error":"..."}` shape. `name` and `client` appear only when valid and available.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"name":"echo__echo","arguments":{"message":"hello"}}' \
  http://localhost:8180/api/tools/call
```

**Response:**
```json
{
  "schema_version": 1,
  "client": "cli",
  "name": "echo__echo",
  "outcome": {
    "disposition": "completed",
    "stage": "downstream",
    "reason": "ok",
    "completion": "complete"
  },
  "result": {"content": [{"type": "text", "text": "hello"}]},
  "error": null
}
```

`result` is `null` when no result exists. `error` is `null` on success; otherwise it is `{"code":"<fixed-code>","message":"<safe-message>"}`. A schema-pin hold (`outcome.reason` `schema_pin`, `error.code` `schema_pin`) uses `server "<name>" is blocked pending schema approval; run 'gridctl pins approve <name>' to resume`, with `<name>` taken from the request's canonical server. `outcome.reason` is the machine discriminator. Gate denials may set `outcome.gate`. Execution admission refusal sets `outcome.detail` to `execution_admission`. `completion` is `complete` for a finished success or tool error, `not_started` when the tool was not invoked, `input_required` for an interim result, and `unknown` when timeout, cancellation, or transport loss makes completion uncertain. These are observations, not exactly-once guarantees. Adapter messages do not echo arguments, tokens, or raw bodies. Tool-returned content is user output, including every serializable `ToolCallResult` field. Non-text content blocks, per-block `annotations`, and per-block `_meta` are forwarded unchanged. Truncation and format conversion do not strip those fields. The envelope holds the gateway's decoded result, which omits top-level keys the gateway does not model and rounds an integer above 2^53 inside the result-level `_meta`. Use [`POST /mcp`](#post-mcp) to relay the server's bytes when those keys or exact integers matter. HTTP success is not proof that upstream MCP protocol negotiation succeeded. There is no automatic retry.

`trace_id` is an optional top-level string: the hex trace ID of the call's root `tools/call` span, usable with `GET /api/traces/{traceId}`. It is present only when tracing recorded that span (tracing enabled, the span sampled, and a trace buffer configured), including for gate denials and tool errors. It is omitted when tracing is disabled, when the span was not sampled, and on request validation errors. The field is additive; `schema_version` stays `1`. `gridctl call --format json` does not include it. Call responses set `Cache-Control: no-store`.

If the gateway refuses an oversized downstream message or tool result, HTTP status is `200` and `result` is `null`. `outcome.disposition`, `outcome.reason`, and `error.code` are `transport_error`, `outcome.stage` is `downstream`, and `outcome.completion` is `unknown`. The message is `downstream transport error`. The same response applies when a stopped stdout reader causes the gateway to refuse a later call on that connection, even before writing it. See [downstream response limits](#downstream-response-limits).

#### `GET /api/tools/discover`

Read-only live tool search and targeted help. Query parameters: optional `client`, optional exact `server`, optional exact canonical `name`, optional `query`, optional `limit` (default 20, range 1-200). `name` cannot be combined with `server` or `query`. Duplicate scalar parameters are rejected. Code mode does not change membership. Matching uses the same generated descriptions as code-mode search, including the `MCP server:` prefix. Results are sorted by name. Hidden tools, and tools of a server held for schema-pin approval, are omitted from results and counts. `GET /api/tools` and `GET /api/tools/catalog` are operator surfaces and still include a held server. Unknown or invisible exact server/name lookup is HTTP `404` with the typed endpoint-error envelope. An empty search is success with `tools: []`.

Discovery does not dispatch tools, consume call gates, start replicas, or record runs.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8180/api/tools/discover?query=message&limit=20"
```

**Response:**
```json
{
  "schema_version": 1,
  "client": "cli",
  "tools": [
    {
      "name": "echo__echo",
      "description": "MCP server: echo. Call using the exact tool name \"echo__echo\". Echo a message.",
      "inputSchema": {"type": "object", "properties": {"message": {"type": "string"}}}
    }
  ],
  "total_visible": 1,
  "matched": 1,
  "returned": 1,
  "truncated": false
}
```

`total_visible` counts the scoped inventory after the optional exact server filter and before query or limit. `matched` is the count before limit. `returned` is the array length. `truncated` is true when `returned < matched`. Empty arrays are `[]`, never null. Count fields never include hidden tools. Each returned tool is an aggregated definition, including forwarded `_meta`, `icons`, `execution`, unknown annotation keys, and the [title rule](#post-mcp). Code mode does not change this inventory.

#### `GET /api/tools/usage`

Returns per-(server, tool) usage observed by the gateway: cumulative call count, last-called timestamp, and token counts. Powers the Tools workspace **Audit Mode** (which separates actively-used, configured-but-unused, and disabled tools), the Tools detail panel's Usage section, and the Metrics workspace's Tools scope and the Calls, Avg/call, and Last used columns of its Servers table.

Usage is recorded for both direct tool calls and tools invoked through code mode's `execute` (both flow through the same observer). For servers with metrics persistence enabled, the data is restored from disk on startup so it survives gateway restarts; otherwise it reflects activity since the last gateway start.

Token counting and client attribution apply to every call. Recognizable typed capability strings are redacted from usage records on failed calls. See [Diagnostic redaction](usage-observability.md#diagnostic-redaction).

`observedSince` is when this gateway process began recording. With persistence enabled, restored counts and timestamps may predate it; clients should treat tools absent from `servers` (or with no `lastCalledAt`) as "no recorded calls" rather than asserting a longer disuse history than `observedSince` supports.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/tools/usage
```

**Response:**
```json
{
  "observedSince": "2026-05-20T10:00:00Z",
  "servers": {
    "github": {
      "create_issue": { "calls": 42, "lastCalledAt": "2026-05-24T09:13:00Z", "inputTokens": 5120, "outputTokens": 18400 },
      "list_repos": { "calls": 3, "lastCalledAt": "2026-05-21T08:00:00Z", "inputTokens": 240, "outputTokens": 900 }
    }
  }
}
```

`servers` is an object keyed by server name; each value maps unprefixed tool names to their stats. Tools that have never been called are omitted. `inputTokens` and `outputTokens` are the cumulative tokens of the tool's own calls (omitted when zero). Returns `503` when no metrics accumulator is configured.

#### `GET /api/skills/usage`

Returns per-skill cumulative `prompts/get` usage observed by the gateway: a call count and the last-called timestamp for each registry skill that has been served. Powers the Skills Library's usage labelling. The data is seeded from disk on startup when metrics persistence is enabled, so it survives gateway restarts; otherwise it reflects activity since the last gateway start.

`observedSince` is when this gateway process began recording; with persistence enabled, restored counts may predate it, so the Library uses it to label the young-tracking-window case rather than calling a skill unused. Both `observedSince` and a skill's `lastCalledAt` are rendered as `null` (not omitted) when no value exists, keeping the join shape stable.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/skills/usage
```

**Response:**
```json
{
  "observedSince": "2026-05-20T10:00:00Z",
  "skills": {
    "code-review": { "calls": 17, "lastCalledAt": "2026-05-24T09:13:00Z" },
    "release-notes": { "calls": 2, "lastCalledAt": null }
  }
}
```

`skills` is always a non-nil object (`{}` when nothing has been served). Returns `503` when no metrics accumulator is configured.

#### `GET /api/logs`

Returns structured log entries from the gateway log buffer.

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `lines` | int | `100` | Number of recent log entries to return |
| `level` | string | - | Comma-separated level filter (e.g., `"ERROR,WARN"`) |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/logs?lines=50&level=ERROR,WARN"
```

**Response:**
```json
{
  "logs": [
    { "level": "INFO", "ts": "2026-07-24T10:00:00.000Z", "msg": "tool call finished", "trace_id": "abc123", "attrs": { "server": "github", "tool": "create_issue", "client": "claude-code", "replica_id": 0 } }
  ],
  "total": 812,
  "bufferCapacity": 1000
}
```

`logs` is the requested window of buffered entries in chronological order. `total` is the number of entries currently in the ring buffer and `bufferCapacity` its maximum, so callers can label the window honestly against retention. When no log buffer is configured, `logs` is `[]` and both counters are `0`.

When `level` is set, the whole buffer is scanned newest-first for up to `lines` entries of the requested levels, so sparse severities are returned even when the most recent entries are all other levels. The web UI's Logs workspace polls this endpoint (window size selectable as 200, 500, or 1000 entries, 500 by default) and filters client-side.

Tool-call log lines carry `server`, `tool`, `replica_id`, and (when the caller is identified) `client` in `attrs`, plus a top-level `trace_id` when tracing is enabled, for correlation with `/api/traces`.

For container stdio and local processes, an unexpected stdout scan failure logs one WARN `downstream stdout scan failed` even if no call is pending. `attrs` includes `server` and `category`: `line_too_long` includes `limit` in bytes (`1048576`), while `read_failed` omits it. The warning excludes response bytes and the underlying error text. Ordinary EOF does not emit this warning.

Container and local-process stderr captured after attach is a WARN `server stderr` entry with `server` and `output` in `attrs`. A container stderr line longer than 1 MiB is logged once with `truncated: true` and at most 1 MiB of `output`; later lines on that stream are still captured. Local-process stderr still stops the scanner at 1 MiB. Rejected server requests (`server request rejected`, with `method` and `code`) are DEBUG for stdio, local process, HTTP, and SSE. Dropped stdio and local-process notifications (`server notification dropped`, with `method`) and skipped HTTP and SSE notifications (`server notification skipped`, with `method`) are also DEBUG. A handshake-era `notifications/tools/list_changed` is the exception: it is logged at DEBUG as `server notification handled` with `server` and `method`, and it schedules one tool refresh for that server. A delivered handshake notification is a DEBUG `list_changed sent` line with `session` and nothing else. A delivered `subscriptions/listen` notification is DEBUG `list_changed sent` with `subscription` and `kind`. A skipped upstream listen delivery is DEBUG `list_changed skipped` with `subscription`, `kind`, and `reason`. A failed replica refresh is a WARN `downstream tool refresh failed` line with `server`, `replica`, and `error`. An upstream listen open is INFO `listen stream opened` with `client` and `subscription`. A cap rejection is WARN `listen stream rejected` with `client` and `limit`. The first downstream listen attempt logs INFO `listen stream opened` with `server` and `attempt` when the acknowledgement arrives, not when the attempt starts. A failed first connect does not log that line. A later attempt logs INFO `listen stream reconnecting` with the same fields before it connects, and a second consecutive failure to acknowledge is WARN `listen stream reconnect failed` with `server`, `attempt`, and `error`. Handshake-generation HTTP and SSE POST streams answer server requests the same way stdio does: `ping` with an empty result, and every other method with `-32601 Method not found`. A failed reply is a WARN `server request reply failed` line with `error`. A response with a different id is a DEBUG `server response skipped` line, and a stateless-generation server request is a DEBUG `server request skipped` line with `method`. Params are not logged. Unsolicited requests on the GET listener stream, including keepalive pings, are still unhandled. Those DEBUG lines are absent unless the gateway log level is debug.

Shared redaction masks recognizable typed capability strings in log messages,
keys, and nested JSON-compatible attributes. A nested attribute containing a
recognized secret may be a sanitized JSON string rather than an object.
Code-mode failure logs contain local categories and timing, not source excerpts
or thrown values. See [diagnostic migration](usage-observability.md#diagnostic-privacy-and-migration).

#### `GET /api/clients`

Returns detected LLM clients and their link status.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/clients
```

**Response:**
```json
[
  {
    "name": "Claude Desktop",
    "slug": "claude",
    "detected": true,
    "linked": true,
    "transport": "mcp-remote bridge",
    "configPath": "/Users/user/Library/Application Support/Claude/claude_desktop_config.json",
    "effectiveScope": {
      "configured": true,
      "unscoped": false,
      "servers": ["github"],
      "tools": ["github__search-repos", "github__create-issue"]
    }
  }
]
```

`effectiveScope` is the backend-computed per-client access scope when a
`clients:` block is configured (servers and prefixed tools the client can
reach). It is absent when no scoping is in effect.

When the stack has a `link:` block, declared clients additionally carry
`declared: true` and a `linkEntry` object with the declared options (`group`,
`clientId`, `name`, and `discovery` when set), so the UI can render desired state (declared) next to
actual state (linked). `discovery` is `deferred` or `full` and is omitted when unset. For a declared entry whose resolved server name differs
from the default (a `group` or `name` override), `linked` reflects that
resolved entry name.

`notes` is a string array of client-specific post-link guidance declared by
the client's provisioner (currently only LM Studio), omitted when empty. The
Connections detail pane renders it verbatim.

#### `POST /api/clients/{slug}/scope/preview`

Computes what committing a per-client access-scope draft would do, without touching the stack file. Returns the exact YAML patch the matching `PUT .../scope` would write plus a per-client impact summary, so the UI's commit gate can render the consequences (and block a lockout) before saving.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"servers": ["github"], "tools": []}' \
  http://localhost:8180/api/clients/cursor/scope/preview
```

**Request body:** same shape as the scope `PUT` (`servers` and `tools` allow-lists). At least one of `servers` or `tools` must be set.

**Response (200):**
```json
{
  "client": "cursor",
  "profileKey": "cursor",
  "createsBlock": true,
  "lockout": false,
  "totalServers": 4,
  "totalTools": 43,
  "diff": "--- stack.yaml\n+++ stack.yaml\n@@ ...",
  "selected": {
    "name": "Cursor",
    "slug": "cursor",
    "beforeServers": 4,
    "afterServers": 1,
    "beforeTools": 43,
    "afterTools": 12,
    "lostServers": ["gitlab", "jira", "slack"],
    "gainedServers": []
  },
  "affected": []
}
```

`createsBlock` is `true` when no `clients:` block exists yet, in which case `affected` lists the other linked clients that flip to default-deny. `lockout` is `true` when the resulting scope would leave the client able to reach nothing.

**Errors:** `400 invalid_client` (empty after normalization) or a missing scope axis; `422` (`unknown_server`/`unknown_tool`) when the draft references a server or tool the gateway does not know; `503` when no stack file is configured or the gateway is unavailable.

#### `PUT /api/clients/{slug}/scope`

Sets a client's server-level access profile in the `clients:` block of the live
stack YAML and triggers a hot reload. The slug is normalized to the stable
profile key used for enforcement. The write is atomic and conflict-detected.

**Auth:** Yes

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"servers": ["github"], "tools": []}' \
  http://localhost:8180/api/clients/cursor/scope
```

**Request body:** `servers` and `tools` are allow-lists; an empty `tools`
leaves the client unrestricted within its allowed servers.

**Response (200):**
```json
{
  "client": "cursor",
  "profileKey": "cursor",
  "servers": ["github"],
  "tools": [],
  "reloaded": true,
  "reloadedAt": "2026-05-29T17:00:00Z"
}
```

**Errors:** `422` (`unknown_server`/`unknown_tool`) when the scope references a
server or tool the gateway does not know; `409` (`stack_modified`) when the
stack file changed on disk since it was read; `409 restart_required` or
`400 invalid_candidate` for [reload preflight rejection](#reload-security-results)
after saving; `502` (`reload_failed`) for other post-write reload failures.

---

### Token Metrics

#### `POST /api/clients/{slug}/link`

Links a client to the gateway (writing its own config file, exactly as
`gridctl link` would) and declares it in the stack's `link:` block, so the UI
and stack.yaml stay in lockstep. The dual write is ordered: the stack patch is
precomputed first (a malformed stack rejects the request with no host write),
then the client config is written, then the stack file. These endpoints write
files in the operator's home directory — the same local-operator capability
the vault and stack-editing endpoints already assume.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"group": "dev", "clientId": "cursor"}' \
  http://localhost:8180/api/clients/cursor/link
```

**Request body (all optional):** `group` links the tool group's endpoint (the
entry name defaults to `gridctl-<group>`), `clientId` binds the link to a
`clients:` access profile, `name` overrides the server entry name, and
`discovery` (`deferred` or `full`) writes a `discovery` query parameter.
`force` overwrites a foreign or drifted entry. A `discovery` value other than
`deferred` or `full` is HTTP 400 with `discovery must be deferred or full`.
The preview endpoint accepts the same body.

**Response (200):**
```json
{
  "client": "cursor",
  "serverName": "gridctl-dev",
  "linked": true,
  "declared": true,
  "configPath": "/home/user/.cursor/mcp.json"
}
```

`alreadyLinked: true` is added when the client config already carried the
identical entry (declaring adopts it).

**Errors:** `404 unknown_client`; `422 client_not_detected`; `409
link_conflict` when a foreign entry occupies the target name (nothing is
written); `500 stack_not_updated` when the client config was written but the
stack file was not (external edit or write failure — both facts are in the
message; nothing is rolled back); `503` when no stack file is configured.

#### `DELETE /api/clients/{slug}/link`

Removes the client's gateway entry and its `link:` declaration, unlink-first.
The declared entry fixes the server name to remove; an undeclared client falls
back to the default. Returns `404` when the client is neither linked nor
declared, and `500 stack_not_updated` when the unlink succeeded but the stack
write did not.

**Auth:** Yes

#### `POST /api/clients/{slug}/link/preview`

Computes what linking would change without writing anything: the client config
before and after, plus the unified diff of the stack.yaml `link:` patch.

**Auth:** Yes

**Response (200):**
```json
{
  "client": "cursor",
  "serverName": "gridctl",
  "configPath": "/home/user/.cursor/mcp.json",
  "before": "{ ... current config ... }",
  "after": "{ ... config with gridctl entry ... }",
  "stackDiff": "@@ -31,3 +31,4 @@\n   - claude\n   - cursor\n+  - grok"
}
```

`stackDiff` is hunks only (`@@` headers and prefixed lines). It does not include
`---` or `+++` file header lines.

#### `POST /api/clients/{slug}/unlink/preview`

Computes what unlinking would change without writing the client config, the
stack file, the project lockfile, or a backup. The declared `link:` entry fixes
the server name, including a group link (`gridctl-<group>`).

**Auth:** Yes

**Response (200):**

| Field | Description |
|-------|-------------|
| `client` | Client slug |
| `serverName` | Entry name that would be removed |
| `detected` | Whether the client is installed here |
| `configPath` | Client config path. Omitted when `detected` is false |
| `declared` | Whether the stack's `link:` block declares the client |
| `action` | `would-remove`, `not-linked`, `skipped-foreign`, `skipped-drift`, `error`, or `not-detected` when the client is not installed |
| `detail` | Wiring detail, or the error text when `action` is `error`. Omitted when unset |
| `remediation` | Wiring remediation. Omitted when unset |
| `before`, `after` | Client config before and after. Present when detected and the config can be read. Omitted when the client is not detected, and when `action` is `error` because the file could not be read. When `action` is not `would-remove` and the diff was computed, `after` equals `before`. A `would-remove` result can still have identical `before` and `after` when the entry is already gone from the file |
| `stackDiff` | Unified diff of the `link:` removal, hunks only (no `---` or `+++` file headers). Omitted when the client is not declared |

A client that is neither linked nor declared returns 200 with `action: "not-linked"` and `declared: false`. An unknown slug returns `404 unknown_client`. A stack file that fails to patch, other than a missing `link:` block or an undeclared entry, returns the same 500 as `DELETE /api/clients/{slug}/link` (`Failed to update stack: ...`) and writes nothing. When the wiring dry run returns `action: "error"`, the response is 200 and `detail` is the engine's error text, including when the config cannot be read. `before` and `after` are omitted in that case. A diff failure that is not an engine error still returns 500.

```json
{
  "client": "cursor",
  "serverName": "gridctl-dev",
  "detected": true,
  "configPath": "/home/user/.cursor/mcp.json",
  "declared": true,
  "action": "would-remove",
  "before": "{ ... current config ... }",
  "after": "{ ... config without the entry ... }",
  "stackDiff": "@@ -32,4 +32,3 @@\n   - claude\n-  - client: cursor\n-    group: dev"
}
```

#### `GET /api/metrics/tokens`

Returns historical token usage time-series data.

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `range` | string | `"1h"` | Time range: `"30m"`, `"1h"`, `"6h"`, `"24h"`, `"7d"` |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/metrics/tokens?range=1h"
```

**Response:**
```json
{
  "range": "1h",
  "interval": "1m",
  "data_points": [
    {
      "timestamp": "2026-03-12T10:00:00Z",
      "input_tokens": 1200,
      "output_tokens": 800,
      "total_tokens": 2000
    }
  ],
  "per_server": {
    "github": [
      {
        "timestamp": "2026-03-12T10:00:00Z",
        "input_tokens": 1200,
        "output_tokens": 800,
        "total_tokens": 2000
      }
    ]
  }
}
```

#### `DELETE /api/metrics/tokens`

Clears all accumulated token metrics.

**Auth:** Yes

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/metrics/tokens
```

**Response:**
```json
{"status": "ok", "message": "Token metrics cleared"}
```

---

### Optimize

#### `GET /api/optimize`

Returns an `OptimizeReport` derived from gateway-observed data: the registered server list, per-server token totals, and per-(server, tool) call counts. Heuristics cover unused servers, unused tools, schema overhead, and format-savings shortfalls; gateways with less than 24h of observation get a single `info` finding ("need more data") so reports never over-fire.

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `stack` | string | - | Active stack name. `404` if it does not match. |
| `min_impact` | int | `0` | Drop findings whose projected weekly token impact is below this threshold. `info` findings are always retained. |
| `severity` | string | - | Comma-separated allowlist of `info`, `warn`, `critical`. |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/optimize?min_impact=5000"
```

**Response:**
```json
{
  "findings": [
    {
      "id": "unused-server-github",
      "heuristic": "unused_server",
      "severity": "warn",
      "title": "Unused server: github",
      "summary": "Server 'github' has registered 12 tools but no calls have been observed.",
      "server": "github",
      "impact_tokens_per_week": 18000,
      "remediation": "# Remove the server entirely:\nmcp-servers:\n  # delete the entry for: github\n",
      "detected_at": "2026-05-07T12:00:00Z"
    }
  ],
  "health_score": 90,
  "generated_at": "2026-05-07T12:00:00Z"
}
```

`impact_tokens_per_week` is the projected weekly token saving: schema heuristics assume roughly 500 prompts per week, and `format_savings_shortfall` normalizes its measured savings over the observation window. Findings that cannot be projected report `0`. Returns `503` when no metrics accumulator is configured; `404` when `stack` does not match the active stack.

---

### Groups

#### `GET /api/groups`

Returns every tool group declared under `groups:` in stack.yaml, resolved against the live tool surface. Backs `gridctl groups`. An authenticated request returns `200`: with no groups configured the payload carries `configured: false` and an empty array. Each group also serves MCP at `GET|POST|DELETE /groups/{name}/mcp` (and a negotiation hint at `GET /groups/{name}/sse`). Handshake tool list changes are pushed on that GET stream the same way as [`GET /mcp`](#get-mcp). These routes require the same configured credential as `/mcp` on every request. After authentication, unknown group names return `404` before any session is created.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/groups
```

**Response:**
```json
{
  "configured": true,
  "groups": [
    {
      "name": "release",
      "description": "Release engineering bundle",
      "endpoint": "/groups/release/mcp",
      "member_count": 12,
      "tools": ["create_issue", "github__search_code", "gitlab__create_merge_request"],
      "overrides": {"github__create_issue": "create_issue"},
      "members": [
        {
          "name": "github__delete_repo",
          "canonical": "github__delete_repo",
          "annotations": {"destructiveHint": false},
          "hints_overridden": [{"hint": "destructiveHint", "downstream": true, "exposed": false}]
        }
      ]
    }
  ]
}
```

`tools` are the exposed (post-rename) names; `overrides` maps canonical member names to their renames (empty string for description- or annotation-only overrides). `members` is the group's policy surface and is not reduced when a server is held for schema-pin approval. The client-facing list on the group endpoint withholds that server's tools on top of this surface. Each member's `hints_overridden` (omitted when empty) lists the annotation hints the group override replaces with a different value, only where the downstream server declared that hint, in the order `readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`. An injected hint (not declared downstream) and an override equal to the downstream value are not listed. The pins drift endpoint (`GET /api/pins/{server}/diff`) adds a `groups_rewriting` array to any drifted tool whose description a group rewrites, and a `groups_overriding_hints` array to any drifted tool on which a group override sets an annotation hint.

---

### Limits

#### `GET /api/limits`

Returns the state of every rate limit declared under `limits:` in stack.yaml. Backs `gridctl limits` and the Metrics workspace. Always `200`: with no limits configured the payload carries `configured: false` and an empty `entries` array.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/limits
```

**Response:**
```json
{
  "configured": true,
  "entries": [
    {
      "kind": "rate",
      "scope": "server",
      "key": "github",
      "state": "ok",
      "rate": {
        "calls_per_minute": 30,
        "burst": 10
      }
    }
  ]
}
```

`kind` is always `"rate"`; it stays on the wire so consumers written against the earlier mixed budget/rate era keep parsing. `state` is `ok` or `exceeded` (the token bucket is currently empty). Hot-reload edits to the `limits:` block are reflected on the next request.

#### `GET /api/policy`

Returns the authored `policy:` block and the verdict each pre-whitelist catalog tool would receive. Always `200`. With no block the payload is `configured: false` and empty `rules` and `tools` collections, never null. A hidden tool is included with `exposed: false` and the verdict dispatch would apply if the tool were exposed. Dispatch itself rejects that name as unknown before any gate.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/policy
```

**Response:**
```json
{
  "configured": true,
  "default": "allow",
  "block_destructive": false,
  "rules": [{"index": 0, "match": "vault__*", "action": "block"}],
  "tools": {
    "vault__read_secret": {"action": "block", "source": "rule", "rule_index": 0, "rule": "vault__*", "exposed": true}
  }
}
```

`action` is the authored action, including `require_approval`. That action is enforced as block. `source` is `rule`, `block_destructive`, or `default`. `rule` and `rule_index` are omitted unless a rule matched. `rule_index` is zero-based, as authored. `block_destructive` is present whenever the block is configured, including when it is false.

`POST /api/tools/call` uses `error.code` `policy_blocked` and `outcome.reason` `policy_blocked` when this gate denies. HTTP status stays `200`. `outcome.disposition` is `denied`, `outcome.stage` is `gate`, `outcome.gate` is `policy`, `outcome.completion` is `not_started`, and `result` is null. The safe message is `tool blocked by policy` and does not include the rule pattern. Rate-limit denials remain `gate_denied`.

---

### Traces

Read the gateway's in-memory distributed-trace buffer. Each trace captures the spans for one upstream operation (tool call, prompt, etc.).

Gateway diagnostic names, attributes, and errors mask recognizable typed
capability strings before recording or export. Sensitive downstream errors use
safe local categories. Use generated trace IDs for correlation rather than
secret-bearing names. These protections do not sanitize arbitrary application
responses. See [diagnostic privacy](usage-observability.md#diagnostic-privacy-and-migration).

#### `GET /api/traces`

Returns recent trace summaries, newest first.

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `server` | string | - | Filter to traces for this server |
| `errors` | bool | `false` | When `true`, return only traces that contain an error |
| `minDuration` | string | - | Minimum duration: a Go duration (e.g. `"250ms"`, `"2s"`) or a bare integer in milliseconds (e.g. `500`). Unparseable values return `400` |
| `limit` | int | `100` | Maximum number of traces to return |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/traces?errors=true&limit=20"
```

**Response:**
```json
{
  "traces": [
    {
      "traceId": "a1b2c3",
      "rootSpanId": "root-1",
      "operation": "tools/call create_issue",
      "tool": "create_issue",
      "client": "claude-code",
      "server": "github",
      "startTime": "2026-05-29T17:00:00.123456789Z",
      "duration": 142,
      "spanCount": 3,
      "hasError": false,
      "status": "ok"
    }
  ],
  "total": 1,
  "tracingEnabled": true,
  "bufferSize": 42,
  "bufferCapacity": 1000
}
```

`duration` is in milliseconds. `status` is `"ok"` or `"error"`. `operation` is the root span name (`tools/call <tool>` after routing; `tools/call` when routing did not resolve a tool). `tool` is the resolved tool name (empty when the call failed before routing); `client` is the connecting client's name (empty when the client did not identify itself). `bufferSize` and `bufferCapacity` describe ring-buffer occupancy against `gateway.tracing.max_traces`. When no trace buffer is configured the envelope is empty with `"tracingEnabled": false`, which distinguishes disabled tracing from an enabled but quiet buffer. Span names are not a versioned contract. See [OpenTelemetry attributes](usage-observability.md#opentelemetry-attributes).

#### `GET /api/traces/{traceId}`

Returns the full span tree for a single trace.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/traces/a1b2c3
```

**Response:**
```json
{
  "traceId": "a1b2c3",
  "spans": [
    {
      "spanId": "root-1",
      "parentSpanId": "",
      "name": "tools/call create_issue",
      "startTime": "2026-05-29T17:00:00.123456789Z",
      "endTime": "2026-05-29T17:00:00.265456789Z",
      "duration": 142,
      "status": "ok",
      "attributes": { "mcp.method.name": "tools/call", "gen_ai.tool.name": "create_issue", "gridctl.server.name": "github" },
      "events": []
    },
    {
      "spanId": "span-2",
      "parentSpanId": "root-1",
      "name": "tools/call create_issue",
      "startTime": "2026-05-29T17:00:00.128456789Z",
      "endTime": "2026-05-29T17:00:00.260456789Z",
      "duration": 132,
      "status": "ok",
      "attributes": { "gen_ai.tool.name": "create_issue", "gridctl.server.name": "github", "network.transport": "tcp" },
      "events": [
        { "name": "retry", "timestamp": "2026-05-29T17:00:00.150456789Z", "attributes": { "reason": "backoff" } }
      ]
    }
  ]
}
```

`parentSpanId` is empty for root spans. `endTime` is RFC3339Nano and may be absent for traces persisted before it was serialized; clients should derive `startTime + duration` in that case. Returns `404` when the trace ID is not in the buffer. A new tool-call trace names the root and downstream spans `tools/call <tool>`. Routing stays `mcp.routing`, format conversion stays `mcp.format_conversion`, and cold start stays `mcp.autoscale.cold_start`. Attributes include the current keys and, until 1.1.0, each legacy alias. Seeded traces keep older names and keys. `network.transport` is `pipe` or `tcp` on a new trace.

#### `GET /api/traces/{traceId}/otlp`

Returns a single trace as an OTLP/JSON `TracesData` document, suitable for an OTel Collector `file` receiver or any OTLP JSON decoder. Follows the OTLP/JSON encoding rules: lowerCamelCase keys, `traceId`/`spanId` as hex strings, and nanosecond timestamps as JSON strings. Served with a `Content-Disposition: attachment` header.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/traces/a1b2c3/otlp -o trace.json
```

Returns `404` when the trace ID is not in the buffer or tracing is disabled.

---

### Runs

Metadata-only records of returning tool-dispatch attempts. Protected by gateway auth. Records are untrusted input for rendering. Live queries read successfully appended files, not the in-memory queue. Partial results set `partial: true` with warnings that do not echo malformed contents. Remote APIs do not accept arbitrary filesystem paths; offline path selection is a local CLI operation. `503` when no stack is loaded.

Recorded target names and caller labels mask recognizable typed capability
strings, including pre-routing denials. Filters match recorded values; use
generated attempt/trace IDs for correlation instead of secret-bearing names.
Other sensitive text may remain. See [diagnostic privacy](usage-observability.md#diagnostic-privacy-and-migration).

#### `GET /api/runs`

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `since` | RFC3339 | - | Lower bound on `returnedAt` |
| `until` | RFC3339 | - | Upper bound on `returnedAt` |
| `requested` | string | - | Requested tool name |
| `server` | string | - | Resolved server |
| `tool` | string | - | Resolved tool |
| `disposition` | string | - | `completed`, `tool_error`, `denied`, `routing_failed`, `transport_error`, `cancelled`, `timeout`, `input_required`, or `retry_rejected` |
| `client` | string | - | Caller-declared client label |
| `access` | string | - | Caller-declared access label |
| `attempt` | string | - | Attempt ID |
| `parent` | string | - | Parent attempt ID |
| `root` | string | - | Root attempt ID |
| `previous` | string | - | Previous input-required round |
| `trace` | string | - | Sampled trace ID when present |
| `limit` | int | `100` | Maximum records (capped at 1000) |
| `cursor` | string | - | Opaque page cursor from a previous response |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/runs?disposition=denied&limit=20"
```

**Response:** shared query envelope `{schema_version, source, filters, records, warnings, partial, next_cursor?, wipe_epoch}`. Record fields are snake_case (`attempt_id`, `returned_at`, `duration_ms`, `disposition`, `stage`, `reason`). `source` names the live stack and path. Unparseable `since`/`until` return `400`. An invalid cursor returns `400`; a cursor invalidated by wipe, rotation, or pruning returns `409`.

#### `GET /api/runs/status`

**Auth:** Yes

Recorder health independent of the JSONL destination, plus inventory and the recording, privacy, and retention notes. Historical loss after restart is `unknown`. Writer fields use the recorder's snake_case names (`writer_health`, `queue_depth`, `historical_loss`). While recording is disabled, `retention_max_bytes` and `retention_max_age_days` report the retention that enabling would apply, read from the stack file's `runs.retention` (or the seven-day and 100 MiB defaults). Values declared only in an `extends` base or an override file are not read here and show as the defaults.

#### `GET /api/runs/export`

**Auth:** Yes

Same query parameters and shared envelope as `GET /api/runs`, including `source` and `filters`, with `Content-Disposition: attachment; filename="runs.json"`.

#### `POST /api/runs/wipe`

**Auth:** Yes

Stack-wide coordinated wipe. Works whether or not recording is enabled, including on a daemon started with recording disabled. `?server=` is rejected with `400`. Not secure erasure and does not remove exports or backups.

**Response:** `{success, partial, recording_enabled, scope, note?}`. A partial wipe still returns HTTP 200 with `success: false`, `partial: true`, and `error`.

#### `PATCH /api/stack/runs`

**Auth:** Yes

Writes enablement, `omit_labels`, and retention into the live stack YAML and reloads.

This endpoint and both telemetry PATCH endpoints validate the entire proposed stack before writing. They check relative `ssh.knownHostsFile` paths beside the active stack and expand `~/` using the daemon user's OS home. A missing file returns `422` and leaves the stack unchanged.

```bash
curl -X PATCH -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled": true, "retention": {"max_size_mb": 100, "max_age_days": 7}}' \
  http://localhost:8180/api/stack/runs
```

At least one of `enabled`, `omit_labels`, or `retention` is required. Enabling should be preceded by the privacy and retention notes from `/api/runs/status`. **Errors after saving:** `409 restart_required` or `400 invalid_candidate` for [reload preflight rejection](#reload-security-results); `502 reload_failed` for other reload failures. The saved file is retained.

---

### Hot Reload

#### `POST /api/reload`

Triggers a configuration reload from the stack file. Manual reload does not require `--watch`; that flag enables automatic file watching. Security preflight runs before no-op detection, source preparation, or any other application step.

When a source-based server changes without an execution transition, reload resolves and builds its desired
image before unregistering or stopping the running server. A resolution or
build failure is reported for that server while its old workload remains in
place. The failed declaration remains unapplied, so another reload of the same
stack file retries preparation. A successful build is passed to every
replacement or autoscaled replica.

Changed execution intent gets per-server capability preflight. Failure before acceptance keeps the old applied declaration; after acceptance, old routes and replicas retire before image preparation, and a failed replacement keeps the new desired revision visible without a weaker fallback. Execution-only changes preserve schema pins, including simultaneous pool tuning. Gateway startup-security rejection still precedes these operations.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/reload
```

**Response (success):**
```json
{
  "success": true,
  "message": "configuration reloaded successfully",
  "added": ["mcp-server:new-server"],
  "modified": ["mcp-server:existing-server"]
}
```

A server added, enabled, or modified while waiting on authorization is listed in `added`, `enabled`, or `modified` and also in `needs_auth` (`mcp-server:<name>`). That list is omitted when empty. The reload is a success (`success: true`, HTTP 200) when that is the only outcome. It is not an entry in `errors`.

**Response (no changes):**
```json
{
  "success": true,
  "message": "no changes detected"
}
```

**Response (invalid candidate, HTTP 400):**
```json
{
  "success": false,
  "code": "invalid_candidate",
  "message": "candidate configuration could not be resolved or validated; active configuration is unchanged",
  "changed_fields": null,
  "errors": ["groups[ops].tools[0]: tool 'vault__read_secret' is hidden by mcp-servers[vault].tools and can never be called"],
  "error": {
    "code": "invalid_candidate",
    "message": "candidate configuration could not be resolved or validated; active configuration is unchanged",
    "changed_fields": null,
    "errors": ["groups[ops].tools[0]: tool 'vault__read_secret' is hidden by mcp-servers[vault].tools and can never be called"]
  }
}
```

Security differences return HTTP `409` with the [restart-required envelope](#reload-security-results), even if no ordinary configuration changed. A change to a restart-only gateway field (`gateway.code_mode`, `gateway.code_mode_timeout`, `gateway.name`, `gateway.description`, `gateway.public_url`, `gateway.tracing`, `gateway.metrics`, `gateway.tokenizer`, `gateway.tokenizer_api_key`, `gateway.security.schema_pinning.enabled`) returns the same envelope and names the field. Stackless initialize does not apply that check. A daemon started with `--code-mode` ignores a `gateway.code_mode` edit. `output_format`, `maxToolResultBytes`, and schema-pinning `action`, `scan`, and `scan_ignore` hot-reload on a reload that changes them. Stackless initialize does not apply those fields. Other application failures return `400` with `success: false`, a `message`, and optional per-item `errors`; they can leave partially applied ordinary changes. Returns `503` while the reload handler is unavailable, including early startup. Empty change/error lists are omitted. Nonempty `disabled` and `enabled` lists name servers and resources whose `enabled` flag flipped (`mcp-server:<name>` or `resource:<name>`). A field edit on a workload that stays disabled updates the loaded config and is not listed.

---

### Reset

REST half of `gridctl reset`: removes everything gridctl placed on the machine (projected skills, agents, and context rules, projected hook groups in Claude Code settings, generated OpenCode hook plugins and Copilot CLI hook files, owned keys in Antigravity's hooks file, and their script copies, owned gateway entries in client MCP configs, installed user services, and every stack's daemons, containers, and networks). Services are disabled and stopped before daemons. Hook unsync runs before `purge: true` deletes `~/.gridctl`. A hand-edited hook group, key, or generated file is `kept-drift` unless `force` is set, including when `purge` is set; drift on one client keeps that hook on every client. A hand-edited script copy is kept on the default tier; `purge: true` still deletes it with `~/.gridctl`. A settings file that does not parse is `failed` and left untouched; the preview shows that projection as `skipped`. A hook row includes optional `script_dir`, the script copy. The default tier preserves `~/.gridctl`; `purge: true` deletes it too. Both endpoints share the same engine and guards as the CLI; the web UI's Reset dialog is built on them.

**Transport guards (both endpoints):** requests are accepted only from loopback connections; a request carrying an `Origin` header must be same-origin; and `Content-Type: application/json` is required (so the request can never be a CORS simple request). Violations return `403` (or `415` for the content type). These guards apply on top of gateway auth.

#### `POST /api/reset/preview`

Computes the reset inventory without writing anything and issues the single-use confirm token the execute call must present.

**Auth:** Yes (plus the transport guards above)

**Request:**
```json
{ "purge": false, "force": false }
```

**Response:**
```json
{
  "confirm_token": "<single-use token>",
  "confirm_phrase": "/Users/you/.gridctl",
  "doc": { "...": "the dry-run result document, grouped per client" }
}
```

The token is bound to the exact `purge` and `force` combination it was issued for and expires after five minutes. `confirm_phrase` is the resolved state-directory path a purge must echo back; it is a deliberate-attention gate printed by the preview, not a secret.

#### `POST /api/reset`

Executes the reset. Requires a live preview token; purge additionally requires the resolved-path confirm phrase, so the UI gate is server-enforced rather than decorative.

**Auth:** Yes (plus the transport guards above)

**Request:**
```json
{
  "purge": true,
  "force": false,
  "confirm_token": "<from the preview>",
  "confirm_phrase": "/Users/you/.gridctl"
}
```

**Response:** the full result document, flushed before the serving daemon dismantles itself (the daemon sits inside the blast radius, so teardown of its own process, state file, and any purge removal is deferred until after the response is written).

**Errors:**
- `403` / `415` - transport guard violations (non-loopback, cross-origin, wrong content type)
- `409` - a reset is already running
- `422` - missing, expired, already-used, or wrong-tier confirm token (re-run the preview), or a purge whose `confirm_phrase` does not equal the resolved path
- `503` - reset engine not initialized

---

### Stack Management

Endpoints for validating, inspecting, and editing the active stack spec. Most write paths use the same lock + hash + atomic-write pattern as the tool-whitelist editor: concurrent external edits surface as `409 stack_modified`, and a successful write may trigger a hot reload. Reload preflight can return `409 restart_required` or `400 invalid_candidate` after saving; other post-write reload failures return `502 reload_failed`. See [reload security results](#reload-security-results).

#### `POST /api/stack/validate`

Validates the submitted YAML without saving. The endpoint expands environment variables, applies defaults, and runs structured validation, including the [Git and OpenAPI auth warnings](cli-reference.md#offline-stack-validation). Warnings alone leave `valid: true`. The CLI-only `--check-mutable-refs` diagnostic is not applied here.

Both validation endpoints check relative `ssh.knownHostsFile` paths beside the active stack, even when the wizard is previewing a new stack that will be saved elsewhere. With no active stack, they use the saved-stacks directory. If that directory cannot be determined, relative lookups fail. `~/` uses the daemon user's OS home directory. Neither request selects a destination directory.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/yaml" \
  --data-binary @stack.yaml \
  http://localhost:8180/api/stack/validate
```

**Response:** `ValidationResult` JSON (`valid`, `errorCount`, `warningCount`, `issues[]`, and optional `execution`). Each issue is `{field, message, severity}` and may include `line` when the failure names a source line. Unknown keys are issues, not a single `yaml` error. This endpoint does not follow `extends`. The `execution` map is keyed by server name and contains normalized requested reports with `outcome: "pending"`, configured controls, and `eligible: false`; it does not establish runtime enforcement.

#### `POST /api/stack/resource/validate`

Validates one resource without requiring a complete stack. `resourceType` must be `mcp-server` or `resource`, and `yaml` contains one unindented resource block. The endpoint expands variables, applies defaults, and runs the same validation rules as full-stack validation. The CLI-only `--check-mutable-refs` diagnostic is not applied here. The JSON body is limited to 1 MiB and rejects unknown fields.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"resourceType":"mcp-server","yaml":"name: demo\nopenapi: {spec: https://example.org/spec.json, auth: {tokenEnv: API_TOKEN}}"}' \
  http://localhost:8180/api/stack/resource/validate
```

**Response (200):**
```json
{
  "valid": true,
  "errorCount": 0,
  "warningCount": 1,
  "issues": [
    {
      "field": "openapi.auth.type",
      "message": "type is required to apply OpenAPI authentication settings",
      "severity": "warning"
    }
  ]
}
```

Server issues omit the full-stack `mcp-servers[0].` prefix. In this example, set `type: bearer` alongside `tokenEnv` to enable bearer authentication. Validation does not fetch the spec or look up the token.

Invalid YAML, unresolved variables, and invalid resource field values also return `200` with `valid: false` and one or more `{field, message, severity}` issues. An issue may include `line` when the failure names a source line. An unknown or mistyped key in the resource block returns `400` with the same validation result body (`valid: false` and its issues), not an `error` string. Malformed JSON, an oversized body, or an unsupported `resourceType` returns `400` with `{error}`.

For MCP servers with valid execution declarations, this response includes the same desired-only `execution` map as full-stack validation. Review uses these backend-normalized settings from the proposed YAML.

#### `GET /api/python/packages/{package}/versions`

Returns exact, non-yanked public PyPI releases for package selection as `{package, latest, versions}`. `latest` is the latest stable exact release. PyPI requests have a 15-second deadline and a 16 MiB metadata limit; successful inventories are cached in the daemon and advertised to the browser as private cacheable for five minutes. Resolution uses only official PyPI and returns `422` for missing or invalid projects.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" \
  http://localhost:8180/api/python/packages/mcp-server-fetch/versions
```

**Response (200):**
```json
{
  "package": "mcp-server-fetch",
  "latest": "0.6.0",
  "versions": ["0.6.0", "0.5.1", "0.5.0"]
}
```

Successful responses include `Cache-Control: private, max-age=300`. A missing or invalid project, an upstream failure, or metadata over the response limit returns `422` as `{ "error": "..." }`.

#### `POST /api/python/resolve`

Resolves a generated Python MCP server into the same immutable build plan used by apply and CLI plan. The `server` object uses lower-camel versions of the stack's MCP server fields, including `buildArgs`, `replicaPolicy`, and `source.projectPath`. Source auth uses `credentialRef`, `sshUser`, and `sshKeyPath`. Autoscale fields are also lower camel, such as `targetInFlight` and `scaleUpAfter`. `stackName` defaults to `preview` when omitted. The body is limited to 1 MiB and rejects unknown fields.

The optional `server.execution` block uses the same snake_case keys as YAML, including `memory_bytes`, `read_only`, and nested `size_bytes`. Resolving a build does not establish execution eligibility.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"stackName":"preview","server":{"name":"fetch","source":{"type":"pypi","package":"mcp-server-fetch","ref":"0.6.0"}}}' \
  http://localhost:8180/api/python/resolve
```

**Response (200):**
```json
{
  "declaredIdentity": {
    "type": "pypi",
    "ref": "0.6.0",
    "package": "mcp-server-fetch"
  },
  "resolvedIdentity": {
    "type": "pypi",
    "ref": "0.6.0",
    "package": "mcp-server-fetch",
    "version": "0.6.0",
    "artifact": "mcp_server_fetch-0.6.0-py3-none-any.whl",
    "artifactSha256": "<sha256>"
  },
  "python": "3.12",
  "command": ["mcp-server-fetch"],
  "buildInputDigest": "<sha256>",
  "imageTag": "gridctl-preview-fetch:0.6.0-a1b2c3d4e5f6",
  "cached": false,
  "mutableRef": false,
  "provenance": {
    "sourceContentDigest": "<sha256>",
    "generatorVersion": "<version>",
    "baseImage": "python@sha256:<digest>",
    "uvImage": "ghcr.io/astral-sh/uv@sha256:<digest>"
  },
  "generatedFile": {
    "name": ".gridctl.Dockerfile",
    "mediaType": "text/x-dockerfile",
    "content": "FROM python@sha256:<digest>\n..."
  }
}
```

The response includes declared and immutable source identities, selected Python and command, build-input digest, image tag, cache state, mutable-ref state, and non-secret provenance. `generatedFile` is present only when gridctl generates the Dockerfile. Temporary host build-context paths and credentials are never returned, and source URLs are redacted. Malformed JSON or an oversized body returns `422`; invalid declarations, non-Python sources, credential-resolution failures, and source-resolution failures also return `422` as `{ "error": "..." }`.

#### `POST /api/python/generated-file`

Accepts the same request as `/api/python/resolve` and returns the exact generated Dockerfile. This endpoint and the `generatedFile` field above call the shared builder planner rather than maintaining a separate API template.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"stackName":"preview","server":{"name":"fetch","source":{"type":"pypi","package":"mcp-server-fetch","ref":"0.6.0"}}}' \
  http://localhost:8180/api/python/generated-file
```

**Response (200):**
```json
{
  "name": ".gridctl.Dockerfile",
  "mediaType": "text/x-dockerfile",
  "content": "FROM python@sha256:<digest>\n..."
}
```

Malformed requests and resolution failures return `422` as described for `/api/python/resolve`. A valid Python source that selects a custom Dockerfile returns `422` because gridctl did not generate a file.

#### `GET /api/stack/plan`

Compares the on-disk stack file against the configuration the daemon loaded and returns a plan diff. The web UI's Reload config preview and "Compare to running" render this diff. The spec-mode overlay reads drift from [`/api/stack/health`](#get-apistackhealth).

Optional `override` is the path the daemon merged, omitted when none. A change item adds `override: true` when a detail comes from an overridden field. Store-backed `image`, `url`, and `network` details on an `mcp-server` item are reported as `image changed`, `url changed`, and `network changed`, without old or new values. A `resource` item uses that same form for store-backed `image` and `network`. Other details are unchanged. A candidate that cannot be loaded returns `500` with `Failed to load stack file: ...` and a value-free message. Missing variable names may appear. Resolved values never do.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stack/plan
```

Returns `503` when no stack is deployed.

#### `GET /api/stack/health`

Returns aggregate spec health: validation status, drift against the configuration the daemon loaded, dependency resolution, and per-replica health for multi-replica servers. Drift uses the same comparison as [`/api/stack/plan`](#get-apistackplan). That comparison reports store-backed `image`, `url`, and `network` changes without values; this endpoint lists added, removed, and changed names only. When the comparison cannot be computed, `drift.status` stays `unknown` rather than `in-sync`. A candidate that cannot be loaded does not make this endpoint return `500`; `/api/stack/plan` returns `500` with a value-free message.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stack/health
```

**Response:**
```json
{
  "validation": { "status": "valid", "errorCount": 0, "warningCount": 0 },
  "drift": { "status": "in-sync" },
  "dependencies": { "status": "resolved" },
  "replicas": {
    "github": [
      { "replicaId": 0, "state": "healthy", "inFlight": 0, "uptimeSeconds": 3600 }
    ]
  }
}
```

Validation counts include Git and OpenAPI auth warnings. Relative `ssh.knownHostsFile` paths are checked beside the stack file, even when the override is elsewhere.

Optional `override` is the override file active for this check, omitted when none. `validation.status` is `valid`, `warnings`, or `errors`. `drift.status` is `in-sync`, `drifted`, or `unknown`. Replica entries here do not include `exit` or server `stderrTail`. Those fields are on [`/api/mcp-servers`](#get-apimcp-servers) and [`/api/status`](#get-apistatus). Multi-replica entries do include `restartPolicy`, `restartExhausted`, and `containerRestarts` when set, with the same meaning as on `/api/mcp-servers`. An autoscaled server omits `restartPolicy`.

#### `GET /api/stack/spec`

Returns the raw `stack.yaml` content for the active stack. This may contain authored credentials and is not the shareable export transform. Raw spec retrieval, editing, and saving remain unchanged.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stack/spec
```

**Response:**
```json
{ "path": "/path/to/stack.yaml", "content": "version: \"1\"\n..." }
```

#### `GET /api/stack/export`

Rereads the active stack configuration and returns semantic YAML without resolving environment or stored values. Authored references, including `$NAME`, `${NAME}`, `${var:KEY}`, and `${vault:KEY}`, retain their decoded content. The additive `notice` explains the authored-literal review requirement. When the exported stack has a `configs` `file` entry, `notice` appends a second line: `Referenced config files are not bundled; copy them alongside the exported stack.` When `stack.override.yaml` exists beside the stack file, `notice` appends `an override file exists at <path>; pass --with-override to include it`. This endpoint does not merge that file. A pack override under `~/.gridctl/overrides/` is not discovered. The Stack spec view's Export YAML action uses this endpoint, displays its notice and value-free error message (including the field path and corrective action), and never downloads raw editor content as a substitute.

Nonempty inline credentials in gateway auth, downstream token/value/client-secret, tokenizer API key, source credential reference, every `headers:` value, and recognized sensitive environment keys reject the entire export. A server that still declares `a2a:` rejects the export with the removal message and emits no document. Header paths use `mcp-servers[i].headers[j]`, a zero-based index into alphabetically sorted names. Nonempty default/replacement operands in those fields also reject export. Client IDs are not classified as secrets. Errors use the existing `{"error":"..."}` shape with HTTP 500 and bounded indexed locations, never credential values. No `content` is returned on failure.

This policy does not detect arbitrary secrets in command arguments, encoded text, free-form strings, URL queries, or literal portions of mixed reference/literal strings. Review those before sharing. It never creates variables or rewrites the source. Recipients may need to supply variables and referenced files.

This breaking security correction is included in v1.0.0-rc.1, with a major-version increment under Article VIII. Migrate inline credentials to authored references without literal defaults, and supply their values separately. There is no resolved-export fallback. See [CLI export semantics](cli-reference.md#export-semantics) for inheritance and file behavior.

With no stack file configured, the endpoint returns HTTP 503 and `{"error":"No stack file configured"}`. Success returns YAML inside JSON; there is no format parameter or `skills.yaml` sidecar. The browser downloads that YAML as `stack.yaml` and disables Export YAML while the request is pending.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stack/export
```

**Response:**
```json
{ "content": "version: \"1\"\n...", "format": "yaml", "notice": "Export preserves authored references without resolving values. Review authored literals, including mixed reference/literal strings, before sharing." }
```

#### `GET /api/stack/recipes`

Returns built-in stack templates. The create wizard does not use this endpoint.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stack/recipes
```

**Response:** JSON array of `{id, name, description, category, spec}` objects.

#### `GET /api/catalog`

Searches the server catalog: the curated set embedded in the binary merged with MCP Registry results (curated first, deduped by registry namespace). Backs the wizard's catalog picker; same data as `gridctl search`. The endpoint never fails because the registry is down; degraded results carry `registry_error` or `stale` instead.

**Auth:** Yes

**Query parameters:**

| Parameter | Description |
|---|---|
| `q` | Search query. Empty lists the curated catalog only; the registry is not contacted. |
| `source` | `curated`, `registry`, or `all` (default `all`). |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/catalog?q=postgres"
```

**Response:** `{query, source, stale?, registry_error?, servers: [...]}` where each server is a full catalog entry (`name`, `title`, `description`, `tier`, `status`, `install`, `inputs`, ...). For Registry packages, `install` preserves `registry_type`, `identifier`, and exact `version` alongside the mapped image, command, or URL. The create-server wizard uses that provenance, rather than parsing an arbitrary command, to offer `Run in a container` only for eligible PyPI installs. Secret input defaults are always empty.

#### `POST /api/stack/append`

Appends an `mcp-server` or `resource` snippet to the live `stack.yaml`. Both preview and write validate the entire proposed stack, including existing SSH servers. If a relative `ssh.knownHostsFile` path does not resolve beside the stack, both return `422` without writing. Warnings alone do not block the append. Comments and key ordering elsewhere in the file are preserved.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"resourceType": "mcp-server", "yaml": "name: new-server\nimage: alpine\n..."}' \
  http://localhost:8180/api/stack/append
```

`resourceType` must be `mcp-server` or `resource`. Returns `422` with `{error, validation}` when the post-append stack would be invalid (for example, a duplicate name); `validation` is a `ValidationResult` with every issue. An unknown or mistyped key in the snippet returns `400` with a `ValidationResult` body. Other rejections return `{error}`. The wizard's Review step shows the message and every returned issue in a persistent alert. After it appends an MCP server, returning to Review with the same YAML offers `Check deployment`, which polls `GET /api/status` instead of calling this endpoint again. In form mode the wizard's Configure step catches empty required fields and names that collide with a server or resource in the running stack's status before Review; a name declared in the stack file but absent from status still reaches this endpoint and returns `422`. This endpoint's validation remains authoritative.

Success returns `{success: true, resourceType, resourceName, path, watching}`. `path` is the absolute path of the stack file that was written. `watching` is `true` while a file watcher for that stack file runs in the daemon (started with `--watch`, or by `POST /api/stack/initialize`). The append itself does not reload the gateway: the gateway applies the change only when it is watching the file, or on the next reload (Reload config or `gridctl reload`).

#### `POST /api/stack/append/preview`

Returns the stack file before and after the append the same request would perform, without writing. The preview runs the append's own decoding, validation, and patch steps, so `after` is byte-identical to what `POST /api/stack/append` writes for the same request against the same file content. It creates no backup or temporary file and does not reload. The wizard's Review step uses it to name the target file and show a diff before Deploy.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"resourceType": "mcp-server", "yaml": "name: new-server\nimage: alpine\n..."}' \
  http://localhost:8180/api/stack/append/preview
```

The request body is the same as `POST /api/stack/append` (limited to 1 MiB).

**Response:** `{resourceType, resourceName, path, before, after, watching}`. `before` is the stack file content as read, `after` is the content the append would write, and `watching` has the same meaning as on the append. The response carries raw stack file content, the same data as `GET /api/stack/spec`.

Error statuses match the append: `503` with no stack file; `400` for bad JSON, an unsupported `resourceType`, an invalid snippet, a missing name, or an unknown key in the existing stack file (with a `ValidationResult` body); `422` with `{error, validation}` when the post-append stack would be invalid; and `422` or `500` for variable resolution, read, parse, or patch failures.

#### `POST /api/stack/initialize`

Cold-loads a saved stack into a stackless daemon (`gridctl serve`). Starts the file watcher when one is configured.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "my-stack"}' \
  http://localhost:8180/api/stack/initialize
```

Loads `~/.gridctl/stacks/<name>.yaml`. Success returns `{success: true, name, watching}`. The saved candidate must match the already-running listener's effective security, including when that listener has no configured authentication. Rejection preserves the accepted path/configuration and does not start a watcher.

Returns `409` when a stack is already loaded, or `409 restart_required` for [security preflight rejection](#reload-security-results); `400 invalid_candidate` for candidate resolution/validation failure; `400` with per-server `errors[]` for ordinary application failure; `404` when the saved file is missing; and `503` when startup security preflight is not yet available. An auth-enabled saved stack cannot enable auth on a no-auth stackless listener through initialization: stop that process and start `gridctl apply` on the saved stack with the original startup options.

#### `PATCH /api/stack/telemetry`

Updates the top-level `telemetry:` block in the live stack YAML (persist defaults and retention). Returns a refreshed telemetry inventory in the response.

**Auth:** Yes

```bash
curl -X PATCH -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"persist": {"logs": true, "metrics": true}, "retention": {"max_size_mb": 50}}' \
  http://localhost:8180/api/stack/telemetry
```

At least one `persist` or `retention` field must be set. Omitted sub-fields are left unchanged.

**Errors after saving:** `409 restart_required` or `400 invalid_candidate` for [reload preflight rejection](#reload-security-results); `502 reload_failed` for other reload failures. The saved file is retained.

---

### Stack Library

Saved stacks live under `~/.gridctl/stacks/` as `<name>.yaml`.

#### `GET /api/stacks`

Lists saved stacks.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/stacks
```

**Response:**
```json
{ "stacks": [{ "name": "my-stack", "path": "/Users/me/.gridctl/stacks/my-stack.yaml" }] }
```

#### `POST /api/stacks`

Saves a stack YAML to the library.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "my-stack", "yaml": "version: \"1\"\nname: my-stack\n..."}' \
  http://localhost:8180/api/stacks
```

`name` must match `[a-zA-Z0-9_-]+`. Returns `400` when the YAML does not parse as a valid stack.

---

### Wizard Drafts

Persists in-progress wizard form state under `~/.gridctl/cache/wizard-drafts/`. The directory is created (or tightened) to mode `0700` and each draft file is written with mode `0600`. The server stores the body as sent; the web UI omits literal credentials (bearer tokens, header values, OAuth client secrets, the gateway token, and credential-named environment and build argument values) from the `formData` and `yaml` it sends, and keeps `${var:KEY}` and other references.

#### `GET /api/wizard/drafts`

Lists saved wizard drafts, newest first.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/wizard/drafts
```

**Response:** JSON array of `{id, name, resourceType, formData, yaml, createdAt, updatedAt}`. `yaml` is optional: the YAML text of a draft saved in YAML mode. It is omitted for drafts saved in Form mode and for drafts saved before the field existed.

#### `POST /api/wizard/drafts`

Creates a new wizard draft.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"name": "GitHub MCP", "resourceType": "mcp-server", "formData": {}}' \
  http://localhost:8180/api/wizard/drafts
```

The body may include an optional `yaml` string, the YAML text of a draft saved in YAML mode; it is stored and returned unchanged.

**Response:** `201 Created` with the draft object (server-generated `id`).

#### `DELETE /api/wizard/drafts/{id}`

Deletes a wizard draft.

**Auth:** Yes

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/wizard/drafts/abc123
```

**Response:** `204 No Content`

---

### MCP Server Control

#### `POST /api/mcp-servers/{name}/restart`

Restarts an individual MCP server connection. For container-based servers (stdio transport), this restarts the Docker container and re-establishes the MCP session. For external servers (HTTP/SSE), this re-initializes the MCP handshake and refreshes tools. For process-based servers (local, SSH), this kills and restarts the process.

Hardened container replicas, including HTTP/SSE, recheck engine settings before restart and require fresh instance-bound evidence before returning to rotation. Local and SSH restarts retain their replica pool. Stopping a local SSH client does not prove remote descendant cleanup.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/mcp-servers/github/restart
```

**Response:**
```json
{
  "status": "restarted",
  "server": "github"
}
```

**Errors:**
- `404` - a name the gateway has no state for (including a resource name and a disabled server)
- `409` - a declared server that is not registered and not being retried (waiting on authorization, authorized but not registered, failed registration, or first attempt in progress); the message names the state and the next step
- `500` - a restart that was attempted and failed (including an immediate attempt on a retrying server)

#### `GET /api/mcp-servers/{name}/logs`

Returns structured log entries from the gateway log buffer filtered to the named server.

**Auth:** Yes

| Query Param | Type | Default | Description |
|-------------|------|---------|-------------|
| `lines` | int | `100` | Number of recent log entries to return for this server |

```bash
curl -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/mcp-servers/github/logs?lines=50"
```

The response is the same JSON array of buffered entries as [`/api/logs`](#get-apilogs), limited to entries tagged with the requested server. The buffer is scanned newest-first for up to `lines` matching entries, so servers with a small share of the buffer still get their full history within the ring. Returns an empty array (`[]`) when no log buffer is configured. WARN `server stderr` lines for that server appear here after attach, including after the container is removed, until the ring drops them.

#### `PUT /api/mcp-servers/{name}/tools`

Updates an MCP server's tool whitelist in the live `stack.yaml` and triggers a hot reload. Powers the live tool whitelist editor in the Stack sidebar. The YAML write is atomic; concurrent external edits surface as `409` so the UI can re-fetch without clobbering changes.

**Auth:** Yes

**Request:**
```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"tools": ["get_file_contents", "search_code"]}' \
  http://localhost:8180/api/mcp-servers/github/tools
```

The body must be a JSON object with a `tools` field. An empty array (`[]`) clears the filter and exposes all server tools. The request body is capped at 64 KiB.

**Response:**
```json
{
  "server": "github",
  "tools": ["get_file_contents", "search_code"],
  "reloaded": true,
  "reloadedAt": "2025-01-15T10:30:00Z"
}
```

`reloaded` is `false` when no reload handler is available; `reloadedAt` is omitted in that case. Normal daemon startup installs the handler independently of `--watch`.

**Errors:**
- `400 unknown_tool` - Tool name not advertised by the server (whitelist is stale)
- `400 hidden_tool_reference` - The candidate whitelist would hide a tool a group `tools:` entry or override names. Nothing is written. The nested `error` object adds `issues`, each `{field, message}`, for the hidden-tool findings only. The hint is to remove the tool from the group or keep it exposed. Any other candidate load failure, including a validation error, a missing vault variable, or an unreadable `extends` parent, is `400` with `{"error": "<message>"}` and without this code, and the file is left unchanged. The check uses the daemon's load pipeline, including `extends`
- `400` - Body missing `tools` array, or contains an empty tool name
- `404` - Server not found in the stack file
- `409 stack_modified` - Stack file changed on disk between read and write
- `409 restart_required` / `400 invalid_candidate` - YAML saved but [reload preflight rejected](#reload-security-results); active configuration unchanged
- `502 reload_failed` - YAML written but hot reload failed
- `503` - No stack file configured (stackless mode)

#### `PUT /api/mcp-servers/tools`

Applies tool-whitelist changes to **multiple** servers in one atomic `stack.yaml` write and triggers a **single** hot reload, the fleet-bulk counterpart to the per-server endpoint above. Powers the Tools workspace Fleet actions (fleet-wide expose-all and hide-by-pattern), where applying N servers via N single-server calls would cost N reloads.

**Write semantics: all-or-nothing.** Every server's tools are validated before anything is written; if any tool is unknown the whole batch is rejected (`400 unknown_tool`, naming the offending server) and the stack file is left untouched. A candidate that would hide a tool a group `tools:` entry or override names is `400 hidden_tool_reference` and also writes nothing. The reload runs once after the single write. A subsequent reload rejection retains the saved file; the file write and live application are not one transaction.

**Auth:** Yes

**Request:**
```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"servers": [
        {"name": "github", "tools": ["search_code"]},
        {"name": "atlassian", "tools": []}
      ]}' \
  http://localhost:8180/api/mcp-servers/tools
```

The body must be a JSON object with a non-empty `servers` array; each entry needs a `name` and a `tools` array (`[]` clears that server's whitelist = expose all). Server names must be unique within the batch. The body is capped at 512 KiB.

**Response:**
```json
{
  "servers": [
    { "server": "github", "tools": ["search_code"] },
    { "server": "atlassian", "tools": [] }
  ],
  "reloaded": true,
  "reloadedAt": "2025-01-15T10:30:00Z"
}
```

`reloaded`/`reloadedAt` follow the single-server rules (one reload for the whole batch; `false` without live-reload).

**Errors:**
- `400 unknown_tool` - A tool name is not advertised by its server (message names the server); nothing written
- `400 hidden_tool_reference` - The candidate whitelist would hide a tool a group `tools:` entry or override names. Nothing is written. The nested `error` object adds `issues`, each `{field, message}`, for the hidden-tool findings only. Any other candidate load failure, including a validation error, a missing vault variable, or an unreadable `extends` parent, is `400` with `{"error": "<message>"}` and without this code, and the file is left unchanged. The check uses the daemon's load pipeline, including `extends`
- `400` - Body missing/empty `servers`, an entry missing `name`/`tools`, a duplicate server, or an empty tool name
- `404` - A named server is not in the stack file; nothing written
- `409 stack_modified` - Stack file changed on disk between read and write; nothing written
- `409 restart_required` / `400 invalid_candidate` - YAML saved but [reload preflight rejected](#reload-security-results); active configuration unchanged
- `502 reload_failed` - YAML written but hot reload failed
- `503` - No stack file configured (stackless mode)

#### `POST /api/servers/probe`

Probes an external URL (or any other) MCP server configuration ephemerally and returns its advertised tool list, without registering it with the gateway. Powers the wizard's "Discover tools" button on the MCP server form.

**Auth:** Yes

**Request:**
```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: wizard-1" \
  -d '{"name":"remote","url":"https://mcp.example.com/sse"}' \
  http://localhost:8180/api/servers/probe
```

The body mirrors the MCP server config (`name`, `image`, `source`, `url`, `port`, `transport`, `command`, `env`, `build_args`, `network`, `ssh`, `openapi`, `tools`, `output_format`, `ready_timeout`, `replicas`, `auth`, `headers`). `headers` is sent on the probe request for an external URL server. Values are scrubbed from probe errors. The `auth` block uses the stack YAML shape (`type`, `token`, `header`, `value`, `scopes`, `client_id`, `client_secret`) so Discover tools can probe protected external servers; a `type: oauth` server with no stored broker tokens returns the `needs_auth` code. The body is capped at 64 KiB.

`X-Session-ID` is optional; when absent, the remote address is used for per-session accounting. Concurrency is capped at **3 in-flight probes per session** and **10 globally** - excess requests get `429` (session) or `503` (global) with `Retry-After: 3`.

The optional `execution` object uses the strict stack execution schema with snake_case keys. Inapplicable declarations are rejected as `invalid_config` before contacting the server. A probe is not container enforcement acceptance.

An `a2a` key is not a probe source. Validation refuses a server that declares one.

**Response:**
```json
{
  "tools": [
    {
      "name": "fetch_url",
      "description": "Fetch the contents of a URL",
      "inputSchema": { "type": "object", "properties": { "url": {"type": "string"} } }
    }
  ],
  "probedAt": "2025-01-15T10:30:00Z",
  "cached": false
}
```

**Error envelope:**
```json
{ "error": { "code": "invalid_config", "message": "...", "hint": "..." } }
```

Error codes:
- `invalid_config` (400) - Body malformed or required fields missing
- `rate_limited` (429 / 503) - Session or global probe cap exceeded
- `unsupported_transport` (503) - Probe is not configured on this daemon
- `internal` (500) - Unexpected probe failure
- Other codes (422) - Probe ran but the upstream rejected the handshake

Env-var values, auth secrets (`auth.token`, `auth.value`, `auth.client_secret`), and every non-empty `headers` value present in the request body are scrubbed from error messages and hints to avoid leaking secrets.

#### `POST /api/servers/card`

Fetches a SEP-2127 Server Card for an external URL and returns a stack-shaped draft. Powers the wizard's "Detect from URL" button. It does not register the server, mark it trusted, or change pins.

**Auth:** Yes

**Request:**
```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: wizard-1" \
  -d '{"url":"https://mcp.example.com/mcp"}' \
  http://localhost:8180/api/servers/card
```

The body is `{ "url": "<absolute http or https URL>" }`, capped at 64 KiB. The handler shares the probe limiter. `X-Session-ID` is optional; when absent, the remote address is used. Concurrency is capped at 3 in-flight requests per session and 10 globally. Excess requests get `429` (session) or `503` (global) with `Retry-After: 3`.

The handler fetches `<url>/server-card` with no credentials, no redirects, and a 64 KiB / 10 second bound, and falls back to the URL origin's `/.well-known/ai-catalog.json` when the card is missing. Catalog entries whose card URL is on another host are skipped. A selected remote whose scheme, host, or port differs from the submitted URL is refused. A URL template is refused with the same `off_origin` code and is not followed.

**Response:**
```json
{
  "card": {
    "$schema": "https://static.modelcontextprotocol.io/schemas/v1/server-card.schema.json",
    "name": "io.example/mcp",
    "description": "Example server",
    "version": "1.0.0",
    "remotes": [
      { "type": "streamable-http", "url": "https://mcp.example.com/mcp" }
    ]
  },
  "server": {
    "name": "mcp",
    "url": "https://mcp.example.com/mcp",
    "transport": "http",
    "auth": { "type": "bearer", "token": "${var:token}" }
  },
  "inputs": [
    { "name": "token", "description": "Gateway bearer token", "required": true, "secret": true }
  ]
}
```

`server` uses stack field names (`url`, `transport`, `auth`, and `protocol_generation` when set) and contains no credential value. `auth` is omitted when the card has no mappable auth header. `Authorization` whose value is exactly `Bearer {x}` maps to bearer auth even when the card lists other headers. A single other header whose value is exactly `{x}` maps to header auth. `protocol_generation` is set only when every listed protocol version is supported and those versions share one era. A further required header, or a header with a literal value, is named in `warnings` and is not written into `server`. `inputs` lists the variables the draft turned into placeholders. `warnings` and `inputs` are omitted when empty.

**Error envelope:** same shape as the probe, `{ "error": { "code", "message", "hint" } }`.

Error codes:
- `invalid_config` (400) - Body is not JSON, or `url` is missing
- `invalid_config` (413) - Body exceeds 64 KiB
- `no_card` (404) - No card at the URL or in the origin catalog
- `invalid_card` (422) - Card failed validation
- `off_origin` (422) - Remote origin differs, or the remote is a URL template
- `fetch_failed` (502) - Fetch failed, including a refused redirect
- `rate_limited` (429 / 503) - Session or global probe cap exceeded

#### `POST /api/openapi/operations`

Parses an OpenAPI document and returns every operation it contains, without registering anything with the gateway. Powers the wizard's "Load operations" button on the OpenAPI Configuration section. A sibling of the probe rather than part of it: the probe returns `[]mcp.Tool`, which discards the method, path, and tags an operations picker filters on.

**Auth:** Yes

**Request:**
```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -H "X-Session-ID: wizard-1" \
  -d '{"spec":"https://petstore3.swagger.io/api/v3/openapi.json"}' \
  http://localhost:8180/api/openapi/operations
```

The body takes `spec` (a URL or a path on the gateway host) and an optional `tls` block (`certFile`, `keyFile`, `caFile`, `insecureSkipVerify`), mirroring the `openapi` block of the YAML schema. There is deliberately **no auth block**: specs are fetched unauthenticated on the deployed path too, so accepting credentials would imply a capability the gateway does not have. The body is capped at 64 KiB.

`X-Session-ID` behaves as it does for the probe. Concurrency is capped at **3 in-flight loads per session** and **10 globally**, with `Retry-After: 3` on rejection. Successful parses are cached for 5 minutes, keyed on the spec reference and TLS material.

External `$ref` resolution is **disabled** on this path (it stays enabled for deploy), because the endpoint is reachable from the browser against an arbitrary operator-supplied URL and following references would let a hostile spec drive further daemon-side requests. kin-openapi enforces this by rejecting the whole document, so a multi-file spec fails to preview with a `$ref`-specific hint while still deploying normally.

**Response:**
```json
{
  "title": "Swagger Petstore",
  "version": "1.0.17",
  "operations": [
    {
      "operation_id": "pets.list",
      "tool_name": "pets_list",
      "method": "GET",
      "path": "/pets",
      "summary": "List all pets",
      "tags": ["pet"],
      "deprecated": false
    },
    { "method": "POST", "path": "/health", "skipped": true, "skip_reason": "no_operation_id" }
  ],
  "skipped_count": 1,
  "loaded_at": "2025-01-15T10:30:00Z",
  "cached": false
}
```

`operation_id` and `tool_name` are both returned on purpose: `openapi.operations.include` / `exclude` match the raw `operation_id`, while `tool_name` is the sanitized identifier advertised over MCP. They differ whenever an ID contains characters outside `[a-zA-Z0-9_-]`, so anything persisted into `stack.yaml` must use `operation_id`. Operations that cannot become tools are returned as `skipped` rows with a `skip_reason` (`no_operation_id` or `unusable_tool_name`) rather than being omitted, and enumeration is shared with the deployed tool builder so preview and deploy cannot disagree.

**Error envelope:**
```json
{ "error": { "code": "fetch_failed", "message": "...", "hint": "..." } }
```

Error codes:
- `invalid_request` (400) - Body malformed or `spec` empty
- `needs_auth` (422) - The spec URL answered 401/403
- `fetch_failed` (422) - Host unreachable, local path missing, or the URL served a docs page instead of the document
- `parse_failed` (422) - Document served but not valid OpenAPI 3.x, including a disallowed external `$ref` or an unexpanded `${VAR}` in the path
- `rate_limited` (429 / 503) - Session or global load cap exceeded
- `internal` (500 / 503) - Unexpected failure, or preview not configured on this daemon

#### `PATCH /api/mcp-servers/{name}`

Sets `enabled` on one MCP server in the base stack file and reloads. The body is `{"enabled": <bool>}`. Enabling removes the key. Disabling inserts `enabled: false`. The handler never edits an override file.

**Auth:** Yes

When the write target would be an override (a configured override path, the daemon's merged path, a pinned pack checkout, or an existing sibling `stack.override.yaml`), the handler writes nothing and returns `409` with code `override_required`. A pinned checkout is refused even when the daemon was started with `--no-override`. That check runs before the unknown-server check. The message is `This stack writes enable and disable to an override file.` The hint names `gridctl enable` or `gridctl disable` and the override path.

```bash
curl -X PATCH -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"enabled": false}' \
  http://localhost:8180/api/mcp-servers/github
```

**Response:** `{"server","enabled","changed","reloaded","reloadedAt"}`. `reloadedAt` is omitted when the reload did not run. An unchanged server returns `changed: false` and `reloaded: false` without writing.

Error codes:

- `override_required` (409) - an override is the write target; nothing was written
- `stack_modified` (409) - the file changed between read and write; nothing was written
- `restart_required` (409) - the file was saved, and saved security differs from startup
- `invalid_candidate` (400) - the edited file failed validation; nothing was written
- `reload_failed` (502) - the file was saved and the hot reload failed
- 404 - the server is not declared, and no override target was required
- 400 - the body is not JSON, or `enabled` is missing
- 503 - no stack file is configured

Disabled servers, `overrides`, and the optional `override` path are described on [`GET /api/status`](#get-apistatus), [`GET /api/stack/health`](#get-apistackhealth), [`GET /api/stack/plan`](#get-apistackplan), and [`GET /api/stack/export`](#get-apistackexport).

#### `PATCH /api/mcp-servers/{name}/telemetry`

Updates the per-server `telemetry.persist` overrides in the live stack YAML. Each signal (`logs`, `metrics`, `traces`) can be set to `true`, `false`, or `null` (clear the override and inherit the stack default). Send `persist: null` to remove the entire per-server telemetry block.

**Auth:** Yes

```bash
curl -X PATCH -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"persist": {"logs": true, "metrics": null}}' \
  http://localhost:8180/api/mcp-servers/github/telemetry
```

**Response:** `{success: true, inventory: [...]}` — same inventory shape as `GET /api/telemetry/inventory`.

**Errors:** `404` when the server is not in the stack; `409 stack_modified`; `409 restart_required` or `400 invalid_candidate` for [post-save reload preflight rejection](#reload-security-results); `502 reload_failed` for other reload failures; `503` when no stack file is configured.

---

### Downstream Server Authorization (OAuth)

These endpoints drive OAuth 2.1 brokering for external URL servers declared with `auth: {type: oauth}` in `stack.yaml`. They power the sidebar Authorize flow in the web UI and the `gridctl auth` command group. The `/api/*` endpoints return `501` when OAuth brokering is disabled on the daemon (the encrypted token store failed to initialize); with brokering enabled but no OAuth-configured servers, `GET /api/auth/servers` returns an empty list. `/oauth/callback` is mounted only when brokering is enabled.

#### `GET /api/auth/servers`

Returns per-server downstream authorization state for every OAuth-configured server.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/auth/servers
```

**Response:**
```json
[
  {
    "server": "notion",
    "resource": "https://mcp.notion.com/mcp",
    "status": "authorized",
    "issuer": "https://auth.notion.com",
    "scopes": ["read", "write"],
    "expiry": "2026-07-19T12:00:00Z"
  }
]
```

`status` is `authorized` when the stored grant has a refresh token or a locally valid access token. Otherwise it is `needs_auth`, and the response omits `issuer`, `scopes`, and `expiry`. This endpoint does not contact the downstream server. A server can remain `authorized` after rejecting a token. Check [`GET /api/status`](#get-apistatus) for registration and health errors.

#### `POST /api/servers/{name}/auth/login`

Starts the authorization-code flow for a server: discovers the authorization server, registers or reuses a client, and returns the URL the browser must open plus the single-use `state` token that keys the flow. That URL's `redirect_uri` is `<gateway.public_url>/oauth/callback` when `public_url` is set (path prefix included), otherwise `http://localhost:<port>/oauth/callback`.

**Auth:** Yes

**Request:** optional JSON body `{"timeoutSeconds": 300}`; an empty body keeps the broker default. The timeout is capped at 15 minutes.

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -d '{}' http://localhost:8180/api/servers/notion/auth/login
```

**Response:**
```json
{
  "authorize_url": "https://auth.notion.com/authorize?client_id=...&state=...",
  "state": "b64-opaque-state"
}
```

**Errors:** `502` when discovery or client registration fails.

#### `GET /api/servers/{name}/auth/wait?state=...`

Long-polls until the flow keyed by `state` completes, fails, or times out. Resolving with `200` means authorized; the UI uses this to flip from "Waiting for provider" to done.

**Auth:** Yes

**Response:** `{"status": "authorized"}`

**Errors:** `400` when `state` is missing; `502` when the flow failed or timed out.

#### `POST /api/servers/{name}/auth/manual`

Completes a flow from a pasted redirect URL, the `--manual` path for sessions where the browser cannot reach the daemon's callback (for example over SSH). When `gateway.public_url` is set, that URL is `<public_url>/oauth/callback` (path prefix included) rather than `http://localhost:<port>/oauth/callback`. The example below is the unset case.

**Auth:** Yes

**Request:**
```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"redirectUrl": "http://localhost:8180/oauth/callback?code=...&state=..."}' \
  http://localhost:8180/api/servers/notion/auth/manual
```

**Response:** `{"status": "authorized"}`

**Errors:** `400` when `redirectUrl` is missing; `502` when the code exchange fails.

#### `POST /api/servers/{name}/auth/logout`

Revokes (best effort) and deletes the stored grant for a server.

**Auth:** Yes

**Response:** `{"status": "logged_out"}`

#### `POST /api/servers/{name}/auth/reset`

Deletes the stored grant **and** the cached dynamic client registration for a server. Use this when logins keep failing after the provider rotated or deleted the OAuth app - the next login re-registers from scratch.

**Auth:** Yes

**Response:** `{"status": "reset"}`

#### `GET /oauth/callback`

The authorization-code redirect target. When `gateway.public_url` is set, the registered `redirect_uri` is `<public_url>/oauth/callback`, including any path prefix the proxy must strip. Otherwise it is `http://localhost:<port>/oauth/callback`. A non-loopback `http` `public_url` logs one warning that the redirect is not TLS; startup still uses the value. A pre-registered `client_id` must allow that URI on the provider. Changing `public_url` requires a daemon restart. A reload that changes it returns `restart_required`, applies nothing, and leaves the callback on the startup value until the daemon is restarted. Mounted **outside** the inbound auth middleware (the provider's browser redirect cannot carry a gateway bearer token) and authenticated by the flow's single-use `state` parameter instead. Serves a small HTML page that closes the popup. Not called directly by API clients.

---

### Telemetry Persistence

Inspect and manage on-disk telemetry files under `~/.gridctl/telemetry/`. Complements the `gridctl telemetry` CLI.

#### `GET /api/telemetry/inventory`

Returns one record per `(server, signal)` pair that has at least one file on disk. When run-record files exist, the list also includes a stack-level row with `signal: "runs"` and an empty `server`.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/telemetry/inventory
```

**Response:**
```json
[
  {
    "server": "github",
    "signal": "logs",
    "path": "/Users/me/.gridctl/telemetry/my-stack/github/logs.jsonl",
    "sizeBytes": 4096,
    "oldestTime": "2026-05-20T10:00:00Z",
    "newestTime": "2026-05-24T09:00:00Z",
    "fileCount": 1
  }
]
```

Returns `[]` when no stack is loaded or nothing has been persisted.

#### `DELETE /api/telemetry`

Wipes persisted telemetry files for the active stack.

**Auth:** Yes

| Query Param | Type | Description |
|-------------|------|-------------|
| `server` | string | Limit to one MCP server |
| `signal` | string | Limit to `logs`, `metrics`, `traces`, or `runs` |

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" "http://localhost:8180/api/telemetry?server=github&signal=logs"
```

Both query params are optional; omitting both wipes every server and signal, including stack-level run records. `signal=runs` is stack-wide and rejects `server`. Per-server run deletion is not supported. `gridctl telemetry wipe` does not delete run records. **Response:** `{success: true, inventory: [...]}` with the post-wipe inventory.

---

### Variables (Secrets & Config)

Use `/api/var` to manage secrets and configuration, organized into variable sets for scoped injection. Encryption at rest applies to the whole store and is optional.

#### Migrating from `/api/vault`

Starting in v1.0.0-rc.12, clean requests to `/api/vault`, `/api/vault/`, and
all descendants that pass the normal middleware return `410 Gone` with
`Content-Type: application/json` and no redirect:

```json
{"error":"/api/vault was removed in v1.0.0-rc.12; use /api/var"}
```

`HEAD` returns the headers without a body. The retirement handler never
accesses the store or sends the old `Deprecation`, `Sunset`, or `Link`
headers. Host and authentication checks still apply. `OPTIONS` preflight
ends in the CORS layer before routing.

This change affects only REST requests. The Variables workspace stays at
`/vault`, and [stack references](config-schema.md#variable-expansion) such
as `${vault:KEY}` remain supported through 1.x.

Before upgrading, check scripts and proxy rules on rc.11:

1. Check for `GET /api/vault/drift` first. It looked up a variable named
   `drift`. `GET /api/var/drift` returns a report instead. If you read that
   key through the alias, move it to a noncolliding name and update dependent
   references on rc.11.
2. For equivalent operations, replace only the prefix. For example,
   `GET /api/vault/status` becomes `GET /api/var/status`. Keep the method,
   encoded suffix, query, authentication, and body. The old `Link` pointed
   to the collection, so don't follow it for nested requests.
3. Verify the response status and shape. `POST /api/var/lock` encrypts or
   re-encrypts the store. `POST /api/var/relock` ends the unlocked session
   without rewriting the file.

#### `GET /api/var/status`

Returns vault lock state and counts. Does not require the vault to be unlocked.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/status
```

**Response:**
```json
{
  "locked": false,
  "encrypted": true,
  "variables_count": 12,
  "secrets_count": 12,
  "sets_count": 2,
  "unlock_source": "stdin"
}
```

The counts are only included when the store is unlocked. `variables_count` is
the canonical total; `secrets_count` is a compatibility alias with the same
value. `unlock_source` (additive) reports how this daemon's encrypted store was
unlocked: `environment` (`GRIDCTL_VAULT_PASSPHRASE`), `passphrase_file`
(`GRIDCTL_VAULT_PASSPHRASE_FILE`), `stdin` (the `apply` prompt or
`--passphrase-stdin`), `api` (`POST /api/var/unlock` or `POST /api/var/lock`),
or `cli` (an unlock request with `"source": "cli"`, which `gridctl var unlock`
sends). It is omitted when the
store is locked, plaintext, or unlocked without a recorded source; treat an
unlocked encrypted store without it as plainly unlocked.

#### `POST /api/var/unlock`

Unlocks an encrypted vault with a passphrase. The unlock is held in the daemon's memory and nothing is written to disk, so a restarted daemon loads the store locked unless its environment carries `GRIDCTL_VAULT_PASSPHRASE` or `GRIDCTL_VAULT_PASSPHRASE_FILE`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/unlock \
  -H "Content-Type: application/json" \
  -d '{"passphrase": "my-secret-passphrase"}'
```

The optional `source` field (additive) records how the session started and is
reported as `unlock_source`: `"api"` (the default when omitted) or `"cli"`. Any
other value returns 400. An already unlocked store returns
`{"status": "already_unlocked"}` and keeps its recorded source. The daemon
registers the passphrase for log redaction after a successful unlock.

**Response:**
```json
{"status": "unlocked"}
```

#### `POST /api/var/lock`

Encrypts the vault with a passphrase. The store stays unlocked in this daemon
afterward, and `unlock_source` reports `api`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/lock \
  -H "Content-Type: application/json" \
  -d '{"passphrase": "my-secret-passphrase"}'
```

**Response:**
```json
{"status": "locked"}
```

On a store that is already encrypted this re-encrypts it with whatever
passphrase the request carries, without checking it against the current one.
To end an unlocked session, use `POST /api/var/relock`; to rotate the
passphrase, use `gridctl var change-passphrase`.

#### `POST /api/var/relock`

Ends this daemon's unlocked session on an encrypted store. The daemon drops
the variables, sets, passphrase, and unlock source from memory and reports the
store locked; the file on disk is not touched. The request has no body.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/relock
```

**Response:**
```json
{"status": "locked"}
```

| Store state | Status | Body |
|---|---|---|
| Encrypted, unlocked | 200 | `{"status": "locked"}` |
| Encrypted, already locked | 200 | `{"status": "already_locked"}` |
| Plaintext | 409 | `{"error": "store is not encrypted"}` |
| No store configured | 503 | `{"error": "Variable store not available"}` |

After a relock, every endpoint that needs the unlocked store answers `423 Locked`
until `POST /api/var/unlock` (or `gridctl var unlock`) supplies the passphrase.
`gridctl var lock` calls this route on every running gateway when the store is
already encrypted.

#### `GET /api/var`

Lists all variables with type, visibility, set assignment, value-free metadata,
and last-rotation time. Values are not included.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var
```

**Response:**
```json
[
  {
    "key": "DB_PASSWORD",
    "type": "string",
    "is_secret": true,
    "set": "production",
    "description": "Database password",
    "docs": "https://example.com/database-credentials",
    "last_rotated": "2026-08-28T18:30:00Z"
  },
  {"key": "LOG_LEVEL", "type": "string", "is_secret": false}
]
```

`description`, `docs`, `example`, `deprecated`, `set`, and `last_rotated` are
omitted when empty. An absent `last_rotated` means unknown, including variables
whose value has not changed since rotation tracking was added.

#### `POST /api/var`

Creates a variable. Variables default to `type: "string"` and
`is_secret: true` when those fields are omitted.

If a variable with the same key already exists, this route replaces it unless
`create_only` is `true`. A replace through this route overwrites every field:
omitted fields such as `set`, `description`, `docs`, `example`, and
`deprecated` are cleared. Use `PUT /api/var/{key}` for a partial update.

| Field | Type | Description |
|-------|------|-------------|
| `create_only` | boolean | Optional, default `false`. When `true`, an existing key is refused with `409 Conflict` and left unchanged. |

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var \
  -H "Content-Type: application/json" \
  -d '{"key": "DB_PASSWORD", "value": "secret123", "type": "string", "is_secret": true, "set": "production", "description": "Database password", "create_only": true}'
```

**Response:** `201 Created`
```json
{"key": "DB_PASSWORD", "type": "string", "is_secret": true, "status": "created"}
```

The response is the same whether the variable was created or replaced.

**Response (`create_only` and the key exists):** `409 Conflict`
```json
{"error": "variable \"DB_PASSWORD\" already exists"}
```

The error names the key and never includes a value.

Key names must match `[a-zA-Z_][a-zA-Z0-9_]*`.
Names beginning with `GRIDCTL_`, plus `OP_CONNECT_TOKEN` and
`OP_SERVICE_ACCOUNT_TOKEN`, are reserved internal credentials. Creating or
updating one returns `400 Bad Request` with the key name but never its value.

#### `GET /api/var/{key}`

Returns the full variable record, including its value and metadata.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/DB_PASSWORD
```

**Response:**
```json
{
  "key": "DB_PASSWORD",
  "value": "secret123",
  "type": "string",
  "is_secret": true,
  "set": "production",
  "description": "Database password",
  "last_rotated": "2026-08-28T18:30:00Z"
}
```

#### `PUT /api/var/{key}`

Partially updates a variable. Omitted fields retain their stored values. The
accepted fields are `value`, `type`, `is_secret`, `set`, `description`, `docs`,
`example`, and `deprecated`; an empty string clears an optional text field.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/DB_PASSWORD \
  -H "Content-Type: application/json" \
  -d '{"value": "new-secret"}'
```

**Response:**
```json
{"key": "DB_PASSWORD", "type": "string", "is_secret": true, "status": "updated"}
```

#### `DELETE /api/var/{key}`

Deletes a variable.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/DB_PASSWORD
```

**Response:** `204 No Content`

#### `GET /api/var/sets`

Lists all variable sets with member counts.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/sets
```

#### `POST /api/var/sets`

Creates a new variable set.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/sets \
  -H "Content-Type: application/json" \
  -d '{"name": "production"}'
```

**Response:** `201 Created`
```json
{"name": "production", "status": "created"}
```

Set names must match `[a-z0-9][a-z0-9-]*`.

#### `DELETE /api/var/sets/{name}`

Deletes a variable set.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/sets/staging
```

**Response:** `204 No Content`

#### `PUT /api/var/{key}/set`

Assigns or unassigns a variable to a variable set.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/DB_PASSWORD/set \
  -H "Content-Type: application/json" \
  -d '{"set": "production"}'
```

**Response:**
```json
{"key": "DB_PASSWORD", "set": "production", "status": "updated"}
```

#### `GET /api/var/usage`

Returns which stack nodes reference each `${var:KEY}` in the active stack. Derived from the loaded stack file only — no secret values, safe while the vault is locked.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/usage
```

**Response:**
```json
{
  "DB_PASSWORD": [
    { "kind": "resource", "name": "postgres", "field": "env.POSTGRES_PASSWORD" }
  ]
}
```

Returns `{}` when no stack is deployed. Keys with the `secret:` prefix are omitted.
Provider references are [`GET /api/secrets`](#get-apisecrets), not store rows.

Variables injected in bulk through `secrets.sets` also appear, as a synthetic
consumer of kind `secrets-set` whose `name` is the set. When that set is scoped
to named workloads, one such consumer is returned per receiving workload, with
`target` naming it and `targetKind` saying whether it is an `mcp-server` or a
`resource`. An unscoped set fans out to everything and returns a single
consumer with neither field set. `name` always holds the set name.

```json
{
  "GITHUB_TOKEN": [
    {
      "kind": "secrets-set",
      "name": "github-creds",
      "field": "secrets.sets",
      "target": "github",
      "targetKind": "mcp-server"
    }
  ]
}
```

#### `GET /api/var/drift`

Reports unresolved `${var:KEY}` references and value-free declaration
diagnostics for the active stack. An unresolved reference without a default
would fail deployment; a declaration-only diagnostic is advisory. Responses
contain keys, reference sites, declarations, and diagnostics, never values.

A reference carrying a default (`${var:KEY:-fallback}`) is valid config and is
never reported. Entries can include the stack's value-free `declaration` and
declaration `diagnostics`. When the store is locked or absent, declared keys are
returned with `"unknown": true` because membership cannot be checked; an
undeclared reference is not reported as missing without that evidence.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/drift
```

**Response:**
```json
[
  {
    "key": "GITLAB_API_TOKEN",
    "consumers": [
      { "kind": "mcp-server", "name": "gitlab", "field": "auth.token" }
    ],
    "declaration": {
      "required": true,
      "secret": true,
      "type": "string",
      "description": "GitLab API token"
    },
    "diagnostics": [
      { "code": "required_unset", "key": "GITLAB_API_TOKEN", "message": "required variable is unset", "consumers": 1 }
    ]
  }
]
```

Returns `[]` when no stack is deployed.

#### `GET /api/secrets`

Lists declared secret providers and `${secret:}` references for the loaded
stack. Values, token-file contents, and provider stdout are not included.
Does not require the variable store to be unlocked. This route is separate
from `/api/var`.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/secrets
```

**Response:**
```json
{
  "providers": [
    {
      "name": "bao",
      "type": "exec",
      "command": ["bao", "kv", "get", "-field=value", "{{path}}"],
      "timeout": "10s",
      "token_file": false
    }
  ],
  "references": [
    {
      "key": "secret:bao/secret/pagerduty/token",
      "provider": "bao",
      "path": "secret/pagerduty/token",
      "consumers": [
        { "kind": "mcp-server", "name": "netbox", "field": "env.PD_TOKEN" }
      ],
      "status": "resolved",
      "error": null,
      "last_resolved": "2026-10-19T12:00:00Z"
    }
  ]
}
```

`command` is the authored argv with `{{path}}` intact, or `null` when the
provider has no command. `timeout` is the authored duration, or `10s` when
omitted. `token_file` is true when a path is set and never includes that path.
`status` is `resolved`, `error`, or `pending`. `pending` means the reference is
in the loaded stack and has not been recorded as resolved or failed. `error`
is a value-free category message, or `null`. `last_resolved` is UTC RFC3339, or
`null`. `consumers` uses the same shape as [`GET /api/var/usage`](#get-apivarusage).
Returns `{"providers":[],"references":[]}` when no stack is loaded.

#### `POST /api/var/import`

Bulk imports variables. The metadata-preserving shape is `{"variables": [...]}`;
the legacy `{"secrets": {"KEY": "value"}}` map remains accepted and imports
each entry as a secret string.

**Auth:** Yes | **Requires:** Vault unlocked

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/var/import \
  -H "Content-Type: application/json" \
  -d '{"variables": [{"key": "API_KEY", "value": "key123", "type": "string", "is_secret": true, "description": "Service API key"}, {"key": "DB_HOST", "value": "localhost", "type": "string", "is_secret": false}]}'
```

**Response:**
```json
{"imported": 2, "skipped": []}
```

Reserved internal credential keys are skipped while valid entries are imported.
The response names every skipped key in deterministic order and never includes
its value:

```json
{
  "imported": 1,
  "skipped": ["GRIDCTL_VAULT_PASSPHRASE", "OP_CONNECT_TOKEN"]
}
```

Status and lock management remain available while locked. `GET /api/var/usage`, `GET /api/var/drift`, and `GET /api/secrets` can report references without reading secret values. Operations that need an unlocked store return `423 Locked`:

```json
{
  "error": "vault is locked",
  "hint": "POST /api/var/unlock with passphrase"
}
```

---

### Schema Pins

Inspect and manage TOFU schema pins for MCP servers. Pins protect against rug pull attacks by detecting when an MCP server silently modifies its tool definitions. The pin store is automatically updated on deploy; these endpoints are for inspection and remediation.

Old pin files may still hold `_agent_card`, `_agent_identity`, and the removed adapter's tool records. They are ordinary pin records. `DELETE /api/pins/{server}` and `gridctl pins reset <server>` clear them. If an ordinary server later takes the same name, those records read as removed tools and do not drift unless a live tool name collides with an old record. With schema pinning disabled the store is absent, reset answers "Pin store not available", and the records are inert.

#### `GET /api/pins`

Returns pin records for all servers in the deployed stack.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/pins
```

**Response:**
```json
{
  "github": {
    "server_hash": "abc123...",
    "pinned_at": "2026-03-24T09:14:22Z",
    "last_verified_at": "2026-03-24T09:14:22Z",
    "tool_count": 23,
    "status": "pinned",
    "tools": {
      "github__create_pull_request": {
        "hash": "def456...",
        "name": "github__create_pull_request",
        "pinned_at": "2026-03-24T09:14:22Z"
      }
    },
    "approvals": [
      {
        "approved_at": "2026-10-02T15:04:05Z",
        "approved_by": "wcollins",
        "approved_by_source": "declared",
        "approved_hash": "abc123...",
        "bound": false,
        "reason": "Reviewed the new pull-request schema",
        "evidence": ["https://example.test/pull/42"]
      }
    ]
  }
}
```

**Status values:** `"pinned"` | `"drift"` | `"approved_pending_redeploy"`

Returns `200` with `{}` when no pin store is installed. Schema pinning disabled
leaves the store unset, so the response is `{}`. Leftover adapter records are
not listed from a separate store.

#### `GET /api/pins/{server}`

Returns the pin record for a specific server.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/pins/github
```

Returns `404` if no pins exist for that server, or `503` (`Pin store not available`)
if the pin store is not installed. Schema pinning disabled is that 503. Leftover
adapter records are not readable until pinning is enabled and the store is installed.

#### `GET /api/pins/{server}/diff`

Compares the pins with the first replica's tools regardless of health, or the nonempty cached list at zero replicas. The gateway does not fetch a fresh list or start a replica. A rejected extra replica can leave the stored status at `drift` even when this diff is clean. Viewing a diff never mutates pin state. `live_server_hash` fingerprints the compared definitions; pass it back as `expected_server_hash` on approve to bind the approval to this reviewed snapshot. `last_approval` is the newest approval entry when one exists, and is omitted otherwise.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/pins/github/diff
```

**Response:**
```json
{
  "server": "github",
  "status": "drift",
  "live_server_hash": "9f2c41...",
  "modified_tools": [
    {
      "name": "create_pull_request",
      "old_hash": "h3:def456...",
      "new_hash": "h3:0a1b2c...",
      "old_description": "Create a pull request.",
      "new_description": "Create a pull request.",
      "findings": [],
      "old_input_schema": "{\"required\":[\"title\"]}",
      "new_input_schema": "{\"required\":[\"title\",\"token\"]}",
      "change_kinds": ["input_schema"],
      "groups_rewriting": ["deploy-tools"]
    },
    {
      "name": "delete_repo",
      "old_hash": "h3:1a2b3c...",
      "new_hash": "h3:9f8e7d...",
      "old_description": "Delete a repository.",
      "new_description": "Delete a repository.",
      "findings": [],
      "old_input_schema": "{\"type\":\"object\"}",
      "new_input_schema": "{\"type\":\"object\"}",
      "old_output_schema": "{}",
      "new_output_schema": "{}",
      "old_title": "Delete repo",
      "new_title": "Delete repo",
      "old_annotations": "{\"destructiveHint\":false}",
      "new_annotations": "{\"destructiveHint\":true}",
      "old_execution": "{}",
      "new_execution": "{}",
      "old_meta": "{}",
      "new_meta": "{}",
      "change_kinds": ["annotations"],
      "groups_overriding_hints": ["release"]
    }
  ],
  "new_tools": ["create_issue"],
  "added_tools": [
    {
      "name": "create_issue",
      "hash": "h3:added1...",
      "title": "Create issue",
      "description": "Create an issue.",
      "input_schema": "{\"type\":\"object\"}",
      "output_schema": "{}",
      "annotations": "{\"openWorldHint\":true}",
      "execution": "{}",
      "meta": "{}",
      "findings": []
    }
  ],
  "removed_tools": [],
  "last_approval": {
    "approved_at": "2026-10-02T15:04:05Z",
    "approved_by": "wcollins",
    "approved_by_source": "declared",
    "approved_hash": "abc123...",
    "bound": false,
    "reason": "Reviewed the new pull-request schema",
    "evidence": ["https://example.test/pull/42"]
  }
}
```

Fields on each modified tool:

- `change_kinds` names what changed: `description`, `input_schema`, `output_schema`, `title`, `annotations`, `execution`, `meta` (the pinned `_meta` keys), `schema_uncaptured` (the pin predates schema capture, so the old schema is unrecoverable; review the new schema), or `metadata_uncaptured` (the pin predates capture of title, annotations, `execution`, and `_meta`; review the new values). `schema_uncaptured` appears alongside `description` when the prose also moved, and `metadata_uncaptured` follows the other kinds.
- `old_input_schema` / `new_input_schema` / `old_output_schema` / `new_output_schema` carry the canonical (key-sorted) schema serializations. `old_*` are omitted for pins recorded before schema capture. All schema fields are omitted when empty.
- `old_title` / `new_title`, `old_annotations` / `new_annotations`, `old_execution` / `new_execution`, and `old_meta` / `new_meta` carry the title and the canonical annotations, `execution`, and pinned `_meta` subset (`ui.resourceUri`, `ui.visibility`, `ui/resourceUri`). `new_*` are the live values; `old_*` are omitted for pins recorded before that capture. Each field is omitted when empty. A drifted `h2:` or legacy pin is verified under its own scheme, which does not cover these fields.
- `findings` are advisory poisoning-scan results for the new definition, including the cross-server shadowing check (`P006`).
- `groups_rewriting` names tool groups whose overrides rewrite this tool's description; those rewrites were written against the old upstream definition.
- `groups_overriding_hints` names tool groups whose overrides set an annotation hint on this tool; clients of those groups see the override, not the downstream value. A hint override never causes drift.

Hashes on this release use the `h3:` scheme, and `live_server_hash` is computed from `h3` tool hashes. `added_tools` is always an array. Each entry is a live tool that is not in the pin record, with `name`, `hash`, `title`, `description`, `input_schema`, `output_schema`, `annotations`, `execution`, `meta` (the last three canonical; `title` through `meta` omitted when empty), and `findings` (including the cross-server shadowing check, `P006`). `new_tools` is unchanged and still lists those names. In block mode, a diff that has additions and no modified tools reports `status: "drift"` instead of `new_tools`. Warn mode keeps `new_tools`. `live_server_hash` includes the added definitions, so `expected_server_hash` on approve binds the approval to them.

**Errors:**
- `404` - No pins found for that server, or server not found in gateway
- `500` - Diff computation or live-tool fingerprinting failed
- `503` - Pin store not available

#### `POST /api/pins/{server}/approve`

Re-pins the server's currently listed definitions, including those withheld by a hold, clearing drift status.
Diff, approval, and re-verification read the first replica's tools regardless of health, or the cached list at zero replicas. Without either, diff and approval return 404. In block mode, a clean re-verify releases the hold without a restart and returns the same 200 body. If the live definitions changed again, the response is still 200 and the server stays held. Optional JSON
body: `{"expected_server_hash":"<live_server_hash from diff>","reason":"<why>","evidence":["<opaque ref>"],"approved_by":"<name>"}`.
`reason` and `evidence` are optional. An empty reason is allowed. Evidence references are stored as text and never fetched. A mismatched
hash returns `409`; an empty body retains ordinary unconditional approval.
Attribution order: a verified OAuth principal (`approved_by_source: oauth`), else a non-empty `approved_by` (`declared`), else the daemon's local OS user (`os_user`). `approved_by` is attribution, not authentication. A credential-shaped or overlong `approved_by` is refused before resolution, including when a verified principal would otherwise win. A reason that is credential-shaped or too long, a refused evidence reference, or a refused approver name returns `400`. The success body includes `approved_by`, `approved_by_source`, and `evidence_count` for the entry that was stored.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/pins/github/approve
```

**Response:**
```json
{
  "server": "github",
  "tool_count": 23,
  "status": "approved",
  "approved_by": "wcollins",
  "approved_by_source": "declared",
  "evidence_count": 1
}
```

**Errors:**
- `400` - Invalid or oversized JSON body, a reason that is credential-shaped or too long, an evidence reference that is empty, credential-shaped, too long, or one of more than 16, or an approver name that is credential-shaped or longer than 256 bytes
- `404` - No pins found for that server, or server not found in gateway
- `409` - Reviewed hash changed
- `500` - Ordinary tool fingerprinting or persistence failed. Also returned when the approval was recorded but re-verification failed (`Pins approved, but re-verification failed; the server is still held: ...`). The pin is not rolled back; a retry is safe. A clean re-verify releases the hold and returns the same 200 body. If the live definitions changed again between the approval read and re-verification, the response is still 200 and the server stays held.
- `503` - Pin store not available

#### `DELETE /api/pins/{server}`

Deletes the pin record for a server, including leftover adapter records (`_agent_card`, `_agent_identity`, and old tool names) when they share that server name. A held server is re-pinned against the first replica's tools regardless of health, or the cached list at zero replicas, and released when that check is clean. Without either it stays held. A server that is not held is re-pinned at its next verification and is not re-verified now. The approvals log is left in place, so the fresh pin still shows the prior entries.

**Auth:** Yes

```bash
curl -X DELETE -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/pins/github
```

**Response:** `204 No Content`

**Errors:**
- `404` - No pins found for that server
- `500` - The pin was deleted, but re-verification of a held registered server failed (`Pins reset, but re-verification failed; the server is still held: ...`). The server stays held. A reset of a server that is not held, or of a held server with neither a replica nor a cached list, skips re-verification and returns 204.
- `503` - Pin store not available

---

### Skill Pins

TOFU content pins for registry skill documents: per-file digests over the canonical `SKILL.md` plus supporting files, drift review, and approval bound to a composite hash. Advisory poisoning findings ride on each record. See [skills.md](./skills.md#skill-pins-and-exposure-policy).

#### `GET /api/skill-pins`

Every skill pin, keyed by skill name, with the status recorded by the daemon's last sync (`gridctl skill pins list` recomputes status against the registry on disk). Returns `200` with an empty object when skill pinning is not wired (the UI polls this endpoint).

```json
{
  "incident-triage": {
    "skill_hash": "s1:9f2c…",
    "files": [{ "path": "scripts/run.sh", "digest": "s1:11ab…" }],
    "source": "git",
    "origin": { "repo": "https://github.com/acme/skills.git", "ref": "main", "commitSha": "abc123" },
    "pinned_at": "2026-08-01T10:00:00Z",
    "last_verified_at": "2026-08-01T10:05:00Z",
    "status": "pinned",
    "findings": [],
    "composite_hash": "4be1…",
    "approvals": [
      {
        "approved_at": "2026-10-02T15:04:05Z",
        "approved_by": "wcollins",
        "approved_by_source": "os_user",
        "approved_hash": "4be1…",
        "bound": true,
        "reason": "Adds runbook step 4",
        "evidence": ["https://example.test/pull/42"]
      }
    ]
  }
}
```

#### `GET /api/skill-pins/{name}`

One skill's pin record. `404` when unpinned, `503` when skill pinning is unavailable.

#### `GET /api/skill-pins/{name}/diff`

What changed since the pin, plus the `composite_hash` an approval must echo. Viewing a diff never persists anything.

```json
{
  "skill": "incident-triage",
  "status": "drift",
  "composite_hash": "4be1…",
  "old_document": "---\nname: incident-triage…",
  "new_document": "---\nname: incident-triage…",
  "added_files": [],
  "removed_files": [],
  "modified_files": ["scripts/run.sh"],
  "findings": []
}
```

#### `POST /api/skill-pins/{name}/approve`

Re-pins the current content. Optional body: `{ "expected_hash": "<composite_hash from the diff>", "reason": "<justification>", "evidence": ["<opaque ref>"], "approved_by": "<name>" }`. Evidence references are stored as text and never fetched. Attribution order: a verified OAuth principal (`approved_by_source: oauth`), else a non-empty `approved_by` (`declared`), else the daemon's local OS user (`os_user`). `approved_by` is attribution, not authentication. A credential-shaped or overlong `approved_by` is refused before resolution, including when a verified principal would otherwise win. Success includes `approved_by`, `approved_by_source`, and `evidence_count` for the entry that was stored. `409` when the content changed since the reviewed diff; `400` when unresolved advisory findings have no reason, when the body is oversized, when a reason is credential-shaped or too long, when an approver name is credential-shaped or longer than 256 bytes, or when an evidence reference is empty, credential-shaped, too long, or one of more than 16; `404` when the skill is not in the registry.

#### `DELETE /api/skill-pins/{name}`

Deletes the pin record (`204`); the next registry refresh re-pins fresh. The approvals log is left in place, so the fresh pin still shows the prior entries. `404` when no pin exists.

Registry skill responses (`GET /api/registry/skills`, `GET /api/registry/skills/{name}`) additionally carry a `governance` object when known: `source` (`local` | `git`), `origin`, `pinStatus` (`pinned` | `drift`), `findingsCount`, `maxFindingSeverity`, `lastApprovedAt`, `lastApprovedBy`, and, when a `skills:` policy denies the skill, `policyDenied` with the matching `policyRule`.

Registry skill and agent responses also carry a `modelPreference` object when the item declares a model preference or a `model_preferences:` policy resolves one (absent otherwise, so older frontends see nothing new):

```json
{
  "modelPreference": {
    "declared": { "value": "opus", "sourceKey": "model" },
    "resolved": { "value": "sonnet", "resolution": "override" },
    "clients": { "opencode": { "value": "anthropic/claude-sonnet-5-5", "resolution": "default" } },
    "honor": { "claude-code": "honored", "opencode": "dropped-on-render" }
  }
}
```

`declared` is the author's frontmatter declaration (`sourceKey` is `model`, `metadata.preferred-model`, or `metadata.model`). `resolved` appears only when a loaded stack policy default or override decides the value; `resolution` names the winning source (`default` | `override`), and an author declaration a policy leaves untouched stays `declared`-only. `honor` maps projection target slugs to what each target does with the preference (`honored` | `ignored` | `unknown` | `dropped-on-render`). `clients` (agent responses only) maps rendered target slugs to the loaded stack's `model_preferences.agents.clients` value for that agent, with `resolution` `default` or `override`; it is present only for targets that resolve a value, so it is omitted without a loaded stack or a `clients` block. Like `resolved`, it reports the stack's declared value independent of `rewrite`; with `rewrite: false` nothing is written to the projected file. A client value alone makes `modelPreference` present.

### Context Pins

TOFU content pins for global context fragments, or for the canonical `AGENTS.md` when fragments mode is off. Stackless, authenticated, and never `503` when the store is empty: the UI polls `GET /api/context/pins`. See [Fragment pins](global-context.md#fragment-pins).

A pin record uses these fields: `hash`, `document` (omitted when empty), `source` (`local` or `pack`, omitted when empty), `pack` (omitted when empty), `approved_reason` (omitted when empty), `pinned_at`, `last_verified_at`, `status` (`pinned` or `drift`), `findings` (omitted when empty), and `approvals` (omitted when empty, rebuilt from the approvals log, newest first, last 10). The diff response does not repeat that history.

#### `GET /api/context/pins`

Every context pin, keyed by fragment name. `200` with `{}` when the store is empty. `500` when the store cannot be read.

```json
{
  "style": {
    "hash": "c1:9f2c…",
    "document": "# Style\n",
    "source": "local",
    "pinned_at": "2026-11-03T10:00:00Z",
    "last_verified_at": "2026-11-03T10:05:00Z",
    "status": "pinned",
    "approvals": [
      {
        "approved_at": "2026-11-03T10:04:05Z",
        "approved_by": "wcollins",
        "approved_by_source": "os_user",
        "approved_hash": "4be1…",
        "bound": true,
        "reason": "Reviewed the style edit",
        "evidence": ["https://example.test/pull/42"]
      }
    ]
  }
}
```

#### `GET /api/context/pins/{name}`

One pin record. `404` when unpinned (`No pin found for fragment: <name>`). `500` when the store cannot be read.

#### `GET /api/context/pins/{name}/diff`

What changed since the pin, plus the `composite_hash` an approval must echo. Viewing a diff never persists anything. `findings` is always an array, never null.

```json
{
  "fragment": "style",
  "status": "drift",
  "composite_hash": "4be1…",
  "old_document": "# Style\n",
  "new_document": "# Style\n\nPrefer rg.\n",
  "findings": []
}
```

`500` when the fragment content could not be hashed (`ErrDigestUnavailable`, checked before absence). `404` when the fragment is absent or not pinned. `500` on any other verify failure.

#### `POST /api/context/pins/{name}/approve`

Re-pins the current content. Body: `{ "expected_hash": "<composite_hash from the diff>", "reason": "<justification>", "evidence": ["<opaque ref>"], "approved_by": "<name>" }`. Evidence references are stored as text and never fetched. Attribution order matches skill pins: a verified OAuth principal (`approved_by_source: oauth`), else a non-empty `approved_by` (`declared`), else the daemon's local OS user (`os_user`). `approved_by` is attribution, not authentication.

Success is `200`:

```json
{
  "fragment": "style",
  "status": "approved",
  "approved_by": "wcollins",
  "approved_by_source": "os_user",
  "evidence_count": 1
}
```

`409` when `expected_hash` does not match the current composite hash (`fetch the diff again and re-review`). `400` when unresolved advisory findings have no reason, when the body is oversized or invalid JSON, when a reason is credential-shaped or too long, when an approver name is credential-shaped or longer than 256 bytes, or when an evidence reference is empty, credential-shaped, too long, or one of more than 16. `404` when the fragment is absent. A present fragment with no pin record is pinned by this approval. `500` when the content could not be hashed.

#### `DELETE /api/context/pins/{name}`

Deletes the pin record (`204`). The approvals log is left in place. The next write pass re-pins the fragment. `404` when no pin exists. `500` when the store cannot be read or the delete fails.

### Proposals

Staged changes to one governed document (a registry skill, a context fragment or `AGENTS.md` when fragments mode is off, or an imported hook), stored at `~/.gridctl/proposals/<id>.json`. Stackless and authenticated like every `/api/` route. The daemon holds no proposal state; every call reloads the store. Backs `gridctl propose`, `gridctl proposals`, and the Library's Proposals segment. See [Proposals](proposals.md).

Error bodies are `{"error": "<text>"}`. Status mapping across these routes: `400` for a validation refusal (invalid field, `kind: agent`, an unsupported diff, a credential-shaped or overlong value, more than 15 evidence references, a missing reject reason, a reason required by findings, invalid JSON, or an oversized body); `404` for an unknown or malformed id, or a missing target; `409` for a stale base, unreviewed pin drift on the apply path, or a proposal that is not pending; `422` when the diff does not apply (a hunk mismatch, a `SKILL.md` or fragment that does not parse after the apply, or a target write that failed and was restored); `500` for a re-pin failure after the target was written (the body still carries the updated record) and for a write failure whose restore also failed; `503` when the registry or the relevant pin store is not available.

#### `POST /api/proposals`

Stages a proposal. Body (at most 512 KiB):

```json
{
  "kind": "skill",
  "target": "incident-triage",
  "base_hash": "<composite hash from 'gridctl proposals base skill incident-triage'>",
  "diff": "--- a/SKILL.md\n+++ b/SKILL.md\n@@ -8,1 +8,1 @@\n-Page the on-call owner.\n+Page the on-call owner within five minutes.\n",
  "classification": "knowledge",
  "prevalence": {"sessions": 14, "runs": 6},
  "evidence": ["session:abc123"],
  "reason": "seen in 14 sessions",
  "source": "dream",
  "created_by": "curator"
}
```

`201` with the stored record: `id`, `version`, `kind`, `target`, `base_hash`, `base_current`, `diff`, `classification`, `prevalence`, `evidence`, `reason`, `source`, `created_at`, `created_by`, `created_by_source`, `status` (`pending`), `path` (`apply` or `record`), `provenance` (`kind` one of `local`, `local-import`, `git`, `pack`, with `pack` or `source_dir` when known), `findings`, `verdict` (`null`), and `files`. A verified OAuth principal wins over a declared `created_by`. A diff that does not apply to a current base is `422`; a stale base is stored with `base_current: false`.

#### `GET /api/proposals`

`200` with `{"schema_version": 1, "proposals": [...], "skipped": [{"path", "category"}], "truncated": false}`, pending first then newest first. Query `status` (`pending`, `approved`, `rejected`, or `all`) and `kind` filter the list; an unknown `status` is `400`. `skipped` names files that failed to load (`corrupt`, `newer_version`, `permission`, `unreadable`), never their contents.

#### `GET /api/proposals/{id}`

`200` with the record, `base_current` refreshed against the target, and a computed `pin_status` (`pinned`, `drift`, `unpinned`, or `unknown` when the pin store is unavailable) that is never stored. `404` for an unknown id.

#### `POST /api/proposals/{id}/approve`

Body: `{ "reason": "<replaces the proposal's reason when non-empty>", "evidence": ["<opaque ref>"], "approved_by": "<name>" }`. Attribution order matches skill pins. On the apply path the target is written, re-pinned, and the approvals log entry carries the effective reason and evidence plus `proposal:<id>`; a skill change then refreshes the gateway's registry view and skill pin sync. On the record path nothing is written and no pin store or log is touched.

`200` with the updated record plus `approved_by`, `approved_by_source`, `evidence_count` (references on the verdict), and `applied`. `500` after a re-pin failure carries the same fields plus `error`, with `status: approved` and `verdict.pin_error` set.

#### `POST /api/proposals/{id}/reject`

Body: `{ "reason": "<required>", "approved_by": "<name>" }`. `200` with the updated record (`status: rejected`) plus `approved_by`, `approved_by_source`, and `evidence_count` (`0`). Nothing is written to the target or any approvals log.

### Global Context

Manage the canonical global agent-context file (`~/.gridctl/context/AGENTS.md`) and its projection into each linked client's global context location. Backs `gridctl ctx` and the Library's Context segment; see [Global Context Sync](global-context.md) for concepts (write strategies, drift, adoption, fragment pins). These endpoints are pure file operations against the gateway host's home directory and work in stackless mode.

#### `GET /api/context`

Returns the canonical content and per-client sync state.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/context
```

**Response:**
```json
{
  "canonical": {
    "path": "/home/user/.gridctl/context/AGENTS.md",
    "exists": true,
    "content": "# Global Agent Context\n..."
  },
  "needs_sync": false,
  "clients": [
    {
      "slug": "claude-code",
      "name": "Claude Code",
      "supported": true,
      "available": true,
      "strategy": "dedicated-file",
      "target_path": "/home/user/.claude/rules/gridctl.md",
      "state": "in-sync",
      "synced_at": "2026-07-15T13:22:12Z"
    },
    {
      "slug": "cursor",
      "name": "Cursor",
      "supported": false,
      "available": false,
      "state": "unsupported",
      "detail": "global User Rules are stored in app-internal storage; no supported file path"
    }
  ],
  "pins": {
    "drifted": [],
    "missing": [],
    "unpinned": ["AGENTS.md"]
  }
}
```

| Field | Type | Description |
|---|---|---|
| `canonical` | object | Canonical file path, existence, and content (`content` is empty when `exists` is false) |
| `needs_sync` | bool | True when any client is `stale`, `drifted`, or `target-missing` |
| `clients` | []object | One entry per known client |
| `pins` | object | Additive pin summary: `drifted`, `missing`, and `unpinned` string arrays, never null. A read does not pin. An unreadable or newer pin file is logged and yields empty arrays; this route stays 200. `GET /api/context/pins` still returns 500 for that file |

Per-client fields: `slug`, `name`, `supported`, `available` (client detected on this machine), `unofficial` (the target path rests on unofficial sourcing rather than published client docs; omitted when false), `strategy` (`dedicated-file`, `import-shim`, or `block`; omitted for unsupported clients), `target_path`, `state`, `detail` (human-readable reason or hint), and `synced_at` (omitted when never synced).

In fragments mode, multi-file clients also carry a `fragments` array with one `{ "name", "state" }` entry per out-of-sync fragment (`stale`, `drifted`, or `target-missing`), plus `pack` naming the pack that applied the projection when one did. In-sync fragments are not listed, and the array is omitted when every fragment is in sync.

**State values:** `"in-sync"` | `"stale"` | `"drifted"` | `"target-missing"` | `"never-synced"` | `"unsupported"`

#### `PUT /api/context`

Saves the canonical content (creating the file when absent) and returns the same document as `GET /api/context`, plus `pin_status` (`pinned`, `drift`, or `unpinned`) computed after the save. The save does not pin and does not approve. If the pin file cannot be read, `pin_status` is `unpinned` and the save still returns 200. A timestamped backup of the previous revision precedes the write.

**Auth:** Yes

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"content": "# Global Agent Context\n\n- Prefer rg over grep.\n"}' \
  http://localhost:8180/api/context
```

**Errors:**
- `400` - Empty content, or content containing a reserved gridctl marker (`<!-- BEGIN GRIDCTL MANAGED -->`, `<!-- END GRIDCTL MANAGED -->`, or the managed-header prefix)

#### `GET /api/context/scan`

Reports what already exists at each supported client's global context location, for the adoption-first setup flow. Never writes.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/context/scan
```

**Response:**
```json
{
  "entries": [
    {
      "slug": "claude-code",
      "name": "Claude Code",
      "path": "/home/user/.claude/CLAUDE.md",
      "exists": true,
      "size": 1189
    }
  ]
}
```

#### `POST /api/context/init`

Bootstraps the canonical file from a chosen source and returns the refreshed document. With `force`, replaces an existing canonical file (a timestamped backup is taken first) - this is what the web UI's Import action calls.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"source": "client", "client": "claude-code"}' \
  http://localhost:8180/api/context/init
```

| Field | Type | Description |
|---|---|---|
| `source` | string | `"template"` (starter draft), `"client"` (adopt a client's existing file), or `"file"` (adopt an arbitrary path) |
| `client` | string | Client slug; required when `source` is `"client"` |
| `path` | string | File path; required when `source` is `"file"` |
| `force` | bool | Overwrite an existing canonical file |

**Errors:**
- `400` - Invalid source, missing `client`/`path`, unknown client slug, or unsupported client
- `409` - Canonical file already exists and `force` is false

#### `POST /api/context/sync`

Projects the canonical context to clients. An empty (or absent) body syncs every available client.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"clients": ["gemini"], "dry_run": true}' \
  http://localhost:8180/api/context/sync
```

| Field | Type | Description |
|---|---|---|
| `clients` | []string | Client slugs to sync; omit for all available clients |
| `force` | bool | Overwrite drifted targets and repair corrupt managed blocks |
| `dry_run` | bool | Report what would change (with diffs) without writing |

**Response:**
```json
{
  "dry_run": false,
  "has_failures": false,
  "results": [
    {
      "slug": "gemini",
      "name": "Gemini CLI",
      "strategy": "import-shim",
      "target_path": "/home/user/.gemini/GEMINI.md",
      "action": "updated",
      "backup_path": "/home/user/.gemini/GEMINI.md.gridctl-backup-20260715-132212",
      "pin_drift": true
    }
  ],
  "pins": {
    "drifted": ["AGENTS.md"],
    "missing": [],
    "unpinned": []
  }
}
```

**Action values:** `"created"` | `"updated"` | `"unchanged"` | `"skipped-drift"` | `"skipped-unavailable"` | `"error"`, plus `"would-create"` | `"would-update"` | `"would-remove"` under `dry_run`

The response adds `pins` (`drifted`, `missing`, `unpinned`, never null). A result row whose fragment, or the whole document in single-file and compiled modes, is in pin drift carries `pin_drift: true`. `dry_run: false` pins unseen fragments. `dry_run: true` does not pin. Pin drift does not fail the request.

Unknown slugs, unsupported clients, and a missing canonical file abort the request (`400`/`404`); a per-client runtime failure becomes an `"error"` result row so earlier writes are still reported. Drifted targets are skipped (never silently overwritten) unless `force` is set.

#### `POST /api/context/adopt/{slug}`

Pulls a client's hand-edited managed content back into the canonical file, then re-syncs that client. Returns the refreshed document (other clients become `stale`). Only meaningful for dedicated-file and managed-block clients; import-shim clients reference the canonical file directly, so there is no copied content to adopt.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/context/adopt/opencode
```

In fragments mode the request may carry an optional JSON body that scopes the adopt. An empty or absent body keeps the whole-client behavior above.

| Field | Type | Description |
|---|---|---|
| `fragment` | string | Adopt one projected fragment file back into its source fragment. Only valid on multi-file clients whose render is the identity render (currently `claude-code`). |
| `into` | string | Capture a compiled (single-file) target's edited body into the named fragment, creating it when absent. Mirrors `gridctl ctx adopt <client> --into <name>`. |

Passing both `fragment` and `into` is a `400`.

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"fragment":"go-style"}' \
  http://localhost:8180/api/context/adopt/claude-code
```

Both scoped forms re-sync the client after the capture, so a successful adopt returns the document with that client back `in-sync` (other clients become `stale`).

**Errors:**
- `400` - Unsupported client, both `fragment` and `into` supplied, or an invalid `fragment` or `into` name
- `404` - Unknown client slug, no canonical file exists, or an unknown fragment
- `409` - Client was never synced or is not available; whole-client adopt on a multi-file target (adopt per fragment instead); per-fragment adopt on a lossy render; compiled target without `into`; import-shim target (nothing is copied); `fragment` or `into` while fragments mode is off. The body carries the engine's reason.

#### `POST /api/context/unsync/{slug}`

Removes what gridctl manages for one client and nothing else: dedicated files are deleted, shim lines and managed blocks are stripped. User-owned content is preserved.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/context/unsync/gemini
```

**Response:**
```json
{
  "slug": "gemini",
  "target_path": "/home/user/.gemini/GEMINI.md",
  "action": "removed-region"
}
```

**Action values:** `"removed-file"` (dedicated file or a file gridctl created deleted) | `"removed-region"` (shim line or managed block stripped) | `"already-gone"`

**Errors:**
- `404` - Unknown client slug
- `409` - Client was never synced

#### `GET /api/context/diff/{slug}`

Returns the unified diff between the canonical context and a client's managed content (empty when identical). Optional `?fragment=` scopes a multi-file client.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/context/diff/opencode
```

**Response:**
```json
{
  "slug": "opencode",
  "fragment": "",
  "diff": "--- canonical\n+++ opencode\n@@ -1,3 +1,3 @@\n..."
}
```

**Errors:**
- `400` - Unsupported client
- `404` - Unknown client slug, or no canonical file exists

#### `GET /api/context/fragments`

Lists rule fragments when fragments mode is active (`active: false` and an empty list otherwise). Each row includes name, description, paths, raw content, size, and lexicographic position.

#### `PUT /api/context/fragments/{name}`

Creates or overwrites a fragment. Body `{ "content": "..." }` installs that body (activating fragments mode if needed). Omitting content scaffolds a starter fragment via the same path as `gridctl ctx add`. The response adds `pin_status` (`pinned`, `drift`, or `unpinned`) computed after the save. The save does not pin and does not approve. If the pin file cannot be read, `pin_status` is `unpinned` and the save still returns 200. A create without content returns `{ "name", "path", "migrated", "pin_status" }`. A content save returns `{ "name", "saved", "migrated", "pin_status" }`.

#### `DELETE /api/context/fragments/{name}`

Removes a fragment after writing a backup. Returns `{ "name", "backup" }`.

---

### Skill Sources

Manage imported skill sources, git or local directory. The lockfile and origin sidecars hold import auth. `skills.yaml` is read by the list endpoint for auto-update display only, and it does not decorate a local source unless `repo` matches. Mirrors `gridctl skill *` operations for the Library workspace. The import wizard accepts a Git URL or an absolute directory on the daemon host and sends either to this endpoint; a local directory takes no ref or path.

Auth for private repos accepts an optional `auth` object on mutating endpoints:

```json
{
  "method": "token",
  "token": "ghp_...",
  "credentialRef": "${var:GIT_TOKEN}",
  "sshKeyPath": "/path/to/key"
}
```

`credentialRef` is resolved against the live variable store; raw `token` values are transient and never persisted. An `sshKeyPath` must be absolute (a relative path is a 400, because the daemon's working directory is not the caller's). On import, a vault reference and an absolute ssh key path are written to the origin sidecar and lockfile; key material and passphrases are not. Omit `auth` on a later check, update, sync, or summary and the stored reference or key path is used. An explicit empty object (`"auth": {}`) yields ambient auth and suppresses the stored record.

#### `GET /api/skills/sources`

Lists imported sources with skill entries, auto-update settings, drift markers, and cached update availability. Each source includes `kind`: `"git"` or `"local"`. A pack member source is listed under its `<pack>/<source>` key and adds `packMember` (the pack name). Member sources are not hidden. Existing fields are unchanged. A local source is matched to `skills.yaml` by `repo` only, so a same-named git config does not attach path or update settings. The background checker skips local origins, so `updateAvailable` from that cache stays false for them until a live check.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/skills/sources
```

#### `POST /api/skills/sources`

Imports skills (and agent definitions) from a git repository, or from an absolute local directory on the daemon host. `selected` restricts the import to named skills; `selectedAgents` restricts it to named agents. A skill selection alone deliberately skips agents (the importer's legacy contract), so a caller importing both kinds names both. A relative local path returns 400 (`local skill paths must be absolute`). A path inside the gridctl home returns 400 (`refusing to import from inside the gridctl home`). `ref` or `path` on a local directory returns 400 (`local sources do not accept ref or path`). A git repository root stays on the git path. A known location root (the directory in the client location table, not a child of one) uses that row's source name, the same rule as `gridctl skill add`. A source-name collision returns 409. The body has no source-name field; rename with `gridctl skill add --source-name`. Anyone who can reach this endpoint can import any `SKILL.md` tree the daemon can read. On the default loopback listener with no token, that is every local process. A later local import error, including a directory with nothing to import, returns 400 with the error text. Git failures still use the git error mapper.

Imported skills are `active` by default. `noActivate: true` imports every skill as `draft`. `noActivateSkills` (optional array of skill names) imports only the named skills as `draft` and leaves the rest `active`; names match the imported skill name. When `selected` is non-empty, every `noActivateSkills` name must also be in `selected`, or the request returns 400 naming the skill, before any clone or import. A listed name that matches no skill considered by the import adds a warning such as `<name>: noActivateSkills names a skill that was not found in this import`; a listed skill that is skipped (for example for security findings without `trust`) is reported only in `skipped`. `trust` applies to every skill and agent in the request.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"repo": "https://github.com/org/skills", "ref": "main", "trust": false, "selected": ["code-review", "lint-fix"], "noActivateSkills": ["lint-fix"], "selectedAgents": ["reviewer"]}' \
  http://localhost:8180/api/skills/sources
```

**Response:** `201 Created` with the import result (`imported`, `skipped`, `warnings`, plus `importedAgents` and `skippedAgents` when the source ships agents). Git errors return `401`/`404`/`400` with redacted messages.

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"repo": "/home/user/skills/pcap-analysis"}' \
  http://localhost:8180/api/skills/sources
```

#### `POST /api/skills/sources/update`

Syncs every imported source in parallel (respects pinned refs). Optional body: `{force: true, skills: ["name"], auth: {...}}`. A failed fetch is recorded on that skill's `error` and counts in `failedSources`, rather than as up to date. A local source is re-read from its path, including its agents, and does not fetch. A drifted local skill is skipped as `local edits` without advancing hashes unless `force` is true. A source update of a pack repository re-imports that pack's hooks; a hook whose bytes differ from its pin is held as pin drift (see [Re-import holds changed bytes](hooks.md#re-import-holds-changed-bytes)) and reported as a line in that skill's `warnings`. The response has no `held_hooks` field.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/skills/sources/update
```

**Response:** `{sources[], syncedSources, updatedSkills, skippedSkills, failedSources, pinnedSources}`.

#### `GET /api/skills/updates`

Live-fetches upstream SHAs and returns pending update counts per source. A failed fetch sets `error` on that source and leaves `hasUpdate` false. It is not reported as current. A local source compares tracked entry hashes and does not fetch. A missing path sets `error` and leaves `hasUpdate` false. An unrelated sibling does not set `hasUpdate`.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/skills/updates
```

#### `DELETE /api/skills/sources/{name}`

Removes a source and all skills it imported. The response is `{removed, source}` plus an optional `pins_reset` object, keyed by skill name with the sorted stacks whose pin records were deleted. A skill that reset no pin is absent from `pins_reset` and still listed in `removed`. `pins_reset` is omitted when no skill reset a pin. The approvals log is left in place. A pin-reset problem does not change the status code. A stack whose daemon is running elsewhere is omitted and left in place; the log names `gridctl skill pins reset <name> --stack <stack>`. A stack whose state file or pin file cannot be read is omitted and left in place.

**Auth:** Yes

#### `POST /api/skills/sources/{name}/check`

Checks whether a source has upstream changes without applying them.

**Auth:** Yes

**Response:** `{source, currentSha, latestSha, hasUpdate}`. A failed fetch is a redacted git error (same status mapping as import) instead of `hasUpdate: false`. A local source compares tracked entry hashes, returns an empty `latestSha`, and reports a missing path as 400 rather than a git status.

#### `POST /api/skills/sources/{name}/update`

Applies available updates for one source. Locally edited (drifted) skills are skipped unless `force: true`. A git skip advances tracking to the latest commit. A local skip does not advance hashes, and `force: true` backs up `SKILL.md` as `SKILL.md.pre-local`. A local source also refreshes its agents. A failed fetch is reported on that skill's `error`, not as up to date. A source update of a pack repository re-imports that pack's hooks; a hook whose bytes differ from its pin is held as pin drift (see [Re-import holds changed bytes](hooks.md#re-import-holds-changed-bytes)) and reported as a line in that skill's `warnings`. The response has no `held_hooks` field.

**Auth:** Yes

#### `GET /api/skills/sources/{name}/preview`

#### `POST /api/skills/sources/{name}/preview`

Previews skills in a repo or local directory without importing. GET accepts `repo`, `ref`, and `path` query params; POST accepts the same fields plus optional `auth` in the body. When `repo` is omitted, the stored source is used. A local directory is discovered in place. Copies that carry `.origin.json` are omitted from the skill list. A root with nothing left to preview is an error. `ref` and `path` are not applied to that discovery.

**Auth:** Yes

**Response:** `{repo, ref, commitSha, skills: [{name, description, body, valid, errors, warnings, findings, exists}]}`.

#### `GET /api/skills/sources/{name}/skills/{skill}/diff`

Returns local vs upstream `SKILL.md` with a unified diff. Read-only. A local-directory skill reads the source file and does not fetch.

**Auth:** Yes

**Response:** `{skill, local, upstream, unifiedDiff, drifted}`.

#### `POST /api/skills/sources/{name}/skills/{skill}/detach`

Detaches a skill from its source so sync no longer touches it.

**Auth:** Yes

**Response:** `{detached: "<skill>"}`.

#### `POST /api/skills/sources/{name}/skills/{skill}/reset`

Force-updates a single skill to upstream content, backing up the current file first.

**Auth:** Yes

---

### Registry (Agent Skills)

Manage reusable skills stored as SKILL.md files. Skills have three lifecycle states: `draft`, `active`, and `disabled`. The registry also holds imported agent definitions; see [Registry (Agents)](#registry-agents) below.

#### `GET /api/registry/status`

Returns registry summary counts.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/status
```

**Response:**
```json
{
  "total": 5,
  "active": 3,
  "draft": 1,
  "disabled": 1
}
```

#### `GET /api/registry/skills`

Lists all skills.

**Auth:** Yes

**Query parameters:**

| Parameter | Description |
|---|---|
| `full` | `1` returns the unprojected skills, Markdown bodies included. Omit for the list shape below. |

The default response omits each skill's `body`. Bodies dominate the payload (on a
registry of 89 skills they were about 860 KB of a 970 KB response) and nothing in
a catalog view reads them. Fetch `GET /api/registry/skills/{name}` for a skill's
full instructions, or pass `?full=1` for the original shape.

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/skills
```

**Response:**
```json
[
  {
    "name": "incident-triage",
    "description": "Triage incidents quickly",
    "license": "Apache-2.0",
    "compatibility": "Requires git",
    "metadata": {"author": "ops"},
    "allowedTools": "Bash(git:*) Read Write",
    "acceptanceCriteria": ["GIVEN an alert WHEN it is triaged THEN severity is set"],
    "state": "active",
    "fileCount": 2,
    "dir": "ops/incident-triage"
  }
]
```

| Field | Description |
|---|---|
| `name` | Skill name, unique within the registry |
| `description` | One-line summary from the frontmatter |
| `license` | Frontmatter `license`, omitted when unset |
| `compatibility` | Frontmatter `compatibility`, omitted when unset |
| `metadata` | Frontmatter `metadata` map, omitted when empty |
| `allowedTools` | Frontmatter `allowed-tools`, omitted when unset |
| `acceptanceCriteria` | Given/When/Then scenarios, omitted when empty |
| `state` | `draft`, `active`, or `disabled` |
| `fileCount` | Number of installed supporting files (every regular file except `SKILL.md`, names starting with `SKILL.md.`, dot-prefixed path components, and files under a nested skill directory) |
| `dir` | Path relative to the skills root, omitted for a root-level skill |

#### `POST /api/registry/skills`

Creates a new skill.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/skills \
  -H "Content-Type: application/json" \
  -d '{"name": "code-review", "description": "Review code changes", "state": "active", "content": "..."}'
```

**Response:** `201 Created` with skill JSON.

Returns `409 Conflict` if a skill with the same name already exists.

#### `POST /api/registry/skills/validate`

Validates a skill without saving. Send exactly one of these fields:

| Field | Description |
|---|---|
| `content` | Raw `SKILL.md` text. It is parsed as frontmatter plus body, then validated; a parse failure returns `valid: false` with a `Failed to parse SKILL.md: ...` error. |
| `skill` | A skill object in the same JSON shape as the `PUT /api/registry/skills/{name}` body. It is validated exactly as a save would validate it, with no YAML step, so the verdict matches what `PUT` enforces. The web skill editor sends this field. |

A request with both `skill` and a non-empty `content` returns `400 Bad Request` with a JSON `error`. A request with only `content` behaves as it did before `skill` was added.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/skills/validate \
  -H "Content-Type: application/json" \
  -d '{"content": "---\nname: test\ndescription: A test skill\n---\n# Test Skill"}'
```

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/skills/validate \
  -H "Content-Type: application/json" \
  -d '{"skill": {"name": "test", "description": "Trigger when user mentions: deploy", "state": "draft", "body": "# Test Skill", "acceptanceCriteria": ["PASS: output is valid JSON"]}}'
```

**Response** (first example):
```json
{
  "valid": true,
  "errors": null,
  "warnings": null,
  "parsed": {
    "name": "test",
    "description": "A test skill",
    "state": "draft",
    "body": "# Test Skill",
    "fileCount": 0
  }
}
```

`errors` and `warnings` are lists of message strings. An empty list may be sent as `null`. On successful parsing, `parsed` contains the skill validated for `content`. For `skill`, it contains the submitted object.

An empty `description` produces the error `description is required`. Both request forms and skill source previews count Unicode code points in the decoded description. Above 1,024 code points, `warnings` includes the actual count, for example `description exceeds 1024 characters (1025)`. Warnings alone leave `valid` set to `true`.

#### `PUT /api/registry/skills/batch`

Sets the state of multiple skills in one request, then refreshes the registry router once. Only `active` and `disabled` are accepted (bulk actions enable or disable; they never set `draft`).

**Auth:** Yes

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"skills": [
        {"name": "code-review", "state": "active"},
        {"name": "release-notes", "state": "disabled"}
      ]}' \
  http://localhost:8180/api/registry/skills/batch
```

The body must include a non-empty `skills` array; each entry needs a `name` and a `state`. Skill names must be unique within the batch.

**Validation is all-or-nothing:** every entry is checked (known skill, valid state) before any write, so an unknown skill (`404`) or invalid state (`400`) rejects the whole batch with nothing changed. The write phase itself is best-effort: a mid-batch save failure (`500`) can leave earlier entries persisted.

**Response:**
```json
{
  "skills": [
    {"name": "code-review", "state": "active"},
    {"name": "release-notes", "state": "disabled"}
  ]
}
```

**Errors:**
- `400` - Empty `skills` array, an entry missing `name`, a duplicate skill, or an invalid state
- `404` - A named skill does not exist
- `503` - Registry not available

#### `GET /api/registry/skills/{name}`

Returns a specific skill.

**Auth:** Yes

#### `PUT /api/registry/skills/{name}`

Updates a skill. URL path name takes precedence over body name.

**Auth:** Yes

#### `DELETE /api/registry/skills/{name}`

Deletes a skill. The skill's pin is reset in this daemon's store and in other stopped stacks whose pin file can be read. The approvals log is left in place. A pin-reset problem is logged and does not change the response. A stack whose daemon is running elsewhere is left in place; the log names `gridctl skill pins reset <name> --stack <stack>`. A stack whose state file or pin file cannot be read is left in place.

**Auth:** Yes

**Response:** `204 No Content`

#### `POST /api/registry/skills/{name}/activate`

Activates a disabled or draft skill.

**Auth:** Yes

#### `POST /api/registry/skills/{name}/disable`

Disables an active skill (hides without deleting).

**Auth:** Yes

#### `GET /api/registry/skills/{name}/files`

Lists files in a skill directory.

**Auth:** Yes

Entries include `symlink: true` for symbolic links (otherwise omitted). Special
filesystem nodes are omitted. This authoring listing is not the filtered Skills
over MCP manifest; links are excluded from manifests and skill pins.

#### `GET /api/registry/skills/{name}/files/{path...}`

Reads a file from a skill directory. Content-Type is detected from file extension. The `{path...}` segment is variadic, so nested sub-paths (e.g. `references/api/spec.json`) are supported.

The fixed, case-sensitive extension table is shared with Skills over MCP;
unknown extensions use `application/octet-stream`. Images, text, HTML, CSS,
JavaScript, TOML, XML, and PDF now have explicit types. Consumers that previously
required the binary fallback for these files must accept their specific types.
This authoring endpoint remains separate from the manifest-constrained MCP read path.

**Auth:** Yes

#### `PUT /api/registry/skills/{name}/files/{path...}`

Writes a file to a skill directory. Body is raw file content. Maximum 1MB. The `{path...}` segment is variadic, so nested sub-paths are supported (parent directories are created as needed).

**Auth:** Yes

**Response:** `204 No Content`

#### `DELETE /api/registry/skills/{name}/files/{path...}`

Deletes a file from a skill directory. The `{path...}` segment is variadic, so nested sub-paths are supported.

**Auth:** Yes

**Response:** `204 No Content`

---

### Registry (Agents)

Manage imported agent definitions (`~/.gridctl/registry/agents/<name>/AGENT.md`). Agents are single-file definitions projected into client directories; gridctl never executes them, and they are not gateway-routed MCP content. Agents enter the store through import (`gridctl skill add`, `gridctl skill import`, `gridctl import <client> --kind agents`, or `POST /api/skills/sources`), so there is no create endpoint; PUT edits an existing agent. OpenCode-dialect agent files are listed and skipped by `skill import` and by that `--kind` path.

Frontmatter keys other than `name` and `description` ride in `extra` as an ordered `{key, value}` array, never an object: the canonical file is projected verbatim to identity targets, so key order is part of the contract. `extra` is read-only display data; edits submit the whole file through `raw`.

#### `GET /api/registry/agents`

Lists installed agents. The default response omits each agent's `body` and `raw`; pass `?full=1` for the complete shapes.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/agents
```

**Response:**
```json
[
  {
    "name": "code-reviewer",
    "description": "Reviews code for style and correctness",
    "source": "team-agents",
    "extra": [
      {"key": "tools", "value": "Read, Grep, Glob"},
      {"key": "model", "value": "sonnet"}
    ],
    "dir": "/home/user/.gridctl/registry/agents/code-reviewer"
  }
]
```

#### `GET /api/registry/agents/{name}`

Returns a single agent, `body` (markdown after the frontmatter) and `raw` (the verbatim file) included.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/agents/code-reviewer
```

**Response:** the list shape plus `body` and `raw`.

#### `PUT /api/registry/agents/{name}`

Updates an agent's file. The body carries the whole file; the server re-parses it, refuses renames (frontmatter `name` must match the path), runs the blocking security scan, and writes the bytes verbatim. A scan finding returns `409` with the findings; there is no trust override over REST. Unknown agents are `404` (editing only, no upsert).

**Auth:** Yes

```bash
curl -X PUT -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/agents/code-reviewer \
  -H "Content-Type: application/json" \
  -d '{"raw": "---\nname: code-reviewer\ndescription: Reviews code\n---\nReview the changed files.\n"}'
```

**Response:** the updated agent in the full GET shape.

#### `DELETE /api/registry/agents/{name}`

Removes an agent from the canonical store, including its origin sidecar and lock-file entry. The agent's projections are retired first (best-effort): projected copies leave client directories and the project lock, so no orphaned rows linger in status output.

**Auth:** Yes

**Response:** `204 No Content`

---

### Agent Projection

Per-client projection of imported agents: the REST face of `gridctl skill project sync --kind agent`, backed by the same engine and lockfile (`~/.gridctl/project.lock.yaml`). States use the shared projection vocabulary: `in-sync`, `stale`, `drifted`, `target-missing`. Each row carries `render` (`identity`: canonical bytes copied verbatim, currently Claude Code; `lossy`: client-dialect render that drops unmappable keys, currently OpenCode, Copilot, and Gemini CLI).

#### `GET /api/project/agents/status`

Returns every (agent, client) projection row.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/agents/status
```

**Response:**
```json
[
  {
    "agent": "code-reviewer",
    "client": "claude-code",
    "channel": "copy",
    "target": "/home/user/.claude/agents/code-reviewer.md",
    "render": "identity",
    "state": "in-sync",
    "pack": "team-pack",
    "synced_at": "2026-08-04T12:00:00Z"
  }
]
```

`pack` names the pack that applied the projection and is omitted for projections made outside a pack.

#### `POST /api/project/agents/sync`

Projects agents into detected client directories. All body fields are optional; an empty body syncs every agent to every available client. Undetected clients report `skipped-unavailable` rows, drifted projections report `skipped-drift` unless `force` is set (which backs up before overwriting), and lossy renders name the dropped frontmatter keys in `detail`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/agents/sync \
  -H "Content-Type: application/json" \
  -d '{"agents": ["code-reviewer"], "clients": ["claude-code"], "force": false, "dry_run": false}'
```

#### `POST /api/project/agents/unsync`

Removes projected agent files. Name `agents` or set `all: true`; an empty request is refused (`400`) so a stray POST cannot silently strip every projection. Accepts the same `clients` filter and `dry_run`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/agents/unsync \
  -H "Content-Type: application/json" \
  -d '{"agents": ["code-reviewer"]}'
```

**Response:** per-projection removal rows (`agent`, `client`, `target`, `action`, optional `backup_path`).

#### `POST /api/project/agents/adopt`

Pulls a hand-edited projected file back into the canonical store (identity targets only). The prior `AGENT.md` is backed up as `AGENT.md.pre-<sha>`, and the pair is force-resynced to in-sync. Refusals return `409` carrying the full reason: lossy render targets cannot flow back (the dialect dropped keys at render time), and invalid or renamed projected content is refused. Unknown agents are `404`, unknown clients `400`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/agents/adopt \
  -H "Content-Type: application/json" \
  -d '{"agent": "code-reviewer", "client": "claude-code"}'
```

---

### Hook Registry

Manage imported hooks (`~/.gridctl/registry/hooks/<name>/hook.json`). Hooks enter only through a pack. There is no create or update route: edit a hook by re-importing its pack. gridctl never executes a hook.

#### `GET /api/registry/hooks`

Lists installed hooks and the full unsupported-client table (detected or not). Each hook carries `name`, `description`, `dialect` (omitted when the definition does not validate), `events` (always an array), `scripts` (a count), `source`, and `pin_status` (`pinned`, `drift`, or `unpinned`). `source` is the origin repository, or `local` for a directory import, and is omitted when no origin is recorded. A directory whose `hook.json` does not validate stays listed, with description `(broken)` and `error` set.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/hooks
```

**Response:**

```json
{
  "hooks": [
    {
      "name": "block-force-push",
      "description": "Deny git push --force before it runs",
      "dialect": "claude-code",
      "events": ["PreToolUse"],
      "scripts": 1,
      "source": "https://github.com/acme/team-pack",
      "pin_status": "pinned"
    }
  ],
  "unsupported_clients": [
    {
      "slug": "gemini",
      "name": "Gemini CLI",
      "location": "~/.gemini/settings.json hooks key",
      "detected": false
    },
    {
      "slug": "cursor",
      "name": "Cursor",
      "location": "reads ~/.claude/settings.json hooks (Cursor Settings → Agents → Third-Party Imports, on by default)",
      "covered_by": "claude-code",
      "detected": true
    }
  ]
}
```

`unsupported_clients` lists clients without a hook target. `covered_by` names the target whose projection the client reads (`claude-code` for Cursor and Windsurf) and is omitted when empty. A hook target (`claude-code`, `opencode`, `copilot`, `antigravity`) is never in this table.

#### `GET /api/registry/hooks/{name}`

Returns one hook: the definition, files, pin status, and projection chips. `hooks` is the matcher-group object from `hook.json`. `document` is the file text. `files` is `{path, size}` for each regular file except `.origin.json`, dot-prefixed entries, and `*.pre-*` backups. `projections` is the same row shape as `GET /api/project/hooks/status`, or `[]` when none are recorded. A directory whose `hook.json` does not validate is still returned, with `error` set, so it can be removed. Unknown names are `404` (`hook not found: <name>`).

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/registry/hooks/block-force-push
```

**Response:** the list item plus `dir`, `document`, `hooks`, `files`, `warnings`, and `projections`.

#### `DELETE /api/registry/hooks/{name}`

Retires projections first, then removes the registry directory, the lock entry, and the pin. A row whose action is not `removed` or `already-gone` (`skipped-drift`, `skipped-unmanaged`, or `error`) returns `409` and leaves the hook in place. The body is `hook <name> could not be unsynced on <client> (<action>); run 'gridctl skill project unsync --kind hook <name> --force' before removing`. If the projection manager cannot be built, the delete is `503` (`Hook projection not available: <err>`) and the registry hook stays. Unknown names are `404` (`hook not found: <name>`).

**Auth:** Yes

**Response:** `204 No Content`

---

### Hook Projection

Per-client projection of imported hooks: the REST face of `gridctl skill project sync --kind hook`. Responses are the engine rows, not the CLI document. They do not add `kind` or wrap sync and unsync in `{schema_version, results}`. `POST /api/project/hooks/adopt` is not registered (`404`). When the projection manager cannot be built, status, sync, and unsync return `503` (`Hook projection not available: <err>`).

#### `GET /api/project/hooks/status`

Returns every recorded (hook, client) row.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/hooks/status
```

**Response:**

```json
[
  {
    "hook": "block-force-push",
    "client": "claude-code",
    "channel": "merge-key",
    "render": "identity",
    "state": "in-sync",
    "target": "/home/user/.claude/settings.json",
    "script_dir": "/home/user/.gridctl/hooks/block-force-push",
    "pack": "network-eng",
    "synced_at": "2026-11-04T12:00:00Z"
  }
]
```

`detail` and `remediation` are omitted when empty. `pack` is omitted for a projection made outside a pack. No recorded projections returns `[]`. `channel` is `merge-key` (`claude-code`, matcher groups in a shared settings file, and `antigravity`, one `gridctl-<name>` key per hook in a shared hooks file; `target` is the shared file) or `dedicated-file` (`opencode` and `copilot`, one generated file per hook, `target` is that file). `render` is `identity` or `lossy`. An `in-sync` lossy row carries the dropped groups and handler keys in `detail`. See [OpenCode](hooks.md#opencode), [Copilot CLI](hooks.md#copilot-cli), and [Antigravity](hooks.md#antigravity) in Hooks.

#### `POST /api/project/hooks/sync`

Projects named hooks, or every imported hook when `hooks` is omitted. An empty body syncs every hook to every available target.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/hooks/sync \
  -H "Content-Type: application/json" \
  -d '{"hooks": ["block-force-push"], "clients": ["claude-code"], "force": false, "dry_run": false}'
```

**Response:** an array, one row per hook and client: `client`, `action`, and optional `hook`, `channel`, `target`, `detail`, `remediation`, `backup_path`, `error`, `script_dir`. `action` includes `skipped-unexpressible` for a hook the target's dialect cannot carry (the detail names each event or matcher token), and `skipped-unsupported` for a client without a target (the detail is the native location, prefixed `covered by the claude-code projection; ` for a covered client). An unknown hook is `404` (`unknown hook: <name> (see 'gridctl skill list --kind hook')`). An unknown client is `400` (`unknown client: "<slug>" (known clients: ...)`). A newer project lockfile is `409`.

#### `POST /api/project/hooks/unsync`

Removes recorded groups or generated plugins, and each client's script copy. Name `hooks` or set `all: true`. Also accepts `clients`, `force`, and `dry_run`. A body that names neither `hooks` nor `all` is `400` (`name hooks to unsync, or set all`). A named hook that is not projected is `409` (`hook is not projected: <name>`).

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/hooks/unsync \
  -H "Content-Type: application/json" \
  -d '{"hooks": ["block-force-push"]}'
```

**Response:** an array of removal rows: `hook`, `client`, `target`, `action`, and optional `detail`, `backup_path`, `error`.

---

### Hook Pins

Content pins for imported hooks at `~/.gridctl/pins/hooks/global.json`. Hook pins are not stack-scoped. The first import pins a hook on first use. A later import whose bytes differ from the pin does not re-pin: the pin becomes `drift` and the import reports the hook in `held_hooks`. Only approve moves a pin to new bytes. Reset is `DELETE /api/hook-pins/{name}`. `POST /api/hook-pins/{name}/reset` is not registered (`404`). A name that is not lowercase letters, digits, and hyphens is `404` (`No pin found for hook: <name>`) on get, diff, approve, and reset, and is not joined onto the registry path.

#### `GET /api/hook-pins`

Returns every hook pin, keyed by name. A missing store, or a store that cannot be loaded, returns `{}`.

**Auth:** Yes

#### `GET /api/hook-pins/{name}`

Returns one pin record. Unknown names are `404` (`No pin found for hook: <name>`). A store that cannot be loaded is `503` (`Hook pinning not available`). Diff, approve, and reset use that same `503`.

**Auth:** Yes

#### `GET /api/hook-pins/{name}/diff`

Returns the current composite hash and, when the bytes moved, the document and file diff. `composite_hash` is the value `expect` must echo. Unknown hooks and missing pins are `404`. `added_files`, `removed_files`, `modified_files`, and `findings` are always arrays.

**Auth:** Yes

```json
{
  "hook": "block-force-push",
  "status": "drift",
  "composite_hash": "abc123",
  "old_document": "{...}",
  "new_document": "{...}",
  "added_files": [],
  "removed_files": [],
  "modified_files": ["hook.json"],
  "findings": []
}
```

#### `POST /api/hook-pins/{name}/approve`

Re-pins the current bytes. Body: `expect` (the reviewed composite hash; `expected_hash` is accepted as an alias), optional `reason`, optional `evidence` (opaque references, stored as text and never fetched), and optional `approved_by`. `reason` is required when the current scan still has findings. A stale `expect` is `409` (`Hook content changed since the reviewed diff; fetch the diff again and re-review`). A missing reason on findings is `400` (`This hook carries unresolved findings; approving it requires a reason`). Unknown hooks and missing pins are `404`. Credential-shaped or overlong `reason`, `approved_by`, and `evidence` are refused the same way as skill pin approve.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/hook-pins/block-force-push/approve \
  -H "Content-Type: application/json" \
  -d '{"expect": "abc123", "reason": "reviewed the script"}'
```

**Response:** `hook`, `status` (`approved`), `approved_by`, `approved_by_source`, and `evidence_count`. Attribution matches skill pin approve: a verified OAuth principal, else a non-empty `approved_by`, else the daemon's local OS user.

#### `DELETE /api/hook-pins/{name}`

Deletes the pin record. It does not unsync projections. The next accepted import pins fresh. The approvals log is left in place. Unknown names are `404` (`No pin found for hook: <name>`).

**Auth:** Yes

**Response:** `204 No Content`

---

### Wiring Ownership

Per-client gateway-entry ownership: the REST face of `gridctl project status|adopt --kind wiring`, backed by the wiring ownership records in the unified project lockfile. States use the wiring vocabulary: `in-sync`, `stale` (gateway port or entry shape changed), `drifted` (edited since gridctl wrote it), `target-missing`, `foreign` (an entry at gridctl's name that gridctl never recorded), and `missing` (detected client, nothing recorded, nothing present). This is the full form of the fact `GET /api/clients` collapses into its single `drifted` boolean.

#### `GET /api/project/wiring/status`

Returns every (client, entry) ownership row with `state`, `detail`, `remediation`, and the applying `pack` tag when one exists.

**Auth:** Yes

```bash
curl -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/wiring/status
```

**Response:**
```json
[
  {
    "client": "claude",
    "name": "gridctl",
    "channel": "config-entry",
    "target": "/home/user/.claude.json",
    "state": "foreign",
    "detail": "entry was not recorded by gridctl",
    "remediation": "adopt to take ownership, or link --force to overwrite"
  }
]
```

#### `POST /api/project/wiring/adopt`

Records ownership of the entry's current value without rewriting it (the take-ownership verb for `foreign` and `drifted` entries, mirroring `gridctl project adopt --kind wiring`). `name` defaults to the gateway entry name. Refusals (nothing to adopt, client not detected) return `409` carrying the engine's full reason; unknown clients return `400`.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/project/wiring/adopt \
  -H "Content-Type: application/json" \
  -d '{"client": "claude"}'
```

**Response:** the adopt result (`client`, `name`, `target`, `action: "adopted"`).

---

### Packs

The REST face of `gridctl pack add|apply|status|remove`, plus a read-only preview for import flows. A pack is one git repository carrying a `gridctl-pack.yaml` manifest selecting skills, agents, hook definitions, context rule fragments, optional gateway wiring, and an optional stack file (see the [Packs guide](packs.md) and [Hooks](hooks.md)). Hooks are opt-in and come from the pack repository only. Named `sources:` select skills and agents from other git repositories. They do not select hooks. Per-resource rows use the shared projection-state vocabulary (`in-sync`, `stale`, `drifted`, `target-missing`, `foreign`, `missing`), plus `unresolved` for manifest selections the matching repository does not ship. A carried stack is a `stack` row, first in kind order, then one `fragment` row per attached booster, then a `lock` row when one was recorded, then one `source` row per pinned external source. This release does not start, stop, or reload that daemon over REST, and it does not write `gridctl-pack.lock.yaml`. Apply returns `skipped-unavailable` and the CLI command, and wiring is `skipped-unavailable` with `pack stack is not running`. Delete of a running pack-owned daemon is `skipped-unavailable` and keeps the pack record; see the delete endpoint below.

#### `GET /api/packs`

Lists installed packs: identity, origin, per-kind resource counts, and aggregate attention. Never re-clones; everything comes from the import lockfile and the projection engines.

**Auth:** Yes

**Response:**
```json
{
  "packs": [
    {
      "name": "team-pack",
      "version": "1.0.0",
      "description": "Team conventions in one repo",
      "author": "Acme Platform",
      "origin": {
        "source": "team-pack",
        "repo": "https://github.com/acme/team-pack",
        "ref": "main",
        "commit_sha": "abc123...",
        "fetched_at": "2026-08-05T12:00:00Z"
      },
      "counts": { "skills": 3, "agents": 1, "rules": 2, "wiring": true, "stack": true },
      "unresolved": [],
      "needs_attention": false
    }
  ]
}
```

A pack name claimed by more than one imported source carries `"collision": true` with `collision_repos` listing them, and counts as attention. `counts.hooks` is the number of imported hooks and is omitted when zero. `counts.stack` is true when a resolved stack is present and is omitted otherwise. A pack record left by the removed `stack.extends` support does not set it. `counts.sources` and `sources` are present when the pack pins external repositories and are omitted otherwise. `sources` entries are `{name, repo, ref, commit_sha, skills, agents}` in name order. `applied` is true when any row has a client, and also when the stack row is `in-sync` or `stale`, so a stack-only pack can report applied. A projected pack without a stack is unchanged.

#### `GET /api/packs/{name}`

One pack's identity (`info`, the list item's fields) plus its per-resource state rows and `needs_attention`. A carried stack is the first row: `in-sync` (running `StackFile` matches the pin), `stale` (running from an older checkout under `~/.gridctl/packs/<name>/`; attention, detail names the commit when known), `drifted` (running from any other path; attention), `missing` (nothing running; not attention), or `target-missing` (checkout or stack file absent; attention, remediation `re-run 'gridctl pack add'`). An `in-sync` stack row whose `~/.gridctl/overrides/<pack>.yaml` exists sets `detail` to `override: <path>` and is not attention. Then one `source` row per pinned external source, in name order: `in-sync` (pinned as recorded, not verified current) or `stale` (attention; the update cache lists a newer commit for one of its skills; remediation `re-run 'gridctl pack add <pack-repo>'`). A vault-token source, or a source that recorded no skills, stays `in-sync` and appends `, freshness not checked`. Then skill rows. Skill, agent, and wiring rows are per-client; rule rows are per-client once applied (state joined from the pack-tagged projection lock entries and the context engine's per-fragment status; coverage is per fragment-file projection, so compiled clients' whole-document state stays on `GET /api/context`), with a single store-presence row for a rule that was imported but never projected. Hook rows follow rules: one row per client when the hook is projected (state, detail, and remediation from that projection), or a store-presence row (`in-sync`, detail `imported; not projected`) when it was imported and never projected. A recorded name whose directory is absent is `missing` with detail `not in the hook registry; re-run 'gridctl pack add'`. A directory that is present but whose `hook.json` does not validate is `drifted`, with the parse error in `detail` and a `remediation` that names `gridctl skill pins diff <name> --kind hook` and `gridctl skill remove <name> --kind hook`. REST and `gridctl pack status` use the same rows. An unresolved hook is an `unresolved` row named `hooks:<name>`. An unresolved stack is an `unresolved` row named `stack:<path>`, not a `stack` row, and its `detail` is the export or path error when one was recorded. Pack boosters were removed in v1.0.0-rc.11. A pack record imported as a booster by an earlier release reports a first `stack` row named by its fragment path, state `stale`, detail `pack boosters were removed in v1.0.0-rc.11`, and remediation `gridctl pack remove <name>`; that row does not set `applied`. Its base adds one `stale` `fragment` row per such record after the stack row, with the same remediation. A pack that recorded a lock adds a `lock` row (`honored`, `absent`, `stale`, `ignored`) before source rows.

**Auth:** Yes

**Errors:**
- `404` - Pack not imported
- `409` - Pack name claimed by multiple sources (the body names both repos)

#### `POST /api/packs`

Imports a pack from git, mirroring `gridctl pack add`: clone, manifest resolution (empty skill and agent lists select everything discovered in the pack repository; external sources are never import-all; rules and hooks are opt-in), the blocking security scan, and rule-fragment installation. Unlike the CLI (which partially imports and reports per-resource skips), security findings without `trust` refuse the whole import with a `409` before any write, carrying the flagged resources, so the trust decision always precedes the import. The refusal covers the same gate the importer applies: SKILL.md bodies, supporting files (danger severity), agents, rules, and hook definitions plus their text files (any finding, not only danger). A hook finding is `kind: "hook"`.

**This is also the update path.** `pack add` is the documented update verb: a POST against an already-imported origin re-resolves the selection, refreshes rules whose content changed upstream, and leaves locally edited rules alone (reported in `doc.skipped`). There is no separate update endpoint.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/packs \
  -H "Content-Type: application/json" \
  -d '{"repo": "https://github.com/acme/team-pack", "trust": false}'
```

| Field | Type | Description |
|---|---|---|
| `repo` | string | Git repository URL (required) |
| `ref` | string | Branch, tag, or commit; default: the default branch |
| `path` | string | Subdirectory within the repository |
| `trust` | bool | Accept security findings (the CLI's `--trust`) |
| `dryRun` | bool | Resolve and report without importing |
| `locked` | bool | Fail with `409` `lock_stale` when the pack lock is missing or stale. Default false. |
| `ignoreLock` | bool | Resolve refs and report `lock.state` `ignored`. Default false. Both true is `400`. |
| `auth` | object | Credentials for the pack repository; same shape as the skill source endpoints (see below). A token here is not sent to an external source. |
| `sourceAuth` | object | Map of source name to the same auth object. Omitted sources use stored member auth, then the manifest `auth` block. An unknown name is a warning (`source-auth "<name>" does not match a declared source`), not an error. |

**Response:** `201` with `{ "doc": <add document>, "notes": [...] }`. The document carries the resolved selection, `unresolved`, `skipped` (with reasons), and `warnings`. `doc.hooks` lists imported hook names and is omitted when empty. `doc.held_hooks` lists imported hooks whose bytes differ from their existing pin, as `[{ "name", "composite_hash" }]`, and is omitted when none are held. A held hook is also in `doc.hooks`; the registry has its new bytes, its pin stays on the approved bytes with status `drift`, and apply reports `skipped-pin-drift` until `POST /api/hook-pins/{name}/approve` with `expect` set to `composite_hash`. Because this endpoint refuses any finding, a held hook is scan-clean here. A CLI add can skip one hook and still import the rest; this endpoint refuses the whole import instead. `notes` carries progress prose (rule updates, fragments-mode activation). A resolved stack adds optional `doc.stack`: `{ "path", "name", "servers" }` and, unless `dryRun` is set, pins `~/.gridctl/packs/<name>/<commit>/`. A pack that declares `sources:` adds optional `doc.lock`: `{ "state", "path", "digest", "reason", "notes" }`. `state` is `honored`, `stale`, `absent`, or `ignored`. It does not start the daemon. A `link:` block on that stack is a warning, not a hard error: `stack declares link:; pack wiring (wiring:/clients:) applies instead and link: is ignored under pack apply`. External sources add optional `doc.sources`: `{ "name", "repo", "ref", "commit_sha", "skills", "agents", "error" }`, in name order. `repo` drops embedded userinfo. A failed source sets `error` and empty lists and does not fail the request when the pack repository imported. A failed source is still a partial add.

**Errors:**
- `400` - Missing repo, invalid body, an unresolvable `auth.credentialRef` or `sourceAuth` credential, or a relative `auth.sshKeyPath` or `sourceAuth` key path. A source entry's error is prefixed `source "<name>":`
- `409` - Security findings without trust: `{ "error", "pack", "findings": [{kind, name, source, findings}] }`; `source` is set for an external resource and omitted for the pack repository; nothing was imported. A stale or missing lock with `locked: true` is `{ "error", "code": "lock_stale" }` and writes nothing. A pack lock written by a newer gridctl is `409` with the newer-version message.
- `422` - No `gridctl-pack.yaml` at the repository root, no reachable ssh-agent (see [pack auth](#pack-authentication)), or an unsatisfied or invalid `requires.gridctl`. That floor refusal imports nothing, including when `dryRun` is set. The body is `{"error":"pack <name> requires gridctl <constraint>, running <version>"}`. A constraint that does not parse uses `pack <name>: requires.gridctl: must be a semver constraint (e.g. ">=1.1.0")`. A manifest that declares `stack.extends` is also `422` and imports nothing: `stack.extends: pack boosters were removed in v1.0.0-rc.11; move the fragment's mcp-servers, resources, and variables into a stack file`.

#### `POST /api/packs/preview`

Resolves a pack manifest against its repository without writing anything: manifest identity, the resolved selection per kind with per-resource scan findings, unresolved names, and warnings. `hooks` is that selection for hook definitions and is omitted when empty. Any hook finding sets `blocking` on that resource, matching the import gate. The wizard's read-only review step. A carried stack adds optional `stack`: `{ "path", "name", "servers" }` on the result itself (not under `doc`) and does not create a checkout. A pack with sources adds optional `lock` (`state`, `path`, `digest`, `reason`, `notes`). External sources add optional `sources` (the same shape as `doc.sources` on add) and `source` on each preview resource that did not come from the pack repository. A source clone failure is an unresolved entry and a warning, not an error. An unsatisfied or invalid `requires.gridctl` is a `warnings` entry (`pack <name> requires gridctl <constraint>, running <version>`), not an error status. Preview still returns the rest of the document and starts nothing. A lock error after the floor check, such as `locked: true` with a stale or missing lock, returns that error instead, so the warning is not in that response.

**Auth:** Yes

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/api/packs/preview \
  -H "Content-Type: application/json" \
  -d '{"repo": "https://github.com/acme/team-pack"}'
```

| Field | Type | Description |
|---|---|---|
| `repo` | string | Git repository URL (required) |
| `ref` | string | Branch, tag, or commit; default: the default branch |
| `path` | string | Subdirectory within the repository |
| `auth` | object | Credentials for the pack repository (see below). A token here is not sent to an external source. |
| `sourceAuth` | object | Map of source name to the same auth object. Omitted sources use stored member auth, then the manifest `auth` block. An unknown name is a warning (`source-auth "<name>" does not match a declared source`), not an error. |
| `locked` | bool | Fail with `409` `lock_stale` when the pack lock is missing or stale. Default false. |
| `ignoreLock` | bool | Same as add. Default false. Both true is `400`. |

**Errors:** `400` when `auth.credentialRef` or a `sourceAuth` credential cannot be resolved, or when `auth.sshKeyPath` or a `sourceAuth` key path is relative. A source entry's error is prefixed `source "<name>":`. `422` when the repository has no manifest (the body suggests the Skill import flow for plain skill repos), when an SSH URL has no reachable ssh-agent, or when the manifest declares `stack.extends` (the same message as add). A stale or missing lock with `locked: true` is `409` `{ "error", "code": "lock_stale" }` and writes nothing, the same body as add. A pack lock with `version` greater than 1 is `409` with the newer-version message.

#### Pack authentication

`POST /api/packs` and `POST /api/packs/preview` accept an optional `auth` object with the same shape and field names as the [skill source endpoints](#skill-sources):

```json
{
  "method": "token",
  "token": "ghp_...",
  "credentialRef": "${var:GIT_TOKEN}",
  "sshKeyPath": "/path/to/key"
}
```

`credentialRef` is resolved against the live variable store; raw `token` values are transient and never persisted. An absolute `sshKeyPath` is the other persisted, non-secret field (never key material or a passphrase). A relative `sshKeyPath` is a 400. Both are recorded on the pack's imported source and, when resources are imported, on each resource's origin sidecar. Literal and piped tokens persist nothing.

Omit `auth` entirely on a repository already imported with a reference or an ssh key path and that stored auth is resolved automatically, including wiring-only packs and rules, which is how an update previews a private pack with no user input. Sending an empty object (`"auth": {}`) is an explicit request to use no credentials and suppresses the stored record.

`POST /api/packs/{name}/apply` takes no `auth`: it projects already-imported material and never clones.

**The ssh-agent case.** An SSH URL with no reachable agent returns `422` with a structured body rather than a generic failure, because it is fixable by the caller and a token cannot fix it:

```json
{
  "error": "Pack preview failed: ssh agent not available: SSH_AUTH_SOCK is unset in this gridctl process...",
  "code": "ssh_agent_unavailable",
  "httpsEquivalent": "https://github.com/acme/team-pack"
}
```

`httpsEquivalent` is the server's rewrite of the SSH URL and is present only when the input was SSH-form. Clients should branch on `code`, not on the message. The daemon inherits `SSH_AUTH_SOCK` only from the shell that started it, so a browser-driven import cannot rely on the agent in the user's terminal; see [troubleshooting](troubleshooting.md#ssh-agent-not-available).

#### `POST /api/packs/{name}/apply`

Projects one pack. Apply is additive and never transactional: each resource succeeds or skips independently, and the response reports every outcome. There is no `port` field. A carried stack is not deployed: the launcher is nil on this interface.

**Auth:** Yes

| Field | Type | Description |
|---|---|---|
| `clients` | []string | Restrict wiring to these client slugs (the CLI's `--clients`) |
| `force` | bool | Overwrite drifted or foreign resources after backup (`--force`) |
| `dry_run` | bool | Report what would change without writing (`--dry-run`) |

An empty or absent body is a plain apply. **Response:** the apply document: `applied`, `total`, and per-resource `rows` (kind, name, client, action, detail, remediation). A carried stack is the first row. Over REST its action is `skipped-unavailable`, detail `stack deploy is not available over this interface`, remediation `run 'gridctl pack apply <name>' from the CLI`. The wiring row is `skipped-unavailable` with detail `pack stack is not running` and remediation `resolve the stack row above, then re-run 'gridctl pack apply <name>'`. Drifted resources are skipped with a remediation hint unless forced; resources tagged by a different pack are refused with the owning pack named. `pack apply` adds one hook row per hook and client, including `skipped-unsupported` for detected clients without a hook target and `skipped-unexpressible` for a hook a target's dialect cannot carry. Those rows are counted in `applied`/`total`. Over the CLI they do not by themselves make the command exit 1. REST apply returns the same hook rows.

**Errors:** `404` - Pack not imported; `409` - Name collision; `422` - the recorded `requires.gridctl` is unsatisfied or invalid, and nothing is projected, including when `dry_run` is set. The body is `{"error":"..."}` with the same pack message as add. A pack imported before the field existed has no recorded floor and is not checked. A pack record imported as a booster by an earlier release is also `422` and projects nothing: `pack '<name>' extends '<base>': pack boosters were removed in v1.0.0-rc.11; run 'gridctl pack remove <name>' and move the fragment's servers into a stack file`. Applying a base that such a record still extends reports the stack row as `error` with remediation `gridctl pack remove <booster>` for each, then `gridctl pack apply <base>`.

#### `DELETE /api/packs/{name}`

Cascade removal in dependency order: the stack step first when a stack record exists, then pack-tagged projections are unsynced, pack-tagged wiring records removed through the ownership manager, then registry entries (including hook directories, sidecars, and hook pin records) and the pack record. Skill pin records are reset in each stack file that holds the skill. The skill row detail is `registry entry removed, pin reset (<stacks>)` when a pin was reset (stack names sorted and joined with `, `), or `registry entry removed` when it was not. `dry_run` previews `would reset pin (<stacks>)` for pin files that hold the skill, including a stack the real delete would leave in place, and writes nothing. A pin-directory listing error is logged and does not fail the preview. The approvals log is left in place. A pin-reset problem does not fail the removal. A stack whose daemon is running elsewhere is left in place; the log names `gridctl skill pins reset <name> --stack <stack>`. A stack whose state file or pin file cannot be read is left in place. `pack remove` unsyncs hook projections first and leaves user groups in place. REST delete does the same unsync before it removes registry hook directories, sidecars, and pin records. A hook whose unsync rows are not all `removed` or `already-gone` is kept, listed in `kept`, and reported with the same refusal as `gridctl skill remove --kind hook`. `force` clears that hook's drift only. `dry_run` reports that keep instead of `would-remove`. A drifted projection is still kept unless `force` is set. `?dry_run=1` returns the cascade preview without executing; `?force=1` removes hand-edited projections and a locally modified rule. It does not remove a hook whose unsync did not retire, or an unreadable rule. A partial removal trims the pack record to the kept resources rather than deleting it, so the response's `kept` list is the truth about what remains. Rule fragment projections still retract by pack tag. The store file of every rule the pack record lists is removed whether or not a projection existed. A locally modified rule, including one with no recorded provenance, is kept (`skipped-drift`, listed in `kept` as `rule/<name>`) unless `force` is set. An unreadable rule is kept with an `error` row the same way, including when `force` is set. `dry_run` reports those keeps. A kept rule leaves the pack record in place. A compiled client document is refreshed by the next `gridctl ctx sync`. If that removal leaves the fragment store empty, that sync reports that no fragments exist and leaves the compiled document in place.

This release cannot stop a daemon. If a pack-owned daemon is running, a real delete returns a first `stack` row of `skipped-unavailable` with detail `stack deploy is not available over this interface` and remediation `gridctl destroy <name>`, and leaves that daemon, `~/.gridctl/packs/<name>/`, and the pack record in place so `gridctl pack remove` can finish the job. `?dry_run=1` still reports `would-remove` and a stop for that daemon; the preview does not mean REST can perform the stop. A same-named daemon running from another path is not stopped. A real delete gets no stack row for it and still removes the pack checkout. `?dry_run=1` reports `would-remove` for that checkout and says the daemon is left running. When nothing is running, delete removes the checkout. Stop the daemon with `gridctl pack remove` before deleting the pack here. Deleting a pack record imported as a booster by an earlier release never stops or restarts a daemon: the stack row is `removed`, and when its base daemon still runs the composed stack, the remediation is `gridctl pack apply <base>`.

**Auth:** Yes

**Errors:** `404` - Pack not imported; `409` - Name collision.

---

### MCP Protocol

The gateway speaks two protocol generations concurrently on `/mcp`, classified
per request:

- **Handshake generation** (`2025-11-25`, `2025-06-18`, `2025-03-26`,
  `2024-11-05`): the version is negotiated at `initialize` (a supported
  requested version is echoed back; any other value receives a successful
  response carrying the latest supported handshake version, and the client
  decides whether to disconnect), and a `Mcp-Session-Id` session carries
  identity. Post-initialize requests may send the `MCP-Protocol-Version`
  header; an absent header is accepted (the session-negotiated version
  applies), while an unsupported value is rejected with `400 Bad Request`
  naming the supported set. Malformed `initialize` params return a JSON-RPC
  `InvalidParams` error.
- **Stateless generation** (`2026-07-28`): no handshake and no sessions.
  Every request carries `_meta` with `io.modelcontextprotocol/protocolVersion`
  and `io.modelcontextprotocol/clientCapabilities` (`clientInfo` is optional),
  plus a matching `MCP-Protocol-Version` header and an `Mcp-Method` header
  mirroring the body method. `Mcp-Name` mirrors `params.name` for `tools/call`
  and `prompts/get`, `params.uri` for `resources/read`, and `params.taskId`
  for `tasks/get`, `tasks/update`, and `tasks/cancel` (plain or base64-sentinel
  encoded). Other methods, including `resources/directory/read`, do not
  require `Mcp-Name`. Identity derives per
  request from the verified OAuth claim, or in other modes from `_meta`
  `clientInfo`, the `client` query parameter, or the `X-Gridctl-Client-Id`
  header. Rejections are typed at HTTP 400: missing or
  incomplete `_meta` is `-32602`, a header/body mismatch is `-32020`
  (HeaderMismatch), and an unsupported version is `-32022`
  (UnsupportedProtocolVersion) carrying the supported set. Unknown or removed
  methods (`ping`, `logging/setLevel`, `initialize`) return HTTP 404 with
  `-32601`, and results carry `resultType` plus `ttlMs`/`cacheScope` cache
  metadata on list and read responses. List `cacheScope` follows two rules,
  one for `tools/list` and `server/discover` and one for prompt and resource
  lists. An authenticated caller with no `clients:` block on `/mcp` still
  receives `public` when every contributor is public and the method's rule
  does not force `private`.

#### `POST /mcp`

Registry Skills over MCP uses `io.modelcontextprotocol/skills` with
`directoryRead: true` in `capabilities.extensions` on `server/discover`, and
on `initialize` only for clients that declare the extension. An unavailable
registry or a handshake session without that declaration receives `-32601`
for `skills/list`, `skills/get`, and `resources/directory/read`. File reads
remain available without extension negotiation.

Each skill entry contains `uri`, `frontmatter` parsed from the served canonical
`SKILL.md` (without `state`), and `resources`: a sorted manifest of `{uri,
digest, size}` with `SKILL.md` first, or `"dynamic"` above 512 files or
16,777,216 bytes. Digests use `sha256:<hex>` and sizes count raw bytes. Dynamic
skills remain readable; hosts may decline them. `resources/list` includes
both legacy and new document URIs. Nested skills use independent roots and
are absent from parent manifests; see [Skills](skills.md#how-skills-reach-the-model).

Stateless skills results and registry file reads carry `resultType: "complete"`,
`ttlMs: 60000`, and `cacheScope: "private"`; handshake results omit these fields.
For example, loading one skill into the registry makes the stateless `tools/list` and
`server/discover` responses private with `ttlMs: 0` under the separate fleet
rule, even if policy hides that skill. The 60-second hint applies to the
registry responses above.

There is no pagination. Non-empty skills/directory cursors return `-32602
invalid cursor`. Missing, inactive, denied, and malformed skill/directory
URIs return `-32602` with `data.uri` on both generations. `skills/get` reports
`No skill is served at <uri>`. File-read misses retain `-32002` on handshake
and `-32602` on stateless, with `data.uri`. Directory URIs have no trailing
slash. All these methods use the global skill exposure policy, including on
group endpoints. Policy is applied before a skill is hashed, so a denied skill
costs no manifest I/O. `skills/list` omits a skill whose manifest cannot be
built and still returns the other visible skills. `skills/get`,
`resources/directory/read`, and `resources/read` for the omitted skill return
the underlying error.
`GET /api/status` adds optional `extensions` listing declared
extension identifiers.

`skills/list` returns entries under `skills`; `skills/get` returns one under
`skill`. Directory results use `resources`, with direct children sorted by
`name`: files have `uri`, `name`, and `mimeType`; directories use
`mimeType: "inode/directory"`. The `SKILL.md` child's name and description
come from frontmatter. A file URI or a directory with no served children is
not a readable directory.

OAuth handshake sessions retain the raw principal that initialized them. A
different verified principal on POST, GET, or DELETE receives HTTP 404 with
body `session expired\n`, leaving the original session untouched. Declared
client labels do not change this identity. Token validation is per request;
an already-open SSE stream is not closed at token expiry.

JSON-RPC 2.0 endpoint for MCP protocol operations.

**Auth:** Yes

**Supported methods:**

| Method | Description |
|--------|-------------|
| `initialize` | Initialize MCP session (handshake generation only) |
| `server/discover` | Server identity, versions, and capabilities (stateless generation) |
| `tools/list` | List available tools |
| `tools/call` | Call a tool (stateless generation adds MRTR relay: `input_required` results, `requestState`, `inputResponses`). Result keys the gateway does not model are relayed (see below) |
| `prompts/list` | List registry skills, then downstream prompts named `<server>__<prompt>` |
| `skills/list` | List active registry skills allowed by the global policy, with frontmatter and manifests; rejects non-empty cursors |
| `skills/get` | Refresh one entry by its exact `skill://registry/<name>/SKILL.md` URI |
| `resources/directory/read` | List direct children of `skill://registry/<name>` or a supporting directory, without a trailing slash; rejects non-empty cursors |
| `prompts/get` | Get a registry skill or a prefixed downstream prompt. Downstream messages are relayed verbatim |
| `resources/list` | List paired registry `skills://registry/<name>` and `skill://registry/<name>/SKILL.md` entries, then downstream resources with unchanged URIs |
| `resources/read` | Read a registry skill or a downstream resource. URIs are not rewritten. Handshake not-found is `-32002` with `data.uri`; stateless not-found is `-32602` with `data.uri` |
| `resources/read` (`skill://registry/`) | Read canonical `SKILL.md` or a manifest supporting file; UTF-8 without NUL uses `text`, other bytes use base64 `blob` |
| `resources/templates/list` | List downstream resource templates. The registry contributes none |
| `tasks/get`, `tasks/update`, `tasks/cancel` | Tasks-extension proxy (stateless generation only) on `/mcp` and group endpoints, when exactly one stateless server visible to the caller declares the extension. The caller's Tasks declaration is carried when that server has one replica. With more than one replica it is stripped, and a compliant server answers with `-32021`. A caller who cannot see the server gets the same HTTP 200 `-32602` as when none exists. The result is relayed as sent and is not truncated, converted, metered, or recorded as a run |
| `subscriptions/listen` | Stateless long-lived notification stream (see below) |
| `ping` | Connectivity check (handshake generation only) |
| `notifications/initialized` | Client initialization notification (handshake generation only) |

List tools without opening a session using the stateless protocol:

```bash
curl -X POST -H "Authorization: Bearer $TOKEN" http://localhost:8180/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -H 'MCP-Protocol-Version: 2026-07-28' \
  -H 'Mcp-Method: tools/list' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

**Example response:** `ttlMs` and `cacheScope` depend on the downstream servers and request scope. This example includes a handshake server.

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "resultType": "complete",
    "ttlMs": 0,
    "cacheScope": "private",
    "tools": [
      {
        "name": "github__get_file_contents",
        "title": "github__get_file_contents",
        "description": "Get file contents from a repository",
        "inputSchema": {
          "type": "object",
          "properties": {
            "owner": {"type": "string"},
            "repo": {"type": "string"},
            "path": {"type": "string"}
          },
          "required": ["owner", "repo", "path"]
        }
      }
    ]
  }
}
```

Tool names are namespaced as `{server}__{tool}` to prevent collisions. When this list returns downstream tools, each definition forwards `_meta`, `icons`, `execution`, and unknown annotation keys. `title` is the prefixed name when the downstream title is empty or equal to the bare tool name, and the downstream title otherwise. A group rename updates `title` only when it equals the aggregated name. `tools/list` returns servers in ascending name order and, within a server, tools in the order that server listed them. The order is identical across consecutive requests, across sessions, on `/groups/{name}/mcp`, and across gateway restarts when the downstream order is unchanged. Client-profile filtering, group projection, and `tools:` whitelist edits remove or rename entries but do not reorder the remaining ones. A server held for schema-pin approval (`gateway.security.schema_pinning.action: block`) is omitted from this list on `/mcp` and group endpoints, from code-mode `search`, and from deferred `search_tools` and the `always_expose` set. `action: warn` does not omit it. A direct call to a held server is still refused. `GET /api/tools`, `GET /api/tools/catalog`, and `/api/groups` still include it. Code mode replaces this list with the `search` and `execute` meta-tools. When code mode is on, `tools/list` is those two meta-tools, and the ordering rule applies to what `search` returns: matches stay in the aggregated order. `search` still returns only `name`, `description`, and `inputSchema`. Deferred discovery (`gateway.tool_discovery.mode: deferred`, or `?discovery=deferred`) returns `search_tools`, `call_tool`, and the pinned set. With code mode also on, the list is `search`, `execute`, then that deferred projection. `search_tools` returns full tool definitions, unlike code-mode `search`. Direct calls by canonical name remain allowed. On the stateless path, cache metadata for `tools/list` and `server/discover` folds every registered server, so a server that is not on the stateless generation, or that reported no `ttlMs`, gives `ttlMs` 0 and `private` even when it lists no tools. `cacheScope` is `public` only when every server declares public and none of these hold: a group endpoint, a configured `clients:` block, code mode, deferred discovery, or a `discovery` override on the request. `ttlMs` is unchanged by those conditions.

`prompts/list` and `resources/list` list registry entries first in name order, then downstream entries by server name, each server's entries in the server's own order. `resources/templates/list` is downstream only (the registry contributes none), by server name, each server's entries in its own order. Downstream prompts and resources come only from servers that declare the capability. A server held for schema-pin approval is omitted, and `prompts/get` and `resources/read` for it are rejected the same way as an out-of-scope name. OpenAPI servers contribute none. An upstream `cursor` is ignored and no `nextCursor` is emitted. Downstream lists are drained up to 64 pages per server; hitting the bound logs a warning and returns what was collected. When two servers publish the same URI, or the same `uriTemplate`, the alphabetically first is listed and served. The other is omitted and `resourceCollisions` increments. Different templates that match one URI resolve to the first server by name at read time. Exact URIs win over a `ui://` index taken from tool `_meta.ui.resourceUri` and the deprecated `_meta["ui/resourceUri"]`, which wins over template matches. A resource list that fails or exceeds the 10-second deadline is skipped. Other servers are still returned, and `resourceListError` is `timeout`, `canceled`, `rpc`, or `transport`. That field does not record `prompts/list` failures, and an upstream disconnect is not stored as a server fault. A read that misses the index refreshes both resource lists concurrently under one 10-second deadline.

On the stateless path, these list results use `resultType: "complete"`. `ttlMs` is the minimum across contributing lists. The registry, when it contributed entries, counts as 60000 and private. A handshake-era contributor, or one that omitted `ttlMs`, pins the aggregate to 0. Servers that contributed no entries do not participate, so a handshake-era tool-only server does not change these values. `cacheScope` is `public` only when every contributor is public. It is also `private` on a group endpoint or when a `clients:` block is configured, and `ttlMs` is unchanged by those conditions. With no downstream contributors the result is `ttlMs` 60000 and `private`. A stateless read passes through the downstream `ttlMs`, `cacheScope`, and `resultType`, except that a result with `resultType: "input_required"` whose input requests need a client capability the request did not declare is refused with HTTP 400 and `-32021`, as on `tools/call`. A handshake client that receives `input_required` gets an internal error naming MRTR, using the same pattern as `tools/call`, with the noun matching the method (`prompt` or `resource`). Downstream JSON-RPC errors pass through with their original code. Timeouts and transport errors return `-32603` and name the server, not payload bytes. Unknown or out-of-scope prompt names keep the existing unknown-skill error.

`resources/subscribe` and `resources/unsubscribe` stay unsupported (`-32601`). Handshake-era `initialize` on `/mcp` and `/groups/{name}/mcp` advertises `tools.listChanged` and does not advertise prompt or resource `listChanged`, because the GET stream emits only tool events. The stateless `server/discover` result advertises `tools.listChanged`, and advertises prompt and resource `listChanged` whenever those capabilities are advertised at all. `resources.subscribe` stays false on both generations. The gateway advertises `prompts` and `resources` when the registry is present or any downstream declares them. `limits:` and run recording cover `tools/call` only. `instructions` on handshake `initialize` and stateless `server/discover` follow the effective discovery mode of that session or request. A stateless client that skips `server/discover` should pass the same `discovery` value on `tools/list`, `tools/call`, and `subscriptions/listen`.

#### `subscriptions/listen`

Stateless clients open a long-lived notification stream with `POST /mcp` or `POST /groups/{name}/mcp`. The request uses the same `_meta`, `MCP-Protocol-Version`, and `Mcp-Method` checks as every other stateless method. A notification (no `id`) is acknowledged with HTTP 202. `params.notifications` is required and must be an object; otherwise the response is HTTP 200 with `-32602` and `params.notifications must be an object`.

The response is `text/event-stream` with `Cache-Control: no-cache`. Headers are flushed before the first event. Every event, including the acknowledgement and the final result, is an SSE `message` event. The first event is `notifications/subscriptions/acknowledged`. Its `params.notifications` is the honored subset, and `params._meta["io.modelcontextprotocol/subscriptionId"]` is the listen request id as sent (number or string, not re-encoded). The gateway honors `toolsListChanged`, `promptsListChanged`, and `resourcesListChanged` only when the client requested that kind and the stateless advertisement has the matching `listChanged` flag. `resourceSubscriptions` is accepted and never honored. If nothing is honored, the acknowledgement is still sent and is followed immediately by the final result, then the stream closes.

While the stream is open, the server writes a `: keepalive` comment every 30 seconds and one `message` event per delivered notification. Each notification is `notifications/tools/list_changed`, `notifications/prompts/list_changed`, or `notifications/resources/list_changed`, with no params other than `_meta["io.modelcontextprotocol/subscriptionId"]`. Delivery is coalesced with the same timing as the handshake GET stream (250 ms quiet, 2 second maximum latency). A burst produces at most one event per kind per subscriber. Nothing is replayed. Open the stream before the first list if you need the change that follows that list. Tool events use the subscriber's effective discovery mode: a deferred subscriber is notified when the pinned set or the stack mode changes, and not when the catalog changes without touching that set. A full-mode subscriber under code mode is skipped. The stream keeps the `discovery` value it opened with.

Tool events use the same visible-list fingerprint as the handshake path, including client profile, group, a schema-pin hold, and code-mode suppression. Prompt and resource events are sent when the changed server is the registry, or when that server is visible to the subscriber's identity and group. Unregister decides group membership from the server's tool names before it leaves the router, so a group that could see it still gets the event. Triggers are registry refresh, skill-policy changes, registration and unregistration of a server that declares prompts or resources, a schema-pin hold flip on a server that declares prompts or resources, a downstream list-changed notification, and a resource reindex after a missed event.

At most 16 streams may be open per access identity, and 256 overall. A request over either limit is HTTP 200 with `-32603` and `listen stream limit exceeded: 16 per client` or `listen stream limit exceeded: 256 overall`. Closing a stream frees its slot. Client disconnect ends the stream with no final result. Gateway shutdown writes the final JSON-RPC result (`resultType: "complete"`, the same subscription id in `_meta`) and then closes. Listen streams are not sessions and do not appear in `/api/sessions`.

The gateway opens one downstream `subscriptions/listen` stream per registered stateless HTTP server that declares `tools.listChanged`, `prompts.listChanged`, or `resources.listChanged`, requesting only those declared kinds. An SSE URL reaches that path only when `protocol_generation` is pinned to `stateless`; it is the same HTTP client. Handshake-era servers keep POST-response-stream handling. A server that declares none of the three capabilities gets no stream. A registration blocked by schema pins stays registered and opens no stream. Approve and reset open the stream when they release the hold. A clean verification on reconnect or replica recovery releases the hold and does not open the stream that registration skipped. Stream loss reconnects with backoff (1 second, doubling, 30 second cap, jitter). An acknowledged stream resets that delay to 1 second; only a connect that never reaches the acknowledgement counts as a failure. Every successful connect refreshes that server's tools. A later connect also reindexes resources when that kind was requested, so a missed resource event is not silent. The first connect does not send a second resource notification; registration already did. Untagged or foreign-tagged notifications on the downstream stream are ignored. `subscriptionStream` reports the state; see the [server status fields](#get-apistatus).

#### Downstream response limits

For container stdio and local processes, the gateway limits each stdout line to 1 MiB (1,048,576 bytes, including the JSON-RPC envelope and terminating LF but excluding container framing) before it checks the 16 MiB tool-result limit.

For every MCP method over HTTP or SSE, the gateway reads up to 16 MiB plus 64 KiB per JSON response or SSE event after decompression. This includes the JSON-RPC envelope and SSE framing. An oversized JSON `Content-Length` triggers refusal before decoding. The SSE limit resets at each blank line, so a stream can carry any number of smaller events. An oversized `subscriptions/listen` event ends the stream before or after acknowledgement. The gateway logs `listen event too large` with the server and byte limit and reconnects with the backoff described above.

For non-200 errors, the gateway reads only the first 64 KiB of the body (4 KiB for `subscriptions/listen`). A longer error body is truncated rather than treated as an oversized message.

#### `tools/call`

`tools/call` responses use `Cache-Control: no-store` in both generations.

If the downstream server returns a JSON-RPC `error` for `tools/call`, gridctl
returns `result.isError: true` on both MCP generations. The original code and
`data` are no longer available as structured error fields. See
[G05 and retry guidance](troubleshooting.md#what-the-gateway-changes-on-purpose).

A `tools/call` result is relayed with the downstream server's bytes. Top-level keys the gateway does not model, and the number and string literals inside them, reach the client unchanged on both generations and through deferred `call_tool`. Truncation, output conversion, the MRTR `requestState` envelope, and the synthesized `resultType: "complete"` on the stateless edge replace only the top-level keys they change. A result with a duplicate top-level key, a top-level key that differs from a modeled key (`content`, `isError`, `structuredContent`, `_meta`, `resultType`, `inputRequests`, `requestState`) only by case, or a duplicate key inside a content block is re-encoded from the gateway's decoded view instead. A result larger than 16 MiB is refused with an `isError` result that names the limit. No part of the result is relayed. On HTTP and SSE, the refusal includes the result size only if the result and its framing fit within 16 MiB plus 64 KiB. The stateless edge does not add `ttlMs` or `cacheScope` to a `tools/call` result. A result whose `resultType` is not `complete` or `input_required` passes through on the stateless edge after the same gates as any other call. On the handshake edge, any `resultType` other than absent or `complete` is replaced with an `isError` result that says the session's protocol generation cannot relay it. The REST and CLI envelope (`POST /api/tools/call`) embeds the decoded result, omits unknown top-level keys, and rounds an integer above 2^53 inside the result `_meta`.

A `tools/call` request's `_meta` reaches the server on both generations except for `progressToken` and six gateway-owned keys: `io.modelcontextprotocol/protocolVersion`, `io.modelcontextprotocol/clientInfo`, `io.modelcontextprotocol/clientCapabilities`, `traceparent`, `tracestate`, and `baggage`. The gateway removes all seven top-level `_meta` keys case-insensitively on every relayed request (`tools/call`, `prompts/get`, `resources/read`, and the task methods). It withholds `progressToken` without replacement because it does not relay `notifications/progress`. It leaves fields named `progressToken` inside vendor objects and `arguments` untouched. If filtering empties `_meta`, the gateway drops it before adding its own protocol keys for stateless servers and trace keys for sampled spans.

Only the member spelled exactly `_meta` is carried; a case variant such as `_META` is removed. A `_meta` that is not a JSON object is dropped and the call proceeds. Deferred `call_tool` carries the outer call's `_meta` under the same rules. Code-mode inner calls carry none. Number literals in `arguments` reach the server as written, including integers above 2^53 and literals outside the `float64` range; key order and duplicate keys inside `arguments` are not preserved. The only other params sent downstream are `name`, `arguments`, and the MRTR fields. See [What the gateway changes on purpose](troubleshooting.md#what-the-gateway-changes-on-purpose).

A `tools/call` that returns a task (`resultType: "task"`) the gateway did not negotiate for the caller becomes an `isError` result. The text says the server started a task this caller cannot poll through the gateway and that the operation may still be running. The gateway does not cancel the task and keeps no record of it. The run is recorded as `transport_error` with completion `unknown`. Tasks is negotiated only when the caller declared the extension and the target is the caller's single visible, single-replica Tasks server, and never for a code-mode inner call.

Stateless `tasks/get`, `tasks/update`, and `tasks/cancel` relay only when
exactly one declaring server is visible to the caller. A hidden server is
skipped before that count, so a caller who can see exactly one of several
is routed to it. Refusal is HTTP 200 and `-32602`, and nothing is sent
downstream. The message is `no connected server declares the io.modelcontextprotocol/tasks extension`
when the caller sees none, or `multiple servers declare the io.modelcontextprotocol/tasks extension; task handles cannot be routed without gateway-side task state, which gridctl does not keep`
when the caller sees more than one. These messages do not depend on replica
counts. `server/discover` declares `io.modelcontextprotocol/tasks` (value
`{}`) only to a caller who can see exactly one declaring server, and only
when that server has one replica. A scoped caller's `server/discover` result
is `cacheScope: private`. The caller's Tasks declaration is carried on
`tools/call`, these task methods, `prompts/get`, `resources/read`, and list
fan-outs only to that server. Every other stateless downstream request has
the extension removed, and the server's `strippedClientCapabilities` lists
`extensions/io.modelcontextprotocol/tasks`. `subscriptions/listen` never
carries it, and task status notifications are not relayed. The `extensions`
field on [`GET /api/status`](#get-apistatus) lists Tasks whenever a
connected stateless server declares it, which is not a per-caller promise.
Client profiles and groups are the [same server-level rules](config-schema.md#clients-per-client-access-scoping)
as prompts and resources.

The streamable HTTP transport also serves two other verbs on `/mcp`, for the
handshake generation only (a request declaring the stateless generation
receives `405 Method Not Allowed`; that generation has no sessions and no
GET stream, and delivers list changes on `subscriptions/listen`):

#### `GET /mcp`

Opens a server-to-client SSE stream for the session identified by the
`Mcp-Session-Id` header. Response headers are sent immediately. Clients
may send `Last-Event-ID` to resume a disconnected stream.

Handshake sessions receive `notifications/tools/list_changed` on this
stream when that session's visible tool list changes. A group session
receives the same event on `GET /groups/{name}/mcp`. The SSE event type
is `message`. The data is `{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`,
with no `id` and no `params`. Visible means the list `tools/list` would
return for that session after client-profile, group, and schema-pin-hold filtering. A
change the session cannot see produces no event. A full-mode session
under code mode produces none. A deferred session is fingerprinted from
its effective mode, including when code mode is also on. Triggers are coalesced: a 250 ms quiet window, and at least one
flush every 2 seconds while triggers continue. A session with no open
stream gets nothing at the time of the change; the event is stored and
replayed if the client reconnects with `Last-Event-ID`. Autoscaler cold
start and scale-up are not triggers. Drift those introduce is reported
on the next trigger from any other source.

Downstream handshake servers are honored when stdio, a local process, or
an HTTP or SSE POST response stream carries the same notification.
Servers that omit `tools.listChanged` are still honored. The gateway does
not open a standalone GET listener to HTTP servers, so a notification
that arrives only on a downstream GET stream is not seen. Each server is
refreshed at most once per 500 ms. A server that keeps emitting the
notification postpones that refresh until the emissions stop. Each
replica refresh is bounded at 10 seconds. Schema pin verification runs before
the upstream notification, so a block-mode hold is in place before clients are
told to re-list, and that list omits the held server.

**Auth:** Yes

#### `DELETE /mcp`

Terminates the session identified by the `Mcp-Session-Id` header.

**Auth:** Yes

#### `GET /sse` (legacy compatibility)

Compatibility shim for clients that still probe the retired SSE transport.
Emits a single `endpoint` event directing the client to the streamable
endpoint, then closes; there are no sessions and no keepalives:

```
event: endpoint
data: POST /mcp
```

**Auth:** Yes

Normal completion is not shutdown notification. The browser does not consume `/sse`. Status polling is the disconnect signal.

#### `POST /message` (retired)

Always returns `410 Gone` with a message pointing at `POST /mcp`. The
session-based SSE message endpoint was retired with the legacy transport.

**Auth:** Yes

---

### Static Files (Web UI)

#### `GET /`

Serves the embedded web UI. Unmatched paths fall back to `index.html` for SPA routing, but paths within protected namespaces still pass through authentication first. A missing file under `/assets/` returns 404 with `Cache-Control: no-store` instead of falling back. Static assets are served with appropriate content types. `index.html` is served with `Cache-Control: no-cache`, and existing files under `/assets/` (named by content hash) with `Cache-Control: public, max-age=31536000, immutable`.

**Auth:** No (UI shell, assets, and deep links outside protected namespaces)

---

## Error Responses

REST handlers generally return errors as JSON:

```json
{"error": "error message"}
```

`POST /api/tools/call` and `GET /api/tools/discover` use a dedicated versioned envelope instead: `schema_version`, typed `outcome`, `result: null`, and `error: {"code","message"}`. Do not parse those routes as the legacy string-valued `error` shape.

HTTP middleware and routing errors can be plain text, including `401 Unauthorized` from gateway authentication and `403 Forbidden` from Host or MCP Origin checks.

**Status codes:**

| Code | Meaning |
|------|---------|
| `200` | Success. For `/api/tools/call`, also a valid dispatch whose typed outcome is a denial or tool error |
| `201` | Resource created |
| `204` | Success, no content |
| `400` | Invalid input or request |
| `401` | Missing or invalid authentication |
| `403` | Host, MCP Origin, OAuth required scope, or endpoint-specific access check rejected the request |
| `404` | Resource not found, including exact live-tool lookup of an unknown or hidden target |
| `405` | HTTP method not allowed |
| `409` | Resource conflict (e.g., duplicate name), or `restart_required` for gateway security changes or a restart-only gateway field |
| `410` | Retired endpoint: [variable store aliases](#migrating-from-apivault) or `POST /message` |
| `413` | Request body exceeds the `/api/tools/call` 2 MiB envelope |
| `415` | Unsupported content type on `/api/tools/call` (must be `application/json`) |
| `422` | Well-formed request whose content cannot be processed (an unknown server or tool in a scope, a confirm token, a PyPI project, a pack requirement, or a proposal diff that does not apply) |
| `423` | Vault is locked |
| `503` | Service unavailable (OAuth verification unavailable, runtime not configured, reload or initialization handler unavailable, or tools call/discover with no gateway) |

## CORS

The gateway sets CORS headers based on `gateway.allowed_origins`:

```
Access-Control-Allow-Origin: {origin}
Access-Control-Allow-Methods: GET, POST, PUT, DELETE, OPTIONS
Access-Control-Allow-Headers: Content-Type, Authorization
Vary: Origin
```

Operational `OPTIONS` requests return `200 OK` without authentication and never dispatch an operation. CORS response headers are present only when the request supplies an allowed Origin; a custom `gateway.auth.header` is also included in `Access-Control-Allow-Headers`. Preflight success does not authenticate the subsequent request. An unlisted Origin on `/mcp`, `/api/*`, and other operational routes receives no `Access-Control-Allow-Origin`. OAuth metadata preflight also requires an accepted Host.

### Public discovery routes

OAuth mode also exposes the [RFC 9728 metadata routes](#oauth-protected-resource-metadata).
Those accept GET and OPTIONS with wildcard CORS and Host checks, including
preflight. The card and catalog rules below are separate.

These GET routes are enumerated, unauthenticated, and not configurable from the stack file. They carry no credential, session, or user data. Host checks still apply. With an `Origin` header they answer `Access-Control-Allow-Origin: *`, `Access-Control-Allow-Methods: GET`, `Access-Control-Allow-Headers: Content-Type, If-None-Match`, and `Access-Control-Expose-Headers: ETag`, regardless of `gateway.allowed_origins`. `OPTIONS` returns 200 and does not dispatch. Other methods return 405. Responses use `Cache-Control: public, max-age=3600` and a strong ETag. A matching `If-None-Match` returns 304. Card responses use `Content-Type: application/mcp-server-card+json`. The catalog uses `Content-Type: application/ai-catalog+json`.

SEP-2127 is Final. The extension repository's discovery notes and the AI Catalog specification are drafts. The vendored schema commit named in `pkg/servercard/testdata/NOTICE.md` is the contract.

| Route | Purpose | Owner |
|-------|---------|-------|
| `GET /mcp/server-card` | SEP-2127 Server Card for this gateway | `internal/api` card handlers, `pkg/servercard` |
| `GET /groups/{name}/mcp/server-card` | SEP-2127 Server Card for one configured tool group. Unknown groups return 404 | `internal/api` card handlers, `pkg/servercard` |
| `GET /.well-known/ai-catalog.json` | AI Catalog (`specVersion` 1.0) pointing at those cards | `internal/api` card handlers, `pkg/servercard` |

Each card includes `$schema`, a sanitized `name` (`io.gridctl/<segment>`, or `io.gridctl/<segment>.<group>`), `title`, `description`, and `version`. Group cards set `_meta["io.gridctl/group"]`. No card lists tools, prompts, resources, capabilities, or a credential value. `supportedProtocolVersions` matches `server/discover`.

The advertised origin is `gateway.public_url` when set. Otherwise it is the request Host when the request arrived on loopback and the Host is loopback, or when the Host matches `gateway.allowed_hosts`. Scheme for those Host cases is `https` when the request is TLS, or when the Host is in `gateway.allowed_hosts` and `X-Forwarded-Proto` is `https`; otherwise `http`. `X-Forwarded-Proto` is ignored unless the Host matched `gateway.allowed_hosts`. If none of those origins apply, the card omits `remotes` and the catalog serves `"entries": []`. The body does not use the hardcoded localhost gateway address. A request-derived body sets `Vary: Host`. A non-loopback start with `public_url` unset logs one warning that the card advertises an endpoint only for Hosts in `gateway.allowed_hosts`. Stackless mode serves the default card only.

When an origin exists, a catalog entry's `identifier` is `urn:air:<hostname without port>:mcp:<segment>` (a group uses `<segment>.<group>`), `type` is `application/mcp-server-card+json`, and `url` is the absolute card URL. A path prefix on `gateway.public_url` is included in that URL.

When shared-credential auth is configured, `remotes[].headers` names a placeholder and a `variables` entry. Bearer uses `Authorization: Bearer {token}`. API-key auth uses the configured header, or `Authorization` when `gateway.auth.header` is empty, with value `{key}` and no Bearer prefix. The token value is never emitted. OAuth mode adds no card credential placeholder; hosts discover authorization through the Bearer challenge and RFC 9728 metadata.

Consuming a foreign card is [`POST /api/servers/card`](#post-apiserverscard). That route is protected, shares the probe limiter, and is not one of the public discovery documents above.
