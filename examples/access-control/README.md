# 🔐 Access Control

A tool can appear in search results even when the gateway blocks the call. [Try it with the Quick Start server](#block-one-listed-tool) or use the YAML files below as configuration examples.

## 📄 Examples

| File | Description |
|------|-------------|
| `tool-filtering.yaml` | Sleeping Alpine placeholders: server-level filtering |
| `read-only-secrets.yaml` | Sleeping Alpine sketch (no Vault): `policy:` that blocks `vault__*` and allows `vault__list_paths` |
| `per-client-scoping.yaml` | Sleeping Alpine placeholders: per-client allow-lists via the `clients:` block |

## 💡 Concepts

### Server-Level Filtering

The `tools` field on an MCP server whitelists which tools are exposed to all clients. Tools not in the list are loaded for the management UI's catalog, but they are absent from listings and rejected on `tools/call`:

```yaml
mcp-servers:
  - name: restricted-server
    image: my-mcp:latest
    port: 3000
    tools: ["read", "list"]   # Only these names pass this inventory filter
```

The filter narrows the list before call policy runs. A listed tool can still be refused.

### Per-Client Scoping

The top-level `clients:` block restricts which servers and tools each *connecting client* can reach, independent of the global server-level filter. Omitting it removes only the profile restriction. Groups, inventory filters, discovery mode, and server holds still matter.

```yaml
clients:
  default: deny            # unlisted clients see nothing (or set "allow")
  profiles:
    cursor:
      servers: [github]    # cursor reaches only the github server
    claude-code:
      tools:               # claude-code reaches only these prefixed tools
        - github__search-repos
```

The scope is enforced on `tools/list`, `tools/call`, the code-mode search/execute surface, and deferred `search_tools` and `call_tool`. Downstream prompts and resources follow server membership and are not narrowed by a tool whitelist. Stateless `tasks/get`, `tasks/update`, and `tasks/cancel` follow that same server membership. Bind a linked client to a profile with a stable identifier:

```bash
gridctl link cursor --client-id cursor
```

This example uses self-declared client identifiers, so scoping is a guardrail for cooperating clients, not authentication against a hostile client. With `gateway.auth.type: oauth`, the verified identity claim selects profiles instead; map raw, case-sensitive subjects through `aliases:`. The linked `--client-id` then becomes display-only. Configured authentication is required on every operational request, including grouped MCP endpoints. See [gateway authentication](../../docs/config-schema.md#auth).

See [docs/config-schema.md](../../docs/config-schema.md#clients-per-client-access-scoping) for the full reference, including client-identity reconciliation and reload semantics.

### Per-tool call policy

The top-level `policy:` rules block or allow a listed tool by canonical name. It does not hide the tool. The last matching rule wins, so a broad block can keep one exception. See [Policy](../../docs/config-schema.md#policy-per-tool-call-policy).

## Block one listed tool

The [Quick Start stack](../getting-started/quick-start.yaml) exposes only `echo` and `get-sum` on `@modelcontextprotocol/server-everything@2.4.0`. Keep the `tools:` list and schema pinning `block` in place. One of the server's other tools can read environment variables.

Run this whole Bash block from the checkout root on Linux with gridctl on `PATH`, Node.js 24+, `npx`, npm registry access, Python 3, `jq`, `setsid`, `pgrep` (procps), `grep`, and standard core utilities. Use a trusted local machine and a clean shell without secrets: the local process inherits environment values. Validation exits 2 for the single no-auth warning accepted here. The listener stays on loopback, accessible to other local processes. No container runtime, client setup, or Vault is needed.

Use a host where no other gridctl stack is named `quick-start`. The temporary `DOCKER_HOST` replaces any inherited endpoint, but gridctl can still detect a local engine. `gridctl status` may list unrelated containers. `gridctl destroy` can remove containers belonging to a stack named `quick-start` even under a different `GRIDCTL_HOME`.

Read [home isolation](../../docs/installation.md#isolated-and-ci-installs) and [port conflicts](../../docs/troubleshooting.md#port-conflicts) first. Leave any existing listener alone. The subshell checks 18180 before launch and uses a separate process session so it can check the gateway and its descendants together. If cleanup cannot confirm shutdown, inspect the retained directory and check for remaining processes. Set `GRIDCTL_HOME` to its `home` subdirectory in a fresh shell before retrying `gridctl destroy` with that directory's absolute `stack.yaml` path.

```bash
(
set -eu -o pipefail
set +m
unset CDPATH
free_port() {
  python3 - <<'PY'
import socket, sys
with socket.socket() as s:
    s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    try:
        s.bind(('127.0.0.1', 18180))
        s.listen()
    except OSError:
        sys.exit('Port 18180 unavailable. Stop here.')
PY
}
free_port
work=$(mktemp -d "${TMPDIR:-/tmp}/gridctl.XXXXXXXX")
work=$(cd -- "$work" && pwd -P)
unset GRIDCTL_GATEWAY_TOKEN GRIDCTL_RUNTIME GRIDCTL_VAULT_PASSPHRASE \
      GRIDCTL_VAULT_PASSPHRASE_FILE CONTAINER_HOST DOCKER_CONTEXT
export GRIDCTL_HOME="$work/home" DOCKER_HOST="unix://$work/unused.sock" NO_COLOR=1
pid=
pending=0
stop() {
  trap '' INT TERM HUP
  gridctl destroy "$work/stack.yaml" || return 1
  # A partial launch may not have written its state yet.
  if jobs -pr | grep -Fxq "$pid"; then kill -TERM "$pid" 2>/dev/null || :; fi
  for i in {1..50}; do
    rc=0
    pgrep -s "$pid" >/dev/null || rc=$?
    if [[ $rc == 1 ]] && free_port; then
      rc=0
      wait "$pid" || rc=$?
      echo "Session $pid stopped; port 18180 free"
      pid=
      trap 'exit 1' INT TERM HUP
      return "$rc"
    fi
    sleep 0.2
  done
  return 1
}
cleanup() {
  if [[ -n $pid ]]; then
    stop || echo "Gateway did not stop cleanly" >&2
    if [[ -n $pid ]]; then
      echo "Check session $pid; kept $work" >&2
      exit 1
    fi
  fi
  rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 1' INT TERM HUP
start() {
  rc=0
  gridctl validate "$work/stack.yaml" >"$work/check" 2>&1 || rc=$?
  cat "$work/check"
  if [[ $rc == 2 ]]; then
    grep -Fq 'valid with 1 warning' "$work/check"
    grep -Fq 'gateway.auth: no authentication configured' "$work/check"
  else
    test "$rc" = 0
  fi
  free_port
  trap 'pending=1' INT TERM HUP
  setsid gridctl apply "$work/stack.yaml" --port 18180 --foreground >"$work/apply.log" 2>&1 &
  pid=$!
  trap 'exit 1' INT TERM HUP
  test "${pending:-0}" = 0
  for i in {1..60}; do
    kill -0 "$pid" || break
    if gridctl status --json | jq -e --argjson pid "$pid" '
      .gateways[0].pid == $pid and .gateways[0].port == 18180 and
      .mcp_servers[0].name == "everything" and .mcp_servers[0].replicas[0].healthy' >/dev/null; then
      gridctl status
      gridctl tools search everything >"$work/list"
      cat "$work/list"
      grep -q 'everything__echo ' "$work/list"
      grep -q 'everything__get-sum ' "$work/list"
      return 0
    fi
    sleep 1
  done
  cat "$work/apply.log" >&2
  return 1
}
sum() {
  gridctl call everything__get-sum '{"a":2,"b":3}' >"$work/sum"
  cat "$work/sum"
  grep -Fxq 'The sum of 2 and 3 is 5.' "$work/sum"
}
cp examples/getting-started/quick-start.yaml "$work/stack.yaml"
start
gridctl call everything__get-sum --help
sum
stop
cat >>"$work/stack.yaml" <<'YAML'

policy:
  default: allow
  rules:
    - match: "everything__get-sum"
      action: block
YAML
start
gridctl call everything__echo '{"message":"hello from gridctl"}'
rc=0
gridctl call everything__get-sum '{"a":2,"b":3}' >"$work/text" 2>&1 || rc=$?
cat "$work/text"
echo "text exit: $rc"
test "$rc" = 1
grep -Fq 'tool blocked by policy' "$work/text"
rc=0
gridctl call everything__get-sum '{"a":2,"b":3}' --format json >"$work/json" || rc=$?
cat "$work/json"
echo "JSON exit: $rc"
test "$rc" = 1
jq -e '.outcome.reason == "policy_blocked" and .outcome.gate == "policy"' "$work/json"
stop
cp examples/getting-started/quick-start.yaml "$work/stack.yaml"
start
sum
stop
)
```

The [live schema](../../docs/cli-reference.md#live-tools) requires two numbers, `a` and `b`. Before the rule takes effect and after you remove it, the sum call exits 0:

```text
The sum of 2 and 3 is 5.
```

With the rule in place, search still shows `everything__echo` and `everything__get-sum`. Echo exits 0. The sum call exits 1 in both text and JSON modes:

```text
Echo: hello from gridctl
tool blocked by policy
text exit: 1
```

The JSON check reads `outcome.reason` (`policy_blocked`) and `outcome.gate` (`policy`). An unknown name, bad input, or a held server would not prove the rule worked. For empty discovery check the running stack, client scope, and [server holds](../../docs/security/practical-guide.md#review-a-changed-server). For an unknown tool check spelling and `tools:`. For a policy denial inspect matching rules in order.

The exercise tests restarts with the same stack path and pins each time. Only the policy changes. A running stack also supports [hot reload](../../docs/config-schema.md#reload-status-and-inheritance) with `gridctl reload`, `--watch` on apply, or `POST /api/reload`. The exercise doesn't test that path.

The gateway checks the eligible canonical name before rate limits and downstream execution. The last matching rule wins. Here unmatched names default to allow, including echo and any different name you later expose. Another eligible client calling that same name through this gateway gets the same policy decision, even if its discovery view differs. Offline [`gridctl validate --policy`](../stack-declaration-policy/) checks declarations. [`skills:`](../../docs/skills.md#skill-pins-and-exposure-policy) governs registry skills.

## Verifying the policy

`read-only-secrets.yaml` puts the policy on a `vault` server with no `tools:`
whitelist, so a blocked call is a policy denial rather than the whitelist's
unknown-tool outcome. This is a sleeping Alpine sketch. Replace the image and sleep command with a real Vault MCP server. Grant only the permissions needed to list paths. Check both names and their argument schemas with `gridctl call <name> --help` after apply. These conditional examples assume both accept `{}` and the gateway is on 8180. Supply valid arguments instead if required. The later list exception wins over the broad `vault__*` block. Both read attempts should exit 1:

```bash
gridctl call vault__list_paths                  # exit 0
gridctl call vault__read_secret                 # exit 1; prints "tool blocked by policy"
gridctl call vault__read_secret --format json   # outcome.reason is policy_blocked; outcome.gate is "policy"
```

A raw stateless call returns an in-band `isError` result, not JSON-RPC `-32602`. Expect HTTP 200 and text beginning `Error: tool blocked by policy (rule 1: vault__*)`:

```bash
curl -s localhost:8180/mcp \
  -H 'content-type: application/json' \
  -H 'MCP-Protocol-Version: 2026-07-28' \
  -H 'Mcp-Method: tools/call' \
  -H 'Mcp-Name: vault__read_secret' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"vault__read_secret","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

The optional layered form keeps both controls. Add `tools: [list_paths]` beside the same policy. In that form `vault__read_secret` returns `unknown tool` from the whitelist, and the policy denial becomes observable only after the tool is exposed again.

## Verifying the whitelist

After `gridctl apply` on a server whose `tools:` list exposes `list_paths`
and hides `read_secret`:

```bash
gridctl call vault__list_paths   # exit 0
gridctl call vault__read_secret  # exit 1

# Stateless tools/call. Expect JSON-RPC -32602, message "Unknown tool: vault__read_secret".
curl -s localhost:8180/mcp \
  -H 'content-type: application/json' \
  -H 'MCP-Protocol-Version: 2026-07-28' \
  -H 'Mcp-Method: tools/call' \
  -H 'Mcp-Name: vault__read_secret' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"vault__read_secret","arguments":{},"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}'
```

Hidden and unknown tools use the same wire error. A POST without the
stateless headers is handshake traffic and does not return that error.
When `gateway.auth` is set, the `curl` request also needs that credential.
The example files in this directory do not start a Vault server; the
commands apply to a stack that exposes `list_paths` and hides `read_secret`.

`gridctl validate` refuses a group `tools:` or `overrides` entry that
names a hidden tool. Drop the reference, or add the tool back to the
server whitelist. A profile `tools:` entry or a group `exclude` entry that
names one is a warning.

## 💻 Usage

Inspect the sketches without starting containers:

```bash
gridctl validate examples/access-control/read-only-secrets.yaml
```

Exit 2 means warnings. Review them before deploying a substitute. Next, [review a changed server](../../docs/security/practical-guide.md#review-a-changed-server).
