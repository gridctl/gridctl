<p align="center">
  <img alt="gridctl" src="assets/gridctl.png" width="420">
</p>

<p align="center">
  <strong>Infrastructure as Code for AI agents.</strong>
</p>

<p align="center">
  Define your MCP servers, skills, and agent configuration in Git. Enforce tool access policies at runtime.
</p>

Gridctl checks calls routed through its MCP gateway. A stack declares servers and policy. Instruction files live alongside it. Gridctl separately projects skills and instructions to supported clients. Git shares those declarations, while credentials and approvals stay local.

[Make a first call](#-quick-start) · [Restrict a tool](#restrict-one-tool) · [Review changes](#review-a-new-tool) · [Share a setup](#share-a-setup) · [Connect assistants and project files without a pack](#connect-assistants-without-a-pack) · [Examples](#-examples) · [Architecture](#architecture)

<p align="center">
  <a href="https://github.com/gridctl/gridctl/releases"><img src="https://img.shields.io/github/v/release/gridctl/gridctl?include_prereleases&style=flat-square&color=f59e0b" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-f59e0b?style=flat-square" alt="License"></a>
  <a href="https://github.com/gridctl/gridctl/actions"><img src="https://img.shields.io/github/actions/workflow/status/gridctl/gridctl/gatekeeper.yaml?style=flat-square&label=build" alt="Build"></a>
  <a href="SECURITY.md"><img src="https://img.shields.io/badge/Security-Policy-f59e0b?style=flat-square" alt="Security Policy"></a>
  <a href="https://www.bestpractices.dev/projects/12295"><img src="https://www.bestpractices.dev/projects/12295/badge" alt="OpenSSF Best Practices"></a>
</p>

## ⚡️ Why gridctl

Can I restrict one tool? I want my assistant to list paths in Vault without reading the secrets behind them. If an external Vault MCP server exposes separate `list_paths` and `read_secret` tools, I can block reads at the gateway. Vault still needs to enforce least privilege on the server's credentials. Vault here is the external service, separate from Gridctl's local variable store.

A name rule can't split operations inside a single tool, constrain arguments, or inspect returned secrets. A direct connection or a shell command bypasses the gateway.

For infrastructure, networking, platform, and DevOps teams, [restrict a tool](#restrict-one-tool), check what a second client can call, then [review a new tool](#review-a-new-tool) before accepting the change. If you're a developer managing several assistants, [link clients and project files without a pack](#connect-assistants-without-a-pack).

## 🪛 Install

```bash
curl -fsSL https://raw.githubusercontent.com/gridctl/gridctl/main/install.sh | sh
```

Installs the latest release to `~/.local/bin/gridctl`. Full instructions for Homebrew, pre-built binaries, building from source, container runtime setup, and updating/uninstalling are in the [Installation guide](docs/installation.md).

The installer checks SHA256, not release origin. For covered releases, follow [Release Verification](docs/release-verification.md) before extraction or installation, then install the same verified local archive. The guide explains coverage, expected signer and source identity, and the published inventories.

## 🚦 Quick Start

Needs Node.js 24 or later for `npx`, and network access to the npm registry on the first run. No container engine is needed: the server runs as a local process. `gridctl tools search` and `gridctl call` are included in v1.0.0-rc.2. Without a checkout, `gridctl init` writes a `stack.yaml` with the same server and pin setting.

<!-- quick-start:stack examples/getting-started/quick-start.yaml -->
```yaml
# Quick start: one MCP server behind the gateway, no container engine.
# Needs Node.js 24 or later (for npx). Docker and Podman are not used.
version: "1"
name: quick-start

gateway:
  security:
    schema_pinning:
      # A server whose tool definitions drift from their pin is withheld
      # from clients until `gridctl pins approve <server>`. Delete this
      # line for the default (warn), which records drift and keeps serving.
      action: block

mcp-servers:
  # The MCP project's reference server, run as a local process at an
  # exact version.
  - name: everything
    command: ["npx", "-y", "@modelcontextprotocol/server-everything@2.4.0"]
    # Expose two of its tools. It is a protocol test server; its other
    # tools include one that returns the gateway's environment variables.
    tools: ["echo", "get-sum"]
```

<!-- quick-start:commands -->
```bash
gridctl apply examples/getting-started/quick-start.yaml
gridctl status
gridctl tools search echo
gridctl call everything__echo '{"message":"hello from gridctl"}'
gridctl pins list
gridctl destroy examples/getting-started/quick-start.yaml
```

On a host with Docker or Podman installed, `apply` prints `Runtime detected runtime=docker` (or `podman`) when it finds the engine; this stack does not use it.

Connect an installed client separately with `gridctl link`, which detects clients and lets you choose. An explicit command such as `gridctl link claude-code` exits 1 when that client is not installed. Linking is not needed for `gridctl tools search` or `gridctl call`.

If Node.js is missing or older than 24, the server fails to start or npm logs an engine warning; `gridctl doctor` reports whether `npx` is found. A busy 8180 is covered in [Port Conflicts](docs/troubleshooting.md#port-conflicts).

Running the commands above shows gateway `quick-start` running and this server row in `gridctl status`:

<!-- quick-start:status-output -->
```text
MCP SERVERS
NAME        TYPE           REPLICAS  PROMPTS  RESOURCES  STATE
everything  local-process  —               4          8  healthy
```

`gridctl tools search echo` printed:

<!-- quick-start:search-output -->
```text
1 matched, 1 shown (substring match)
  everything__echo  MCP server: everything. Call using the exact tool name "everything__echo". Ec...
```

`gridctl call everything__echo '{"message":"hello from gridctl"}'` printed:

<!-- quick-start:call-output -->
```text
Echo: hello from gridctl
```

`gridctl pins list` showed the two allowed tools pinned on first contact (a LAST VERIFIED timestamp follows on each row):

<!-- quick-start:pins-output -->
```text
SERVER      TOOLS  STATUS
everything      2  ✓ pinned
```

With a checkout on Linux, [block one listed tool](examples/access-control/README.md#block-one-listed-tool) next. Both tools stayed visible, but the same sum failed with `tool blocked by policy`.

`gridctl destroy` keeps the pins. If the server comes back held, [review the diff](docs/security/practical-guide.md#review-a-changed-server) before deciding. While the gateway is running, the dashboard at `http://localhost:8180` shows the tools. The CLI doesn't need it.

## Restrict one tool

In the [no-container policy lab on Linux](examples/access-control/README.md#block-one-listed-tool), I left `echo` and `get-sum` in the server's `tools:` list. The runtime `policy:` blocked `everything__get-sum` by its full name. Echo still worked because unmatched names defaulted to allow. That would also allow a different newly exposed name through this rule.

For Vault I'd reverse the starting point for that server. This [illustrative policy](examples/access-control/read-only-secrets.yaml) blocks its whole prefix, then makes one exception:

```yaml
policy:
  default: allow
  rules:
    - match: "vault__*"
      action: block
    - match: "vault__list_paths"
      action: allow
```

The last match wins. The gateway checks an eligible name before rate limits and downstream execution. A second client calling the same eligible name through this gateway under the same policy gets the same decision. Inventory filters, groups, client profiles, discovery modes, and holds can change what each client sees or can reach. Self-declared client IDs don't authenticate anyone. [OAuth](docs/config-schema.md#auth) scopes access by a verified identity claim.

## Review a new tool

A new Vault tool might deserve review even when policy already blocks the call. Schema pinning trusts the first inventory. The default `warn` logs changes and keeps serving. With `gateway.security.schema_pinning.action: block`, a newly listed tool or a changed pinned description holds the whole ordinary server.

```bash
gridctl status
gridctl pins diff vault
```

Replace `vault` with your server name. Exit 1 from the diff indicates drift. If the update doesn't explain the change, leave it held. Otherwise [approve the reviewed hash and verify discovery and a call](docs/security/practical-guide.md#review-a-changed-server).

## Share a setup

Put your agent setup in version control. Commit non-secret stack YAML, skill directories with `SKILL.md` and supporting files, agent definitions, rules, and any reviewed hook sources. Reference local values such as `${var:REGION}` as in the [portable stack](examples/portable-stack/). Keep values, tokens, client configs, daemon state, `skills.lock.yaml`, `project.lock.yaml`, pin stores, and approval logs [on each host](docs/concepts.md#what-goes-in-git).

For a team distribution, include `gridctl-pack.yaml` and, when locking external sources, `gridctl-pack.lock.yaml`. It pins source commits, not all runtime dependencies or local trust decisions. A teammate needs compatible software, installed targets, and their own credentials. [Review, import, apply, and check a pack](docs/packs.md#install-a-reviewed-pack) on that host. A commit alone changes no running gateway or assistant behavior.

## Connect assistants without a pack

Without a pack, I start the gateway again after teardown. From a checkout with Claude Code and Cursor installed:

```bash
gridctl apply examples/getting-started/quick-start.yaml
gridctl link claude-code
gridctl link cursor
```

`gridctl link` alone offers a picker. It writes gateway wiring only. An optional [`link:` block](docs/config-schema.md#link-declared-clients) reconciles on apply once healthy and warns and skips missing clients. Use `gridctl import` to [bring existing server settings into a stack](docs/installation.md#migrating-an-existing-mcp-setup).

For an [imported, active skill](docs/skills.md) allowed by exposure policy, I choose which installed target gets the files:

```bash
gridctl skill project sync incident-triage --clients claude-code
gridctl skill project status
```

Check [skill channels](docs/skills.md#how-skills-reach-the-model), [agent formats](docs/skills.md#agent-definitions), [hooks](docs/hooks.md#projection), and [context coverage](docs/global-context.md#write-strategies) separately. A link doesn't guarantee support for any of them.

`--group <name>` selects a [configured group endpoint](docs/config-schema.md#groups-tool-bundles). `--discovery deferred` requests [search and call tools](docs/config-schema.md#tool-discovery) instead of a full list. Grouped requests still require configured authentication. Supply credentials separately.

<details>
<summary>Manual configuration</summary>

### Most Applications
```json
{
  "mcpServers": {
    "gridctl": {
      "url": "http://localhost:8180/mcp"
    }
  }
}
```

### Claude Desktop
```json
{
  "mcpServers": {
    "gridctl": {
      "command": "npx",
      "args": ["-y", "mcp-remote@0.14.2", "http://localhost:8180/mcp", "--allow-http"]
    }
  }
}
```

Restart Claude Desktop after editing. Check discovery against your configured scope.

### Antigravity
```json
{
  "mcpServers": {
    "gridctl": {
      "serverUrl": "http://localhost:8180/mcp"
    }
  }
}
```

Antigravity borrows Windsurf's `serverUrl` field but speaks streamable HTTP, so point it at the `/mcp` endpoint (not `/sse`). The IDE and CLI share `~/.gemini/config/mcp_config.json` on Antigravity 2.0. Since Antigravity caps each MCP server at 100 tools, pair a large stack with `gateway.code_mode: on`, or with `gateway.tool_discovery.mode: deferred` when the host should not run code.

</details>

## 📙 Examples

- [Run a live local process](examples/getting-started/quick-start.yaml) with Node.js 24+ and npm access, then [deny a call](examples/access-control/README.md#block-one-listed-tool) on Linux.
- [Study a multi-server stack](examples/getting-started/mcp-basic.yaml) with Alpine placeholders, or [share a pack](examples/portable-pack/) whose example process sleeps.
- [Build a pinned Python server](examples/python-sources/pypi.yaml) with Docker or Podman and access to PyPI. See [container troubleshooting](docs/troubleshooting.md#container-runtime).

[Choose another example by task](examples/README.md).

## Architecture

- MCP client → gateway inventory and call checks → downstream server. Linking writes the endpoint into the client's settings.
- Reviewed sources → local registry and projection → supported client files.

The [CLI](docs/cli-reference.md#live-tools) uses REST for discovery (`GET /api/tools/discover`) and gateway dispatch (`POST /api/tools/call`). That verifies a gateway path without opening a host MCP session. The agent runtime plans the work. `gridctl plan` previews deployment changes.

![Gridctl dashboard showing the stack's gateway and connected MCP servers](assets/dashboard.png)

## 📖 Documentation

[Deploy a stack](docs/config-schema.md#stack) and choose [execution controls](docs/execution.md). For a large inventory, compare [tool groups](docs/config-schema.md#groups-tool-bundles), [discovery](docs/config-schema.md#tool-discovery), and [call limits](docs/config-schema.md#limits-rate-limits). [Inspect usage and traces](docs/usage-observability.md) before [scaling replicas](docs/scaling.md).

[Authenticate clients and protect secrets](docs/security/practical-guide.md). For library changes, [author a skill](docs/skills.md#authoring-in-the-library-workspace), [review a proposal](docs/proposals.md), or [distribute a pack](docs/packs.md).

[All guides](docs/README.md) · [CLI reference](docs/cli-reference.md) · [Configuration](docs/config-schema.md) · [REST API](docs/api-reference.md) · [Project status](docs/project-status.md)

## Support

[Diagnose a problem](docs/troubleshooting.md), [report a bug](https://github.com/gridctl/gridctl/issues), or [report a vulnerability privately](SECURITY.md).

## 🤝 Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). PRs welcome for new transport types, example stacks, and documentation improvements.

Inspired by [Containerlab](https://containerlab.dev).

## 🪪 License

[Apache 2.0](LICENSE)
