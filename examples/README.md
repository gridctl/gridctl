# Examples

Choose a live exercise to test calls, or a configuration sketch to review before supplying your own servers.

## 🚀 Quick Start

Follow the [Quick Start](../README.md#quick-start) with Node.js 24+, `npx`, and npm access. Then [block one listed tool](access-control/README.md#block-one-listed-tool) from a Linux checkout. Both exercises use a live local process without a container engine.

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
| [🔐 access-control/](access-control/) | [Live denial and recovery](access-control/README.md#block-one-listed-tool); Alpine sketches for inventory, policy, and profiles |
| [⚡ code-mode/](code-mode/) | Reduce context window with search + execute, or with deferred `search_tools` and `call_tool` |
| [🔒 gateways/](gateways/) | Bridge to existing infrastructure |
| [🖇️ declarative-link/](declarative-link/) | Auto-link LLM clients on apply with a `link:` block |
| [🔑 secrets-vault/](secrets-vault/) | Encrypted variables, variable sets, and external secret providers |
| [📈 autoscale/](autoscale/) | Reactive autoscaling of MCP server replicas |
| [🧳 portable-stack/](portable-stack/) | Configuration sketch with local variable references and private image placeholders |
| [Change review pack](../docs/packs.md#try-a-change-review-pack) | Verify a teammate's installed instructions, then explore the [full template](portable-pack/) with a sleeping stack. |
| [🔭 tracing/](tracing/) | Distributed tracing, OTLP trace export, and opt-in OTLP metrics |
| [Run records](runs/) | Included in v1.0.0-rc.2: opt-in metadata-only persisted dispatch records |
| [📋 registry/](registry/) | Skills and agents registry ([agentskills.io](https://agentskills.io) spec) |
| [🧪 _mock-servers/](_mock-servers/) | Test servers for development |

## 🎬 Recommended Path

1. [Call Everything and stop the stack](../README.md#quick-start). The pinned server exposes two tools.
2. [Keep both names visible and refuse one call](access-control/README.md#block-one-listed-tool). The separate Alpine YAML sketches sleep and serve no tools.
3. [Review a changed definition](../docs/security/practical-guide.md#review-a-changed-server) on a controlled test server with blocking pins. For an existing hold, start at status.
4. [Share just a stack](portable-stack/) with values supplied locally. Replace the private images before deploying.
5. [Try a change review pack](../docs/packs.md#try-a-change-review-pack) in disposable homes before [preparing a team repository](../docs/packs.md#prepare-a-team-repository).
6. Optionally [build a Python container](python-sources/pypi.yaml) with Docker or Podman and PyPI access to try a live `fetch` tool.

## 📊 Feature Matrix

| Example | Transport | Demonstrates |
|---------|-----------|--------------|
| quick-start | stdio (host process) | Pinned reference server via npx, tool allowlist, schema pinning `block`, no container engine |
| [Policy lab](access-control/README.md#block-one-listed-tool) | stdio (host process) | Live denial and recovery on Linux |
| [Pin review](../docs/security/practical-guide.md#review-a-changed-server) | Operator-controlled server | Server-wide hold, diff, conditional approval, and rediscovery |
| mcp-basic | http (containers) | Multiple sleeping Alpine placeholders, tool filtering |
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
| tool-filtering | http (containers) | Alpine sketch: server-level tool whitelists |
| read-only-secrets | http (container) | Per-tool `policy:` that blocks `vault__*` and allows `vault__list_paths`; alpine placeholder |
| per-client-scoping | http (containers) | Alpine sketch: `clients:` blocks restricting servers and tools per client |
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
| portable-stack | http (containers) | Private image placeholders and local variable references |
| portable-pack | - (pack manifest) | Skills, agents, hook, rules, wiring, sleeping stack, and commented external source |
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
| mcp-remote | 0.14.2 | [Claude Desktop setup in the installation guide](../docs/installation.md#claude-desktop) |

Placeholder private or fake images stay as authored (`ghcr.io/org/...`, `example/fetch:1`, `my-mcp:latest`, `my/filesystem-mcp:latest`, `my-image:latest`). They are listed in `examples/reference-exceptions.txt` and must not be swapped for unrelated public software.

Excluded from this pin policy: commented sketches, local mock-server paths, host `sleep` commands, variable-only selectors, schematic `npx some-stdio-mcp-server` forms, API status payloads, and runtime-generated `gridctl link` client wiring. Public setup snippets, including the installation guide's Claude Desktop `npx` bridge, are pinned.

Owner: repository maintainers. Cadence: when adding or changing runnable examples or public setup snippets; review pins when promoting a new upstream release, and at least quarterly. Check with `task examples:check`, which builds `./gridctl`, validates every runnable example stack, and runs the pin check (`task examples:refs` alone requires an existing `./gridctl`). `task verify` and Gatekeeper run the same task. A new YAML file under `examples/` that is not a stack needs an exclusion in `scripts/example-stacks.sh`.

## 💻 Usage Pattern

Most examples follow the same deployment pattern. The [stack declaration policy](stack-declaration-policy/) fixture is evaluated with `gridctl validate --policy` and is not a deploy demo.

```bash
# Deploy a stack
stack=examples/getting-started/quick-start.yaml
gridctl apply "$stack"

# View status
gridctl status

# Tear down
gridctl destroy "$stack"
```
