<p align="center">
  <img alt="gridctl" src="assets/gridctl.png" width="420">
</p>

<p align="center">
  <strong>Put your agent setup in version control.</strong>
</p>

<p align="center">
  MCP servers, skills, agent definitions, and rules, declared in files you commit.<br>
  Gridctl runs MCP servers behind one gateway; separate projection writes skills, agents, hooks, and rules to supported clients.
</p>

<p align="center">
  <a href="https://github.com/gridctl/gridctl/releases"><img src="https://img.shields.io/github/v/release/gridctl/gridctl?include_prereleases&style=flat-square&color=f59e0b" alt="Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache%202.0-f59e0b?style=flat-square" alt="License"></a>
  <a href="https://github.com/gridctl/gridctl/actions"><img src="https://img.shields.io/github/actions/workflow/status/gridctl/gridctl/gatekeeper.yaml?style=flat-square&label=build" alt="Build"></a>
  <a href="SECURITY.md"><img src="https://img.shields.io/badge/Security-Policy-f59e0b?style=flat-square" alt="Security Policy"></a>
  <a href="https://www.bestpractices.dev/projects/12295"><img src="https://www.bestpractices.dev/projects/12295/badge" alt="OpenSSF Best Practices"></a>
</p>

<p align="center">
  <a href="https://devhunt.org/tool/gridctl" title="DevHunt - Tool of the Week"><img src="assets/devhunt.svg" width="200" alt="DevHunt - Tool of the Week, 1st Place"></a>
</p>

---

![Gridctl](assets/dashboard.png)

Gridctl defines a stack of [MCP](https://modelcontextprotocol.io/) servers in YAML, starts them, and exposes them through one gateway. Alongside the gateway it keeps a registry of [Agent Skills](https://agentskills.io) and agent definitions, and projects those, your [agents.md](https://agents.md) global-context rules, and the gateway wiring into the clients you select, with lockfile-tracked ownership. A pack imports that set from a git repository.

`gridctl link` writes the gateway endpoint into a client config. It does not install skills, agents, or rules. Those are a separate projection, and each resource reaches only the clients that can read it ([skill channels](docs/skills.md#how-skills-reach-the-model), [context coverage](docs/global-context.md#write-strategies)). Commit the stack file, the pack manifest, and the instruction files. When locking external sources, commit `gridctl-pack.lock.yaml` alongside the pack manifest. Keep `skills.lock.yaml`, `project.lock.yaml`, pin records, and secret values on the host. A repeatable setup depends on pinned inputs and a compatible host. A successful tool call shows that the gateway served that tool on this machine. It is not proof that another host will reconstruct the same setup. See [Concepts](docs/concepts.md).

```bash
gridctl apply stack.yaml
```

Inspired by [Containerlab](https://containerlab.dev).

## ⚡️ Why gridctl

Gridctl is for developers who maintain an agent setup of their own, or a shared one a team commits. MCP servers, skills, agent definitions, and rules belong in files. The running processes, secret values, and per-machine client installs do not.

The stack you commit is what `gridctl apply` brings up on this host. What comes back depends on the pins in those files and on a host that can run them. It does not promise identical agent behavior, and linking does not install skills, agents, or rules. Terms are defined in [Concepts](docs/concepts.md).

Gridctl does not run the agent's planning or model loop. Use an agent runtime of your choice over the gateway, and let that runtime plan. `gridctl plan` is a different command: it previews deployment changes against the running stack, and it does not plan agent work. See [What gridctl deliberately does not do](docs/skills.md#what-gridctl-deliberately-does-not-do).

The file below is a stack. It declares servers and gateway access. Skills, agents, and rules are separate files.

```yaml
version: "1"
name: daily

#  Secret set passed in at runtime
secrets:
  sets:
    - dev

# Global gateway configuration
gateway:
  name: dev

# LLM clients auto-linked to this gateway on apply
link:
  - claude
  - claude-code
  - cursor
  - antigravity
  - grok

# Downstream MCP servers behind the gateway
mcp-servers:

  # Jira and Confluence via Atlassian's hosted remote MCP.
  # Authorize once with `gridctl auth login atlassian`; tokens are stored
  # encrypted and refreshed automatically.
  - name: atlassian
    url: https://mcp.atlassian.com/v1/mcp/authv2
    auth:
      type: oauth

  # GitHub repos, issues, and PRs (containerized stdio server)
  - name: github
    image: ghcr.io/github/github-mcp-server:v1.12.1@sha256:0ba840c46a237879c8300e7fddb0b6347f20e029ccb9cbe2ce4a943daa1ff560
    transport: stdio
    env:
      GITHUB_PERSONAL_ACCESS_TOKEN: ${var:GITHUB_PERSONAL_ACCESS_TOKEN}

  # Browser automation and page inspection
  - name: playwright
    command:
      - npx
      - '@playwright/mcp@0.0.80'

  # SaaS app actions through Zapier's hosted MCP endpoint.
  # Same flow: `gridctl auth login zapier` after apply.
  - name: zapier
    url: https://mcp.zapier.com/api/v1/connect
    auth:
      type: oauth
```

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

`gridctl destroy` keeps the pin. If a later change to the server's version or to its `tools:` list leaves the server `held`, `gridctl pins approve everything` releases it; see [what a hold looks like](docs/config-schema.md#what-a-hold-looks-like).

The `PROMPTS` and `RESOURCES` columns are from downstream prompt and resource aggregation, included in v1.0.0-rc.2. A release before that may omit them. The web UI at `http://localhost:8180` shows the server and its `echo` and `get-sum` tools. It is not required for the call, and it is not the invocation path. A default apply listens on 8180. The PID, start time, and port in `gridctl status` vary by host.

To run a container server next, build a pinned Python MCP server from PyPI into a non-root image. Needs Docker or Podman, and network access to PyPI on the first build. A missing runtime is covered in [Container Runtime](docs/troubleshooting.md#container-runtime).

```bash
gridctl apply examples/python-sources/pypi.yaml
gridctl call fetch__fetch '{"url":"https://example.com"}'
gridctl destroy examples/python-sources/pypi.yaml
```

`gridctl status` then shows container `fetch` running with pin status pinned, and the call returns the text of the page.

## 🖥️ Connect LLM Application

The easiest way to connect a client to the gateway is with `gridctl link`, which auto-detects installed LLM clients and injects the gateway configuration. Linking does not install skills, agents, or rules. See [Concepts](docs/concepts.md#link).

```bash
gridctl link              # Interactive: detect and select clients
gridctl link claude       # Link a specific client
gridctl link --all        # Link all detected clients at once

# Local-model clients bog down on large tool lists; link a smaller
# surface via a tool group (or enable gateway code_mode)
gridctl link lmstudio --group <name>
```

Declaring a `link:` block in stack.yaml (as above) does the same thing on every `gridctl apply`: each listed client is linked idempotently once the gateway is healthy, and clients that aren't installed warn and skip. `gridctl destroy --unlink` removes those entries again.

Already have MCP servers configured in your clients? `gridctl import` runs the same detection in reverse: it scans those configs (read-only), including project MCP files from the working directory up to the nearest git root, dedupes the servers it finds, and appends your selection to stack.yaml, offering plaintext secrets into the encrypted variable store on the way. `gridctl import <client> --kind all`, included in v1.0.0-rc.2, also imports that client's skills, agents, and global context in one run, with one summary. Omitting `--kind` stays servers-only. OpenCode's user file is still one selected file, not OpenCode's merged configuration. See the [CLI reference](docs/cli-reference.md#llm-clients).

Supported clients: Claude Desktop, Claude Code, Cursor, Windsurf, VS Code, Gemini, Antigravity, OpenCode, Grok Build, Continue, Cline, AnythingLLM, LM Studio, Roo, Zed, Goose

<details>
<summary>Manual configuration</summary>

#### Most Applications
```json
{
  "mcpServers": {
    "gridctl": {
      "url": "http://localhost:8180/mcp"
    }
  }
}
```

#### Claude Desktop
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

Restart Claude Desktop after editing. All tools from your stack are now available.

#### Antigravity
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

## 🎬 Features

### Stack as Code

Declarative, version-controlled MCP environments. Validate before you commit, plan before you apply, and detect the moment your environment drifts from what's in version control. Drift detection runs in the background: the canvas flags servers running but absent from your spec, and declarations in your spec that haven't been deployed.

```bash
gridctl search postgres        # Find servers in the catalog and the MCP Registry
gridctl add github             # Append a catalog server to stack.yaml by name
gridctl validate stack.yaml    # Lint and schema-check the spec (exit 0/1/2)
gridctl validate stack.yaml --policy policy.yaml  # Offline declaration-policy check (opt-in, v1.0.0-rc.2)
gridctl plan stack.yaml        # Diff against running state
gridctl apply stack.yaml       # Apply the spec
gridctl export                 # Export authored config with references preserved
```

Export rereads the running deployment's stack file without resolving variables. Recognized inline credentials block export; replace them with authored references and supply values separately on the recipient's host. Review other authored literals before sharing. The Stack spec view's Export YAML action applies the same policy; raw spec content may still contain credentials. See [export semantics and migration guidance](docs/cli-reference.md#export-semantics).

Learn more → [Configuration Reference](docs/config-schema.md)

### Generated Python Containers

Build an exact public PyPI release, or a packaged Python project from git or a
local directory, without maintaining a Dockerfile. Generated images use pinned
Python and uv bases, run as a non-root user, and keep existing host `uvx`
workflows unchanged. In the web UI, choose the Python Package template or the
Generated Python source strategy; eligible catalog packages also offer a
`Run in a container` toggle that is off by default.

```yaml
mcp-servers:
  - name: fetch
    source:
      type: pypi
      package: mcp-server-fetch
      ref: 2026.8.18

  - name: time
    source:
      type: git
      url: https://github.com/modelcontextprotocol/servers.git
      ref: d73f99efbfd40c3aa1b61e88728b3d49fb52608f
      path: src/time
      runtime: python
```

Learn more → [Source configuration](docs/config-schema.md#source) · [Runnable example](examples/python-sources/) · [Python runtime base](docs/mcp-runtime-python.md) (recipe in v1.0.0-rc.2; supported image tags are not published)

### MCP Execution Controls

Included in v1.0.0-rc.2. Opt into `execution.mode: hardened` for managed MCP containers, with explicit numeric UID/GID, finite per-replica limits, read-only root, bounded scratch, and no network by default. Required engine and kernel evidence gates routing. Existing server details show execution evidence separately from MCP health.

Local processes can select `execution.mode: local` for explicit environment inheritance and executable lookup; they remain unsandboxed. Omission retains compatibility behavior. Container observation requires a supported Linux daemon environment; see the guide for runtime limits and acceptance status.

Learn more → [Execution controls](docs/execution.md) · [Runnable example](examples/execution/)

### `gridctl optimize` & Usage Observability

Ordinary successful tool dispatches count arguments and results per server, replica, client, and tool. The Metrics workspace charts throughput, call counts, and the savings from output format conversion (measured from the gateway's own before/after counts). Recognizable typed capability strings are redacted from failed-call diagnostics; see [Diagnostic redaction](docs/usage-observability.md#diagnostic-redaction). `gridctl optimize` scans the running gateway and surfaces actionable findings with projected weekly token impact (unused servers, unused tools, schema overhead, and format-conversion shortfalls), plus a paste-ready YAML remediation for each.

```bash
gridctl optimize                          # styled findings table
gridctl optimize --format json            # machine-readable OptimizeReport
gridctl optimize --severity warn,critical # narrow to actionable findings
```

Learn more → [Usage Observability](docs/usage-observability.md)

### Output Format Conversion

Tool call results default to JSON. Set `output_format` at the gateway or per-server level to convert structured responses into `TOON` or `CSV` before they reach the client, reducing token consumption by **25–61%** for tabular and key-value data. Non-JSON responses and payloads over 1 MB are passed through unchanged. Format conversion rewrites text blocks only; non-text blocks are left intact.

```yaml
gateway:
  output_format: toon      # Default for all servers: json, toon, csv, text

mcp-servers:
  - name: analytics
    output_format: csv     # Override per server
```

Learn more → [Configuration Reference](docs/config-schema.md)

### Tool Surface Control

A large stack floods the client's context with tools it will never call. Three axes compose: the per-server `tools:` whitelist narrows what exists, `groups:` bundle tools across servers behind their own endpoint at `/groups/{name}/mcp`, and `clients:` restricts what each linked client may touch. Those three decide what is listed. A listed tool can still be blocked by the [per-tool call policy](docs/config-schema.md#policy-per-tool-call-policy).

```yaml
groups:
  release:
    servers: [github]                      # every tool of these servers
    tools: [gitlab__create_merge_request]  # plus specific prefixed tools
    exclude: [github__delete_repo]         # subtract, applied last
```

```bash
gridctl groups                     # Groups, member counts, and endpoints
gridctl link cursor --group release
```

With `gateway.auth` configured, grouped endpoints require the same credential as `/mcp` on every request. Linking selects an endpoint but does not provision credentials. OAuth resource-server mode (`gateway.auth.type: oauth`), included in v1.0.0-rc.3, validates an external issuer's JWTs and uses the verified identity claim for client profiles and session ownership. A compatible MCP host discovers the issuer and completes login; CLI commands use `GRIDCTL_GATEWAY_TOKEN`. Bearer and API-key modes retain self-declared client selectors. See [gateway authentication](docs/config-schema.md#auth) and [the OAuth example](examples/gateways/gateway-oauth.yaml), including HTTPS and origin-allowlist requirements for remote access.

For deployment and review steps, read the [Practical Security Guide](docs/security/practical-guide.md), which distinguishes current defaults, opt-in controls, and release availability.

Gateway authentication and listener security settings are restart-only: reload rejects security changes, including mixed edits, while preserving the saved file and active settings. Follow [restart recovery](docs/troubleshooting.md#gateway-security-requires-a-restart). The web prompt supports Bearer and API-key modes (included in v1.0.0-rc.2) and verifies credentials before saving; [browser credential guidance](docs/config-schema.md#browser-credentials) covers custom headers and storage limits.

Learn more → [Tools Workspace](docs/tools-workspace.md)

### Live Tool Invocation

Included in v1.0.0-rc.2. Search and invoke tools on a selected running gateway without starting a daemon:

```bash
gridctl tools search "message"
gridctl call echo__echo '{"message":"hello"}' --format json
```

`gridctl search` remains the install catalog. `--as` is display-only in OAuth mode; in other modes it selects a caller-declared scope label without authenticating as that client. See [Live tools](docs/cli-reference.md#live-tools). The web UI's Tools workspace can call a tool through the same endpoint with [Try it](docs/tools-workspace.md#try-it).

### Rate Limits

Cap call rates per client, server, or tool, enforced at tool-call dispatch, so a runaway agent stops at the limit instead of hammering a server. Omitting the block limits nothing.

```yaml
limits:
  rate_limits:
    - server: github
      calls_per_minute: 30
      burst: 10
```

```bash
gridctl limits                     # Every rate limit and its state
```

Learn more → [Configuration Reference](docs/config-schema.md)

### Per-tool call policy

Decide whether a listed tool may be called, independent of the whitelist. Omitting the block allows every listed tool. Rules are ordered and the last match wins, so a broad block can keep a later exception. A denial does not reach the downstream server. This block is not the offline `gridctl validate --policy` check.

```yaml
policy:
  default: allow
  rules:
    - match: "vault__*"
      action: block
    - match: "vault__list_paths"
      action: allow
```

Learn more → [Policy](docs/config-schema.md#policy-per-tool-call-policy)

### Schema Pinning

Gridctl pins every tool definition the first time it sees it, so a server that rewrites a tool's description or schema, renames its title, flips a behavior hint such as `destructiveHint`, or repoints its UI resource surfaces as a reviewable diff. Pins detect drift by default, and one line of stack config makes them hold it: set `gateway.security.schema_pinning.action: block` and a drifted server's tools, prompts, and resources are withheld from clients and its calls are refused until `gridctl pins approve`. The default `warn` logs the drift and keeps serving the changed definitions, and `gridctl apply` prints a notice when a stack leaves the action unset. In block mode a tool added after the first pin, including a rename, holds the server the same way; warn mode pins additions on sight. See [what a hold looks like](docs/config-schema.md#what-a-hold-looks-like).

With [autoscaling](docs/scaling.md#autoscaling), the gateway checks every spawn before routing calls. In `block` mode, a modified or added tool on the first replica holds the server. If an extra replica introduces the change, the gateway rejects that replica without holding the server. You can review and approve the cached list even after the server scales to zero.

Verification also runs on registration, reconnect, tool list changes, replica recovery, a reload into or out of `block`, approval, and reset of a held server. There is no periodic re-verify. Pinned definitions are also scanned for injection signals: hidden instructions, sensitive-file references, hidden Unicode, and cross-server tool shadowing. To require the hold on every stack, run `gridctl validate --policy` with the `schema-pinning-block` rule ([stack declaration policy](docs/stack-declaration-policy.md)).

Each pin kind does something different on drift. Tool drift holds the server only with `action: block`. Hooks are held on re-import: changed bytes keep the old pin and projection waits for approval. Skill documents (`gridctl skill pins`, per-file digests over the whole document set) and context fragments, or the single `AGENTS.md` when fragments mode is off (`gridctl ctx pins`), are recorded and reported: the skill keeps being served, context projection warns and proceeds, and both get the same injection heuristics as advisory findings.

```bash
gridctl pins verify                # Exit 1 on drift
gridctl pins diff github           # Per-tool before/after plus scan findings
gridctl pins approve github        # Re-pin after review
```

Learn more → [Configuration Reference](docs/config-schema.md)

### Downstream Authorization

For OAuth-protected remote servers, gridctl is the OAuth client: one browser login serves every connected LLM client, with tokens encrypted on disk and refreshed automatically. An unauthorized server deploys in a `needs auth` state rather than failing the stack.

```yaml
mcp-servers:
  - name: notion
    url: https://mcp.notion.com/mcp
    auth:
      type: oauth
```

```bash
gridctl auth login notion
gridctl auth status
```

Learn more → [Configuration Reference](docs/config-schema.md)

### Scoped Variable Delivery

Keep secrets and environment-specific configuration in the variable store (encrypted at rest when locked), declare value-free prerequisites in `stack.yaml`, and inspect where each key is consumed without exposing its value. Delivery stays explicit: stack references and scoped sets feed workloads, while `var run` selects the keys made available to a child process.

```yaml
variables:
  GITHUB_TOKEN:
    required: true
    description: Token used by the GitHub server

mcp-servers:
  - name: github
    env:
      GITHUB_PERSONAL_ACCESS_TOKEN: ${var:GITHUB_TOKEN}
```

```bash
gridctl var explain GITHUB_TOKEN     # Resolution, declaration, and consumers
gridctl var run --only GITHUB_TOKEN -- gh auth status
gridctl var scan --staged            # Exact-value check before commit
```

Names beginning with `GRIDCTL_`, plus `OP_CONNECT_TOKEN` and `OP_SERVICE_ACCOUNT_TOKEN`, are reserved for gridctl control-plane credentials and cannot be delivered to workloads.

Learn more → [CLI Reference](docs/cli-reference.md#variables) · [Variable declarations](docs/config-schema.md#variable-declarations)

### Skill Library

Active, policy-visible registry skills reach upstream MCP clients as prompts, resources, and through Skills over MCP (`io.modelcontextprotocol/skills`), with file manifests and directory browsing. Author a skill as `SKILL.md` in any editor, or in the Library workspace. It enters the registry through `gridctl skill add` (a git repo or a local directory), `gridctl skill import <client>`, `gridctl import <client> --kind all`, or a pack. Local-directory import, client-home import, and `--kind` are included in v1.0.0-rc.2. A draft is activated with `gridctl activate`. Client support and file projection options are in the [per-client matrix](docs/skills.md#how-skills-reach-the-model).

```bash
gridctl skill list                        # Show what's in the registry
gridctl skill add <git-repo>              # Import skills (and agents) from a remote repo
gridctl skill add <directory>             # Import a directory that is not a git repository root
gridctl skill import claude-code          # Import skills already present in a client home
gridctl import opencode --kind all        # Servers, skills, agents, and context in one run
gridctl activate my-skill                 # Promote a draft → active
```

Skills follow the [agentskills.io specification](https://agentskills.io): author them as plain markdown with frontmatter and they work with every skill-aware client, not just gridctl.

The registry holds more than skills. The same import pipeline discovers Claude Code subagent definitions (`agents/*.md`) from a git repository, a local directory, or a client home (`gridctl skill import`, or `gridctl import <client> --kind agents` (included in v1.0.0-rc.2)). `gridctl skill project sync <skill>` places named skills onto compatible clients. `gridctl skill project sync --kind agent` places every imported agent onto separate agent targets: an identity copy for Claude Code, and rendered dialects for OpenCode, Copilot, and Gemini CLI. Copilot is an agent projection target, not one of the linkable MCP clients. A shared lockfile tracks every projected file, so drift is detected, hand edits are adoptable, and unsync removes exactly what gridctl wrote. The global context can likewise become a library of rule fragments with per-client assembly; see [Global Context Sync](docs/global-context.md).

Hooks travel with a pack, not with `skill add`. See [Hooks](docs/hooks.md).

Learn more → [Skills guide](docs/skills.md)

### Packs

A pack is a git repo with a `gridctl-pack.yaml` manifest: a versioned selection of skills, agents, hook definitions, rule fragments, gateway wiring, and an optional stack. Hooks are opt-in and come from the pack repository only. `pack add` imports and pins them. `pack apply` projects them to Claude Code, OpenCode, Copilot CLI, and Antigravity and reports other clients. See [Hooks](docs/hooks.md). `gridctl pack lock` writes `gridctl-pack.lock.yaml` so source commits stay pinned. `pack add` imports that selection, then `pack apply` starts a carried stack and projects skills, agents, hooks, rules, and wiring, with secret values supplied on the host. Skills and agents may also come from git repositories the manifest names. Rules, hooks, and the stack still come from the pack repository. Starting and replacing the carried stack are CLI-only; REST and the web UI project resources, including hooks, but do not start or stop the daemon, and they do not write the pack lock.

```bash
gridctl pack add <git-repo>               # Clone, scan, and import the manifest's selection
gridctl pack apply team-pack              # Start a carried stack, then project to detected clients
gridctl pack remove team-pack             # Remove tagged projections and installed rule files
```

Every projection a pack applies is tagged with the pack name in the lockfile, which is what makes `pack status` and projection removal exact: resources you created yourself are never claimed or deleted. `pack remove` also deletes each rule file the pack record lists, including one that was never projected, and keeps a locally modified copy unless `--force`. An unreadable copy is kept even with `--force`.

Learn more → [Packs guide](docs/packs.md)

## 📙 Examples

| Example | What It Shows |
|:--------|:--------------|
| [`quick-start.yaml`](examples/getting-started/quick-start.yaml) | First run with no container engine: the pinned reference server as a local process |
| [`pypi.yaml`](examples/python-sources/pypi.yaml) | First container example: pinned `mcp-server-fetch` 2026.8.18 built into a non-root image |
| [`mcp-basic.yaml`](examples/getting-started/mcp-basic.yaml) | Stack structure and tool filtering with placeholders; no live tool |
| [`local-mcp.yaml`](examples/transports/local-mcp.yaml) | Run MCP servers as local host processes over stdio |
| [`ssh-mcp.yaml`](examples/transports/ssh-mcp.yaml) | Connect to MCP servers on remote machines via SSH |
| [`openapi-basic.yaml`](examples/openapi/openapi-basic.yaml) | Turn a REST API into MCP tools via OpenAPI spec |
| [`mcp-apps/`](examples/mcp-apps/) | Remote MCP App server with `protocol_extensions` |
| [`code-mode-basic.yaml`](examples/code-mode/code-mode-basic.yaml) | Gateway code mode with search + execute meta-tools |
| [`deferred-discovery.yaml`](examples/code-mode/deferred-discovery.yaml) | Deferred tool discovery: `search_tools` and `call_tool`, without code execution |
| [`github-mcp.yaml`](examples/platforms/github-mcp.yaml) | GitHub MCP server integration |
| [`registry-basic.yaml`](examples/registry/registry-basic.yaml) | Skills registry with a single server |
| [`var-basic.yaml`](examples/secrets-vault/var-basic.yaml) | Reference variable-store secrets with `${var:KEY}` syntax |
| [`providers.yaml`](examples/secrets-vault/providers.yaml) | External `exec` and `onepassword` providers with `${secret:}` references |
| [`per-client-scoping.yaml`](examples/access-control/per-client-scoping.yaml) | Restrict which servers and tools each linked client may touch |
| [`read-only-secrets.yaml`](examples/access-control/read-only-secrets.yaml) | Per-tool `policy:` block; substitute a real Vault image before calling tools |
| [`declarative-link/stack.yaml`](examples/declarative-link/stack.yaml) | Auto-link LLM clients on apply with a `link:` block |
| [`autoscale-basic.yaml`](examples/autoscale/autoscale-basic.yaml) | Reactive replica autoscaling for a stdio server |
| [`python-sources/`](examples/python-sources/) | Generate non-root Python containers from exact PyPI and Git sources |
| [`execution/`](examples/execution/) | Included in v1.0.0-rc.2: opt-in container restrictions and instance-bound execution evidence |
| [`security-evidence/`](examples/security-evidence/) | Included in v1.0.0-rc.2: partial, unknown, and N/A states for `gridctl doctor --security` |
| [`otlp-jaeger.yaml`](examples/tracing/otlp-jaeger.yaml) | Export traces to Jaeger via OTLP |
| [`otel-collector.yaml`](examples/tracing/otel-collector.yaml) | Export traces and metrics to a local collector |
| [`runs/stack.yaml`](examples/runs/stack.yaml) | Included in v1.0.0-rc.2: opt-in metadata-only persisted dispatch records |
| [`portable-pack/`](examples/portable-pack) | Team pack: skills, agents, a Claude Code hook, wiring, a local-process stack, and a commented external source example from one manifest |

## 📖 Documentation

- **Getting started**: [Installation](docs/installation.md)
- **Reference**: [CLI](docs/cli-reference.md) · [Configuration](docs/config-schema.md) · [REST API](docs/api-reference.md)
- **Guides**: [Concepts](docs/concepts.md) · [Skills](docs/skills.md) · [Packs](docs/packs.md) · [Hooks](docs/hooks.md) · [Proposals](docs/proposals.md) · [Tools Workspace](docs/tools-workspace.md) · [Global Context Sync](docs/global-context.md) · [Scaling](docs/scaling.md) · [Usage Observability](docs/usage-observability.md)
- **Operations**: [Project Status](docs/project-status.md) · [Troubleshooting](docs/troubleshooting.md)

Full index at [`docs/`](docs/README.md).

## 🤝 Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). PRs welcome for new transport types, example stacks, and documentation improvements.

## 🪪 License

[Apache 2.0](LICENSE)

---

<p align="center">
  <sub>Put your agent setup in version control.</sub>
</p>
