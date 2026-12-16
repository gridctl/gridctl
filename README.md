<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="web/src/assets/brand/logo.svg">
    <img alt="gridctl" src="assets/gridctl.png" width="420">
  </picture>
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

<p align="center">
  <a href="https://devhunt.org/tool/gridctl" title="DevHunt Tool of the Week"><img src="assets/devhunt.svg" width="200" alt="DevHunt #1 Tool of the Week"></a>
</p>

![Claude Code, Antigravity, OpenCode, and Grok Build linked to one gridctl gateway with GitHub expanded alongside Monday, Playwright, and Zapier](assets/demos/dashboard-dark.png)

## Why gridctl?

Adding an MCP server to Claude Code, Cursor, and OpenCode usually means editing three configuration files. With gridctl, all three assistants connect to the same [Model Context Protocol (MCP)](https://modelcontextprotocol.io/) gateway. Add the server to `stack.yaml` and apply the change once.

The gateway checks tool calls against your policies before forwarding them. You can also [review changes to tool definitions](#schema-pinning) when a server gets an update.

Keep [skills, agent definitions, and instructions](#skills-and-agent-configuration) in Git alongside the stack. Choose which assistants get those files independently of which servers they use.

## Installation

On macOS, Linux, or WSL2, install the latest release to `~/.local/bin`:

```bash
curl -fsSL https://raw.githubusercontent.com/gridctl/gridctl/main/install.sh | sh
```

Or use [Homebrew](docs/installation.md#package-managers) 6.0.13 or later:

```bash
brew install gridctl/tap/gridctl
```

Run `gridctl version` to confirm the installation. The installer verifies the SHA-256 checksum. See [Release Verification](docs/release-verification.md) to check the build's origin or [Installation](docs/installation.md) to build from source.

<a name="-quick-start"></a>

## Quick Start

The [starter stack](examples/getting-started/quick-start.yaml) runs a local MCP server with Node.js 24+ and `npx`. You'll need access to the npm registry on first use. No repository checkout, container engine, or AI assistant is required.

Start in a new, empty directory with [port 8180 free](docs/troubleshooting.md#port-conflicts). `gridctl init` creates `stack.yaml` and names the stack after the directory.

<!-- quick-start:commands -->
```bash
gridctl init
gridctl apply stack.yaml
gridctl status
```

Open [localhost:8180](http://localhost:8180) and select **everything** in the Stack view. The stack exposes two tools: `echo` and `get-sum`.

Find `echo`, check the pinned tool definitions, and call the tool by its full name:

<!-- quick-start:tools -->
```bash
gridctl tools search echo
gridctl pins list
gridctl call everything__echo '{"message":"hello from gridctl"}'
```

<!-- quick-start:call-output -->
```text
Echo: hello from gridctl
```

The demo uses `--port` to run on a different port. The commands above use the default, `8180`.

![gridctl creates stack.yaml, starts the local Everything server, checks its health, and returns the echo message](assets/demos/quick-start.gif)

<details>
<summary>Expected server status and pins</summary>

`gridctl status` shows the server running as a local process:

<!-- quick-start:status-output -->
```text
MCP SERVERS
NAME        TYPE           REPLICAS  PROMPTS  RESOURCES  STATE
everything  local-process  —               4          8  healthy
```

`gridctl pins list` shows both tools pinned on first contact (timestamp omitted):

<!-- quick-start:pins-output -->
```text
SERVER      TOOLS  STATUS
everything      2  ✓ pinned
```

</details>

Leave the stack running to [connect an assistant](#connecting-ai-assistants).

### Cleanup

When you're finished, stop the gateway and server from the same directory:

<!-- quick-start:cleanup -->
```bash
gridctl destroy stack.yaml
```

The stack file and pins stay on disk. Run `gridctl apply stack.yaml` to start it again.

## Architecture

![gridctl routes allowed tool calls to MCP servers and blocks a GitHub file deletion. A separate path shows files moving from Git through the local registry to selected clients.](assets/architecture.gif)

[View the static architecture diagram](assets/architecture.svg)

Your AI assistant decides which tools to call. gridctl checks each call against your configured policies and rate limits before routing it to the appropriate MCP server. The dashboard and [CLI](docs/cli-reference.md#live-tools) use the same gateway, so you can test a policy before connecting an assistant.

Separately, gridctl imports skills and instructions from Git into a local registry and syncs them to your selected clients.

## Stack as Code

If you've used [HashiCorp Terraform](https://developer.hashicorp.com/terraform) or [OpenTofu](https://opentofu.org/), the workflow should look familiar. Describe the desired configuration in a file, review the changes, and apply them.

This `stack.yaml` combines two servers. Atlassian hosts the server for Jira and Confluence. Playwright runs locally through `npx`.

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

Save the file in a separate directory. With the Quick Start stopped, run `gridctl plan stack.yaml` to review the changes. If you confirm at the prompt, gridctl applies them. To deploy directly, run `gridctl apply stack.yaml`. Then authorize Atlassian with `gridctl auth login atlassian`.

## Runtime Policies

In a stack with an MCP server named `vault`, you can let assistants list secret paths without reading the values. If the server exposes those operations as separate tools, add this top-level policy to that stack:

```yaml
policy:
  default: allow
  rules:
    - match: "vault__*"
      action: block
    - match: "vault__list_paths"
      action: allow
```

The [last matching rule wins](docs/config-schema.md#policy-per-tool-call-policy).

| Tool | Gateway decision |
|---|---|
| `vault__list_paths` | Allow |
| `vault__read_secret` | Block |
| `vault__write_secret` | Block |

gridctl matches tool names, not arguments. Keep permissions restricted in Vault, too. Calls made outside the gateway bypass its policy.

The [Vault template](examples/access-control/read-only-secrets.yaml) uses a placeholder server. For a working example, [block `get-sum` on the Quick Start server](examples/access-control/README.md#block-one-listed-tool). The tool still appears in search, but the call returns `tool blocked by policy`.

![Search lists both tools. The gateway allows echo and blocks get-sum at call time.](assets/demos/tool-policy.gif)

## Schema Pinning

An update can change a tool's description or input schema without changing its name. gridctl records tool definitions on first contact and warns about changes by default. The Quick Start uses `block` to hold the server for review when a listed tool changes or a new one appears:

```yaml
gateway:
  security:
    schema_pinning:
      action: block
```

For a server named `vault`, inspect the changes with:

```bash
gridctl pins list
gridctl pins diff vault
```

Compare the diff with the update you expected before [approving the change and verifying a call](docs/security/practical-guide.md#review-a-changed-server).

## Skills and Agent Configuration

A network change plan can list a rollback procedure without saying whether anyone tested it. Put that check in a skill and review it in Git alongside the reviewer agent and device naming rules.

[Try a change review pack](docs/packs.md#try-a-change-review-pack). Commit the instructions, then verify which files a teammate gets from that commit. The exercise runs locally without a gateway or an assistant account.

| Commit to Git | Keep on each machine |
|---|---|
| Stack YAML with [variable references](examples/portable-stack/) | Credentials and variable values |
| Skills, agents, rules, and reviewed hook scripts | Client settings and installed files |
| Pack manifest and source lock | Pins and approvals |

Each teammate [manages trust locally](docs/concepts.md#what-goes-in-git). To include hooks and gateway wiring, [prepare a team repository](docs/packs.md#prepare-a-team-repository) using the [full pack template](examples/portable-pack/). Its stack runs `sleep` as a placeholder.

## Connecting AI Assistants

With the gateway running, choose from the assistants installed on your machine:

```bash
gridctl link
```

gridctl writes the gateway address into each selected client's settings. To link one client directly, use `gridctl link claude-code`, `gridctl link cursor`, or `gridctl link opencode`. Run `gridctl link --help` for the full list.

You can also [declare clients in the stack](docs/config-schema.md#link-declared-clients), [configure a client manually](docs/installation.md#manual-mcp-configuration), or [import existing MCP settings](docs/installation.md#migrating-an-existing-mcp-setup).

Linking sets up the MCP connection. To install a local skill file for a specific client, [import the skill](docs/skills.md) and [select the client with `gridctl skill project sync`](docs/skills.md#projecting-skills-into-clients).

Client support varies for [skills](docs/skills.md#how-skills-reach-the-model), [agent definitions](docs/skills.md#agent-definitions), [hooks](docs/hooks.md#projection), and [global instructions](docs/global-context.md#write-strategies).

## Capabilities

| Capability | What you can do |
|---|---|
| [Stacks](docs/cli-reference.md#stack-lifecycle) | Preview deployments and reload supported changes without restarting the gateway. |
| [Server runtimes](docs/config-schema.md#mcp-servers) | Mix local processes, Docker or Podman containers, SSH, remote MCP servers, and [OpenAPI services](docs/config-schema.md#openapi-server). |
| [Access controls](docs/security/practical-guide.md) | Authenticate with OAuth, scope tools by identity, and set [rate limits](docs/config-schema.md#limits-rate-limits). |
| [Secrets](docs/config-schema.md#secrets) | Reference encrypted local variables or fetch values from an external provider. |
| [Tool discovery](docs/config-schema.md#tool-discovery) | Organize tools into [groups](docs/config-schema.md#groups-tool-bundles), defer discovery, or combine calls in Code Mode. |
| [Agent configuration](docs/packs.md) | Share skills, agents, hooks, and rules through Git-backed packs. |
| [Observability](docs/usage-observability.md) | Inspect traces and use `gridctl optimize` to find tools that consume the most tokens. |
| [Scaling](docs/scaling.md) | Distribute calls across replicas or [scale on demand](docs/config-schema.md#autoscale). |
| [Web dashboard](docs/tools-workspace.md) | Inspect your stack, explore tool schemas, and run tools from the browser. |

## Examples

| Example | What to expect |
|---|---|
| [Quick Start](#quick-start) | Call a local MCP server with Node.js 24+ and `npx`. |
| [Access control](examples/access-control/README.md#block-one-listed-tool) | Block a tool and restore access from a Linux checkout. |
| [Python server](examples/python-sources/pypi.yaml) | Build a pinned PyPI package with Docker or Podman. |
| [Portable stack](examples/portable-stack/) | Template for sharing configuration while keeping values local. |
| [Change review pack](docs/packs.md#try-a-change-review-pack) | With gridctl, Git 2.28+, and a POSIX shell, verify a teammate's installed checklist, reviewer, and naming rule. |

[Browse all examples](examples/README.md)

## Documentation

[All guides](docs/README.md) · [Concepts](docs/concepts.md) · [CLI reference](docs/cli-reference.md) · [Configuration](docs/config-schema.md) · [Security guide](docs/security/practical-guide.md) · [REST API](docs/api-reference.md) · [Project status](docs/project-status.md)

## Community and Support

[Diagnose a problem](docs/troubleshooting.md), [report a bug](https://github.com/gridctl/gridctl/issues), or [report a vulnerability privately](SECURITY.md).

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). PRs welcome for new transport types, example stacks, and documentation improvements.

## License

[Apache 2.0](LICENSE)
