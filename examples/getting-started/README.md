# 🎯 Getting Started

Start with [`quick-start.yaml`](quick-start.yaml): it serves a live tool from the pinned MCP reference server as a local process, with no container engine (Node.js 24 or later for `npx`). The other examples here exercise stack structure only. The first container example that serves a tool is [`python-sources/pypi.yaml`](../python-sources/pypi.yaml).

## 📄 Examples

| File | Description |
|------|-------------|
| `quick-start.yaml` | First run with no container engine: the pinned reference server as a local process, with schema pinning set to `block` |
| `mcp-basic.yaml` | Multiple MCP servers with tool filtering (structure only; no live tool) |
| `skills-basic.yaml` | MCP server with skills registry integration |

## 🚀 Quick Start

```bash
# Serve a live tool with no container engine
gridctl apply examples/getting-started/quick-start.yaml
gridctl call everything__echo '{"message":"hello from gridctl"}'
gridctl destroy examples/getting-started/quick-start.yaml

# Deploy the basic stack (Docker or Podman)
gridctl apply examples/getting-started/mcp-basic.yaml

# Check status
gridctl status
```

## 📖 What You'll Learn

- Defining MCP servers in a stack
- Server-level tool filtering with `tools:`
- Environment variable expansion

## ℹ️ Note: Infrastructure vs Application Logic

The structure examples (`mcp-basic.yaml` and `skills-basic.yaml`) use **placeholder containers** (digest-pinned `alpine:3.22` with `sleep`) to demonstrate
stack structure and tool filtering - not actual MCP server logic.

To see examples with real MCP servers:

| Example | What it demonstrates |
|---------|---------------------|
| `getting-started/quick-start.yaml` | A live tool with no container engine (`echo` from the pinned reference server) |
| `python-sources/pypi.yaml` | The first container example that serves a tool (`fetch`) |
| `transports/local-mcp.yaml` | Stdio transport with working MCP server |
| `transports/external-mcp.yaml` | HTTP/SSE transport with external servers |
| `platforms/github-mcp.yaml` | Real third-party MCP server (GitHub) |
