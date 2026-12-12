<p align="center">
  <img alt="gridctl" src="assets/gridctl.png" width="420">
</p>

<p align="center">
  <strong>Infrastructure as Code for AI agents.</strong>
</p>

<p align="center">
  Define your MCP servers, skills, and agent configuration in Git. Enforce tool access policies at runtime.
</p>

<p align="center">
  <a href="https://github.com/gridctl/gridctl/releases"><img src="https://img.shields.io/github/v/release/gridctl/gridctl?include_prereleases&style=flat-square&color=f59e0b" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-f59e0b?style=flat-square" alt="License"></a>
  <a href="https://github.com/gridctl/gridctl/actions"><img src="https://img.shields.io/github/actions/workflow/status/gridctl/gridctl/gatekeeper.yaml?style=flat-square&label=build" alt="Build"></a>
  <a href="SECURITY.md"><img src="https://img.shields.io/badge/Security-Policy-f59e0b?style=flat-square" alt="Security Policy"></a>
  <a href="https://www.bestpractices.dev/projects/12295"><img src="https://www.bestpractices.dev/projects/12295/badge" alt="OpenSSF Best Practices"></a>
</p>

![Five assistants connected to one Gridctl gateway, with the GitHub server expanded to show its tools](assets/dashboard.png)

[Quick Start](#-quick-start) · [Tool access](#restrict-one-tool) · [Schema changes](#review-a-new-tool) · [Connect assistants](#connect-assistants) · [Examples](#-examples) · [Documentation](#-documentation)

## ⚡️ Why gridctl

Gridctl lets multiple AI assistants share local and remote [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) servers. Define the servers for GitHub, GitLab, and Jira in `stack.yaml`, then [connect Claude Code and Cursor](#connect-assistants) to the same gateway. To add another server, update the stack once instead of editing each assistant's configuration.

The gateway enforces tool access policies on calls that pass through it. If a Vault server exposes separate tools for listing paths and reading secrets, [one policy](#restrict-one-tool) can allow both assistants to list paths and block them from reading secrets. Vault permissions still govern direct access.

Keep skills and instructions alongside the stack in Git. Gridctl installs those files separately in the assistants that support them.

### Stack as code

If you've used [Containerlab](https://containerlab.dev), the workflow should look familiar. Here's a smaller `stack.yaml` with two of the servers pictured above. Atlassian hosts the server for Jira and Confluence. Playwright runs locally.

```yaml
version: "1"
name: browser-lab

mcp-servers:
  - name: atlassian
    url: https://mcp.atlassian.com/v1/mcp/authv2
    auth:
      type: oauth

  - name: playwright
    command: ["npx", "-y", "@playwright/mcp@0.0.80"]
```

`gridctl apply stack.yaml` starts the stack. Playwright needs Node.js and `npx`. To authorize the remote server, run `gridctl auth login atlassian`. The [Quick Start](#-quick-start) uses a different stack and needs no accounts.

## 🪛 Install

```bash
curl -fsSL https://raw.githubusercontent.com/gridctl/gridctl/main/install.sh | sh
```

The script installs the latest release to `~/.local/bin/gridctl`. For Homebrew, prebuilt binaries, or a source build, see [Installation](docs/installation.md).

The installer checks the SHA256 checksum. To verify who built a release and from which commit, [verify the archive](docs/release-verification.md) before you extract and install it.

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

On Linux, [try blocking one of those two tools](examples/access-control/README.md#block-one-listed-tool). You'll need a checkout of this repository.

While the stack is running, open `http://localhost:8180` to see the tools. `gridctl destroy` stops the stack but keeps its pins. If the server comes back as `held`, [review what changed](#review-a-new-tool).

## Restrict one tool

In the [policy example](examples/access-control/README.md#block-one-listed-tool), both tools still show up in search. The only change to the Quick Start stack is a rule that blocks `everything__get-sum`:

```console
$ gridctl call everything__echo '{"message":"hello from gridctl"}'
Echo: hello from gridctl
$ gridctl call everything__get-sum '{"a":2,"b":3}'
tool blocked by policy
$ echo $?
1
```

The policy example blocks one tool and leaves `echo` available. Now suppose a Vault server exposes `list_paths` and `read_secret`. To allow only `list_paths`, block all tools on that server and make one exception:

```yaml
policy:
  default: allow
  rules:
    - match: "vault__*"
      action: block
    - match: "vault__list_paths"
      action: allow
```

The [last matching rule wins](docs/config-schema.md#policy-per-tool-call-policy). The gateway allows `vault__list_paths` and blocks `vault__read_secret` for both assistants. If an upgrade adds `vault__export`, the first rule already covers it.

The [Vault example](examples/access-control/read-only-secrets.yaml) matches tool names. If a single tool can both list and read depending on its arguments, enforce that distinction in Vault.

For different access by user, [scope client profiles](docs/config-schema.md#clients-per-client-access-scoping) with a verified OAuth identity. A client ID supplied by the assistant doesn't authenticate anyone.

## Review a new tool

Suppose the upgrade changes the description of `list_paths` instead. The name still matches the exception, so the policy alone won't catch that change.

Gridctl records the tool definitions it sees on first contact. By default, it logs changes and keeps serving (`warn`). The Quick Start sets `gateway.security.schema_pinning.action: block`, so a new tool or a changed description puts the entire server on hold.

```bash
gridctl status
gridctl pins diff vault
```

Use your server's name in place of `vault`. A diff exits with code 1 when it finds drift. Compare it with the change you expected. If the two don't line up, leave the server on hold. Otherwise, [approve the change and verify a call](docs/security/practical-guide.md#review-a-changed-server).

## Share a setup

Put your agent setup in version control. A pull request that adds a server can include the policy for its tools and the `SKILL.md` that explains when to use them.

The [network engineering pack](examples/portable-pack/) shows how that looks on disk:

```text
gridctl-pack.yaml
stack.yaml
skills/incident-triage/SKILL.md
agents/neteng-reviewer.md
rules/network-style.md
hooks/block-force-push/
```

Commit references like `${var:REGION}` in the [stack](examples/portable-stack/). Keep the values, credentials, client settings, pins, and approvals [on each machine](docs/concepts.md#what-goes-in-git).

To [distribute a pack](docs/packs.md#install-a-reviewed-pack), commit the manifest and, if you lock external sources, `gridctl-pack.lock.yaml`. That lock records which Git commits to import. Each teammate still reviews and applies the pack locally.

## Connect assistants

You can connect several assistants without creating a pack. If you stopped the Quick Start stack, start it again and link the clients you have installed:

```bash
gridctl apply examples/getting-started/quick-start.yaml
gridctl link claude-code
gridctl link cursor
```

Run `gridctl link` without arguments to pick from detected clients. Either way, Gridctl writes the gateway address into each selected client's settings. You can also [declare those clients in the stack](docs/config-schema.md#link-declared-clients) or [import an existing MCP configuration](docs/installation.md#migrating-an-existing-mcp-setup).

Linking doesn't copy files. To install the [active `incident-triage` skill](docs/skills.md) in Claude Code alone, run:

```bash
gridctl skill project sync incident-triage --clients claude-code
gridctl skill project status
```

Client support varies for [skills](docs/skills.md#how-skills-reach-the-model), [agent definitions](docs/skills.md#agent-definitions), [hooks](docs/hooks.md#projection), and [global instructions](docs/global-context.md#write-strategies).

<details>
<summary>Manual configuration</summary>

The examples below use the default endpoint. With `gridctl link`, `--group <name>` selects a [group endpoint](docs/config-schema.md#groups-tool-bundles) and `--discovery deferred` requests [search and call tools](docs/config-schema.md#tool-discovery) instead of a full list. Supply any required credentials separately.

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

## Capabilities

| Task | Where to start |
|---|---|
| Run a mix of local processes, containers, and remote servers | [Server types](docs/config-schema.md#mcp-servers) and [execution controls](docs/execution.md) |
| Give each assistant a smaller tool list | [Groups](docs/config-schema.md#groups-tool-bundles) and [deferred discovery](docs/config-schema.md#tool-discovery) |
| Decide who can call a tool and how often | [OAuth](docs/config-schema.md#auth), [policy](docs/config-schema.md#policy-per-tool-call-policy), and [rate limits](docs/config-schema.md#limits-rate-limits) |
| Investigate a slow call or a large response | [Usage, traces, and `gridctl optimize`](docs/usage-observability.md) |
| Distribute calls across replicas | [Scaling and dispatch policies](docs/scaling.md) |
| Review changes to shared instructions | [Skill library](docs/skills.md#authoring-in-the-library-workspace) and [proposals](docs/proposals.md) |

## 📙 Examples

- [Run a live local process](examples/getting-started/quick-start.yaml) with Node.js 24+ and npm access, then [deny a call](examples/access-control/README.md#block-one-listed-tool) on Linux.
- [Explore a multi-server stack](examples/getting-started/mcp-basic.yaml) or [try a pack](examples/portable-pack/). Both use placeholder processes.
- [Build a pinned Python server](examples/python-sources/pypi.yaml) with Docker or Podman and access to PyPI. See [container troubleshooting](docs/troubleshooting.md#container-runtime).

[Choose another example by task](examples/README.md).

## Architecture

```text
Tool call     Assistant  →  MCP gateway  →  MCP server
Skill files   Git repo   →  Registry     →  Assistant's skill directory
```

The assistant decides which tool to call. The gateway checks the request before sending it to the server. The [CLI](docs/cli-reference.md#live-tools) uses REST to reach the same gateway, so you can test a policy without opening an assistant. `gridctl plan` previews changes to the stack.

## 📖 Documentation

[All guides](docs/README.md) · [Concepts](docs/concepts.md) · [CLI reference](docs/cli-reference.md) · [Configuration](docs/config-schema.md) · [Security guide](docs/security/practical-guide.md) · [REST API](docs/api-reference.md) · [Project status](docs/project-status.md)

## Support

[Diagnose a problem](docs/troubleshooting.md), [report a bug](https://github.com/gridctl/gridctl/issues), or [report a vulnerability privately](SECURITY.md).

## 🤝 Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). PRs welcome for new transport types, example stacks, and documentation improvements.

<a href="https://devhunt.org/tool/gridctl"><img src="assets/devhunt.svg" width="160" alt="DevHunt Tool of the Week, first place"></a>

## 🪪 License

[Apache 2.0](LICENSE)
