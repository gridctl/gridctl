# Examples

Example stacks demonstrating Gridctl patterns and capabilities.

## 🚀 Quick Start

```bash
gridctl apply examples/getting-started/quick-start.yaml
```

The quick start needs Node.js 24 or later for `npx` and no container engine. The first container example is `python-sources/pypi.yaml` (Docker or Podman).

## 📁 Categories

| Folder | Description |
|--------|-------------|
| [🎯 getting-started/](getting-started/) | [quick-start.yaml](getting-started/quick-start.yaml) serves a live tool with no container engine; the other stacks are placeholders that exercise structure only. The first container example that serves a tool is [python-sources/pypi.yaml](python-sources/pypi.yaml) |
| [🔌 transports/](transports/) | MCP transport types: local process, SSH, HTTP, SSE, and external-server auth |
| [📦 platforms/](platforms/) | Third-party MCP servers: remote OAuth endpoints, containers, and host processes |
| [Python sources](python-sources/) | Generate Python containers from exact PyPI releases or packaged source projects |
| [Python runtime base](python-runtime/) | Recipe included in v1.0.0-rc.2: manual derivatives of the Python MCP runtime foundation image. Not a published supported image |
| [Execution controls](execution/) | Included in v1.0.0-rc.2: opt-in container restrictions and per-replica enforcement evidence |
| [Stack config files](stack-configs/) | Inline and stack-relative files copied into container servers |
| [Security evidence](security-evidence/) | Included in v1.0.0-rc.2: partial, stale, suppressed, unknown, and N/A states for `gridctl doctor --security` |
| [Stack declaration policy](stack-declaration-policy/) | Opt-in included in v1.0.0-rc.2: offline `validate --policy` fixture, policy file, and CI workflow design |
| [🔗 openapi/](openapi/) | Turn REST APIs into MCP tools via OpenAPI specs |
| [MCP Apps](mcp-apps/) | Remote MCP App server with the UI client extension |
| [🔐 access-control/](access-control/) | Tool filtering, per-tool call policy, and per-client scoping |
| [⚡ code-mode/](code-mode/) | Reduce context window with search + execute, or with deferred `search_tools` and `call_tool` |
| [🔒 gateways/](gateways/) | Bridge to existing infrastructure |
| [🖇️ declarative-link/](declarative-link/) | Auto-link LLM clients on apply with a `link:` block |
| [🔑 secrets-vault/](secrets-vault/) | Encrypted variables, variable sets, and external secret providers |
| [📈 autoscale/](autoscale/) | Reactive autoscaling of MCP server replicas |
| [🧳 portable-stack/](portable-stack/) | Stack that stays committable by keeping every per-environment value in the variable store |
| [🎒 portable-pack/](portable-pack/) | Pack repo: skills, agents, a Claude Code hook, rules, a local-process stack, and a commented external source example behind one `gridctl-pack.yaml` |
| [🔭 tracing/](tracing/) | Distributed tracing, OTLP trace export, and opt-in OTLP metrics |
| [Run records](runs/) | Included in v1.0.0-rc.2: opt-in metadata-only persisted dispatch records |
| [📋 registry/](registry/) | Skills and agents registry ([agentskills.io](https://agentskills.io) spec) |
| [🧪 _mock-servers/](_mock-servers/) | Test servers for development |

## 🎬 Recommended Path

1. **Start here**: `getting-started/quick-start.yaml` - a live tool with no container engine (the pinned MCP reference server as a local process, schema pinning set to `block`)
2. **First container**: `python-sources/pypi.yaml` - the first container example that serves a tool (`fetch` from pinned `mcp-server-fetch` 2026.8.18); then `daily.yaml` for PyPI and Git together
3. **Stack structure**: `getting-started/mcp-basic.yaml` - networking and tool filtering with digest-pinned alpine placeholders (no live tool)
4. **Real MCP servers**: `transports/local-mcp.yaml` - actual MCP server logic via stdio transport
5. **Platforms**: `platforms/github-mcp.yaml` - third-party MCP servers
6. **OpenAPI**: `openapi/openapi-basic.yaml` - turn any REST API into MCP tools
7. **Registry**: `registry/registry-basic.yaml` - Skills as MCP prompts, resources, and Skills over MCP manifests (imports also discover agents)
8. **Packs**: `portable-pack/` - one manifest importing skills, agents, a Claude Code hook, rules, and a local-process stack as a unit, with a commented external source example
9. **Scaling**: `autoscale/autoscale-basic.yaml` - reactive autoscaling of MCP replicas

> **Note:** Getting-started structure examples use digest-pinned `alpine:3.22` placeholders (`sleep`) to focus on infrastructure concepts, not MCP server logic. `getting-started/quick-start.yaml` serves a live tool as a local process; the first container example that serves a tool is `python-sources/pypi.yaml`.
> Transport and platform examples include real MCP server implementations.

## 📊 Feature Matrix

| Example | Transport | Demonstrates |
|---------|-----------|--------------|
| quick-start | stdio (host process) | Pinned reference server via npx, tool allowlist, schema pinning `block`, no container engine |
| mcp-basic | http (containers) | Multiple servers, tool filtering |
| skills-basic | http (container) | Skills registry alongside a stack |
| local-mcp | stdio | Local host processes |
| ssh-mcp | ssh+stdio | Remote servers over SSH |
| external-mcp | http, sse | External URL servers |
| external-auth | http | External-server auth: oauth, bearer, header, and extra headers |
| atlassian-mcp | http (remote URL) | Hosted platform server with OAuth brokering |
| chrome-devtools-mcp | stdio (host process) | Browser automation via npx |
| context7-mcp | stdio (host process) | Library docs via npx |
| github-mcp | stdio (container) | Official containerized platform server |
| pypi | stdio (generated container) | Exact public PyPI release, automatic console command, pinned Python/uv bases |
| daily | stdio (generated containers) | Exact PyPI release and commit-pinned Git project in one stack |
| python-runtime/locked | stdio (custom Dockerfile) | Locked-project derivative of the Python runtime base with UID 10001 |
| python-runtime/hashed | stdio (custom Dockerfile) | Hashed-wheel derivative of the Python runtime base with UID 10001 |
| execution/stack | stdio (container) | Non-root echo server with finite resources, read-only root, bounded scratch, and network none |
| stack-configs | stdio (container) | Inline and stack-relative files copied into a container; `./` volume source |
| zapier-mcp | http (remote URL) | Hosted platform server with OAuth brokering |
| openapi-basic | openapi | REST API as MCP tools, operation filtering |
| openapi-auth | openapi | Bearer, header, query, OAuth2, basic auth, and mTLS |
| mcp-apps/stack | http (remote URL) | Downstream resources and prompts, MCP Apps client extension |
| tool-filtering | http (containers) | Server-level tool whitelists |
| read-only-secrets | http (container) | Per-tool `policy:` that blocks `vault__*` and allows `vault__list_paths`; alpine placeholder |
| per-client-scoping | http (containers) | `clients:` blocks restricting servers and tools per client |
| code-mode-basic | http (containers) | Search + execute meta-tools |
| deferred-discovery | http (container) | Deferred `search_tools` and `call_tool` without code execution; placeholder container |
| gateway-basic | http | Gateway to an existing MCP server, tokenizer config |
| gateway-remote | http | Authenticated remote gateway access through HTTPS or an encrypted tunnel |
| [gateway-oauth](gateways/gateway-oauth.yaml) | http behind HTTPS proxy | OAuth resource-server mode, external issuer, resource audience, and explicit origins; replace deployment values before use |
| var-basic | stdio, http | `${var:KEY}` references and value-free `variables:` declarations |
| var-sets | http (containers) | Variable sets fanning out to all workloads |
| var-sets-scoped | stdio | Variable sets scoped to named servers and resources |
| providers | stdio | External `exec` and `onepassword` providers with `${secret:}` references |
| vault-basic | stdio, http | Deprecated `${vault:}` alias (regression fixture) |
| autoscale-basic | stdio | Reactive autoscaling with `autoscale:` |
| otlp-jaeger | - | Gateway OTLP trace export |
| otel-collector | - | Gateway OTLP trace and metrics export to a local collector |
| runs/stack | - | Opt-in metadata-only persisted dispatch records |
| registry-basic | stdio | Skills as MCP prompts, resources, and Skills over MCP manifests, single server |
| registry-advanced | stdio | Two servers; comments show cross-server `allowed-tools` |
| model-preferences | http | Model preference defaults for projected skills and agents |
| skills.yaml | - (skill sources) | Remote git skill sources; Library auto-update display, not `skill update` |
| declarative-link | stdio (container) | `link:` block, `groups:` endpoints |
| portable-stack | http (containers) | Committable stack, all values from the variable store |
| portable-pack | - (pack manifest) | Skills, agents, rules, wiring, a local-process stack, and a commented external source example from one manifest |
| declaration-policy-demo | http (container) | Offline `validate --policy` against digest-pinned images and pinning block |

## Dependency references

Runnable public images in these stacks are pinned to a reviewed multi-platform index digest with a version tag. Direct `npx` selectors use an exact release. Exact versions are not a transitive lock, and a digest is content-addressed, not publisher-verified.

Reviewed on 2026-09-14 (linux/amd64 and linux/arm64 unless noted):

| Selector | Pin | Notes |
|---|---|---|
| alpine:3.22 | sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce | Official index; also linux/arm/v6, arm/v7, 386, ppc64le, riscv64, s390x |
| python:3.13-alpine | sha256:7415fbc3c9e4979cc717d92377ab2bc7b2b4a2af1ac03cc52b5f3f88efedaf3a | Official index |
| postgres:16 | sha256:f1c3376c26f2609ab9f29f71f824103fe2fcd8ee0346485cb6122a4f93df6f94 | Official index |
| ghcr.io/github/github-mcp-server:v1.12.1 | sha256:0ba840c46a237879c8300e7fddb0b6347f20e029ccb9cbe2ce4a943daa1ff560 | linux/amd64, linux/arm64 |
| chrome-devtools-mcp | 1.9.0 | npm latest at review |
| @upstash/context7-mcp | 4.1.0 | npm latest at review |
| @playwright/mcp | 0.0.80 | npm latest at review |
| mcp-remote | 0.14.2 | npm latest at review; README Claude Desktop setup snippet |

Placeholder private or fake images stay as authored (`ghcr.io/org/...`, `example/fetch:1`, `my-mcp:latest`, `my/filesystem-mcp:latest`, `my-image:latest`). They are listed in `examples/reference-exceptions.txt` and must not be swapped for unrelated public software.

Excluded from this pin policy: commented sketches, local mock-server paths, host `sleep` commands, variable-only selectors, schematic `npx some-stdio-mcp-server` forms, API status payloads, and runtime-generated `gridctl link` client wiring. Public setup snippets, including the README Claude Desktop `npx` bridge, are pinned.

Owner: repository maintainers. Cadence: when adding or changing runnable examples or public setup snippets; review pins when promoting a new upstream release, and at least quarterly. Check with `task examples:check`, which builds `./gridctl`, validates every runnable example stack, and runs the pin check (`task examples:refs` alone requires an existing `./gridctl`). `task verify` and Gatekeeper run the same task. A new YAML file under `examples/` that is not a stack needs an exclusion in `scripts/example-stacks.sh`.

## 💻 Usage Pattern

Most examples follow the same deployment pattern. The [stack declaration policy](stack-declaration-policy/) fixture is evaluated with `gridctl validate --policy` and is not a deploy demo.

```bash
# Deploy a stack
gridctl apply examples/<category>/<file>.yaml

# View status
gridctl status

# Tear down
gridctl destroy examples/<category>/<file>.yaml
```
