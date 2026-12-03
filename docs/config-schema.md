# Configuration Reference

This document describes every field in the gridctl stack YAML configuration. An optional override file is a separate document; see [Override files](#override-files).

## Stack

The root configuration object.

```yaml
version: "1"
name: my-stack
extends: base-stack.yaml
gateway: ...
logging: ...
telemetry: ...
runs: ...
secrets: ...
variables: ...
network: ...
networks: ...
mcp-servers: ...
resources: ...
clients: ...
limits: ...
policy: ...
groups: ...
link: ...
skills: ...
model_preferences: ...
experimental: ...
requires: ...
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `version` | string | No | `"1"` | Configuration format version |
| `name` | string | **Yes** | - | Stack identifier. Used for container naming and network defaults |
| `extends` | string | No | - | Path to a parent stack file this stack composes on top of |
| `gateway` | object | No | - | Gateway-level settings (auth, CORS, code mode) |
| `logging` | object | No | - | Log file output with rotation (see [Logging](#logging)) |
| `telemetry` | object | No | - | Opt-in disk persistence for logs/metrics/traces (see [Telemetry Persistence](#telemetry-persistence)) |
| `runs` | object | No | - | Opt-in metadata-only persisted dispatch records (see [Run records](#run-records)) |
| `secrets` | object | No | - | Variable set references for automatic secret injection |
| `variables` | map | No | - | Value-free variable prerequisites (see [Variable declarations](#variable-declarations)) |
| `network` | object | No | See below | Single network configuration (simple mode) |
| `networks` | []object | No | - | Multiple network configurations (advanced mode) |
| `mcp-servers` | []object | No | - | MCP server definitions |
| `resources` | []object | No | - | Supporting container definitions (databases, caches, etc.) |
| `clients` | object | No | - | Per-client access scoping (see [Clients](#clients-per-client-access-scoping)) |
| `limits` | object | No | - | Rate limits enforced at dispatch (see [Limits](#limits-rate-limits)) |
| `groups` | map | No | - | Named tool bundles, each at its own endpoint (see [Groups](#groups-tool-bundles)) |
| `link` | []string\|object | No | - | LLM clients `gridctl apply` links to this gateway (see [Link](#link-declared-clients)) |
| `skills` | object | No | - | Global skill exposure policy: allow/deny name globs (see [Skills](#skills-exposure-policy)) |
| `model_preferences` | object | No | - | Model preference defaults and overrides for skill and agent projections (see [Model Preferences](#model-preferences)) |
| `experimental` | object | No | - | Feature flags for experimental behavior (see [Experimental](#experimental-feature-flags)) |
| `policy` | object | No | - | Per-tool call policy enforced at dispatch (see [Policy](#policy-per-tool-call-policy)). Distinct from `gridctl validate --policy` |
| `requires` | object | No | - | Semver floor for the running gridctl (see [Requires](#requires)) |

---

## Requires

Optional tool-version floor. Omitting the block, or leaving `gridctl` empty, means no constraint.

```yaml
requires:
  gridctl: ">=1.1.0"
```

`gridctl` is a semver constraint. `>=1.1.0` is the usual form. Comparisons are `=`, `!=`, `>`, `<`, `>=`, and `<=`. A comma joins AND clauses (`>=1.1.0, <2.0.0`). `||` joins OR clauses. `~` and `^` are accepted. A maximum is allowed and discouraged: a later release that still runs the stack would be refused. Pre-release versions are included, so `1.0.0-rc.2` satisfies `>=0.1.0` and does not satisfy `>=1.0.0`.

`gridctl validate` enforces the constraint in the file it reads. It does not resolve `extends`, matching the rest of validate. `gridctl apply`, a stack loaded into `gridctl serve`, and hot reload enforce the merged constraint. An unsatisfied floor is an error on `requires.gridctl`:

```text
requires.gridctl: stack requires gridctl >=1.1.0, running 1.0.0 (gridctl upgrade --version v1.1.0)
```

The upgrade hint is included when the constraint has no `||` and the highest `>=` clause satisfies the whole constraint. That version is the floor. A `||` constraint, or an AND whose other clauses exclude every `>=` clause, has no hint. A leading `v` on the running version is not shown. A string that does not parse is `must be a semver constraint (e.g. ">=1.1.0")`, including on a build that would otherwise skip enforcement. `gridctl validate` exits 1, and `--format json` carries `field: "requires.gridctl"` with `severity: "error"`. A saved file the running daemon does not satisfy is rejected on reload (`invalid_candidate`, HTTP 400). The loaded configuration keeps running.

A `dev` build, or any build whose version is empty or not a release, checks that the string parses and then skips enforcement. It logs `requires.gridctl not enforced: running version "<version>" is not a release` once per process. For a `dev` build, `<version>` is `dev`.

With `extends`, the parent constraint and the child constraint both apply on the load path (`apply`, `serve`, and reload). A child that omits `requires` still has to satisfy the parent. Two simple floors merge as the child constraint, then `, `, then the parent (`>=1.1.0, >=1.0.0`). When either side uses `||`, the merge is the OR of each child clause AND each parent clause (`>=1.0.0, >=1.5.0 || >=2.0.0, >=1.5.0`), so a version that satisfies only one side is refused. Export keeps the merged constraint. `gridctl validate` on the child file alone sees only the child's block.

A booster fragment cannot carry `requires`. Put the floor on the base pack's stack. The composed file keeps that floor. An override file cannot carry it either. The existing top-level allowlist refuses the key.

Releases before v1.0.0-rc.3 ignore `requires` (fail open) because they decode unknown keys silently, the same as a pack manifest. v1.0.0-rc.3 is the first release that enforces the floor and rejects unknown keys. Upgrade every gridctl that reads the stack to v1.0.0-rc.3 or later before adding the key. On a standalone install, `gridctl upgrade --rollback` checks the floor only for a retained target that advertises schemas and refuses the rollback when that target does not satisfy the floor (`--force` prints the refusal as a warning and continues). A target that advertises none, which includes every release before v1.0.0-rc.3, prints the compatibility-unknown warning and still rolls back. A release before v1.0.0-rc.3 then ignores the key. `gridctl upgrade --version`, Homebrew, and a manually installed archive do not check the floor. See [Rollback refused](troubleshooting.md#rollback-refused).

---

## Gateway

Optional gateway-level configuration for authentication, CORS, and code mode.

```yaml
gateway:
  bind: "0.0.0.0"
  allowed_origins:
    - "https://example.com"
  allowed_hosts:
    - "gridctl.internal"
  auth:
    type: bearer
    token: "${MY_TOKEN}"
  code_mode: "on"
  code_mode_timeout: 30
  output_format: toon
  tracing:
    export: otlp
    endpoint: http://localhost:4318
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `bind` | string | No | `127.0.0.1` | Address the HTTP listener binds. Loopback by default, so the API, web UI, and gateway are unreachable from other hosts and from containers. Set `0.0.0.0` to listen on every interface. The `--bind` and `--bind-all` flags override this. A non-loopback bind requires `auth` and an explicit `allowed_origins` list. gridctl refuses to start without them unless the insecure override is set |
| `insecure_allow_unauthenticated` | bool | No | `false` | Permit a non-loopback bind with no `auth`, or with no explicit origin allowlist. One override covers both refusals. Without it gridctl refuses to start in either combination. Exists as a config field as well as the `--insecure-allow-unauthenticated` flag, because a flag can be dropped by whatever wraps the process (launchd, a Homebrew service, a Dockerfile `CMD`). Warns loudly on every start |
| `allowed_origins` | []string | No | `["*"]` on loopback | CORS allowed origins. On a loopback bind, empty or unset defaults to `["*"]`. A non-loopback bind requires an explicit list, or the insecure override. `"*"` is not an allowlist: on a widened bind it is refused unless the override is set |
| `allowed_hosts` | []string | No | `[]` | Extra `Host` header values accepted for loopback-arriving connections across the HTTP surface, including MCP, REST, the UI, and the OAuth callback (DNS rebinding protection). Probes and terminal operational CORS preflight are exempt; OAuth metadata preflight is checked. Unset accepts only loopback hosts on those connections; non-loopback-arriving connections skip this check. Set when a reverse proxy forwards a non-loopback hostname. A matching Host can also be the origin the Server Card advertises when `public_url` is unset. Unlike `allowed_origins`, `"*"` is **not** a wildcard here and matches nothing |
| `auth` | object | No | - | Authentication configuration |
| `tool_discovery` | object | No | full | Deferred tool discovery. See [Tool discovery](#tool-discovery). Omitted, empty, and `mode: full` keep today's `tools/list` |
| `code_mode` | string | No | `"off"` | Enable code mode: `"on"` or `"off"`. Restart-only. A reload that changes it returns `restart_required` and names `gateway.code_mode`, unless the daemon was started with `--code-mode`, in which case the flag wins and the edit is ignored |
| `code_mode_timeout` | int | No | `30` | Code mode execution timeout in seconds. Must be >= 0. Restart-only. A reload that changes it returns `restart_required` and names `gateway.code_mode_timeout` |
| `output_format` | string | No | `"json"` | Default output format for tool call results: `"json"`, `"toon"`, `"csv"`, or `"text"`. Conversion rewrites text blocks only; non-text blocks are left intact. Per-server `output_format` overrides this value. Hot-reloaded, including a change back to unset |
| `maxToolResultBytes` | int | No | `65536` | Maximum size of a tool-result text block in bytes before truncation. The limit applies to text blocks. Image, audio, resource link, embedded resource, and other non-text blocks are exempt and are not dropped. Ordinary text over the limit is truncated with a suffix noting the original size; [A2A envelopes](#tools-and-capability-delivery) retain atomic JSON and mark omitted content. `0` uses the default (64 KB). Hot-reloaded, including a change back to unset |
| `name` | string | No | `"gridctl-gateway"` | Identity announced to MCP clients in the initialize response (`serverInfo.name`). Some clients (VS Code / GitHub Copilot) display this instead of the entry key in their own config, so give distinct gateways distinct names. Group endpoints announce `<name>/<group>`. The Server Card sanitizes this value for its `name` and does not require it to already match that pattern. Restart-only. A reload that changes it returns `restart_required` and names `gateway.name` |
| `description` | string | No | generated | Optional Server Card description, 1 to 100 characters when set. Unset uses `MCP gateway for stack <name>`, truncated to 100 characters. Read only by the card builder. Restart-only. A reload that changes it returns `restart_required` and names `gateway.description` |
| `public_url` | string | No | - | Absolute `http` or `https` URL the Server Card advertises, with an optional port and path prefix and no userinfo, query, or fragment. Unset leaves the card to a loopback Host or a Host in `allowed_hosts`, and omits `remotes` otherwise. Inbound OAuth uses it as the base for metadata challenges and for the resource URL when the audience is not an HTTP(S) URL; its fallback is the request Host with scheme `http`. Downstream OAuth uses `<public_url>/oauth/callback` as the authorization `redirect_uri`, path prefix included (the proxy must strip that prefix before forwarding). A pre-registered `client_id` must allow that redirect URI on the provider. Unset, the redirect stays `http://localhost:<port>/oauth/callback`. A non-loopback `http` value logs one warning that the redirect is not TLS and providers may refuse it; startup still uses the value. Not used for link URLs or the gateway address. Restart-only. A reload that changes it returns `restart_required` and names `gateway.public_url`, applies nothing, and leaves the callback on the startup value until the daemon is restarted |
| `security` | object | No | - | Security settings (see [Security](#security)) |
| `tokenizer` | string | No | `"embedded"` | Token counting mode: `"embedded"` (cl100k_base approximation) or `"api"` (exact counts via Anthropic `count_tokens` endpoint). Restart-only. A reload that changes it returns `restart_required` and names `gateway.tokenizer` |
| `tokenizer_api_key` | string | No | - | Anthropic API key for `tokenizer: api`. Falls back to `ANTHROPIC_API_KEY` env var. Supports `${VAR}` and `${var:KEY}` references. Restart-only. A reload that changes it returns `restart_required` and names `gateway.tokenizer_api_key`. The value is not printed |
| `tracing` | object | No | - | Distributed tracing configuration (see [Tracing](#tracing)). Restart-only. A reload that changes it returns `restart_required` and names `gateway.tracing`. Header values are not printed |
| `metrics` | object | No | - | Optional OTLP metrics export (see [Metrics](#metrics)). Omitted exports nothing and leaves the in-memory token counters unchanged. Restart-only. A reload that changes it returns `restart_required` and names `gateway.metrics` |

`gridctl plan` reports a live gateway change as `output_format: json → toon`, `maxToolResultBytes changed`, `security.schema_pinning.action: block → warn`, `security.schema_pinning.scan: true → false`, or `security.schema_pinning.scan_ignore changed`. A restart-only field also adds `restart required: gateway.<field>`. Header values, API keys, and URLs with userinfo are not printed. Stackless initialize does not apply these live fields. They take effect on a later reload that changes them, or at the next startup.

The internal sensitive-call classification bypasses the configured tokenizer and
format conversion, using local numeric estimates without client attribution.
The A2A adapter selects it through trusted construction metadata, not a separate
YAML option; other sources retain the ordinary path. See
[sensitive-call counting](usage-observability.md#sensitive-call-counting).

### Tool discovery

`gateway.tool_discovery` changes what `tools/list` returns. It does not change what dispatch accepts. A direct `tools/call` by canonical name still works. Deferred mode does not change `GET /api/tools`, the Tools workspace, or optimize schema-token measurement.

```yaml
gateway:
  tool_discovery:
    mode: deferred
    always_expose:
      - github__search_repos
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `mode` | string | `full` | `full` or `deferred`. Empty means `full` |
| `always_expose` | []string | none | Canonical `server__tool` names that stay on `tools/list` in deferred mode, after scope, group, whitelist, and schema-pin hold filters. Duplicates are rejected. A name absent from the pre-whitelist catalog is logged once per missing set at warn and does not block startup or reload. An empty catalog is skipped |

In `deferred` mode, `tools/list` returns `search_tools`, `call_tool`, and the pinned set, in that order. `search_tools` takes optional `query` (substring), `server` (exact server name), `cursor`, and `limit` (default 20, maximum 200). An empty query lists the visible catalog. The result is a text header plus the same object in `structuredContent`: `tools` (full definitions), `total_visible`, `matched`, `returned`, and `nextCursor` when another page remains. Pages are name-sorted. The serialized `tools` array is cut by count and by half of `maxToolResultBytes` (default 32768). A definition is never truncated. A cursor is bound to the query, server, and catalog view that issued it. A stale cursor is an in-band error: `catalog or scope changed since this cursor was issued; restart from the first page`.

`call_tool` takes required `name` and optional `arguments` (default `{}`). It dispatches that one tool through the ordinary path and returns the result. Calling a meta-tool returns `Error: call_tool cannot call a meta-tool; call the target tool by name`. Policy and rate limits apply to the inner call, not to the outer `search_tools` or `call_tool` frame. A policy-blocked tool is still listed. A denial begins `Error: tool blocked by policy`, does not reach the downstream server, and does not consume a rate-limit token. A `policy:` rule that names `search_tools` or `call_tool` never matches.

A group session's pinned set and search results use that group's exposure names. Pinned names are matched on the canonical `server__tool` name before that rewrite, so `always_expose` stays canonical. Pass a returned name to `call_tool`. Scope, whitelist, group membership, and a schema-pin hold still apply. A pinned name hidden by any of those is omitted.

`?discovery=deferred` or `?discovery=full` overrides the stack mode for one handshake session (frozen at initialize) or one stateless request. Empty means the stack mode. A `subscriptions/listen` stream keeps the value it opened with. Stateless clients that want matching instructions pass the same value on `server/discover`, `tools/list`, `tools/call`, and `subscriptions/listen`. `server/discover` instructions follow the value on that request. Any other value is HTTP 400 with JSON-RPC `-32602` and `unsupported discovery mode "x" (accepted: deferred, full)`. The parameter is a presentation choice, not an identity or authorization claim.

With code mode also on, `tools/list` is `search`, `execute`, `search_tools`, `call_tool`, then the pinned set. Use deferred discovery for small models and hosts without code execution. Use code mode when a capable model should compose several calls in one sandbox run.

A `tool_discovery` edit hot-reloads. No container is restarted. Handshake sessions and listen subscribers are re-fingerprinted from their effective mode. `gridctl plan` reports a mode change as `tool_discovery.mode: full → deferred` and a pin-list change as `tool_discovery.always_expose changed`, without listing the names.

On the stateless generation, continue an `input_required` result by retrying `call_tool` with the same `name` and `arguments` plus the standard top-level `requestState` and `inputResponses` fields, or by retrying the canonical tool directly. Handshake sessions keep the existing cross-era error. `call_tool` does not add continuation fields of its own.

### Auth

When configured, authentication covers `/mcp`, `/sse`, `/message`, `/groups/{name}/mcp`, `/groups/{name}/sse`, and the `/api/` namespace. The `/groups/`, `/a2a/`, and `/.well-known/` namespaces are classified as protected, including unknown paths, except the enumerated public discovery documents: `GET /mcp/server-card`, `GET /groups/{name}/mcp/server-card`, and `GET /.well-known/ai-catalog.json`. Those three are GET-only, carry no credential, session, or user data, and are not configurable from the stack file. Host checks still apply to them. Missing or incorrect credentials receive HTTP 401 before operational handling, including initialization, discovery, tool calls, stream establishment or replay, and session deletion.

The UI shell, assets, and UI deep links remain public so the browser can load. `/health` and `/ready` do not require the gateway token (readiness can still return 503). CORS preflight terminates without dispatching an operation. When downstream OAuth brokering is enabled, the exact `GET /oauth/callback` route uses single-use OAuth state instead of the gateway token; this does not exempt `/api/auth/` or `/api/servers/{name}/auth/`. Host checks and the MCP transport's Origin checks remain independent of authentication; native clients do not need an Origin header.

Send `Authorization: Bearer <token>` for bearer auth, or the raw token in the configured header for API-key auth. Group names, client selectors, `Mcp-Session-Id`, and `Last-Event-ID` are not credentials or credential-bound identities. Shared-token mode does not implement the full MCP OAuth authorization profile.

Remote access requires HTTPS through a TLS-terminating reverse proxy or an encrypted tunnel. A shared token sent over unencrypted remote HTTP can be intercepted; authentication alone does not encrypt traffic. Keep the backend listener private to the proxy or tunnel. Loopback without configured auth remains supported, and a non-loopback listener still requires auth unless the explicit insecure override is set.

```yaml
gateway:
  auth:
    type: bearer
    token: "${GATEWAY_TOKEN}"
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | **Yes** | - | Auth mechanism: `"bearer"`, `"api_key"`, or `"oauth"` |
| `token` | string | bearer/api_key | - | Expected token value. Supports `${VAR}` and `${var:KEY}` references; forbidden for OAuth |
| `header` | string | No | `"Authorization"` | Header name. Only applicable when type is `"api_key"` |
| `issuer` | string | oauth | - | Absolute HTTP(S) issuer URL, with no query or fragment; must equal the discovered issuer |
| `audience` | string | oauth | - | Non-empty value the issuer places in `aud` |
| `jwks_url` | string | No | - | Absolute HTTP(S) JWKS URL; skips discovery when set |
| `required_scopes` | []string | No | `[]` | Every entry must appear in `scope` or `scp`; entries must be non-empty |
| `identity_claim` | string | No | `sub` | Top-level non-empty string claim used as the authenticated access identifier |

**Constraints:**
- `header` can only be set when `type` is `"api_key"`
- Shared-token comparison uses constant-time equality to prevent timing attacks

#### OAuth resource-server mode

OAuth adds the public metadata routes below to the three public discovery documents listed above. Metadata OPTIONS requests also pass Host validation, unlike terminal preflight on operational routes.

```yaml
gateway:
  auth:
    type: oauth
    issuer: https://auth.example.com
    audience: https://gateway.example.com/mcp
    required_scopes: [mcp:tools]
```

The five OAuth fields are forbidden in bearer and API-key modes; OAuth rejects `token` and `header`. Gridctl validates issuer-signed JWTs and does not issue tokens, register users, or implement login or refresh. The issuer must let the MCP host obtain a client ID through dynamic registration, Client ID Metadata Documents, or pre-registration. Configure the audience at the issuer: a Keycloak audience mapper, an Okta custom authorization server audience, an Entra application ID URI, an Auth0 API identifier, or a Dex static client ID.

An unauthenticated MCP host receives a Bearer challenge pointing to RFC 9728 metadata at `/.well-known/oauth-protected-resource` (or the group-suffixed document). OAuth also exposes `/mcp`-suffixed and `/groups/{name}/mcp`-suffixed metadata paths. These documents are public, accept GET and OPTIONS with wildcard CORS, and retain Host checks. Other methods return 405; unknown groups return 404. They remain protected in other auth modes. The resource is the audience when it is an HTTP(S) URL; otherwise it is the MCP endpoint under `gateway.public_url`, or the request Host with scheme `http`.

Send only `Authorization: Bearer <jwt>`; query tokens are ignored. Signatures, issuer, audience, expiry (30-second leeway), optional `nbf` (five-minute leeway), and token type are checked. `at+jwt` and `application/at+jwt` are accepted; absent `typ` or `JWT` is tolerated. Invalid tokens return 401 `invalid_token`; missing required scopes return 403 `insufficient_scope`. Both carry `Gridctl-Auth-Rejected: 1`. Issuer discovery failure lets the daemon start but returns 503 without a challenge until retry succeeds, with exponential backoff capped at 60 seconds.

For CLI access, export `GRIDCTL_GATEWAY_TOKEN` with an issuer-minted token. It overrides the recorded credential in every auth mode. OAuth daemon state stores only the issuer host, never a token. `gridctl link` writes a URL-only entry; a compatible MCP host completes login itself. In the web UI, choose Bearer and paste the issuer-minted token. Expiry causes the existing credential prompt to request a replacement.

Keys are cached, with a refresh for an unknown signing key. Removing a key at the issuer does not immediately revoke tokens validated with a cached key. Validation is per request; existing SSE streams are not torn down at token expiry. Opaque tokens and introspection are unsupported. When the audience is a client ID, an ID token with that audience and absent `typ` can also pass verification (including Dex). Prefer production issuers that mint `at+jwt` access tokens with resource-specific audiences. Remote access still requires HTTPS or an encrypted tunnel and an explicit origin allowlist; see [the OAuth example](../examples/gateways/gateway-oauth.yaml).

Signing algorithms follow the issuer's advertised `id_token_signing_alg_values_supported`, filtered to supported asymmetric algorithms. If none remain, or `jwks_url` skips discovery, the defaults are RS256, ES256, ES384, ES512, PS256, and EdDSA. HMAC and unsigned tokens are rejected. Required scopes are combined from the space-delimited `scope` string and `scp` (a string or string array). These scopes admit requests; `clients:` profiles separately restrict tools. A valid token also permits operational REST management, so a tool profile is not a management-access boundary.

To migrate a shared-credential gateway, replace its auth block with the OAuth fields, remove `token` and `header`, and map each intended principal to a profile alias before restarting. Existing client selectors will become display-only. Supply an issuer token to CLI and browser clients; compatible MCP hosts obtain their own tokens. Gridctl does not refresh CLI or browser tokens.

#### Restart-only settings

OAuth `issuer`, `audience`, `jwks_url`, `required_scopes`, and `identity_claim` are restart-only too. Changing any of them rejects reload or stackless initialization with `restart_required` and its `gateway.auth.<field>` name.

Authentication enablement, type, resolved token, header, bind address, allowed Hosts/Origins, and the insecure unauthenticated override are fixed for the listener's lifetime. Reload compares resolved candidate values against an immutable startup snapshot, using the original CLI overrides. Security-only changes and mixed security/ordinary edits return `restart_required` before applying any change. An observable variable-store rotation is detected even if the reference text is unchanged. A different invoking shell does not update the daemon's environment.

Saved YAML may already differ from active settings. Repeated reloads remain rejected until you restore equivalent settings or restart the gateway. See [restart recovery](troubleshooting.md#gateway-security-requires-a-restart). No credential rotates in process, and no workload is automatically destroyed.

This preflight also applies when loading a saved stack into a stackless `serve` process. That process already has listener settings; initialization cannot add authentication to a no-auth listener. Equivalent effective settings remain reloadable, including case-only header changes and reordered or duplicated allowlist entries. Failed candidate resolution or validation returns `invalid_candidate` without replacing active state. Ordinary post-preflight application failures can still partially apply reloadable changes.

#### Browser credentials

Choose Bearer or API key in the prompt. API keys use the raw value with `Authorization` by default; enter the configured custom header when applicable. Browser Fetch cannot send certain headers, including Host, Cookie, `Sec-*`, and `Proxy-*`, or protocol-owned fields. These browser limitations do not change native-client configuration validity. Control characters and values Fetch cannot represent unchanged are refused without displaying the value.

The prompt verifies the draft against protected `/api/status` before replacing active credentials. Gateway rejection pauses protected requests for re-entry; downstream authentication, forbidden responses, connection failures, malformed responses, and redirects do not erase usable credentials. Mutations are never automatically replayed. Requests stay on the gateway origin and refuse redirects, including same-origin redirects.

Credentials use versioned localStorage for refresh and same-origin detached-window convenience. Legacy raw token strings remain Bearer tokens, including JSON-looking text. Scripts running on this origin can read this storage. If storage fails, verified credentials work only in the current window; refresh and new detached windows require re-entry, and other windows may retain an older saved credential. A storage change requests verification rather than authenticating another window automatically. The authentication prompt links to this Auth section. A successful verification confirms that the credential was saved in this browser for this origin. Forget credential… in the header's More actions menu, and Forget gateway credential… in the command palette, ask for confirmation and then clear the saved entry for this origin; canceling leaves it in place. The gateway keeps running and the credential stays valid. The window that clears it shows the removal notice. Other open windows on this origin show the prompt and ask for verification again. Detached windows do not show either control; they follow a forget from the main window.

Mode, header, and token are saved together in the version-one `gridctl-auth-credential` entry. The old `gridctl-auth-token` key is read only when the new entry is absent. Unsupported versions and corrupt entries prompt re-entry rather than guessing; if they prevent safe replacement, verification still permits window-only use. Unknown fields in a supported version are preserved.

### Security

Optional gateway-level security settings.

```yaml
gateway:
  security:
    schema_pinning:
      enabled: true
      action: warn
      scan: true
      scan_ignore: []
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `schema_pinning` | object | No | - | TOFU schema pinning configuration |

**Schema Pinning:**

Protects against rug pull attacks (CVE-2025-54136 class) by hashing tool definitions (name, description, input schema, and output schema) on first connect and verifying them on every subsequent reconnect or reload. Title, annotations, `_meta`, `icons`, and `execution` are forwarded to clients and are not part of the fingerprint, so changes to those fields do not surface as pin drift.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `true` | Enable tool schema pinning globally; does not disable mandatory A2A card trust. Restart-only. A reload that changes it returns `restart_required` and names `gateway.security.schema_pinning.enabled` |
| `action` | string | No | `"warn"` | Drift response: `"warn"` logs the diff and keeps serving the changed definitions; `"block"` withholds the drifted server's tools, prompts, and resources from every client-facing list and refuses its calls until approved. Hot-reloaded. A change to `block` re-verifies registered servers so an existing drift becomes a hold; a change away from `block` releases every hold. A reload that leaves the action at `block` does not re-verify |
| `scan` | bool | No | `true` | Run poisoning heuristics over tool definitions at pin and drift time; findings are advisory and never block anything. Hot-reloaded on the tool, skill, and daemon context-pin stores |
| `scan_ignore` | string list | No | `[]` | Finding codes to suppress everywhere (e.g. `["P004"]`). Hot-reloaded with `scan` |

**Poisoning scan:**

When `scan` is on, each tool's name, description, and both schemas are checked at pin and drift time for injection signals: hidden-instruction phrases (`P001`), references to sensitive files (`P002`), sensitive-action language (`P003`), suspicious emphasis words (`P004`), hidden Unicode including decoded Tags-block payloads (`P005`), and cross-server tool shadowing (`P006`). P006 warns when a description names another server's distinctively named tool, or a generic tool name (`search`, `fetch`) qualified by its owning server's name; a bare mention of another server is info-tier only. Matching runs on Unicode-normalized text so zero-width, homoglyph, and leetspeak evasion does not defeat it, and quoted matches are downgraded so a tool that documents attack phrases is not flagged as one. Findings render beside the drift diff in `gridctl pins diff`, the diff API, and the Pins workspace; they inform the approve decision and never gate it. Static heuristics are one detection layer, not a complete defense: forwarded `_meta`, `icons`, `execution`, and unknown annotation keys are not scanned, and attacks carried in runtime tool output are invisible to any pin-time check.

With `action: block`, a drifted server stays registered so a direct call is refused (`server "<name>" is blocked pending schema approval; run 'gridctl pins approve <name>' to resume`), but its tools, prompts, and resources are withheld from `tools/list` (including group endpoints and the deferred `always_expose` set), `search_tools`, code mode, and `GET /api/tools/discover`. Operator surfaces still show the held definitions: `GET /api/tools`, `GET /api/tools/catalog`, `/api/groups`, and the pins diff. Clients are notified when the hold is set and when it is released, except a full-mode session under code mode, which is not fingerprinted. `gridctl status` reports the hold. `gridctl pins approve <server>` or `gridctl pins reset <server>` releases it without a daemon restart when re-verification is clean. Re-verify reads the registered client's cached tools, so an unhealthy replica is included. A registered server with no live client is not re-verified and stays held. A re-verify failure leaves the server held. If the live definitions changed again, approve still succeeds and the server stays held. `action: warn` only logs; lists, calls, and status are unchanged. A tool added after the first pin is pinned on sight and listed, in both modes.

Pin files are stored in `~/.gridctl/pins/{stackName}.json`. Approval history lives in `~/.gridctl/pins/approvals/tools/{stackName}.json`; reset deletes the pin record and leaves that log. Use `gridctl pins` subcommands to inspect, approve, or reset tool pins. In the web UI's Pins workspace, server drift shows each new tool's description and schemas from the live tool catalog, labeled as catalog content rather than hash-bound to the diff, or says the definition is not available. Per-server tool-pin opt-out is available via `pin_schemas: false`. Neither switch disables the separate [A2A card-trust service](#a2a), whose records require hash-bound approval and cannot be reset through the pins API.

Pins recorded before output schemas were fingerprinted are upgraded in place: each pin verifies under the scheme it was recorded with, and clean pins are silently rewritten to the current scheme (which pins the output schema for the first time) on the next verify cycle. A fingerprint-scheme change never surfaces as drift.

### Tracing

Configures distributed tracing for the gateway. When omitted, tracing is enabled with defaults (in-memory ring buffer, no OTLP export). Completed traces are always available in the web UI Traces tab via the ring buffer.

Recorded gateway names and attributes mask recognizable typed capability strings
before entering the buffer or OTLP exporter. Sensitive downstream failures use
local categories. See [diagnostic privacy and migration](usage-observability.md#diagnostic-privacy-and-migration).

```yaml
gateway:
  tracing:
    export: otlp
    endpoint: http://localhost:4318
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `true` | Enable or disable tracing |
| `sampling` | float | No | `1.0` | Head-based sampling rate `[0.0–1.0]`. `1.0` samples all traces |
| `retention` | string | No | `"24h"` | How long completed traces are kept in the ring buffer. Accepts Go duration strings (e.g. `"1h"`, `"24h"`) |
| `export` | string | No | `""` | Exporter type: `"otlp"` to enable OTLP HTTP export, or `""` to disable |
| `endpoint` | string | No | `""` | OTLP HTTP endpoint URL. Required when `export` is `"otlp"`. `http://` uses plain HTTP; `https://` uses TLS. A pathless URL, or a URL whose path is `/`, is posted to `/v1/traces`. Any other path is used as-is. Values expand `${var:KEY}` and `${secret:}` |
| `headers` | map | No |  | Extra headers on the OTLP trace export request. Values expand `${var:KEY}` and `${secret:}`. Names are logged; values are redacted. Use a variable reference, not a literal. Export rejects an inline literal |
| `max_traces` | int | No | `1000` | Ring buffer capacity in number of traces |
| `include_infra` | bool | No | `false` | Admit spans from non-gridctl instrumentation scopes (e.g. Docker SDK HTTP self-instrumentation) into the UI trace buffer. OTLP export is unaffected |

**Example - local Jaeger:**

```yaml
gateway:
  tracing:
    export: otlp
    endpoint: http://localhost:4318
```

Start Jaeger: `docker run --rm -p 4318:4318 -p 16686:16686 jaegertracing/jaeger:latest`

**Example - Honeycomb or Grafana Cloud (HTTPS):**

```yaml
gateway:
  tracing:
    export: otlp
    endpoint: https://api.honeycomb.io/v1/traces
```

> Cloud backends typically require auth headers (e.g. `x-honeycomb-team` for Honeycomb).
> Set `headers` with a `${var:KEY}` reference, or use an OTel Collector as a proxy.
> Do not put a literal secret in `stack.yaml`.

`gateway.tracing`, including `headers` and `endpoint`, is read at startup. A reload that changes it returns `restart_required`, applies nothing, and names `gateway.tracing`. Header values are not printed. `gridctl validate` and `gridctl apply` reject a non-absolute endpoint, a scheme other than `http` or `https`, and userinfo, and name `gateway.tracing.endpoint`. An unexpanded reference skips that check.

**Example - header from the variable store:**

```yaml
gateway:
  tracing:
    export: otlp
    endpoint: http://localhost:4318
    headers:
      x-honeycomb-team: ${var:OTEL_HEADER}
```

### Metrics

Optional OTLP metrics export. When the block is omitted, no metrics are exported and the in-memory token counters are unchanged. HTTP/protobuf only. There is no `protocol` field and no Prometheus scrape endpoint.

The block is read at startup, the same as tracing. A reload that changes it returns `restart_required`, applies nothing, and names `gateway.metrics`. An unreachable collector does not block startup or tool calls.

```yaml
gateway:
  metrics:
    otlp:
      endpoint: http://localhost:4318
      interval: 60s
      headers:
        x-honeycomb-team: ${var:OTEL_HEADER}
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `endpoint` | string | Yes, when the block is present |  | OTLP HTTP endpoint URL. A pathless URL, or a URL whose path is `/`, is posted to `/v1/metrics`. Any other path is used as-is. Values expand `${var:KEY}` and `${secret:}` |
| `headers` | map | No |  | Extra headers on the export request. Expanded and redacted like tracing headers. Use `${var:OTEL_HEADER}`, never a literal. Export rejects an inline literal |
| `interval` | string | No | `60s` | Go duration string. Minimum `1s` |
| `timeout` | string | No | `10s` | Go duration string for one export |

`gridctl validate` and `gridctl apply` reject a block with no `endpoint`, an endpoint that is not an absolute `http` or `https` URL or that includes userinfo, a non-duration `interval` or `timeout`, and an `interval` under one second. Errors name `gateway.metrics.otlp.<field>`. An unexpanded reference skips the URL and duration checks.

---

## Logging

Optional log file output with automatic rotation. When `file` is set, logs are written to both the in-memory ring buffer (web UI) and the file simultaneously. This is distinct from [Telemetry Persistence](#telemetry-persistence), which captures per-server signals.

Shared redaction recognizes typed capability strings in messages, field/group
names, and nested JSON-compatible attributes. A nested attribute containing a
recognized secret may be emitted as a sanitized JSON string. Code-mode failure
logs contain categories and timing instead of source excerpts or thrown values;
caller-delivered errors remain available. See [diagnostic migration](usage-observability.md#diagnostic-privacy-and-migration).

```yaml
logging:
  file: /var/log/gridctl.log
  maxSizeMB: 100
  maxAgeDays: 7
  maxBackups: 3
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `file` | string | No | - | Path to the log file. When set, logs are also written here |
| `maxSizeMB` | int | No | `100` | Maximum log file size in MB before rotation |
| `maxAgeDays` | int | No | `7` | Maximum days to retain rotated log files |
| `maxBackups` | int | No | `3` | Maximum number of compressed rotated files to keep |

---

## Telemetry Persistence

Opt-in disk persistence for the three signals gridctl already captures: logs, metrics, and traces. Without a `telemetry` block every signal stays ephemeral (today's behavior); the runtime ring buffers, web UI, and OTLP exporter are unaffected.

```yaml
telemetry:
  persist:
    logs: true
    metrics: false
    traces: true
  retention:
    max_size_mb: 100
    max_backups: 5
    max_age_days: 7
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `persist` | object | No | all `false` | Stack-global toggles for each signal. Per-server blocks override individual signals |
| `retention` | object | No | See below | Lumberjack rotation policy applied to every persisted signal file in this stack |

### Persist

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `logs` | bool | No | `false` | Persist logs to `<server>/logs.jsonl` (NDJSON of buffered slog entries) |
| `metrics` | bool | No | `false` | Persist metrics to `<server>/metrics.jsonl` (one diff snapshot per flush) |
| `traces` | bool | No | `false` | Persist traces to `<server>/traces.jsonl` (OTLP-JSON envelopes per the [OpenTelemetry File Exporter spec](https://opentelemetry.io/docs/specs/otel/protocol/file-exporter/)) |

### Retention

Controls lumberjack rotation. One block per stack - per-signal retention is intentionally out of scope at MVP.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `max_size_mb` | int | No | `100` | Active file size in MB before rotation. Must be `>= 1` |
| `max_backups` | int | No | `5` | Number of rotated siblings kept per signal. Must be `>= 1` |
| `max_age_days` | int | No | `7` | Maximum age of rotated siblings before deletion. Must be `>= 1` |

**Validation:**
- All three retention values must be positive integers within their hard caps (1 TiB, 1024 backups, 10 years).
- `max_size_mb * max_backups` exceeding 5 GB per server logs a soft-cap warning at apply time. Worst-case footprint per server is `(max_backups + 1) × max_size_mb` MB.

### Per-server Overrides

The `telemetry` field on any `mcp-servers` entry overrides individual signals for that server only. Each `*bool` field uses tri-state semantics:

| Value | Meaning |
|-------|---------|
| omitted | Inherit the stack-global value for this signal |
| `true` | Explicitly persist this signal regardless of the stack-global value |
| `false` | Explicitly do not persist this signal regardless of the stack-global value |

```yaml
telemetry:
  persist: { logs: true, metrics: true, traces: true }

mcp-servers:
  - name: github
    image: ghcr.io/github/github-mcp-server:v1.12.1@sha256:0ba840c46a237879c8300e7fddb0b6347f20e029ccb9cbe2ce4a943daa1ff560
    telemetry:
      persist:
        traces: false   # noisy server: keep logs+metrics, drop traces
  - name: filesystem
    image: my/filesystem-mcp:latest  # placeholder private image
    telemetry:
      persist:
        logs: false     # PII risk: never persist logs for this server
```

Removing the per-server `telemetry` block entirely (or via `DELETE` semantics in the API) reverts every signal for that server to the stack-global default.

### Storage Layout

```
~/.gridctl/telemetry/<stack>/<server>/
  logs.jsonl                    # active file
  logs-2026-04-30T12-00-00.000.jsonl[.gz]   # rotated sibling
  metrics.jsonl
  traces.jsonl
```

- Files use mode `0600`; the `<stack>/<server>/` directories are `0700`. Matches the vault and state conventions.
- Rotation is performed by [lumberjack](https://github.com/natefinch/lumberjack) on size; the configured `max_age_days` and `max_backups` are enforced at rotation time.
- `traces.jsonl` is consumable as-is by the OTel collector's [`otlpjsonfilereceiver`](https://github.com/open-telemetry/opentelemetry-collector-contrib/blob/main/receiver/otlpjsonfilereceiver/README.md) for replay into a real backend.

### Inspection and Wipe

The `gridctl telemetry` CLI operates directly on these files:

| Command | Purpose |
|---------|---------|
| `gridctl telemetry status [stack] [--json]` | Inventory of on-disk telemetry across one or all stacks |
| `gridctl telemetry wipe [stack] [--server X] [--signal Y] [-y]` | Delete persisted logs, metrics, and traces; scopes to server/signal when provided. Does not delete run records |
| `gridctl telemetry tail <stack> <server> --signal logs\|metrics\|traces` | `tail -f` the active signal file with lumberjack-rotation handling |

The same operations are available over the REST API (`GET /api/telemetry/inventory`, `DELETE /api/telemetry`) and through the web UI's header Persistence pill, sidebar Telemetry section, and graph node dot indicator.

In the web UI, the header Persistence pill lists active stack-global signals (for example `Persistence: Logs+Metrics`). When every stack-global signal is off while at least one enabled server persists a signal through a per-server override, the pill shows `Persistence: Per-server` in its active state rather than `Persistence: Off`; overrides on disabled servers are excluded because the gateway installs telemetry writers only for enabled servers. Each signal row in the pill's popover still reflects and toggles the stack-global value, and adds a note (`on for N server(s)` or `off for N server(s)`) whenever enabled servers diverge from that stack-global setting. In aggregated views (Metrics and Traces), the `persisted from <date>` divider appends `· N server only` (or `· N servers only`) when the stack-global signal is off, counting distinct servers with effective persisted records on disk; when the stack-global signal is on, and in single-server views such as Logs, that suffix is omitted.

**Default off in beta.** The feature stays opt-in until v0.2 stable - stacks without a `telemetry` block continue to behave exactly as today.

---

## Run records

Opt-in metadata-only history of returning tool-dispatch attempts. Omitted `runs:` leaves recording disabled. Enablement does not inherit tracing or metrics persistence switches.

```yaml
runs:
  enabled: true
  omit_labels: false
  retention:
    max_size_mb: 100
    max_age_days: 7
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `enabled` | bool | No | `false` | Record one final disposition per returning `tools/call` while enabled |
| `omit_labels` | bool | No | `false` | Drop client and access labels from stored records, including OAuth principals |
| `retention.max_size_mb` | int | No | `100` | Total logical record-byte budget per stack, including the active file and rotated segments |
| `retention.max_age_days` | int | No | `7` | Age policy for the active file and closed segments at startup and hourly. No exact deletion while the process is offline |

Records are saved after dispatch returns. Recording is best-effort: a crash may leave no record. The writer queue holds 1024 records (8 KiB maximum each). Queue overflow, write failure, and capacity exhaustion leave tool results unchanged and increment independent drop counters. Saturation warnings are asynchronous and do not block dispatch. A successful append is not a sync; the writer fsyncs about every two seconds, and a synced watermark requires an actual `fsync`. Shutdown drain is two seconds; a blocked `write`/`fsync` syscall may outlive that bound and remaining queued events are counted as dropped. An unopenable destination keeps recording enabled and reports writer health `degraded`. Disabling recording does not delete retained history.

The allowlist is generated IDs, timestamps, total dispatch duration, bounded target names, disposition/stage/reason, optional replica and sampled trace IDs, and optional attribution labels. Argument and result values, hashes, code, raw errors, tokens, headers, and host paths are excluded. Names and labels may still be sensitive. In OAuth mode, the access label is the verified raw identity claim, which can contain URL-like text or base64 punctuation. Other modes use caller-declared labels. Access labels retain the 128-byte bound and omit invalid UTF-8 or control characters.

Recognizable typed capability strings are masked in recorded names and labels,
including early denials. This sanitizes observation copies, not policy inputs.
Use generated attempt/trace IDs for correlation; arbitrary encoded or split
secrets are not recognized. See [diagnostic privacy](usage-observability.md#diagnostic-privacy-and-migration).

Storage is stack-level at `~/.gridctl/runs/<stack>/runs.jsonl` with owner-only directories and files (0700/0600 on Unix). Physical filesystem overhead and a bounded rotation temp file sit outside the logical budget. Retention values must be `>= 1` and within the same hard caps as telemetry (1 TiB, 10 years). Wipe is stack-wide, not per-server, is not secure erasure, and does not remove exports or backups. The Runs tab asks before wiping and states that the wipe ignores the current filters. `gridctl telemetry wipe` does not delete run records; use `gridctl runs wipe`. `GET /api/telemetry/inventory` includes a stack-level `runs` row when files exist; the UI persistence pill still lists only logs, metrics, and traces.

The recording boundary is gateway `tools/call` entry through its normal return. Prompt gets and resource reads are not recorded. HTTP envelope failures, auth failures before dispatch, and wire delivery after return are out of scope. Query through `gridctl runs`, `GET /api/runs`, or the Runs tab beside Traces.

---

## Secrets

References variable sets from the encrypted variable store (`gridctl var`) for automatic secret injection into containers, and optional external secret providers resolved at apply and reload. The `secrets:` field name is kept for compatibility; the store behind it is the unified variable store, and the deprecated `${vault:KEY}` reference syntax is a compatibility alias for `${var:KEY}` (see [Variable Expansion](#variable-expansion)). Omitting `providers:` changes nothing.

```yaml
secrets:
  sets:
    - production
    - shared
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `sets` | []entry | No | - | Variable sets to inject. Explicit `env` values take precedence |
| `providers` | []provider | No | - | External secret providers. Resolved at apply and reload, not at validate, plan, or export |

### Providers

```yaml
secrets:
  providers:
    - name: op
      type: onepassword
      # token_file: ~/.config/gridctl/op-service-account
    - name: bao
      type: exec
      command: ["bao", "kv", "get", "-field=value", "{{path}}"]
      timeout: 10s
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | Yes | - | Provider name. Must match `^[a-z][a-z0-9-]*$` and be unique |
| `type` | string | Yes | - | `exec` or `onepassword` |
| `command` | []string | exec | - | Argv. At least one element must contain `{{path}}`. Not a shell |
| `timeout` | duration | No | `10s` | Between `1s` and `5m` |
| `token_file` | string | No | - | `onepassword` only. Absolute path or `~/...`. Not joined to the stack directory |

A reference is `${secret:<provider>/<path>}`. The path is trimmed and must be non-empty; a whitespace-only path is rejected with `secret reference path is empty`. It may contain slashes. Mixed strings such as `Bearer ${secret:op/a/b}` are allowed. `:-` and `:+` are not operands. A path that contains either is rejected with `secret references do not take default or replacement operands; supply the fallback outside the stack`. The reference is accepted in the same string fields as `${var:KEY}` and stays literal in the loaded stack, in `gridctl validate`, `gridctl plan`, `gridctl export`, and the API. Omitting `providers:` and every `${secret:}` reference leaves those commands unchanged.

A string that already contained `${secret:` as ordinary text now validates as a reference. There is no escape. Rewrite that string if it was not meant to be one.

`gridctl validate` reports an undeclared provider, a bad timeout, a missing `{{path}}`, a relative `token_file`, a `command` on `onepassword`, a `token_file` on `exec`, an operand, and an empty path. Field paths are `secrets.providers[i].<field>` or the consumer field, such as `mcp-servers[i].env.KEY`. It does not run the provider. While `extends` is set, validate does not merge the parent, so the undeclared-provider check is skipped. Apply merges first and then rejects a provider that neither file declares.

Across `extends`, parent providers whose names the child does not declare are appended, even when the child has a `secrets:` block. A same-named child provider wins. `secrets.sets` inheritance is unchanged: the whole block is inherited only when the child omits `secrets:`.

Resolution runs at apply and reload, one subprocess per distinct reference, at most four at a time. A daemonized apply resolves in the parent and again in the child, so `op read` can run twice. `gridctl plan` does not resolve. It prints `secret changed` when the reference text in `env` changes, and `env changed` as well when other environment values differ. It does not print the value and does not detect a rotated provider value.

A failed server reference excludes that server, prints `<server>: secret <provider>/<path>: <category>`, and records `registrationFailed` with that message in `healthError`. The rest of the apply continues. A reference consumed only by a disabled server or resource is not resolved, not recorded as a failure, and not started by reload or the cadence. A failed resource has no status row; apply and reload report the same value-free line. A failed reference outside a server or resource, including the stack name, gateway token, bind, or allowed origins, fails the deploy. `gridctl reload`, or the health-check cadence (default 30 seconds), starts the workload when the reference resolves and logs `secret resolution retried` with counts only. An unchanged stack with an unchanged provider value reports no changes. An unchanged stack with a rotated workload value reports `mcp-server:<name> (secret rotated)` or `resource:<name> (secret rotated)` and recreates that workload. A rotated `gateway.auth.token` on reload is `restart_required` with `gateway.auth.token` in the changed fields. The listener keeps the startup value until the process restarts.

The message never includes stdout, stderr, or the value. Categories are `provider exited <n>`, `timeout after <duration>`, `<binary> not found on PATH`, `op not found on PATH`, `empty value`, `output too large`, `invalid path`, `undeclared provider`, `canceled`, and `token file <reason>` (`symlink`, `mode`, `owner`, `not regular`, `unreadable`, `too large`, `empty`, `home`).

`exec` is trusted exactly as much as the command and the stack author, the same trust class as a local-process `command:`. `{{path}}` is replaced inside each argv element. The command is not a shell and is not resolved against the stack file directory; the process working directory is the gateway's. Its environment drops the `GRIDCTL_` prefix, `OP_CONNECT_TOKEN`, and `OP_SERVICE_ACCOUNT_TOKEN`. An empty filtered environment is empty; it does not inherit the daemon environment. An empty value after trimming one trailing newline is a failure.

`onepassword` runs `op read --no-newline op://<path>`. The path is `vault/item/field` or `vault/item/section/field`, with no `op://` prefix. It passes only `PATH`, `HOME`, `XDG_CONFIG_HOME`, `OP_SERVICE_ACCOUNT_TOKEN`, `OP_CONNECT_HOST`, `OP_CONNECT_TOKEN`, and `OP_ACCOUNT`. If none of those are set, the subprocess environment is empty rather than the daemon environment. `token_file` is absolute or starts with `~/`. A leading `~/` expands against the user home directory at resolve time, not `GRIDCTL_HOME`, and is not joined to the stack directory. Any other relative path fails validation with `token_file must be absolute or start with ~/`. The file is read on every resolve, must be a regular file, and must not be a symlink. On POSIX it must be owned by the current user with mode 0600 or stricter. Windows checks only that it is a regular file. Its content replaces `OP_SERVICE_ACCOUNT_TOKEN` for that subprocess. Manual acceptance against a real `op` service account and Connect, including `token_file` on macOS and Linux, remains.

Export keeps `${secret:}` and the `providers:` block literally, including `token_file` and `{{path}}`. Nothing else resolved is persisted, exported, or served by the API. The daemon state file is the exception: it still stores the resolved gateway token at mode 0600, as it does for `${var:}`. `GET /api/var/usage` omits `secret:` keys. [`GET /api/secrets`](api-reference.md#get-apisecrets) and the Variables workspace list references and status without values. That section is hidden when `providers` is empty and has no value, copy, edit, or delete control. Resolved values are registered for exact-match redaction. A one-character value over-redacts; providers should not return one.

### Scoping a set to named workloads

An entry written as a bare name injects every member of that set into every MCP
server and every resource. To narrow it, write the entry as a mapping and name
the workloads that should receive it:

```yaml
secrets:
  sets:
    - shared                  # every server and resource
    - name: github-creds      # only the github server
      servers:
        - github
    - name: db-creds          # only the postgres resource
      resources:
        - postgres
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | Yes | - | Variable set name |
| `servers` | []string | No | - | MCP servers that receive this set |
| `resources` | []string | No | - | Resources that receive this set |

A scoped entry reaches exactly what it names and nothing else, so
`servers: [github]` injects into the `github` server and into no resources at
all. Naming a server or resource the stack does not declare is a validation
error, because a typo would otherwise withhold credentials silently and surface
later as an opaque runtime auth failure.

Scoping is per entry and opt-in. An entry with neither `servers` nor
`resources` keeps the original fan-out, so stacks written before scoping
existed behave identically.

Scoping mistakes fail closed rather than granting more access than intended.
A misspelled key (`server:` instead of `servers:`) is rejected outright rather
than silently ignored, since a dropped key would leave the entry unscoped. An
explicitly empty scope (`servers: []`) means "no workloads", not "all
workloads", and is reported as an error because a set that injects nowhere is
almost always an unfinished edit.

Sets are applied in the order they are listed, and the first entry to supply a
key wins, matching the rule that explicit `env` values in the stack file beat
injected ones. In practice a key belongs to at most one set, so entries rarely
collide.

A scoped set may be listed only once. Repeated entries inject the union of
their scopes, so a bare `- dev` sitting above `- name: dev` with `servers:
[github]` would fan the set out to every workload while reading as though it
were confined to one. Repeating a bare name is still allowed, since that was
valid before scoping existed and injecting the same set twice changes
nothing.

The Variables workspace reflects scoping: a scoped set's variables list the
workloads they actually reach, and each one links to that node on the Stack
canvas.

### Reserved internal credentials

The `GRIDCTL_` namespace is reserved for gridctl bootstrap and control-plane
settings. `OP_CONNECT_TOKEN` and `OP_SERVICE_ACCOUNT_TOKEN` are reserved as
well. These keys cannot be added to the variable store and are filtered from
store-derived set injection and local MCP process inheritance. A
`${var:GRIDCTL_*}` or `${vault:GRIDCTL_*}` reference stays literal and reports a
reserved-credential resolution error; it never falls back to an ambient value.
The two reserved 1Password keys follow the same rule.

Existing stores are not rewritten merely because they contain a key accepted
by an older gridctl version. Unrelated variables remain usable, and the legacy
entry can still be listed, diagnosed, and deleted. Move any value meant for a
downstream workload to a non-reserved name, update its references, and remove
the old record:

```bash
gridctl var delete GRIDCTL_OLD_KEY --force
```

This policy is a control-plane boundary rather than a general secret-name
filter. Names such as `GITHUB_TOKEN` remain valid store keys. Ordinary
`$GRIDCTL_SETTING` and `${GRIDCTL_SETTING}` interpolation also remains valid
for non-credential settings, while the exact bootstrap credential names never
expand into downstream stack configuration.

---

## Network

Docker network configuration. Use either `network` (simple mode) or `networks` (advanced mode), not both.

### Simple Mode

```yaml
network:
  name: my-net
  driver: bridge
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | No | `"{stack.name}-net"` | Network name. Auto-generated from stack name if omitted |
| `driver` | string | No | `"bridge"` | Network driver: `"bridge"`, `"host"`, or `"none"` |

### Advanced Mode

```yaml
networks:
  - name: frontend
    driver: bridge
  - name: backend
    driver: bridge
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **Yes** | - | Network name. Must be unique |
| `driver` | string | No | `"bridge"` | Network driver: `"bridge"`, `"host"`, or `"none"` |

**Constraints:**
- Cannot have both `network` and `networks` defined
- In advanced mode, container-based servers and resources must specify a `network` field referencing a name from this list, except hardened MCP servers using `execution.network: none`, which must omit the server-level network
- Duplicate network names are rejected

---

## MCP Servers

MCP server definitions. Each server must be exactly one type: container, external URL, local process, SSH, OpenAPI, or experimental A2A.

### Container Server (image)

Runs an MCP server inside a Docker/Podman container from a pre-built image.

```yaml
mcp-servers:
  - name: github
    image: ghcr.io/github/github-mcp-server:v1.12.1@sha256:0ba840c46a237879c8300e7fddb0b6347f20e029ccb9cbe2ce4a943daa1ff560
    transport: stdio
    volumes:
      - /path/to/workspace:/workspace:ro
    env:
      GITHUB_PERSONAL_ACCESS_TOKEN: "${GITHUB_PERSONAL_ACCESS_TOKEN}"
```

Default schema validation does not require a digest. `gridctl validate --check-mutable-refs` reports version tags and unpinned `npx`/`uvx` selectors as advisory warnings; REST validation is unchanged. See [mutable reference diagnostics](cli-reference.md#mutable-reference-diagnostics).

### Container Server (source)

Builds and runs an MCP server from a Dockerfile or a generated Python build.

```yaml
mcp-servers:
  - name: my-server
    source:
      type: git
      url: https://github.com/org/repo.git
      ref: main
      dockerfile: Dockerfile
    port: 8080
```

For an exact public PyPI release, gridctl can generate a digest-pinned,
non-root Python image without a Dockerfile:

```yaml
mcp-servers:
  - name: fetch
    source:
      type: pypi
      package: mcp-server-fetch
      ref: 2026.8.18
```

`type: pypi` implies `runtime: python`, and generated Python servers default to
stdio. See [`examples/python-sources/`](../examples/python-sources/) for a
copy-paste stack. Manual derivatives of the [Python MCP runtime base](mcp-runtime-python.md)
use a custom Dockerfile or a digest-pinned `image:`; the base is not a ready
server.

### External URL Server

Connects to an existing MCP server at a URL (no container created).

```yaml
mcp-servers:
  - name: remote-server
    url: https://mcp.example.com/sse
```

#### External Server Authentication

External URL servers accept an optional `auth:` block. Three types are
supported: a static bearer token, a static custom header, and OAuth 2.1
brokering where gridctl runs the browser authorization flow itself and
manages token refresh for every connected client.

```yaml
mcp-servers:
  # Static bearer token (GitHub PATs, Stripe restricted keys, ...)
  - name: github
    url: https://api.githubcopilot.com/mcp/
    auth:
      type: bearer
      token: ${GITHUB_PAT}          # env or ${var:KEY} references

  # Static custom header
  - name: internal
    url: https://mcp.internal.example.com/mcp
    auth:
      type: header
      header: X-API-Key
      value: ${var:INTERNAL_API_KEY}

  # OAuth 2.1 brokering (Notion, Sentry, Atlassian, ...)
  - name: notion
    url: https://mcp.notion.com/mcp
    auth:
      type: oauth
      # Optional; defaults to the scopes the server advertises.
      scopes: []
      # Optional pre-registered client for authorization servers that do
      # not support dynamic client registration (e.g. Slack).
      client_id: ${NOTION_CLIENT_ID}
      client_secret: ${NOTION_CLIENT_SECRET}
```

| Field | Type | Applies to | Description |
|-------|------|------------|-------------|
| `type` | string | required | `bearer`, `header`, or `oauth` |
| `token` | string | bearer | Token sent as `Authorization: Bearer <token>` |
| `header` | string | header | Header name, e.g. `X-API-Key` |
| `value` | string | header | Header value |
| `scopes` | list | oauth | Scopes to request (default: server-advertised) |
| `client_id` | string | oauth | Pre-registered OAuth client ID (skips dynamic registration) |
| `client_secret` | string | oauth | Client secret, when the provider issued one |

#### Custom headers

External URL servers and OpenAPI servers accept an optional `headers:` map.
Each entry is sent on every downstream HTTP or SSE request, and on OpenAPI
operation requests and the readiness HEAD, next to `auth:` or the
OAuth-brokered `Authorization` header. The auth header wins when the same
name is set in both. The OpenAPI spec fetch stays unauthenticated and does
not receive the map. Absent or empty means no extra headers. Values expand
`${VAR}` and `${var:KEY}` the same way `auth.token` does. `gridctl var explain` lists a `headers.<Name>` consumer.
Treat every value as sensitive.
Logs mask registered values. A short literal such as `acme` is masked
everywhere that string appears, the same way an environment value is.
Traces, run records, and status omit the map. Probe errors scrub the
values. Export refuses an inline literal and reports
`mcp-servers[i].headers[j]`, a zero-based index into the sorted names, so
the name and value are not printed. A change reconnects that server.
`gridctl plan` reports `headers changed` without values.

`headers:` is rejected on image, source, local-process, SSH, and A2A
servers. Names must be HTTP tokens. `Mcp-*`, `Content-Type`, `Accept`,
`Host`, `Content-Length`, `Transfer-Encoding`, and `Connection` are
reserved. `Authorization` is rejected when `auth:` is set; without `auth:`
it is allowed. An empty name or value is an error. A value with leading
or trailing space, or a byte the gateway cannot send as an HTTP field
value, is an error.

```yaml
mcp-servers:
  - name: portainer
    url: https://portainer.example/mcp
    auth:
      type: bearer
      token: ${var:PORTAINER_TOKEN}
    headers:
      X-Portainer-API-Key: ${var:PORTAINER_API_KEY}
      X-Tenant: ${var:TENANT}
    description: Portainer, read only
```

`description` is an operator note accepted on every server kind. It is
exported and shown in `gridctl status --json` and `/api/mcp-servers`. It
is not sent downstream and is not a credential.

With `type: oauth`, an unauthorized server deploys in a `needs auth` state
instead of failing the stack; run `gridctl auth login <name>` (or use the
web UI) to authorize once. `gridctl status` shows that server with its
declared kind, not as a container. That login registers the server, including one
added, edited, or enabled by hot reload, with no daemon restart and no
second reload. A login for a name with no enabled server in the applied
stack logs a warning and does not register. The redirect is
`http://localhost:<port>/oauth/callback` unless [`gateway.public_url`](#gateway)
is set, in which case it is `<public_url>/oauth/callback`. Changing `public_url` is restart-only: a reload returns `restart_required` and leaves the callback on the startup value until the daemon is restarted. Tokens are stored
encrypted under `~/.gridctl/oauth/` keyed by the server URL, refresh
automatically, and survive daemon restarts. This replaces the `npx mcp-remote`
bridge for OAuth-protected servers. See `gridctl auth --help`.

### Local Process Server

Runs an MCP server as a local process on the host (stdio transport).

```yaml
mcp-servers:
  - name: local-server
    command: ["npx", "some-stdio-mcp-server"]
```

For OAuth-protected remote servers, prefer an external URL server with
`auth: {type: oauth}` over wrapping `npx mcp-remote` in a local process;
gridctl brokers the flow natively with encrypted token storage.

### SSH Server

Runs an MCP server command over an SSH tunnel.

```yaml
mcp-servers:
  - name: remote-tools
    ssh:
      host: 10.0.0.5
      user: deploy
      port: 22
      identityFile: ~/.ssh/id_ed25519
      knownHostsFile: ~/.ssh/gridctl_known_hosts  # enables strict host key checking
      jumpHost: bastion.example.com               # route through a bastion host
    command: ["/usr/local/bin/mcp-server"]
```

### OpenAPI Server

Turns a REST API into MCP tools by parsing an OpenAPI specification.

```yaml
mcp-servers:
  - name: petstore
    openapi:
      spec: https://petstore3.swagger.io/api/v3/openapi.json
      baseUrl: https://petstore3.swagger.io/api/v3
      auth:
        type: bearer
        tokenEnv: PETSTORE_TOKEN
      operations:
        include:
          - listPets
          - getPetById
```

The `operations` filter runs at tool-generation time: an excluded operation never becomes a tool at all. List raw `operationId` values from the spec, not the generated tool names - the two differ whenever an ID contains characters outside `[a-zA-Z0-9_-]`, and a list of generated names matches nothing.

In the web wizard, the OpenAPI Configuration section's Operations Filter loads the spec on demand (`POST /api/openapi/operations`) and lets you search and select operations by ID, path, method, or tag, writing the raw IDs for you. Because this filter decides what is generated, what it removes cannot be restored from the runtime `tools` whitelist; `tools` is the reversible filter, applied after generation.

### All MCP Server Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **Yes** | - | Unique server identifier |
| `image` | string | Conditional | - | Docker image (container servers). Tags without a digest are mutable; pinning is not a schema requirement |
| `source` | object | Conditional | - | Build from source (see [Source](#source)) |
| `url` | string | Conditional | - | External server URL |
| `port` | int | Conditional | - | Container port for HTTP/SSE transport. Required for non-stdio container servers |
| `transport` | string | No | `"http"` | Transport mode: `"http"`, `"stdio"`, or `"sse"`. Generated Python sources default to `"stdio"` |
| `command` | []string | Conditional | - | Container entrypoint override, local process command, or SSH remote command |
| `env` | map | No | - | Environment variables |
| `execution` | object | No | Omitted (compatibility) | Opt-in container controls or local environment hygiene (see [Execution](#execution)) |
| `build_args` | map | No | - | Docker build-time arguments (container servers only) |
| `volumes` | []string | No | - | Container mounts in `host:container[:mode]` form. The host path or volume name must be non-empty, the container destination must be a clean absolute path, and mode may be `ro` or `rw`. A host part that starts with `./`, `../`, or `~` is resolved against the stack file's directory (`~` against the home directory) when apply or reload loads the stack. `gridctl validate` does not apply that resolution. `gridctl plan` resolves it only when a running daemon compares its own file, and it never prints the resolved path. Named volumes and absolute paths are unchanged. Valid only for image and source containers; every static, reloaded, and autoscaled replica receives the mounts |
| `configs` | []object | No | - | Files copied into each container replica at create time. Image and source servers only. See [Configs](#configs) |
| `network` | string | Conditional | - | Network to join (required in advanced network mode) |
| `ssh` | object | Conditional | - | SSH connection config (see [SSH](#ssh)) |
| `openapi` | object | Conditional | - | OpenAPI spec config (see [OpenAPI](#openapi)) |
| `a2a` | object | Conditional | - | Experimental outbound Agent Card adapter (see [A2A](#a2a)); requires `experimental.a2a` |
| `auth` | object | No | - | External-server authentication: `type: bearer`, `header`, or `oauth` (see [External Server Authentication](#external-server-authentication)). URL servers only |
| `headers` | map | No | - | Extra HTTP headers for external URL and OpenAPI servers (see [Custom headers](#custom-headers)). Values are sensitive. Omitted means no extra headers |
| `description` | string | No | - | Operator note. Accepted on every server kind, exported, and shown in status JSON. Not sent downstream |
| `enabled` | bool | No | `true` | When `false`, the server is validated but not built, started, registered, health-checked, or pinned. It is absent from `tools/list`, prompts, resources, and code-mode search, and it appears in status as `disabled`. `enabled: true` and an omitted key are the same state. A `groups:`, `clients:`, or `limits:` entry that names it stays valid. A disabled container server consumes no `--base-port` index; `--base-port` is only the starting port, and a later enable takes the next free port |
| `tools` | []string | No | - | Tool whitelist. Empty exposes all tools. Hidden tools are rejected on `tools/call` with the same error as an unknown tool. The web wizard populates this from the live stack for running servers, and offers an optional probe of external-URL servers to discover their tools before deploy. Container / stdio / local-process / SSH servers are curated from the Stack sidebar after deploy; OpenAPI servers are curated before deploy with the wizard's Operations Filter (see [OpenAPI](#openapi-server)). Editable live from the Stack sidebar's Tools editor and the Tools workspace. `PUT /api/mcp-servers/{name}/tools` rewrites this field atomically and triggers a hot reload. A candidate that would hide a tool a group `tools:` entry or override names is refused (`400 hidden_tool_reference`) and the file is left unchanged |
| `output_format` | string | No | - | Output format override: `"json"`, `"toon"`, `"csv"`, or `"text"`. Overrides `gateway.output_format` for this server |
| `pin_schemas` | bool | No | - | Override tool schema pinning for this server. `false` disables tool pinning; `true` requires the global verifier to be enabled. Omit to inherit from `gateway.security.schema_pinning.enabled`. Mandatory A2A card trust is independent |
| `ready_timeout` | duration | No | `30s` | Readiness wait for container-based HTTP/SSE servers. Accepts any `time.Duration` string (e.g. `"60s"`, `"2m"`). When a container does not become ready within this window, the container is stopped and removed; re-provisioning it requires a reload or re-apply (the automatic registration retry loop covers external, local process, SSH, OpenAPI, and stdio servers, but cannot respawn a removed container). Ignored for stdio, external, local process, SSH, and OpenAPI servers, which always use the 30s default; a server unreachable past that window is retried automatically once it comes up |
| `ping_timeout` | duration | No | `5s` | Per-ping deadline used by the gateway health monitor. Accepts any `time.Duration` string (e.g. `"10s"`). Tune this when a server's real `Ping` latency can exceed 5s - e.g. HTTP upstreams with many tools or under autoscale spawn load where the default flakes into spurious `context deadline exceeded` errors. Applies to every pingable transport (HTTP, SSE, stdio, local process, SSH, OpenAPI) |
| `restart` | string | No | `always` | Automatic restart for a managed stdio container the health monitor finds stopped. `always` (the default when the field is absent) restarts on any non-running inspect, including a container an operator stopped with `docker stop` or `podman stop`. gridctl cannot see the runtime's manual-stop flag, so unlike Docker's own `always` this revives that container on the next health tick. `on-failure` restarts only a non-zero exit or an OOM kill, with no cap. `on-failure:N` (N from 1 through 4294967295) allows N monitor-initiated restart attempts since registration or the last manual restart, including attempts that fail; a successful handshake does not refill that budget. `no` never restarts automatically. `POST /api/mcp-servers/{name}/restart` and re-apply still work. Invalid values, including `unless-stopped`, `on-failure:0`, and an N above 4294967295, fail validation at `mcp-servers[N].restart`. `unless-stopped` is rejected because gridctl cannot tell an operator stop from a crash. A removed container is not recreated; re-apply does that. Autoscaled servers are not restarted by this policy, and status omits `restartPolicy` for them. The field is accepted and unused on every other server kind, including container HTTP/SSE. Editing it hot-reloads as a server change. Under `always`, a process that exits after every handshake is restarted once per health interval, with no hidden cap |
| `protocol_generation` | string | No | `"auto"` | MCP protocol generation for this server: `"auto"` probes `server/discover` and falls back to the legacy `initialize` handshake; `"handshake"` and `"stateless"` skip the probe and force one generation. An escape hatch for peers the probe misclassifies; leave absent for normal auto-negotiation |
| `protocol_extensions` | []string | No | empty | Client extensions the gateway declares downstream. The only accepted value is `io.modelcontextprotocol/ui`, which sends `mimeTypes: ["text/html;profile=mcp-app"]` on the handshake `initialize`. On a stateless downstream leg the same extension is added only when the gateway synthesizes client capabilities. When an upstream client declares capabilities, those replace the synthesized object after an allowlist: elicitation, sampling, roots, and the UI extension pass with their value bytes unchanged. Anything else, including Tasks, is stripped. Duplicate keys are not forwarded verbatim; a capability present only in an earlier duplicate is still stripped. Handshake `initialize` is not filtered. Absent leaves the handshake unchanged. Any other value fails validation with `must be io.modelcontextprotocol/ui`. A2A and OpenAPI servers fail with `server <name> does not run the MCP handshake` |
| `replicas` | int | No | `1` | Number of independent processes to spawn for this server. Values >1 load-balance JSON-RPC tool calls across replicas using `replica_policy`. Range: 1–32. Not supported for external URL, OpenAPI, or A2A sources. Mutually exclusive with `autoscale`. See [Scaling](scaling.md) |
| `replica_policy` | string | No | `"round-robin"` | Dispatch policy when `replicas > 1` or `autoscale` is set: `"round-robin"` or `"least-connections"` |
| `autoscale` | object | No | - | Reactive autoscaling block. Mutually exclusive with `replicas`. Not supported for external URL, OpenAPI, or A2A sources. See [Autoscale](#autoscale) |
| `telemetry` | object | No | - | Per-server telemetry persistence overrides. See [Per-server Overrides](#per-server-overrides) |

**Type determination rules:**
- Must have exactly one of: `image`, `source`, `url`, `command` (alone), `ssh` + `command`, `openapi`, or `a2a`
- Multiple types in the same server definition is an error

**Transport constraints by type:**

| Server Type | Allowed Transports | Port | Network |
|-------------|-------------------|------|---------|
| Container (image/source) | `http`, `sse`, `stdio` | Required for http/sse | Required in advanced mode, except hardened network-none servers |
| External (url) | `http`, `sse` | Not allowed | Not allowed |
| Local process (command) | `stdio` | Not allowed | Not allowed |
| SSH (ssh + command) | `stdio` | Not allowed | Not allowed |
| OpenAPI (openapi) | Not applicable | Not allowed | Not allowed |
| A2A (a2a) | Not applicable | Not allowed | Not allowed |

### Configs

Optional files copied into an image or source container after create and before start. Every static, reloaded, and autoscaled replica receives the same files. The server form preserves the list and has no fields for it. Switching the whole stack to form mode is refused while any server has `configs`. `gridctl validate` checks the shape and does not open `file` paths. A missing, unreadable, non-regular, or oversized file fails apply, reload, or spawn with an error that names the server and config index. A file over 1 MiB fails at that read.

```yaml
configs:
  - target: /etc/mimir/http.yaml
    content: |
      http_headers:
        X-Scope-OrgID:
          values: ["${MIMIR_TENANT}"]
  - target: /etc/prometheus/extra.yaml
    file: ./prometheus-extra.yaml
    mode: "0440"
    uid: 65534
    gid: 65534
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `target` | string | **Yes** | - | Absolute container path. It must be clean, must not be `/`, and must not be under `/proc`, `/sys`, or `/dev`. Duplicate targets, and a target that matches a volume destination, are rejected |
| `content` | string | One of `content` or `file` | - | Inline file bytes. `${VAR}` and `${var:KEY}` are expanded like `env`. At most 1 MiB. A resolved secret is written into the container layer and is readable by anyone with engine access, the same as a resolved environment variable. Export keeps the authored reference and does not scan free-form text for secrets |
| `file` | string | One of `content` or `file` | - | Path to a regular file on the host. A relative path is resolved against the stack file's directory when the stack is loaded (`~` against the home directory) and read at container create. `gridctl plan` resolves that path only when a running daemon compares its own file, compares the path rather than the file bytes, and never prints the resolved path. A content change does not appear until the stack file changes or the server is recreated |
| `mode` | string | No | `"0444"` | Three or four octal digits (`0444`, `644`, `0640`). An unquoted `0444` is stored as the string `"0444"`. The `0o` prefix is not accepted |
| `uid`, `gid` | int | No | `0` | Owner and group, from 0 through 2147483647 |

At most 64 entries per server. The engine creates a missing parent directory. An existing directory at `target` fails the copy, and an existing regular file is replaced. Export does not bundle `file` entries. CLI stderr and the REST `notice` add `Referenced config files are not bundled; copy them alongside the exported stack.` `execution.mode: hardened` rejects `configs`, because Docker refuses an archive copy into a read-only root. Declare an engine-local volume under `execution.mounts` and seed it separately. See [execution controls](execution.md) and the [example stack](../examples/stack-configs/).

### Execution

Optional per-MCP-server block. Omission preserves existing launch behavior. `mode: hardened` applies to image and source containers; `mode: local` applies to host processes. External URL, OpenAPI, A2A, and SSH servers reject execution declarations. Resources are not covered.

```yaml
execution:
  mode: hardened
  uid: 65534
  gid: 65534
```

Place this block on a stdio container server with readable code for the selected identity, as in the [complete echo example](../examples/execution/stack.yaml). [Execution controls](execution.md#container-profile) lists every container default and numeric bound.

| Field | Type | Applies to | Default and constraints |
|-------|------|------------|-------------------------|
| `mode` | string | Both | Required: `hardened` or `local` |
| `uid`, `gid` | uint32 | Hardened | Required nonzero numeric container IDs |
| `read_only`, `no_new_privileges` | bool | Hardened | Both `true`; explicit `false` is an exception |
| `drop_capabilities` | []string | Hardened | `[ALL]`; explicit `[]` drops none; no capability additions |
| `memory_bytes`, `cpu_millis`, `pids` | integer | Hardened | `268435456`, `1000`, and `128`; finite per-replica limits, swap disabled |
| `network` | string | Hardened | `none` requires stdio without a port or selected server network; `connected` is an explicit exception |
| `seccomp` | string | Hardened | Only `engine-default` |
| `tmpfs` | []object | Hardened | One `/tmp` scratch mount, 64 MiB; entries require `target` and `size_bytes`; `[]` removes scratch |
| `mounts` | []object | Hardened | Empty; entries require an engine-local volume `source` and data `target`; `read_only` defaults to `true`. Replaces server-level `volumes`, which must be empty |
| `inherit` | []string | Local | Empty; names of ambient environment variables allowed into the child; reserved internal credentials remain denied |
| `lookup` | string | Local | `absolute` requires an absolute first command argument; `ambient_path` explicitly selects through the gateway's PATH |

Keys inside this block are strict, including nested mount/scratch keys. Preserve explicit empty lists and false values when editing or exporting. `extends` replaces a whole server by name; redefining it does not deep-merge execution fields. Normalized equivalent settings compare equal, but removing the block changes the contract and requires recreation. Execution-only changes, including simultaneous pool tuning, preserve schema pins.

Validation reports desired settings, not enforcement. Required engine and kernel evidence must succeed before a hardened replica can serve. See [evidence and reload transitions](execution.md#evidence-and-lifecycle) and [local-process limits](execution.md#local-environment-hygiene).

### Source

Build configuration for container images from source code.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | **Yes** | - | Source type: `"git"`, `"local"`, or `"pypi"` |
| `url` | string | Conditional | - | Git repository URL (required for `git`). PyPI always uses the official public index and rejects this field |
| `ref` | string | Conditional | `"main"` for git | Git branch, tag, or commit. For PyPI, required and must be an exact published PEP 440 version; `latest` and ranges are rejected |
| `path` | string | Conditional | - | Local source root (required for `local`, resolved from the stack file). For git sources with `runtime: python`, a clean checkout-relative source or project subdirectory |
| `project_path` | string | No | - | Clean relative Python project subdirectory below a local source root. Valid only for local sources with `runtime: python`, and used when gridctl generates the Dockerfile |
| `dockerfile` | string | No | - | Explicit Dockerfile path relative to the effective source root. Omission selects generated Python when `runtime: python`; otherwise legacy Dockerfile discovery checks `Dockerfile`, `dockerfile`, then `Containerfile` |
| `runtime` | string | No | - | Set to `"python"` to generate a Python image when `dockerfile` is omitted. Implied for `type: pypi`; no other value is accepted |
| `package` | string | Conditional | - | Public PyPI distribution name, required and valid only for `type: pypi` |
| `python` | string | No | compatible version | Python minor version: `3.10`, `3.11`, `3.12`, or `3.13`. Omission selects the lowest compatible version, or `3.12` when metadata has no usable constraint |
| `extras` | []string | No | - | Normalized Python extras to install, such as `[http, cli]` |
| `with` | []string | No | - | Additional validated PEP 508 dependency specifiers passed to uv |
| `packages` | []string | No | - | Conservative Debian package names installed with `apt-get`; values are sorted and deduplicated |
| `auth` | object | No | - | Authentication block for private git repositories (see [Source Auth](#source-auth)). Not accepted for PyPI |

Generated git and local builds require static package metadata in
`pyproject.toml` or `setup.py`; gridctl reads the files as data and never
imports project code on the host. Git `path` and local `project_path` must stay
inside their source roots and may not traverse through an escaping symlink.
The selected project is copied into a gridctl-owned temporary build context,
so generation does not modify the checkout or local source tree. Host virtual
environments, Python caches, and package build outputs are excluded from that
context and its build identity.

Command selection uses the server-level `command` first. Without an explicit
command, gridctl selects the package's only console script, or the one whose
normalized name matches the package. Zero or ambiguous scripts fail before the
image build and ask for an explicit command. A PyPI release whose selected
metadata artifact does not expose console scripts likewise needs `command`.

Generated Dockerfiles use digest-pinned Python slim and Astral uv images and
run as a dedicated non-root user. PyPI installs use the exact `package==ref`.
Git and local projects use `uv sync --locked --no-dev --no-editable` when an
`uv.lock` exists; without one, uv installs the local package and transitive
dependencies are not locked. Host Python and uv are not required.

Before generation, gridctl normalizes, sorts, and deduplicates extras,
additional dependencies, and Debian packages. Invalid values fail validation
before any Dockerfile instruction is generated.

An explicitly non-empty `dockerfile` always selects the custom Dockerfile path,
even when `runtime: python` is present. A default-named Dockerfile merely
appearing in the source tree does not override generated Python. Python-only
installation fields apply to generated builds, not custom Dockerfiles.

Custom Dockerfiles may derive from the [Python MCP runtime base](mcp-runtime-python.md).
That image is a foundation, not a ready server, and is not added as a source
type or generated-Python default. Generated Python 3.10-3.13 behavior stays
unchanged until a separately tested template revision.

Before building a Git source, gridctl fetches current remote refs, resolves the
configured branch, tag, or commit to a full commit SHA, and checks out that
commit in an isolated builder worktree. Concurrent source builds therefore do
not mutate one another or the skill-import cache.

Resolved build plans mark branch refs as mutable while recording the immutable
commit used by the build. Git, local, and PyPI builds receive
content-addressed image tags rather than `latest`. The tag contains a readable
source pin plus a short digest of the effective build inputs. The digest covers
the selected source or artifact identity, Dockerfile, Python selection,
build arguments, server command, and target platform, so changing an
output-affecting input produces a different image identity. Stack planning and
hot reload use the same complete effective MCP-server comparison; Python
options, source auth, build arguments, commands, replica settings, and other
server fields are not silently ignored.

Apply resolves and builds one desired source image per logical server before
checking existing containers or creating replicas. Static replicas and
autoscaled spawns all use that image. An existing container whose image does
not match is replaced. Hot reload prepares a changed source before stopping
the running server when its execution contract is unchanged, so a resolution or build failure leaves the old workload
and its applied declaration in place. A later reload retries the unchanged
desired declaration. Existing git and local stacks that omit `runtime` keep
legacy Dockerfile discovery behavior.

An execution transition has different failure semantics: after capability preflight accepts the new contract, old routes and replicas are retired before source preparation. A failed replacement retains the accepted desired revision without restoring weaker execution. See [execution lifecycle](execution.md#evidence-and-lifecycle).

An unchanged source build is reused only when the image tag and its
`io.gridctl.build-input-digest` label match the resolved plan. Images created
before this label existed rebuild once; the readable tag alone is not accepted
as cache identity. `gridctl apply --no-cache` skips this lookup and rebuilds
without changing the declarative image tag. Built images also carry
`io.gridctl.source-digest` and, when available, sanitized OCI source/revision
and generator/base-image provenance labels. URL credentials, query strings,
fragments, and secret values are never included in those labels.

`gridctl plan` resolves each source into a first-class build action. Text and
JSON output include the declared and resolved source identity, desired image
tag, mutable Git-ref state, and cache expectation. Cache state is `unknown`
when no Docker or Podman daemon is reachable; source resolution still works.
Pass `--show-dockerfile` to include the exact generated Dockerfile used by the
build. Preview output never includes source credentials or runtime secrets.

Apply and reload emit INFO records with `server` and `phase` fields. Python
source builds use `resolving_source`, `preparing_context`,
`generating_dockerfile`, and `building_image`; runtime startup and MCP
registration use `starting_container` and `connecting_server`. Inspect these
records and INFO-level image-build diagnostics in the gateway daemon log with
`gridctl logs [stack] -f`; each build line carries the server name and
`building_image` phase so structured log consumers can filter it per server.
`gridctl logs --server <name>` instead switches to the started container's
stdout and stderr.

Generated Python sources support the official public PyPI index only. They do
not accept private indexes, custom package CAs, unpackaged scripts, or guessed
`python -m` commands. Use an explicit Dockerfile for those cases and for native
dependencies that cannot be satisfied through declared `source.packages`.

The web create-server wizard includes a Python Package template and exposes
generated Python as an explicit source strategy for Git and local sources.
Package version choices come from the bounded backend resolver, and the
Advanced disclosure contains Python, extras, additional dependencies, and OS
packages. Expert YAML mode preserves the complete Python source block, source
credentials reference, server command, and mounts when returning to the form.
Review uses the backend build plan to show the exact pin, resolved identity,
command, Python version, expected image, cache expectation, and generated
Dockerfile before writing the server.

Catalog entries retain host `uvx` behavior by default. Confirmed exact PyPI
entries offer a `Run in a container` toggle. A catalog input marked as a file
path requires an explicit host path, container path, mount mode, and command
that uses the container path before the wizard enables selection. Before
Deploy, Review names the stack file it writes, says whether the gateway is
watching that file, and shows a diff of the file before and after the append,
computed by the gateway. On a gateway that is not watching the stack file,
the wizard does not poll after Deploy; it says the server was added and asks
for Reload config. After the wizard appends a server to a watched stack file,
review polls registration for up to five minutes. It reports unresolved deployment as pending rather than
success and links to server-filtered logs for detailed build phases. Leaving
the review step stops that poll, and returning to review with the same YAML
offers `Check deployment` instead of appending the server again. Attached
and detached server sidebars both show `Python container`, the declared package
or Git pin, resolved artifact or commit, and the actual versioned image.

### Source Auth

Declares how gridctl authenticates when cloning a private git repository at build time. Raw tokens must **never** appear in `stack.yaml` - use `credential_ref` to point at a variable-store key, which is resolved against the live store on every clone.

```yaml
mcp-servers:
  - name: private-mcp
    source:
      type: git
      url: https://github.com/acme/private-mcp.git
      ref: main
      auth:
        method: token
        credential_ref: "${var:GIT_TOKEN}"
    port: 3000
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `method` | string | **Yes** | - | One of `"token"`, `"ssh-agent"`, `"ssh-key"`, or `"none"` |
| `credential_ref` | string | Conditional | - | `${var:KEY}` reference resolved at clone time. Required for `"token"` |
| `ssh_user` | string | No | `git` | SSH username used with `"ssh-agent"` or `"ssh-key"` |
| `ssh_key_path` | string | Conditional | - | Path to a private key file. Supports `~` expansion. Required for `"ssh-key"` |

**Method behavior:**

| Method | Transport | Credential source | Persisted |
|--------|-----------|-------------------|-----------|
| `token` | HTTPS | `credential_ref` (vault) - resolved on every clone | Reference only |
| `ssh-agent` | SSH | Ambient `SSH_AUTH_SOCK` | None |
| `ssh-key` | SSH | `ssh_key_path` on disk | Path only |
| `none` / omitted | HTTPS or SSH | Unauthenticated clone (public-repo path) | None |

**Security rules:**

- Raw PAT or SSH key material must never appear in `stack.yaml`. `credential_ref` is the only credential field persisted to YAML.
- The vault is consulted on every clone so rotating a secret takes effect immediately - there is no on-disk caching of the resolved token.
- Vault references survive `stack.yaml` extends/merges and variable expansion as opaque strings; they are only resolved at apply time inside the orchestrator.
- The skills registry declares the same field names on `skills.yaml` source auth, but `skill update` does not read that block. See [Skill Source Auth](#skill-source-auth).

### SSH

SSH connection parameters for remote MCP servers.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `host` | string | **Yes** | - | Hostname or IP address |
| `user` | string | **Yes** | - | SSH username |
| `port` | int | No | `22` | SSH port (0–65535) |
| `identityFile` | string | No | - | Path to SSH private key. Supports `~` expansion. Falls back to SSH agent |
| `knownHostsFile` | string | No | - | Path to a known_hosts file. When set, enables `StrictHostKeyChecking=yes` instead of the default TOFU (`accept-new`). Supports `~` expansion. Pre-populate with `ssh-keyscan <host> >> <file>` |
| `jumpHost` | string | No | - | Bastion/jump host to route the connection through (`[user@]host[:port]`). Maps to the SSH `-J` flag |

### A2A

The optional `a2a:` declaration is experimental and off by default. Enable
`experimental.a2a: true` or `GRIDCTL_EXPERIMENTAL_A2A=true` to use it.
Without enablement, both validation and apply fail with an error naming the
flag. The outbound adapter supports A2A 1.0 and 0.3 JSON-RPC with bounded text
and inline JSON data. It exposes MCP tools after Agent Card discovery and
mandatory trust verification. No inbound A2A listener, streaming, file download,
SigV4, or interactive authorization flow is provided. Local fixture acceptance
does not establish hosted-agent compatibility or downstream conversation isolation.
See the [example stack](../examples/a2a/stack.yaml) and the
[external verification record](a2a-verification.md) for the real-agent rehearsal
and pending final PR-head acceptance.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `card` | string | Yes | - | HTTPS Agent Card URL; loopback HTTP is allowed only for local fixtures |
| `endpoint` | string | No | Advertised JSON-RPC URL | Explicit operator-authorized RPC destination; does not override card protocol evidence |
| `dialect` | string | No | `auto` | `auto`, `1.0`, or `0.3`; auto prefers compatible 1.0 JSON-RPC interfaces |
| `profile` | string | No | Empty | Empty or `bedrock`; enables Bedrock discovery/session requirements and its `text` media alias |
| `include` | []string | No | Empty | Original skill IDs to expose; empty selects every compatible skill. Generic `send` remains available |
| `timeout` | duration | No | `5m` | Positive RPC timeout |
| `auth` | object | No | No credentials | `type: bearer` and `token: ${var:A2A_TOKEN}` or `${A2A_TOKEN}`; no automatic OAuth acquisition |

The block is mutually exclusive with `image`, `source`, `url`, `command`,
`ssh`, and `openapi`. It requires no container runtime. Replicas greater than
one, autoscale, execution contracts, transport, port, and network are rejected.
Use `a2a.auth`, not server-level `auth`. An explicitly supplied
`a2a.auth.session_id`, even empty or null, is rejected.

`card`, `endpoint`, and `auth.token` support environment and stored-variable
references. Export preserves authored references and rejects literal bearer
tokens. Apply summaries and CLI status classify the source as `a2a`; server
status JSON includes `a2a: true` and `a2aStatus` with negotiated dialect, card
trust state, safe skill omission reasons, and aggregate live/expired/uncertain
counts. It does not expose card/RPC destinations, sessions, or handles.
Health checks report local card trust, not remote task progress or fresh remote
liveness. They do not poll the card in the background.

Destination validation rejects userinfo, fragments, file URLs, and non-loopback
HTTP. Fixture HTTP requires a loopback dial destination, including `localhost`
resolution. The wire transport uses no environment proxy or cookies. Card GET
credentials attach only to the configured card origin. Discovery follows at
most three same-origin redirects. RPC credentials attach only to the explicit
endpoint, or to a card-advertised endpoint with the card's origin. Origin means
normalized scheme, hostname, and effective port. Cross-origin advertisement
without an explicit endpoint fails closed; RPC redirects are never followed.
Bedrock card paths use
`/runtimes/{escaped-arn}/invocations/.well-known/agent-card.json` with the runtime
ARN URL-encoded as a path segment.

The discovery session is random and private to the wire client. Bedrock RPC
requires a separate conversation session; generic endpoints receive no Bedrock
session header. Caller labels, including `--as`, are not task authority. The
capability primitives described in [capability primitives](capability-primitives.md)
are process-local bearer authority, with absolute expiry and replacement/restart
invalidation. Lost handles cannot be recovered from labels or run history.
Each fresh conversation gets a separate Bedrock session, even with the same
caller label. Only verified handles select an existing session. Unrelated reloads
that keep the adapter instance preserve handles; timeout, token, or include edits
replace the instance and invalidate its handles while retaining card trust.

The installed card-trust service is mandatory independently of global schema pinning and
`pin_schemas: false`. Hidden `_agent_card` and `_agent_identity` digest records
belong only to pin evidence, never callable inventories. Identity includes the
canonical configured card URL, full explicit endpoint (including path/query),
dialect, and profile. Timeout, token rotation, and include edits preserve trust.
Configured identity changes report new first-use trust; changed card bytes under
the same identity require approval. Existing pins missing the identity record
also require approval. Storage failures fail closed. Approval requires the
complete `expected_server_hash` (`gridctl pins approve --expect`), performs a
fresh bounded GET, and checks the registration generation and candidate revision
before persistence and publication. Persistence records one bound entry in the
tool approvals log. A stale approval cannot release a newer
candidate or another policy block. Reload preserves card pins on A2A edits and
removal. Observed card drift retires all affected handles immediately. Approval
publishes new authority; it never revives handles from the previous card.

The wire cache caps freshness at 30 seconds, honors shorter HTTP lifetimes,
and coalesces full GETs at expiry with a five-second deadline. `no-cache` and
`no-store` require another fetch. Errors never serve stale data; failure backoff
is one second or valid `Retry-After` up to 30 seconds. Approval bypasses success
reuse but honors failure backoff. Full GETs deliberately replace conditional
revalidation so version-based ETags cannot hide byte-only drift. Idle agents
are not polled. The wire subset supports text and inline JSON; required unknown
extensions, tenants, authentication schemes, and unattested nonempty scopes
are incompatible. Alternative supported media/authentication choices remain
usable, and no authentication or artifact URL is fetched.

#### Tools and capability delivery

The router prefixes each local tool with `server__`:

| Local tool | Arguments | Authority |
|------------|-----------|-----------|
| `send` | Required string `message`; optional object `data`; optional strings `skill_id`, `context_handle`, and `task_handle`; optional boolean `return_immediately` (default false) | No handles starts a conversation; context alone starts new work; both matching handles resume an interrupted task |
| `skill-<sanitized-id>` | Same as `send`, except no `skill_id` | Advisory entry point; sends the original skill ID in metadata, without restricting remote behavior |
| `task_get` | Required string `task_handle`; optional integer `history_length` (zero by default, 0–100) | Reads only the supplied task; never returns its context capability |
| `task_cancel` | Required string `task_handle` | Requests cancellation; only a remote canceled state confirms it |

Unknown properties, raw task/context IDs, caller-selected sessions, and task-only
continuation are rejected. Skills need compatible text input and text/JSON output;
optional `data` additionally requires JSON input. Missing or incompatible explicit
includes fail registration. Otherwise incompatible skills are omitted with safe
reasons. Generic `send` also checks compatibility and any selected `skill_id`.
The include list controls discovery, not semantic authorization inside the agent.

Skill names preserve case and replace each run outside ASCII letters, digits,
underscore, and hyphen with `-`. Empty or duplicate IDs, sanitized collisions,
and generated names longer than 64 ASCII bytes including `server__skill-` fail
registration. The same final name bound applies to send/get/cancel.

```bash
gridctl call agent__send '{"message":"Hello","return_immediately":true}' --format json
gridctl call agent__task_get @private-args.json --format json
```

Create handle-bearing argument files with mode `0600`, manage them yourself, and
protect stdout. Never put handles in shared command examples, shell history, or
projected client configuration. Use HTTPS or another confidential channel for
remote upstream access. Client transcripts, browser devtools, and stdout capture
are outside gateway diagnostic confidentiality. Possession of a valid capability
authorizes its operation only within current group, client, whitelist, rate-limit,
and pin policy. `--as` does not grant task access.

Each result is one JSON envelope in MCP text content. `kind` is `message` or
`task`; direct messages contain ordered `parts`, while tasks preserve separate
`status_messages`, `artifacts`, and `history`. Accepted text and application JSON
remain content, never routing authority. The envelope carries optional handles
(`task_handle`, `context_handle`) and UTC expiration timestamps
(`task_expires_at`, `context_expires_at`), without raw routing IDs. Get and cancel
echo only the verified task handle supplied by the caller, never the parent
context handle. Parts are ordered objects with `type: text` and `text`, or
`type: data` and an application JSON `data` object. Message entries retain
`role` (`user` or `agent`) and `parts`; artifacts retain optional `name` and
`description` alongside their `parts`. Absent collections are omitted.
States are `submitted`,
`working`, `input-required`, `auth-required`, `completed`, `failed`, `canceled`,
or `rejected`. `input-required` and `auth-required` do not create MCP Tasks or
MCP continuation requests: the REST/CLI invocation can complete while remote
work remains interrupted. Out-of-band authorization is the operator's concern.

Messages plus serialized data are limited to 256 KiB. RPC bodies are capped at
10 MiB, and cards at 1 MiB. Unsupported file/raw/URL response parts fail the whole
result. The configured gateway output limit applies to atomic envelopes: whole
application parts, messages, or artifacts can be omitted with
`content_truncated: true`, while every issued handle and valid JSON are retained.
A budget too small for the minimal envelope refuses before dispatch. Non-JSON
format conversion does not rewrite A2A envelopes. Call responses use `no-store`.

#### Bounds, uncertainty, and downstream isolation

The fixed bounds require no tuning fields: per adapter, 1,024 live roots, 8,192
live tasks, and 65,536 retired-ID tombstones; gateway-wide, 4,096 roots, 32,768
tasks, and 262,144 tombstones. Capacity exhaustion refuses new work before send.
Root expiry is absolute at 24 hours, inherited by tasks without sliding renewal.
Terminal tasks remain readable until expiry. Undelivered fresh sends with unknown
outcomes retain capacity for up to 10 minutes, bounded by root expiry. Reclaiming
that lease does not cancel remote work or recover a lost handle.

One send per conversation may run at a time. A verified cancellation for the
same task being resumed has an independent control slot and may overlap that
send. Other conflicting operations fail fast with retryable
`operation_in_progress`. An overlapping cancel supersedes the send's state
update; after both finish, an authorized get must reconcile an interrupted or
terminal state before another new/resume send. Explicit cancellation remains
available after active calls drain. A working/submitted read cannot clear
uncertainty. An ambiguous context-only new turn cannot be recovered through a
sibling task and blocks new/resume mutations until root expiry.

Local timeout, disconnect, or shutdown is not remote cancellation. Fresh blocking
work exposes no handle until its response arrives; choose `return_immediately`
for early polling/cancel access. No automatic mutation retry or exactly-once
guarantee is provided. Operators need provider-native cleanup and quota controls
for orphan work.

Capabilities prevent unauthorized gateway routing by known IDs. They cannot stop
a remote agent from using shared memory, responding to natural-language requests
for another conversation, or inventing previously unseen foreign IDs. Separate
Bedrock runtime sessions reduce accidental sharing but do not isolate external
shared stores or malicious agents. Workloads requiring tenant confidentiality
need downstream enforcement or separate deployments and credentials.

### OpenAPI

OpenAPI specification configuration for API-backed MCP servers.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `spec` | string | **Yes** | - | URL or local file path to OpenAPI spec (JSON or YAML) |
| `baseUrl` | string | No | - | Override the base URL from the spec |
| `auth` | object | No | - | API authentication (see below) |
| `tls` | object | No | - | TLS / mTLS configuration (see OpenAPI TLS below) |
| `operations` | object | No | - | Operation filter (see below) |

**OpenAPI Auth:**

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `type` | string | **Yes** | - | `"bearer"`, `"header"`, `"query"`, `"oauth2"`, or `"basic"` |
| `tokenEnv` | string | Conditional | - | Env var name for bearer token (required when type is `"bearer"`) |
| `header` | string | Conditional | - | Header name (required when type is `"header"`) |
| `valueEnv` | string | Conditional | - | Env var name for header/query value (required when type is `"header"` or `"query"`) |
| `paramName` | string | Conditional | - | Query parameter name (required when type is `"query"`) |
| `clientIdEnv` | string | Conditional | - | Env var name for OAuth2 client ID (required when type is `"oauth2"`) |
| `clientSecretEnv` | string | Conditional | - | Env var name for OAuth2 client secret (required when type is `"oauth2"`) |
| `tokenUrl` | string | Conditional | - | OAuth2 token endpoint URL (required when type is `"oauth2"`) |
| `scopes` | []string | No | - | OAuth2 scopes to request (optional, for type `"oauth2"`) |
| `usernameEnv` | string | Conditional | - | Env var name for username (required when type is `"basic"`) |
| `passwordEnv` | string | Conditional | - | Env var name for password (required when type is `"basic"`) |

**OpenAPI TLS (mTLS):**

Transport-layer TLS configuration. Can be combined with any `auth` type.

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `certFile` | string | Conditional | - | Client certificate file path (required for mTLS, must be set with `keyFile`) |
| `keyFile` | string | Conditional | - | Client private key file path (required for mTLS, must be set with `certFile`) |
| `caFile` | string | No | - | Custom CA certificate file path for server verification |
| `insecureSkipVerify` | bool | No | `false` | Skip server certificate verification (not recommended for production) |

**Operations Filter:**

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `include` | []string | No | - | Operation IDs to include (whitelist) |
| `exclude` | []string | No | - | Operation IDs to exclude (blacklist) |

Cannot use both `include` and `exclude`.

### Autoscale

Reactive autoscaling block - replaces the static `replicas: N` field with a policy that spawns and reaps replicas based on live in-flight load. Supported on container, local-process, and SSH servers. Rejected on external URL, OpenAPI, and A2A sources with a precise YAML-path validation error. `autoscale` and `replicas` are mutually exclusive on the same server.

```yaml
mcp-servers:
  - name: junos
    command: [.venv/bin/python, servers/junos-mcp-server/jmcp.py, --transport, stdio]
    replica_policy: least-connections
    autoscale:
      min: 1
      max: 8
      target_in_flight: 3
      scale_up_after: 30s
      scale_down_after: 5m
      warm_pool: 0
      idle_to_zero: false
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `min` | int | **Yes** | - | Floor on the replica count. Must be `>= 0`; must be `>= 1` unless `idle_to_zero` is true |
| `max` | int | **Yes** | - | Ceiling on the replica count. Must be `>= 1`, `<= 32`, and `>= min` |
| `target_in_flight` | int | **Yes** | - | Target per-replica in-flight request count. The scaler holds the rolling median at or below this. Must be `>= 1` |
| `scale_up_after` | duration | No | `30s` | Window the rolling median must stay above `target_in_flight` before spawning. Minimum `10s` |
| `scale_down_after` | duration | No | `5m` | Window the rolling median must stay below half the target before reaping. Minimum `1m` |
| `warm_pool` | int | No | `0` | Extra idle replicas kept above the load-derived target. `min + warm_pool` is the scale-down floor. `min + warm_pool <= max` |
| `idle_to_zero` | bool | No | `false` | When true, allows `min: 0` and reaps every replica after sustained idle. The first tool call after idle pays a cold-start penalty (see [docs/scaling.md#cold-start-penalty](scaling.md#cold-start-penalty)) |

Full decision-rule walkthrough, cold-start trade-offs, and observability details live in [docs/scaling.md#autoscaling](scaling.md#autoscaling). Live state is exposed via `/api/status` and `/api/mcp-servers` (see [api-reference.md](api-reference.md#get-apistatus)) and the `AUTOSCALE` column of `gridctl status --replicas`.

---

## Override files

An override file merges on top of the stack after `extends` and before variable expansion, so its values may contain `${VAR}` and `${var:KEY}`. For `<dir>/stack.yaml` the discovered file is `<dir>/stack.override.yaml`. A missing sibling is not an error. `--override <path>` selects another file. The selected path is stored and reported as an absolute path. An explicit path that does not exist fails with `override: <path>: file does not exist`. A directory fails with `override: <path>: is a directory`. `--no-override` ignores every override. `apply`, `serve`, `plan`, and `validate` accept both flags; they are mutually exclusive. `reload` does not accept them. It uses the selection the daemon started with. A daemon started with `--watch` also watches the selected override file. Creating, editing, and deleting it all reload. When that file is in another directory, gridctl creates the directory (mode 0700) before watching it. `--no-override` watches no override file.

For a pack-carried stack the override is `~/.gridctl/overrides/<pack-name>.yaml`. `pack apply` passes that path. The file is optional. `enable` and `disable` on a checkout under a locked pack write that file instead of the checkout, even with `--no-override`. `--override` that names the same path is accepted. A different `--override` is refused and nothing is written. The web toggle also refuses a pinned checkout when the daemon was started with `--no-override`.

The document may contain only `mcp-servers`, and that value is a mapping keyed by server name, not the list shape used in `stack.yaml`. A list fails with `override: <path>: mcp-servers must be a mapping of server names`.

```yaml
mcp-servers:
  github:
    enabled: true
    env:
      GITHUB_TOKEN: ${var:GITHUB_TOKEN}
```

Each named server must exist in the base. Scalars and lists replace. `env` and `headers` merge by key, and the override wins. The allowlist is `enabled`, `env`, `tools`, `replicas`, `restart`, `ping_timeout`, `ready_timeout`, `output_format`, and `headers`. Any other field, including `image`, `url`, `command`, `source`, `volumes`, `configs`, `execution`, `auth`, and `autoscale`, fails with `override: <path>: mcp-servers.<name>.<field> is not overridable`. A top-level key other than `mcp-servers` fails with `override: <path>: top-level key "<key>" is not allowed; only mcp-servers is`. A repeated top-level key fails with `override: <path>: top-level key "<key>" is declared more than once`. A repeated server name fails with `override: <path>: mcp-servers.<name> is declared more than once`. An unknown server fails with `override: <path>: mcp-servers.<name> does not exist in the stack`. A new override file written by `enable` or `disable` uses block style.

`gridctl validate` and a stopped-stack `gridctl plan` do not resolve `extends`. An override that names a server only a parent declares is an error when the file has no `extends`. When the file has `extends`, `validate` reports that name as a warning (exit 2 when it is the only finding). A stopped `plan` does not fail when that warning is the only finding, and it does not print a warning-only result. `apply`, a stack loaded into `serve`, and the daemon's reload resolve `extends` first, so that name is an error only when it is absent from the merged stack.

The override cannot change `gateway`, including bind, auth, and origins. `enable` and `disable` write only `enabled`. On the base file, enable removes the key and disable inserts `enabled: false`. On an override, both write the key, including `enabled: true`, because that is how a base `enabled: false` is turned back on. `export` discovers only a sibling `stack.override.yaml`. It emits the base and appends `an override file exists at <path>; pass --with-override to include it` unless `--with-override` is passed. That flag fails with `override: no override file beside <path>; pass nothing to export the base` when the sibling is absent. A pack override under `~/.gridctl/overrides/` is not part of export discovery.

The canvas shows a disabled server muted, with a `disabled` chip and a hollow square `disabled` status dot. A compact card shows a disabled icon beside the server name instead of the chip. The inspector State row reads `disabled`, Restart is not offered while the server is disabled, and the inspector offers Enable or Disable, hides Tools and the MCP catalog while the server is disabled, and lists each overridden field with an `overridden locally` chip. The spec health badge shows `override: <path>` when one is active. A toggle that would write an override returns `override_required` and points at `gridctl enable` or `gridctl disable`. The web UI does not edit the override file.

`--base-port` remains the starting port for container host ports. Skipping a disabled container server does not reserve its index.

## Resources

Supporting containers such as databases, caches, and other services. MCP `execution` controls do not apply to resources; hardening one MCP server does not harden the whole stack.

```yaml
resources:
  - name: postgres
    image: postgres:16@sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94
    env:
      POSTGRES_PASSWORD: "${DB_PASSWORD}"
    ports:
      - "5432:5432"
    volumes:
      - "pgdata:/var/lib/postgresql/data"
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | **Yes** | - | Unique resource identifier |
| `image` | string | **Yes** | - | Docker image. Tags without a digest are mutable; pinning is not a schema requirement |
| `env` | map | No | - | Environment variables |
| `ports` | []string | No | - | Port mappings (e.g., `"5432:5432"`) |
| `volumes` | []string | No | - | Volume mounts (e.g., `"data:/var/lib/postgres"`). A host part that starts with `./`, `../`, or `~` is resolved the same way as a server volume, including a value that becomes relative only after variable expansion. `gridctl validate` does not apply that resolution. `gridctl plan` resolves it only when a running daemon compares its own file, and it never prints the resolved path |
| `network` | string | Conditional | - | Network to join (required in advanced network mode) |
| `enabled` | bool | No | `true` | When `false`, the resource is validated but not started. CLI `enable` and `disable` and the REST toggle do not edit resources; change the file |

**Constraints:**
- Names must be unique and not conflict with MCP server names
- `image` is always required

---

## Clients (per-client access scoping)

The optional top-level `clients:` block restricts which servers and tools each
connecting client can reach. It follows Kubernetes NetworkPolicy semantics:

- **No `clients:` block** → every client sees every tool (the default, and the
  behavior of every stack written before this feature existed).
- **Block present** → a client matching a profile is limited to that profile's
  allow-list; a client matching no profile is governed by `default:`.

```yaml
clients:
  default: deny          # policy for unlisted clients: deny (default) or allow
  profiles:
    cursor:              # stable client identifier (see "Client identity" below)
      servers:           # allow-list of server names; empty = all servers
        - github
    claude-code:
      tools:             # allow-list of prefixed tool names; empty = all tools
        - github__search-repos
        - gitlab__list-issues
    team-bot:
      aliases:           # wire clientInfo.name values that map to this profile
        - "Custom Agent"
      servers:
        - github
```

### Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `default` | string | No | `deny` | Policy for clients matching no profile: `deny` or `allow` |
| `profiles` | map | No | - | Map of stable client identifier → allow-list |
| `profiles.<id>.servers` | []string | No | - | Allowed server names. Empty means all servers |
| `profiles.<id>.tools` | []string | No | - | Allowed prefixed tool names (`server__tool`). Empty means all tools within the allowed servers |
| `profiles.<id>.aliases` | []string | No | - | Raw OAuth identity claims or self-declared client names that resolve to this profile |

A profile's effective scope is the intersection of its `servers:` and `tools:`
allow-lists with each server's own `tools:` whitelist, for both `tools/list`
and `tools/call`. A profile with neither
`servers:` nor `tools:` is listed but unrestricted (sees everything). Unknown
server references (directly or via a tool prefix) fail config validation.

The same profile also gates downstream prompts and resources, and stateless
`tasks/get`, `tasks/update`, and `tasks/cancel`, at the server level. A profile
allows a server when `servers:` is empty or contains it, and `tools:` is empty
or names at least one prefixed tool for that server, whether or not that tool
exists. Servers that fail that test stay hidden. A profile that omits `registry`
from `servers:` still receives registry skill prompts, resources, and Skills over
MCP entries under the global skill policy. A server `tools:` whitelist narrows
tools only; it does not filter that server's prompts, resources, or task relay
on `/mcp`. An out-of-scope read or get is indistinguishable from an absent one.
A caller who cannot see the task server gets the same HTTP 200 `-32602` as a
gateway with no task server (`no connected server declares the
io.modelcontextprotocol/tasks extension`), and nothing is sent downstream.
With several task servers, a caller who can see exactly one is routed to it.
The gateway does not declare the extension and strips it on stateless
downstream requests, so a compliant server answers these methods with
`-32021`, including a task created outside the gateway.
See [POST /mcp](api-reference.md#post-mcp).

### Client identity

In OAuth mode, the verified `identity_claim` (default `sub`) is the access
identifier on handshake, stateless, grouped, and REST tool paths. Raw subjects
are case-sensitive. Map a subject to a readable profile key through `aliases:`:
exact raw aliases take precedence, followed by normalized profile-key and alias
matching. The principal stays unchanged in sessions and access attribution.
The query parameter, header, `clientInfo.name`, REST `client`, and CLI `--as`
are display labels only. They cannot widen the token principal's scope. Each
handshake session is bound to its creator; another principal gets 404
`session expired` on POST, GET, and DELETE without touching the session.

In bearer, API-key, and unauthenticated modes, the following self-declared
identity rules continue to apply.

Enforcement keys on a **stable client identifier** that reconciles the wire
identity with the configuration and UI identity. It is resolved per session, in
priority order:

1. The `client` query parameter on the gateway URL, or the
   `X-Gridctl-Client-Id` header. `gridctl link --client-id <id>` embeds the
   query parameter into the URL it writes, so the identifier assigned at link
   time is exactly the one enforced and displayed.
2. A profile `aliases:` entry matching the connecting client's
   `clientInfo.name`.
3. The normalized `clientInfo.name` (the fallback heuristic).

All identifiers are normalized (lowercased, hyphenated) so configuration, the
wire, and the UI reconcile on one canonical form.

`discovery` is a presentation choice, not an identity or authorization claim. It does not change `AccessID` or `Principal`.

The identifier is self-declared by the connecting client (it sets its own
`client` parameter, header, or `clientInfo.name`). `gridctl call --as` and the
`client` field on `POST /api/tools/call` / `GET /api/tools/discover` send the
same kind of caller-declared label (default `cli`) and do not take it from
conflicting query or header identities. The Tools workspace's
[Try it](tools-workspace.md#try-it) sends the fixed label `ui`. Per-client scoping is
therefore a least-privilege guardrail for cooperating clients, not an
authentication boundary against a hostile client that can choose its own
identity. OAuth mode uses the authenticated branch above instead.

### Scope coverage (v1)

Tools are filtered by the intersection of the profile and each server's
`tools:` whitelist, for both `tools/list` and `tools/call`. A profile
`tools:` entry that names a tool hidden by a non-empty server whitelist is
a warning, not an error: `tool '<server__tool>' is hidden by mcp-servers[<server>].tools and can never be called; the profile may be wider than the whitelist on purpose`. `gridctl validate` exits 2 when that warning is the only finding. Downstream prompts
and resources use the server-level rule above and are not filtered by that
whitelist. Stateless task methods use that same server-level rule and are
not filtered by the whitelist. Registry skill prompts, resources, and Skills
over MCP stay on the skill exposure policy only.

### Reload semantics

The gateway re-resolves each client's scope from the live configuration on every
`tools/list`, `tools/call`, `prompts/list`, `prompts/get`, `resources/list`,
`resources/templates/list`, `resources/read`, `tasks/get`, `tasks/update`,
and `tasks/cancel`. A `clients:` or `groups:`
change applied via hot-reload (file watch or `POST /api/reload`) therefore
takes effect on the next request, including for already-established sessions,
with no restart and no resource-index rebuild required.

### Editing in the web UI

The Tools workspace has an **Access** button that opens a per-client editor:
pick which servers each linked client may reach, and optionally which tools
on a granted server, and save. A save writes that client's profile to the
`clients:` block via an atomic, conflict-detected write and triggers a hot
reload, so the Stack view then reflects the new scope on the next poll.
Saving the first profile creates the `clients:` block, which flips unlisted
clients to the `default:` policy (deny). When other linked clients would lose
access, the editor names them, says that any other unlisted client is denied
too, and offers to keep each linked client's full access (an empty profile,
which is listed but unrestricted), checked by default, as a separate write
after the edited client is saved. With no other linked client, it warns that
unlisted clients will be denied. See [Fleet, Access, and Groups](tools-workspace.md#fleet-access-and-groups).

---

## Limits (rate limits)

The optional top-level `limits:` block enforces call rates at tool-call
dispatch. Omitting the block preserves legacy behavior: nothing is ever
limited. Each entry scopes to exactly one of `client`, `server`, or `tool`.

```yaml
limits:
  rate_limits:
    - server: github             # exactly one of client / server / tool
      calls_per_minute: 30
      burst: 10                  # optional bucket capacity
    - tool: github__search_code
      calls_per_minute: 6
```

### Rate limit fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `client` / `server` / `tool` | string | One of | - | Scope key. `client` is the stable client identifier used by `clients.profiles`; `server` is a stack server name; `tool` is a prefixed name (`server__tool`) |
| `calls_per_minute` | int | Yes | - | Sustained rate; must be positive |
| `burst` | int | No | max(5, rate/6) | Token-bucket capacity: how many calls may land at once before the sustained rate applies |

### Enforcement semantics

In OAuth mode, a `client:` rate limit matches the principal's resolved
`clients.profiles` key: exact raw aliases take precedence over normalized
profile and alias matches. Map subjects to profiles and name those profiles in
the limits. Subjects mapped to the same profile share its bucket; distinct
profiles have separate buckets even when their raw aliases normalize alike.
Declared client labels never select a bucket. An unlisted principal matches no
client-scoped limit, so use server- or tool-scoped limits for default coverage.
Bearer, API-key, and unauthenticated modes retain normalized access-ID matching.

Each entry is a token bucket checked at `tools/call` dispatch. Prompt gets and resource reads are not gated. A call that finds the
bucket empty is denied as an in-band tool error carrying the configured
rate, the scope that tripped, and retry guidance, so agent LLMs stop
retrying instead of burning tokens. Edits hot-reload without restarting any
server. Current state surfaces in `gridctl limits` and `GET /api/limits`.

Earlier releases also supported dollar `budgets:` in this block; that layer
has been removed (see [Usage Observability](usage-observability.md)). A
leftover `budgets:` key is an unknown field. Delete it. `gridctl validate`
names the path and line.

---

## Policy (per-tool call policy)

The optional top-level `policy:` block decides whether a listed tool may be called. It is not `gridctl validate --policy`. That flag evaluates an offline declaration-policy file and does not read this block. Omitting `policy:` preserves legacy dispatch: every listed tool is allowed. An empty `policy: {}` is valid and reports configured, with zero rules and `default: allow`, which also changes no call outcome.

```yaml
policy:
  default: allow
  block_destructive: false
  rules:
    - match: "vault__*"
      action: block
    - match: "vault__list_paths"
      action: allow
    - match: "pagerduty__manage_incidents"
      action: require_approval
```

### Policy fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `default` | string | No | `allow` | Fate of a call that matches no rule and is not caught by `block_destructive`: `allow` or `block` |
| `block_destructive` | bool | No | `false` | After rules, deny a tool whose downstream annotations set `destructiveHint: true` |
| `rules` | []object | No | empty | Ordered matches. The last match wins |
| `rules[].match` | string | Yes | - | `path.Match` glob over the canonical prefixed name (`server__tool`), or a literal prefixed name |
| `rules[].action` | string | Yes | - | `allow`, `block`, or `require_approval` |

`gridctl validate` rejects a `default` other than `allow` or `block`, an empty or unparseable `match`, a literal `match` that is not a `server__tool` name, a literal whose server is not declared, and an unknown `action`. A glob is not checked against server names. Naming a whitelist-hidden tool is not an error. A `require_approval` rule warns (`require_approval is enforced as block until call approvals are supported`) and exits 2 when that is the only issue.

### Evaluation order

Rules are walked in order. The last match wins, and that action decides. This is not the `skills:` order. A `skills:` deny match always beats an allow match, so that block cannot say "block `vault__*` except `vault__list_paths`". A policy rule can, because the later allow is the last match.

If no rule matched and `block_destructive` is true, a tool whose downstream annotations set `destructiveHint` is blocked. Otherwise `default` decides. A tool with no annotations is unaffected by `block_destructive`.

`block_destructive` reads the downstream server's own annotations as indexed at the last tool refresh, not group override hints. A never-started idle-to-zero server has no annotations yet, so its first call is allowed unless an explicit rule matches. Both limits are deliberate.

`require_approval` is parsed and reported as authored. It is enforced as block, with a distinct message, until call approvals exist.

Group sessions resolve exposure-layer aliases to canonical names before the gate. Rules match canonical `server__tool` names only, not a group's rename.

### Denial shape

A denial on `/mcp` (both protocol generations), group endpoints, and code-mode inner calls is an in-band `isError` tool result. It is not JSON-RPC `-32602`. That code means unknown tool, and a blocked tool is still listed. The text never includes arguments:

- rule: `Error: tool blocked by policy (rule 1: vault__*); do not retry` (one-based index and the pattern)
- `require_approval`: `Error: tool blocked by policy (rule 3 requires approval, which this gateway does not yet support); do not retry`
- `block_destructive`: `Error: tool blocked by policy (block_destructive: destructiveHint is true); do not retry`
- default: `Error: tool blocked by policy (default: block); do not retry`

`gridctl call` exits 1 and prints the safe message `tool blocked by policy`. `--format json` carries `outcome.reason` `policy_blocked` and `outcome.gate` `policy`. `POST /api/tools/call` returns HTTP 200 with `error.code` `policy_blocked` and that same safe message, which does not include the rule pattern. A denied call does not reach the downstream server, does not consume a rate-limit token, and does not cold-start a scaled-to-zero server.

Listing is the whitelist's job. `tools/list`, code-mode `search`, deferred `search_tools`, and `GET /api/tools/catalog` still list a blocked tool. A whitelist-hidden name is rejected as unknown before the policy gate runs, even when a rule names it. That is defense in depth: the rule still blocks the tool if a later Tools workspace edit exposes it again.

### Reload, status, and inheritance

A policy-only edit hot-reloads through file watch, `gridctl reload`, and `POST /api/reload` without restarting or recreating a container. `GET /api/policy` returns the authored block and the verdict each pre-whitelist catalog tool would receive, including hidden tools (`exposed: false`). The block is not inherited across `extends`.

A literal rule whose name is absent from the pre-whitelist catalog logs one warning, `policy rule matches no known tool`. A never-started or scaled-to-zero server can still warn, because that catalog falls back to the filtered cache. A rule that names a whitelist-hidden tool does not warn. The warning is not an error.

Releases before this block ignore the key, so a downgrade fails open. A release that rejects unknown keys and does not know `policy:` refuses the file instead.

---

## Groups (tool bundles)

The optional top-level `groups:` block defines named cross-server tool
bundles, each served at its own MCP endpoint `/groups/{name}/mcp`. Groups
are the curation axis. The three axes compose in one sentence: the
per-server `tools:` whitelist narrows what exists, groups curate what an
endpoint shows, client scoping restricts what a client may touch, and all
three intersect. Omitting the block changes nothing; the default `/mcp`
endpoint always serves the full surface. A listed tool can still be
blocked by [policy](#policy-per-tool-call-policy). That gate does not
change the listing.

With `gateway.auth` configured, `/groups/{name}/mcp` and the legacy negotiation hint at `/groups/{name}/sse` require the same credential as `/mcp` on every request. Authentication precedes the group lookup: missing or incorrect credentials return HTTP 401 even for unknown groups; authenticated requests to unknown groups return 404. Group selection is not credential-bound authorization. See [Auth](#auth).

```yaml
groups:
  release:
    description: Release engineering bundle
    servers: [github]                      # include every tool of these servers
    tools: [gitlab__create_merge_request]  # include specific prefixed tools
    exclude: [github__delete_repo]         # subtract, applied last
    overrides:
      github__create_issue:
        name: create_issue                 # exposure-layer rename
        description: "File a release-blocking issue in the release repo."
        read_only_hint: false
        destructive_hint: true
```

### Group fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `description` | string | No | - | Shown in `gridctl groups` and the API |
| `servers` | []string | No | - | Include every tool of these stack servers |
| `tools` | []string | No | - | Include specific prefixed tool names |
| `exclude` | []string | No | - | Subtract prefixed tool names, applied after inclusion |
| `overrides` | map | No | - | Per-tool customization, keyed by canonical prefixed name; keys must be members |

Group names must match `^[a-z0-9][a-z0-9_-]{0,31}$`. A group must include at
least one server or tool.

A `tools:` entry or an `overrides` key that names a tool outside its
server's non-empty `tools:` whitelist is an error. The message is
`tool '<server__tool>' is hidden by mcp-servers[<server>].tools and can never be called`.
Drop the reference or add the tool back to the server whitelist. An
`exclude` entry that names a hidden tool is a warning
(`excluding a hidden tool has no effect`) because it changes nothing.
A server with an empty or omitted `tools:` list is not checked.

On `/groups/{name}/mcp`, a server contributes prompts and resources, and can
relay `tasks/get`, `tasks/update`, and `tasks/cancel`, only when at least one
of its currently aggregated tools passes group membership.
When that relay runs, a compliant server still answers with `-32021`,
because the gateway does not declare the extension.
A server with no aggregated tools is never a group member, so a prompt-only
or resource-only server stays hidden on every group endpoint, and its tasks
are refused with the same error as when no task server exists.
`exclude` is applied first, so a group whose every member tool is excluded
exposes nothing from that server, including its tasks. A group that excludes
only some of a server's tools still exposes that server's prompts, resources,
and tasks. Registry
skill prompts, resources, and Skills over MCP use the global skill policy
and are not filtered by group membership.

### Override fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | No | - | Rename at the exposure boundary (flat, no `__`). Validated against the client-side 64-character `mcp__<group>__<name>` budget and for collisions within the group |
| `description` | string | No | - | Replace the tool's description verbatim |
| `read_only_hint` / `destructive_hint` / `idempotent_hint` / `open_world_hint` | bool | No | - | Inject or override MCP tool annotations. Unset hints pass the downstream server's own annotation through. A set hint is the operator vouching for the tool's behavior |

### Semantics

Renames exist only at the exposure boundary: dispatch, client scoping,
limits, schema pins, and telemetry always operate on canonical
`server__tool` names (an inbound renamed call is translated at the dispatch
entry, and the canonical name stays callable). Calls to tools outside a
group's surface are rejected with a model-readable error naming the group.
Client scoping applies on group sessions exactly as on `/mcp`: a tool the
caller's `clients:` profile excludes stays invisible and denied even under a
rename. Code mode on a group session searches and executes only the group's
surface, with renames shown server-prefixed so sandbox calls round-trip.
Deferred discovery on a group session lists and searches that same surface
under the group's exposure names. `always_expose` still names the canonical
tool; the pinned entry is emitted under the rename. A rename of `search`,
`execute`, `search_tools`, or `call_tool` is rejected. Those names are reserved
for the meta-tools.

Schema-pin fingerprints hash the downstream definitions, so group rewrites
never cause drift; when an upstream tool does drift, `gridctl pins diff`
flags any group whose description override touches it, since the rewrite was
written against the old definition. A rename whose original tool name still
appears in an active skill logs a warning at startup.

Edits hot-reload: tool, prompt, and resource visibility change on the next
request, and task relay follows the same membership on that request.
Connected clients pick up membership changes on reconnect.
Downstream prompts, resources, and stateless task methods follow the membership
rule above. Registry
skill prompts, resources, and Skills over MCP remain governed by the global skill policy.
Link a client to a group with `gridctl link <client> --group <name>`;
consumption appears in `gridctl groups` and `GET /api/groups`.

---

## Skills (exposure policy)

The optional top-level `skills:` block is a global exposure policy for registry skills: it filters which skills the gateway serves via MCP prompts, resources, and Skills over MCP, and which the daemon projects into client skill directories. Omitting the block exposes every active skill.

Not to be confused with [Skill Sources](#skill-sources) (`~/.gridctl/skills.yaml`, a Library display list that `skill update` does not read); this block decides what an already-registered skill may reach.

```yaml
skills:
  default: allow          # fate of a skill matching neither list ("allow" | "deny")
  allow:
    - "incident-*"        # skill-name globs admitted even under default: deny
  deny:
    - "*refund*"          # globs hidden from exposure; deny beats allow
```

### Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `default` | string | no | `allow` | Fate of a skill matching neither list: `allow` or `deny`. |
| `allow` | list of globs | no | — | Skill-name patterns (path.Match syntax) admitted even under `default: deny`. |
| `deny` | list of globs | no | — | Skill-name patterns hidden from exposure. A deny match always wins. |

### Semantics

Evaluation order per skill name: a `deny` match denies (naming the glob as the rule), then an `allow` match admits, then `default` decides. A denied skill is excluded from `prompts/list`, `resources/list`, `prompts/get`/`resources/read` (indistinguishable from an absent skill on the wire), and projection sync — but denial is a filter, never a state change: the skill keeps its draft/active/disabled state, stays visible in the Library and registry API flagged with the matching rule, and `gridctl apply` prints a warning for every active skill the policy hides. Recorded projections of a newly denied skill are skipped and reported, never silently removed. Unparseable glob patterns are rejected at validation.

The policy is global. A `clients:` profile that omits `registry` still receives registry skills allowed by this policy, while downstream prompts and resources follow server membership. This includes `skills/list`, `skills/get`, `resources/directory/read`, and reads under both `skills://registry/` and `skill://registry/`. Denied skills are absent from extension listings and indistinguishable from missing skills on reads. Group endpoints use the same policy without group-membership filtering. Edits hot-reload without container restarts and take effect on the next request. The block is not inherited across `extends` (matching `clients`/`groups`/`limits`). See [Skills over MCP](skills.md#how-skills-reach-the-model) for negotiation and manifest limits; no new stack field enables it.

## Model Preferences

The optional top-level `model_preferences:` block sets model preference defaults and overrides for skill and agent projections. It manages the `model:` frontmatter in files gridctl projects into client directories; it is a preference layer, not enforcement (clients resolve their own model, and env vars or per-invocation parameters outrank projected frontmatter), and it is unrelated to the removed cost-attribution `model:`/`default_model` fields; nothing here measures, estimates, or prices anything.

```yaml
model_preferences:
  skills:
    rewrite: true            # opt-in; default false = surfacing only, nothing on disk changes
    default: sonnet          # applied where the author declared nothing
    overrides:               # exact registry names; beats the author's declaration, raise or lower
      incident-triage: opus
      simple-formatter: haiku
  agents:
    rewrite: true
    default: sonnet
    clients:                 # agents only: values in each rendered client's own vocabulary
      opencode:
        default: anthropic/claude-sonnet-5-5
        overrides:
          reviewer: anthropic/claude-opus-5-5#high
      gemini:
        default: inherit
```

### Fields

Each scope (`skills`, `agents`) carries the same three fields:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `rewrite` | bool | no | `false` | Opts the scope into projection rewrite. False keeps pure pass-through: preferences are surfaced in the UI, CLI, and API but no projected file changes. |
| `default` | string | no | - | Preference applied where the author declared nothing. High blast radius with `rewrite: true`: every projected skill without a declared model is rewritten and forced to copy channel. Prefer `overrides` for early adoption. |
| `overrides` | map | no | - | Exact registry name to preference, applied regardless of the author's declaration, in either direction. Unknown names warn but never error (the skill may arrive later via pack). |

The `agents` scope also accepts `clients`, a map from rendered agent target slug (`opencode`, `copilot`, `gemini`) to an object with two optional fields:

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `default` | string | no | - | Value written as the `model:` key of every agent rendered for that client. |
| `overrides` | map | no | - | Exact agent name to value for that client; a non-empty override beats the client `default`. |

Client values use the client's own model vocabulary and are written verbatim: OpenCode takes `provider/model` with an optional `#variant` suffix (run `opencode models` for exact IDs), Copilot a model name, and Gemini CLI a model ID or `inherit`. Gridctl never translates a Claude alias into a client value, and the author's declared `model:` never reaches a rendered file. Omitting `clients` keeps rendered output byte-identical to a stack without it.

Top-level values are Claude Code model aliases (`default`, `best`, `fable`, `sonnet`, `opus`, `haiku`, `sonnet[1m]`, `opus[1m]`, `opusplan`, `inherit`) or full model IDs. Alias resolution is provider-conditional; gridctl never claims which concrete version an alias resolves to.

### Semantics

Resolution per name: an override beats the author's declaration beats `default`. With `rewrite: true`, `gridctl skill project sync` writes the resolved preference into the projected file's frontmatter, never into the registry canonical, which stays byte-identical (skill pins hash the canonical, so policy can never trip pin drift). A skill projection whose resolved preference differs from its stored frontmatter cannot stay a symlink (the link points at the canonical), so it is forced to copy channel with the reason shown in status output as `copy (model policy)`. Rendered agent dialects (OpenCode, Copilot, Gemini CLI) drop the author's `model` (their vocabularies are not Claude's), reported per sync and in the honor matrix; the top-level `default` and `overrides` rewrite identity copies only. With `rewrite: true`, a rendered agent projection carries `model:` only when `clients.<slug>` resolves a value for that agent (`overrides[name]`, then `default`): the render writes it after `mode` on OpenCode and after `description` on Copilot and Gemini CLI, the lock entry records it as `model_value`, and the sync row detail reads `model preference "<value>" applied (policy)`, adding `author declared "<value>" is not carried` when the canonical declares one. With `rewrite: true`, no top-level `default` or `overrides`, and only `clients` set, the identity copy stays byte-identical to the canonical.

Policy binding: the daemon compiles the block from its loaded stack and applies it on every projection reconcile, including reconciles triggered by hot reload and manual `gridctl reload`; `gridctl skill project sync --stack <path>` applies it from the CLI, and `skill project status --stack <path>` judges staleness against it. A sync running without stack context never reverts a rewritten projection (status shows `model policy: unknown (no stack loaded)`); the explicit off switch is `rewrite: false` (or removing the covering default/override), which reconciles projections back to pass-through and restores symlink channel on the next policy-aware sync. Removing a `clients` value does the same for rendered agent projections, which return to the bytes a stack without `clients` renders. Under a loaded stack, `skill project status` judges every agent projection, rendered ones included, against the bytes a sync would write now: a `model_value` change reads `stale` with `model preference policy changed`, and any other difference (a gridctl upgrade that changes renderer output) reads `stale` with `projection output changed`. Edits hot-reload without container restarts. The block is not inherited across `extends` (matching `clients`/`groups`/`limits`/`skills`).

Lint is advisory, with one exception. The advisory findings are `model-preference-unknown-alias` (a top-level value is neither a known alias nor shaped like a model ID; client values are never alias-checked), `model-preference-client-value-shape` (an OpenCode client value is not shaped like `provider/model[#variant]`), `model-preference-unhonored` (agents resolve a top-level preference under rewrite for a rendered target that has no `clients` value, listed per target with the remedy `set model_preferences.agents.clients.<slug>`; skills list the targets that ignore the key), and `model-preference-portability` (top-level `model:` in a SKILL.md is rejected by spec-strict consumers outside Claude Code; `metadata` is the portable placement). Warnings never block a deploy, and `gridctl validate` exits `2` while any remains. The exception is structural errors inside `clients`: a key that is not a rendered agent target (including `claude-code`, which takes the top-level fields), a `clients` block under `skills`, an empty or whitespace-only override value, a whitespace-only `default`, and an entry with no value. An explicit `default: ""` beside a non-empty override cannot be told apart from an omitted `default` and is accepted (it resolves to no value). These are validation errors (`gridctl validate` exits `1`), `gridctl apply` and hot reload refuse the stack, and `skill project sync --stack` and `skill project status --stack` exit `2` naming the field.

## Link (declared clients)

The optional top-level `link:` block declares which LLM clients should be
connected to this stack's gateway. `gridctl apply` reconciles it once the
gateway is healthy: each declared client is linked exactly as `gridctl link`
would, idempotently. Omitting the block preserves legacy behavior — linking
stays a manual step.

```yaml
link:
  - claude                # shorthand: client slug only
  - claude-code
  - client: cursor        # object form for options
    group: dev            # link the group endpoint; entry name defaults to gridctl-dev
    client_id: cursor     # stable identifier for a clients: access profile
    discovery: deferred   # per-link tools/list projection; deferred or full
    name: gridctl         # server entry name override in the client config
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `client` | string | **Yes** | - | Client slug (same set as `gridctl link`: claude, claude-code, cursor, windsurf, vscode, gemini, antigravity, opencode, grok, continue, cline, anythingllm, lmstudio, roo, zed, goose) |
| `group` | string | No | - | Tool group whose endpoint to link; must exist in `groups:`. The entry name defaults to `gridctl-<group>` |
| `client_id` | string | No | - | Client identifier embedded on the gateway URL: display-only in OAuth mode, otherwise a per-client scope selector. Not defaulted: existing imperative links carry no identifier, and defaulting one would conflict with them on first reconcile |
| `discovery` | string | No | stack mode | `deferred` or `full`. Written as a `discovery` query parameter. A presentation choice, not an authorization claim |
| `name` | string | No | `gridctl` | Server entry name in the client config |

Reconcile semantics:

- **Additive and idempotent.** Declared clients are linked if installed;
  already-linked clients are silent no-ops. Removing an entry never unlinks
  anything — removal stays explicit via `gridctl unlink`, `gridctl destroy
  --unlink`, or the Connections workspace.
- **Link if present.** A declared client that is not installed on this
  machine warns and skips; stack files travel between machines with
  different clients installed, so this is never an error.
- **Conflicts are never overwritten.** An existing foreign entry under the
  target name warns with a `gridctl link <client> --force` hint.
- **Apply-time only.** `link:` edits take effect on the next `gridctl
  apply`; the file watcher never writes client configs. `gridctl plan` shows
  pending link actions in a separate section (JSON: `clientLinks`).
- **One entry per client.** Linking two groups into the same client is not
  supported in v1.
- **Not inherited across `extends`** (matching `clients:`, `groups:`, and
  `limits:`).
- With a `link:` block present, `apply --flash` is ignored with a notice
  (the block owns the linking decision).

## Experimental (feature flags)

The optional top-level `experimental:` block enables registered experimental
feature flags by name. Omitting the block preserves legacy behavior — every
flag defaults to off, and an unchanged stack.yaml behaves identically across
upgrades.

```yaml
experimental:
  some_flag: true  # hypothetical; see the Registered flags table below
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `<flag name>` | bool | No | `false` | Enables the named experimental flag. Keys are snake_case and spelled identically to the stable config key the feature graduates to |

Registered flags:

| Flag | Stage | Since | Description |
|------|-------|-------|-------------|
| `a2a` | experimental | 1.0.0 | Outbound A2A JSON-RPC tools with mandatory card trust and bearer capabilities. Off by default; graduation decision due by 1.1.0 |
| `transport_dual_stack` | graduated | 0.1.0 | MCP 2026-07-28 transport dual-stack; always on, per-server pinning via `protocol_generation` |

Semantics:

- **Warnings, never errors.** An unknown flag name warns at `gridctl apply`
  and `gridctl validate` and is ignored; the warning lists the valid names
  when any experimental flags are registered, and says "no experimental
  flags are registered in this build" otherwise. A graduated or removed
  flag name warns with a specific migration message. Feature-specific validation
  still applies: an `a2a:` declaration without effective `a2a` enablement is an error.
- **Env override.** Each flag can be overridden per process with
  `GRIDCTL_EXPERIMENTAL_<NAME>` (upper snake_case), accepting the
  `strconv.ParseBool` vocabulary: `1`, `t`, `T`, `TRUE`, `true`, `True`,
  `0`, `f`, `F`, `FALSE`, `false`, `False`. The env value beats the YAML
  value; an unset variable defers to YAML; an unparseable value warns and
  is ignored.
- **Visibility.** Enabled flags appear in `GET /api/status` as `features`
  (with display metadata in `feature_details`), in `gridctl status --json`,
  and as a read-only chip plus per-flag rows in the web UI. Flags cannot be
  toggled from the UI; stack.yaml stays user-owned.
- **Hot reload.** Editing the block on a running stack re-resolves flags
  without restarting any containers.
- **Lifecycle.** Flags graduate by promotion to a real config block; the
  full lifecycle (stages, deadlines, and the graduation clock) is
  documented in [CONTRIBUTING.md](../CONTRIBUTING.md#experimental-feature-flags).

## Skill Sources

`~/.gridctl/skills.yaml` is the Library source list. It is read for auto-update display. `gridctl skill update` and the background checker do not consult it. Imports and later updates authenticate from the origin sidecar and `skills.lock.yaml` written at import.

`skills.lock.yaml` is stamped at the lowest version that can represent its sources. Version 6 is written only when at least one source has `kind: local` (a directory import, with per-skill `tree_hash` and an empty `commit_sha`). Files without a local source keep their previous stamp. This build refuses a file newer than version 9. An older gridctl refuses a version 6 file, including unrelated skill and pack commands. Remove the local sources with this build before downgrading. Version 7 is written when a pack record has external sources or a source carries a pack member marker. An older gridctl refuses that file too. Remove the pack with this build before downgrading. Version 8 is written when a pack record has `lock` or `fragment`, or a member source has `locked_by`, and no hooks. An older gridctl refuses that file, including unrelated skill updates. Remove the pack with this build before downgrading. Version 9 is written when a pack record has a non-empty hook selection. An older gridctl refuses that file, including unrelated skill and pack commands. Remove the pack with this build before downgrading. Files without those keys keep their previous stamp. A pack record's `requires` string does not stamp a new version. An older reader drops that key on its next write. Local paths are not portable: a YAML `gridctl export --output` omits those sources from the generated `skills.yaml` and prints `export: N local skill source(s) omitted from skills.yaml (local paths are not portable)`. JSON and stdout exports have no sidecar.

```yaml
# Display list only. auth: blocks here are not read on update.
defaults:
  auto_update: true
  update_interval: 24h

sources:
  - name: public-skills
    repo: https://github.com/acme/public-skills
    ref: main

  - name: private-skills
    repo: https://github.com/acme/private-skills
    ref: v1.2.0
    auth:
      method: token
      credential_ref: "${var:GIT_TOKEN}"

  - name: private-ssh
    repo: git@github.com:acme/private-skills.git
    auth:
      method: ssh-agent
```

### All Skill Source Fields

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `name` | string | No | Derived from repo URL | Unique source name |
| `repo` | string | **Yes** | - | Git repository URL (HTTPS or SSH) |
| `ref` | string | No | Default branch | Branch, tag, or semver constraint (e.g. `^1.2`) |
| `path` | string | No | - | Subdirectory containing `SKILL.md` files |
| `auto_update` | bool | No | Inherits `defaults.auto_update` | Shown on the Library source list. Does not enable or disable background checks |
| `update_interval` | duration | No | Inherits `defaults.update_interval` | Shown on the Library source list (e.g. `1h`, `24h`). Nothing polls on this value |
| `auth` | object | No | - | Declared auth block. Not consulted by `skill update` (see [Auth](#skill-source-auth)) |

### Skill Source Auth

Optional `auth:` field names. Raw tokens must **never** appear in `skills.yaml`. This block is not consulted on update.

`skills.yaml` `auth:` is not consulted by `gridctl skill update` or the background checker. The Library source list reads the file for auto-update display. The authentication a later update or check uses is the one written to the origin sidecar and `skills.lock.yaml` at import: a `--vault-key` reference, or the absolute `--ssh-key` path. The background checker reuses a stored ssh-key path. It skips any source with a vault reference, because the checker has no variable-store resolver.

```yaml
auth:
  method: token
  credential_ref: "${var:GIT_TOKEN}"
```

| Field | Type | Required | Default | Description |
|-------|------|----------|---------|-------------|
| `method` | string | **Yes** | - | One of `"token"`, `"ssh-agent"`, `"ssh-key"`, or `"none"` |
| `credential_ref` | string | Conditional | - | `${var:KEY}` reference. Required for `"token"` in this schema. Updates resolve the reference written at import, not a value declared only here |
| `ssh_user` | string | No | `git` | SSH username used with `"ssh-agent"` or `"ssh-key"` |
| `ssh_key_path` | string | Conditional | - | Path to a private key file. Required for `"ssh-key"` in this schema. A path declared only here is not persisted |

**Method behavior** (import-time auth from CLI flags and the REST `auth` object, which is what updates read):

| Method | Transport | Credential source | Persisted |
|--------|-----------|-------------------|-----------|
| `token` | HTTPS | `credential_ref` (vault) - resolved on every clone/fetch | Reference only |
| `ssh-agent` | SSH | Ambient `SSH_AUTH_SOCK` | None |
| `ssh-key` | SSH | `ssh_key_path` on disk (optionally decrypted with `GRIDCTL_SSH_KEY_PASSPHRASE`, re-read from the environment and never stored) | Path only, written to the origin sidecar and lockfile at import |
| `none` / omitted | HTTPS or SSH | Ambient `GITHUB_TOKEN` env for HTTPS; `SSH_AUTH_SOCK` for SSH | None |

**Security rules:**

- Raw PAT or SSH key material must never appear in `skills.yaml`, the lock file, or origin sidecars.
- Two non-secret fields are persisted at import: `credential_ref`, and the ssh key path (`ssh_key_path` in the lockfile, `sshKeyPath` in the origin sidecar). The live variable store is consulted on every remote operation that carries a reference, so rotating a secret takes effect immediately. The passphrase is re-read from `GRIDCTL_SSH_KEY_PASSPHRASE` and is never written. Literal and piped tokens persist nothing.
- `skills.yaml` `auth:` is not consulted by `skill update`. The persisted path is the one written to the origin sidecar and lockfile at import, not a path declared only in `skills.yaml`.
- Prefer `credential_ref` over embedding credentials in the `repo` URL (`https://TOKEN@host/...`). Any userinfo or known PAT patterns that do leak into errors and logs are scrubbed by the redaction layer, but vault references keep them out of on-disk state entirely.
- The CLI equivalents are `--auth-token <pat>` (ephemeral, not persisted), `--vault-key <key>` (persisted as `credential_ref`), and `--ssh-key <path>` (persisted as an absolute path) on `skill add` / `skill try`.

---

## Variable Expansion

String values in the configuration support variable expansion:

| Pattern | Description |
|---------|-------------|
| `$VAR` | Simple environment variable reference |
| `${VAR}` | Braced environment variable reference |
| `${VAR:-default}` | Use default if variable is undefined or empty |
| `${VAR:+replacement}` | Use replacement if variable is defined and non-empty |
| `${var:KEY}` | Variable store reference (error if key not found). Canonical syntax. |
| `${vault:KEY}` | Deprecated alias for `${var:KEY}`. Logs a one-shot warning per process. Removed at v1.0. |
| `${secret:<provider>/<path>}` | External provider reference. Stays literal until apply or reload. No `:-` or `:+` operand. See [Providers](#providers). |

Variable expansion is applied to string values across all configuration sections including `env`, `token`, `url`, MCP-server and resource `volumes` entries, `configs` `content` and `file` paths, and values merged from an override file. A `${var:KEY}` whose every consumer is a server or resource with `enabled: false` does not block apply when a store is present. A key with any enabled consumer still refuses with `missing variable(s)`.

An encrypted store loads locked. `gridctl apply` and `gridctl serve` unlock it from `GRIDCTL_VAULT_PASSPHRASE` or from the file named by `GRIDCTL_VAULT_PASSPHRASE_FILE`; `gridctl apply` in a terminal prompts once when the stack references the store, and `--passphrase-stdin` reads the passphrase from a pipe (see [Variables](cli-reference.md#variables)). With a locked store and neither variable set, `apply` without a terminal, and `plan` and `reload`, refuse an unresolved `${var:KEY}` with `variable store is locked; could not resolve: <KEYS>` instead of `missing variable(s)`. A `${var:KEY}` that resolves from the environment while the store is locked loads and logs a warning naming the key, and `secrets.sets` logs that it injected nothing. See [Vault is locked](troubleshooting.md#vault-is-locked).

Stack export is a separate, non-resolving operation: the CLI, REST export endpoint, and web Export YAML action preserve authored expressions instead of substituting values. Nonempty inline literals and default/replacement operands in recognized sensitive fields block export, even when a sensitive-looking environment key actually holds nonsecret configuration. Use references without literal fallback operands in those fields, and provision recipient variables separately. Ordinary defaults and mixed reference/literal strings are preserved, so review authored literals before sharing. This does not change runtime expansion or raw spec editing. See [export semantics](cli-reference.md#export-semantics) for the field policy and inheritance limits.

### Variables vs Secrets

The variable store is unified: it holds both secrets and non-sensitive
configuration. The on-disk metadata distinguishes them:

| Stored as | CLI | Behaviour |
|-----------|-----|-----------|
| Secret (default) | `gridctl var set KEY` | Encrypted at rest when the store is locked; values are replaced with `[REDACTED]` in logs. |
| Plaintext | `gridctl var set KEY --value value --plaintext` | Stored alongside secrets but kept legible in logs and the web UI. |

Secrets and plaintext variables share the same lookup path: `${var:KEY}`
works for both. The unification means a `stack.yaml` can carry environment
knobs (region, cluster ID, account ID) without leaking them through redaction
fatigue, and without forcing the operator into a parallel `.env` workflow.

`gridctl var set --type {string|json|list|number|bool}` records a type
metadata field for each entry. PR 1 records the type only; PR 2 will wire
type-aware expansion so a `type=json` value can unmarshal directly into a
YAML mapping.

Stored records may also carry value-free `description`, `docs`, `example`, and
`deprecated` metadata. JSON import and export use those field names. `.env`
round trips use JSON-quoted `# @description=`, `# @docs=`, `# @example=`, and
`# @deprecated=` comments immediately before the variable. A blank line or a
consumed assignment resets pending markers.

### Variable declarations

An optional top-level `variables:` map documents prerequisites without
supplying values:

```yaml
variables:
  GITHUB_TOKEN:
    required: true
    secret: true
    type: string
    description: Token used by the GitHub server
    docs: https://docs.github.com/authentication

mcp-servers:
  - name: github
    env:
      GITHUB_TOKEN: ${var:GITHUB_TOKEN}
```

Defaults are `required: false`, `secret: true`, and `type: string`.
Declarations are advisory: they never contain defaults or values, participate
in expansion, write the store, prompt, or make a previously valid apply fail.
Across `extends`, parent declarations are inherited, child documentation
replaces parent text only when supplied, `required: true` wins in either layer,
and conflicting explicit type or sensitivity declarations are rejected. A
plaintext declaration cannot weaken a stored secret.

---

## Name Uniqueness

All names across MCP servers and resources share a single namespace. The following conflicts are rejected:

- Duplicate names within MCP servers or resources
- A resource name matching an MCP server name
