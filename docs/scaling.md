# Scaling stdio Servers

Guidance for running multiple replicas of a single MCP server behind one gateway entry.

---

## When to Use Replicas

Run `replicas: N` when one stdio process per server is a liability. Typical symptoms:

- **Head-of-line blocking.** A single synchronous stdio server serializes every tool call across every connected user. Slow or SSH-heavy tools block unrelated calls.
- **Crash survivability.** One panic takes the server offline for everyone. Replicas are independent processes - a crash of replica-1 leaves replicas 0 and 2 serving requests.
- **Horizontal scaling under one namespace.** Operators want N processes for throughput without duplicating the server under `junos-a`, `junos-b`, `junos-c` and teaching every client about three tool namespaces.

Skip replicas when the downstream tool already holds a single shared resource (one database connection, one API token with strict rate limits) - N processes will contend on that resource without speedup.

---

## Supported Transports

| Transport | Replicas supported | Why |
|-----------|--------------------|-----|
| Container (image/source) | Yes | Each replica is its own container with a unique name |
| Local process (command) | Yes | Each replica is its own host process with its own pipes |
| SSH (ssh + command) | Yes | Each replica is its own SSH session |
| External URL | **No** | gridctl does not manage the process - scaling is the operator's responsibility on the remote end |
| OpenAPI | **No** | Stateless HTTP, no process to replicate - put a load balancer in front of the upstream API |

Setting `replicas > 1` on external URL or OpenAPI sources fails validation with the path `mcp-servers[N].replicas` so the error is unambiguous.

For a source-based container server, gridctl resolves and builds the desired
image once before creating the replica set. Every static replica and later
autoscaled spawn uses that same image. Per-server `volumes` mounts and
`configs` files are also copied to every container replica.

Opt-in [execution controls](execution.md) propagate to every static replica, autoscaled spawn, and idle-to-zero wake-up. Hardened containers require fresh instance-bound evidence before serving; health alone does not establish eligibility. Resource limits apply per replica, not to the fleet. Named data volumes can be shared and are not storage-bounded.

---

## Configuration

```yaml
mcp-servers:
  - name: junos
    command:
      - .venv/bin/python
      - servers/junos-mcp-server/jmcp.py
      - --transport
      - stdio
    replicas: 3
    replica_policy: least-connections
```

| Field | Type | Default | Description |
|-------|------|---------|-------------|
| `replicas` | int | `1` | Number of independent processes to spawn. Range: 1–32 |
| `replica_policy` | string | `"round-robin"` | Dispatch policy: `"round-robin"` or `"least-connections"` |

Upper bound of 32 is a sanity check - higher values are almost always a config error.

---

## Dispatch Policies

### `round-robin` (default)

Each call advances a per-server cursor. Calls land on replicas `0, 1, 2, 0, 1, 2, …` skipping any currently-unhealthy replica. O(1) routing overhead.

Use when tool calls have similar cost and you want predictable, even distribution.

### `least-connections`

Each call goes to the healthy replica with the lowest in-flight count, breaking ties by lowest replica id. Counter increments on dispatch, decrements on response. O(N) routing overhead - negligible at the 32-replica cap.

Use when tool calls have highly variable runtimes (e.g. some take 50ms, others take 30s). Keeps slow calls from pinning a single replica while fast ones pile up.

---

## Operator Trade-offs

- **Memory multiplied by N.** Three Python MCP servers cost three Python runtimes and three sets of imported libraries. Measure before scaling past 3–4.
- **Shared external resources stay single-threaded.** If the server holds one DB connection or one API token, replicas share the same bottleneck. They give you crash survivability but no throughput gain.
- **Tool namespace is unchanged.** Clients still see one `junos__*` tool surface. The replica choice is invisible - never shows up in tool names, tool arguments, or response envelopes.
- **Schema pinning stays per-server.** The gateway checks every autoscaled spawn against the server's pins. `warn` logs drift and keeps serving. In `block`, a drifted first replica holds the server. The gateway rejects and reaps a drifted extra replica, so it cannot scale up with those definitions until they are approved. `pins diff` and `pins approve` use the listed definitions, so a change confined to a rejected replica cannot be approved directly. Check that all replicas run the intended version.
- **Tasks needs one replica.** A server that declares the Tasks extension (`io.modelcontextprotocol/tasks`) is offered to clients for Tasks only while it has exactly one replica. `tools/call` and the task methods pick their replicas independently, so a task created on one replica could be polled on another. With more than one replica, `server/discover` does not declare Tasks, the client's Tasks declaration is stripped on requests to that server, and status lists it as stripped. The task methods still route to the server and a compliant server refuses them with `-32021`. Autoscaling that adds a replica has the same effect. See [Tasks through the gateway](troubleshooting.md#tasks-through-the-gateway).

---

## Health and Restart Behavior

Every replica is pinged independently on the gateway's health-check interval. A replica that fails a ping is:

1. Marked unhealthy and excluded from dispatch immediately.
2. Scheduled for reconnection with exponential backoff: **1s → 2s → 4s → 8s → 16s → 30s cap**, with ±25% jitter to prevent a fleet of replicas from resynchronizing their retries.
3. Returned to rotation on the first successful reconnect, with fresh required execution evidence for hardened containers. The backoff resets, so the next failure starts at 1s again.

If **every** replica in a static set is unhealthy, tool calls return a structured error naming the server and including the per-replica failure reason. Clients see `no healthy replicas` instead of a hanging call. An autoscaled server can try a cold start instead.

A managed stdio container uses `restart` for that recovery. Absent means `always`. `on-failure:N` (N from 1 through 4294967295) caps monitor-initiated attempts; a successful handshake does not refill the cap. A larger N fails validation.

```yaml
version: "1"
name: restart-docs
mcp-servers:
  - name: echo
    image: python:3.13-alpine@sha256:7415fbc3c9e4979cc717d92377ab2bc7b2b4a2af1ac03cc52b5f3f88efedaf3a
    transport: stdio
    command:
      - python
      - -u
      - -c
      - |
        import json, sys
        for line in sys.stdin:
            request = json.loads(line)
            if "id" not in request:
                continue
            method = request["method"]
            result = {}
            if method == "initialize":
                result = {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "echo", "version": "1"}}
            elif method == "tools/list":
                result = {"tools": [{"name": "echo", "inputSchema": {"type": "object", "properties": {"message": {"type": "string"}}}}]}
            elif method == "tools/call":
                result = {"content": [{"type": "text", "text": request["params"]["arguments"].get("message", "")}]}
            print(json.dumps({"jsonrpc": "2.0", "id": request["id"], "result": result}), flush=True)
    restart: on-failure:3
```

That command is the stdio server from `examples/execution/stack.yaml`, without the execution block. It stays running, so registration succeeds. A later non-zero exit is what `on-failure:3` bounds.

A reconnect that never completes is bounded by the backoff. A process that fails during handshake attempts reconnection a handful of times per minute, not once per health-check tick. A managed stdio container that finishes a handshake and then exits is different under `restart: always`: the monitor starts it again on the next health tick. Autoscaled servers stay on the scaler's replacement path.

### Tuning the ping timeout

The default per-ping deadline is **5s**, applied by every pingable transport (HTTP, SSE, stdio, local process, SSH, OpenAPI). Tune it per server via `ping_timeout` when a legitimate `Ping` can exceed 5s - typically an HTTP upstream that exposes many tools, or any upstream under sustained autoscale spawn load where network contention widens the tail latency. A tight default plus a slow upstream shows up as intermittent `context deadline exceeded` in `/api/stack/health`; raising `ping_timeout` for just that server stops the flake without relaxing the default for everyone else. Leave it unset for fast local stdio servers.

```yaml
mcp-servers:
  - name: zapier
    url: https://mcp.zapier.com/api/mcp/...
    ping_timeout: "10s"
```

---

## Observability

Per-replica state is surfaced through every existing gridctl observability surface:

- **Logs.** Every log line on the tool-call path carries a `replica_id` field alongside the server name. Grep by `replica_id=1` to isolate one replica's story.
- **Traces.** Each tool-call span gets a `mcp.replica.id` attribute. Use it to filter a trace waterfall to the slow replica.
- **CLI status.** `gridctl status` rolls up replica health per server:
  ```
  NAME   TYPE             REPLICAS   STATE
  junos  local-process    3/3        healthy
  junos  local-process    2/3        degraded (replica-1 restarting, next in 4s)
  ```
  `gridctl status --replicas` expands to one row per replica with PID/container-id, uptime, and in-flight count. STATE also includes execution outcome and mode when a report exists, and `; exited <code>` plus ` (OOM)` when a stopped container was inspected. Use `--json` for structured evidence.

  | State | Meaning |
  |-------|---------|
  | `healthy` | The last ping succeeded. |
  | `restarting` | Unhealthy after at least one failed reconnect or container start, so a backoff retry is scheduled. JSON includes `restartAttempts` and `nextRetryAt`. |
  | `unhealthy` | Unhealthy, with no failed reconnect recorded, or automatic container restarts have stopped (`restartExhausted: true`). |

  A stopped container can add `exit.code`, `exit.oomKilled`, `exit.finishedAt`, `exit.status`, and optional `exit.error` on `status --json` and `/api/mcp-servers` without changing the state label. `exit.status` is passed through. Docker and Podman both reported `exited` for a process that exited 3. Reconnect does not attach unless the container is running. The rollup table does not append the exit annotation. Managed stdio replicas that are not autoscaled carry `restartPolicy` (`always` when `restart:` is absent). An autoscaled server omits it. `containerRestarts` and `restartExhausted` appear only when set. `unhealthy` plus `restartExhausted` is the terminal state: the monitor records the ping failure and exit, and does not start the container or advance backoff. `always` keeps restarting a crash loop once per health interval, and `containerRestarts` counts those attempts, including ones that fail. A successful handshake resets the backoff delay, not that counter. Autoscaled servers are not restarted by this path.
- **REST API.** `/api/stack/health` includes a `replicas` map keyed by server name, each array entry carrying `replicaId`, `state`, `inFlight`, optional `restartAttempts` and `nextRetrySeconds`, `restartPolicy`, `restartExhausted`, and `containerRestarts` when set, plus the transport-specific handle (`pid` or `containerId`). Optional `execution` carries the per-replica report. That response does not copy `exit` or `stderrTail`. `/api/mcp-servers` uses `nextRetryAt` timestamps instead, and its replicas may include `exit` after a failed container inspect, plus the same three restart fields. See the [server status fields](api-reference.md#get-apistatus) and the [report schema](api-reference.md#execution-reports).
- **Metrics.** `pkg/metrics/accumulator.go` tracks per-replica counters. Per-server aggregates remain (they sum across replicas).

---

## Quick Examples

### Multi-user Python server with least-connections

```yaml
mcp-servers:
  - name: junos
    command:
      - .venv/bin/python
      - servers/junos-mcp-server/jmcp.py
    replicas: 3
    replica_policy: least-connections
```

### Container server with three replicas

```yaml
mcp-servers:
  - name: github
    image: ghcr.io/github/github-mcp-server:v1.12.1@sha256:0ba840c46a237879c8300e7fddb0b6347f20e029ccb9cbe2ce4a943daa1ff560
    transport: stdio
    replicas: 3
    env:
      GITHUB_PERSONAL_ACCESS_TOKEN: "${GITHUB_PERSONAL_ACCESS_TOKEN}"
```

Each replica becomes a separate container. Container names are deterministic (`<stack>-<server>-replica-<id>`) so re-applying is idempotent.

### Rejected configurations

```yaml
mcp-servers:
  - name: remote
    url: https://mcp.example.com/sse
    replicas: 3                  # ❌ validation error: external transport cannot use replicas
```

Validation surfaces the exact path (`mcp-servers[N].replicas`) so CI can fail fast.

---

## Autoscaling

A server can replace static `replicas: N` with an `autoscale` block that lets
gridctl spawn and reap replicas reactively based on in-flight load. The same
transport rules apply - autoscale is supported on container, local-process,
and SSH servers, and rejected on external URL and OpenAPI sources.

```yaml
mcp-servers:
  - name: junos
    command:
      - .venv/bin/python
      - servers/junos-mcp-server/jmcp.py
      - --transport
      - stdio
    replica_policy: least-connections
    autoscale:
      min: 1                    # >= 0; must be >= 1 unless idle_to_zero is true
      max: 8                    # >= min; capped at 32
      target_in_flight: 3       # per-replica in-flight the scaler tries to hold below
      scale_up_after: 30s       # min 10s; default 30s
      scale_down_after: 5m      # min 1m; default 5m
      warm_pool: 0              # extra idle replicas kept above the load floor
      idle_to_zero: false       # when true, min may be 0 (scale-to-zero)
```

`autoscale` and `replicas` are **mutually exclusive** on the same server.
A server without an `autoscale` block behaves exactly as it did before; every
new field is optional at the YAML layer.

### Decision rules in plain prose

Every 10s the scaler samples the median in-flight request count across the
server's currently-healthy replicas, appends the sample to a rolling window
at least 30s long, and decides:

1. **Noop** - target is within the current set and no cooldown is pending.
2. **Scale up** - target > current AND the rolling median has exceeded
   `target_in_flight` for the full `scale_up_after` window. Spawns enough
   replicas in one tick to reach target, clamped at `max`. Cooldown: no
   further scale-up until `scale_up_after` has elapsed since the last one.
   *Exception:* if `current < min + warm_pool`, the cooldown is skipped so
   the warm pool recovers eagerly after a crash. A schema-pin rejection
   delays retries for extra replicas by `scale_up_after`, even for the
   warm pool. An empty set can still start its first replica immediately.
3. **Scale down** - when target < current and the median of available samples
   over `scale_down_after` is at most half `target_in_flight`, reap at most
   one replica per tick. Prefer the lowest in-flight count (oldest on ties).
   Scale-down stops at `min + warm_pool`. Successful reaps are at least
   `scale_down_after` apart, independent of the scale-up cooldown.
4. **Idle-to-zero reap** - `idle_to_zero: true` permits `min: 0`. Only when
   both `min` and `warm_pool` are zero does the scaler check for a full
   `scale_down_after` of zero samples before comparing targets. A match
   uses the `idle_to_zero` reason and the same scale-down cooldown.
5. **Cold start** - when there are no healthy replicas, a tool call can
   trigger a synchronous spawn without waiting for the scaler's retry
   cooldown. If an unhealthy replica remains, the new one counts as an
   extra for pin verification. A rejection fails the cold start.

Every decision emits exactly one structured log line with `direction`
(up/down/noop), `current`, `target`, `median_in_flight`, and `reason`
(`load` / `warm_pool` / `idle_to_zero` / `cooldown` / `cold_start`). Scale
actions also produce trace spans (`mcp.autoscale.spawn` and `mcp.autoscale.reap`).

Drain protocol: when a replica is picked for reap, it's removed from
dispatch immediately, then the scaler waits up to 30s for its in-flight
counter to reach zero before closing the client. Exceeding that deadline
puts the replica back in rotation and aborts this tick's scale-down.
With schema pinning enabled, new spawns wait until the reap succeeds or
the scaler restores the replica. This keeps a temporary empty set from
triggering a cold start that could release the restored replica's hold.

### Operator trade-offs

- **Memory cost scales with `max`.** Three Python replicas cost three
  runtimes and three sets of imported libraries. Right-size `max` to your
  peak-demand replica count; a very high `max` is almost always a config
  error (the validator caps it at 32 as a sanity check).
- **Cold-start latency.** A tool call that triggers a spawn at zero replicas
  waits for the server to start and complete its MCP handshake.
- **Warm pool.** Extra replicas absorb brief spikes but can keep more
  processes or containers running while idle. With `idle_to_zero: true`,
  `min: 0`, and `warm_pool: 1`, the scaler won't reap the last healthy
  replica. A crash or a failed or rejected start can still leave the
  pool below its floor.
- **Shared upstream resources stay bottlenecked.** If the server pool shares
  a single DB connection or API token, adding replicas distributes stdio
  pipes but doesn't speed up serialisation at the bottleneck.

### Cold Start Penalty

To allow scale-down to zero, set `idle_to_zero: true`, `min: 0`, and
`warm_pool: 0`. Ordinary load-based scale-down can reach zero before a
full idle interval has elapsed.

The `idle_to_zero` decision reason needs a full `scale_down_after` window of retained
samples. Gridctl retains the greater of 30s and half of `scale_up_after`.
At the default timings, 30s of history cannot satisfy the 5m idle check.
With `scale_up_after: 3m` and `scale_down_after: 1m`, the 90s history
can satisfy it. This limitation applies to the idle check, not ordinary
load-based scale-down.

Budget for these startup costs if a call arrives while the pool is empty:

| Transport | Rough cold-start cost |
|-----------|-----------------------|
| Local process | 100ms–1s |
| SSH | 1–3s |
| Container (stdio) | 2–10s |
| Container (HTTP) | 5–30s (readiness poll) |

**Configure client-side timeouts to tolerate this.** Most MCP clients
(Claude Desktop, Cursor, Windsurf) default to 30–60s tool-call timeouts,
which may be tight for container cold starts. If a container-backed server
can scale down to zero, raise the client's tool-call timeout to at least
**60s**. To protect one replica from scale-down with `min: 0`, set
`warm_pool: 1`.

### Hot reload

- Changes *inside* an existing `autoscale` block are applied as a policy
  update - the scaler swaps the policy atomically on the next tick and no
  in-flight tool calls are disrupted.
- Switching between `replicas: N` and `autoscale:` (or vice versa) is a
  full server restart, same as any other structural change.
- Simultaneous execution and pool edits require recreation rather than an in-place policy update. Execution-only recreation preserves schema pins. Retirement cancels obsolete scaling operations and cleans up late spawns; a failed accepted replacement does not resume weaker replicas.

At idle-to-zero there is no current active container evidence. The next spawn must establish its own eligibility; an earlier replica's observation does not cover it.

### Observability

- **Logs** - look for `autoscale decision` and WARN entries for
  `autoscale spawn failed`, `autoscale cold-start spawn failed`, or
  `autoscale reap failed; re-adding replica`.
  `replica rejected because its definitions differ from the approved pins`
  includes the server name and the `modified` and `added` tool counts.
  A rejection can leave the pin record at `drift` without a server hold.
- **Traces** - `mcp.autoscale.spawn` / `mcp.autoscale.reap` spans with an
  `mcp.autoscale.direction` attribute for UI filtering.
- **CLI** - `gridctl status --replicas` shows an `AUTOSCALE` column rendering
  `min/current/max (target=N)` for autoscaled servers; blank for static ones.
- **REST** - `/api/mcp-servers` and the `/api/stack/health` payload include
  an `autoscale` object per server: `{min, max, current, target, targetInFlight,
  medianInFlight, lastDecision, lastScaleUpAt, lastScaleDownAt, warmPool,
  idleToZero}`.
