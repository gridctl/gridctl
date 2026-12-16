# Reactive autoscaling

gridctl can autoscale a local-process, SSH, or container-backed MCP server
based on live in-flight load. Enable it by replacing `replicas: N` with an
`autoscale` block on the server.

```yaml
mcp-servers:
  - name: junos
    command: [python, junos-server.py]
    autoscale:
      min: 1
      max: 8
      target_in_flight: 3
      scale_up_after: 30s
      scale_down_after: 5m
```

## What it does

Every 10s the scaler samples the median in-flight request count across healthy
replicas and decides:

- **Scale up** - below `min + warm_pool`, try to refill the pool without
  waiting for load. Otherwise, scaling up requires a higher replica target,
  a median of available samples at least as high as `target_in_flight`,
  and an expired scale-up cooldown.
- **Scale down** - when the target falls below the healthy count and the
  median of available samples is at most half `target_in_flight`, reap at
  most one replica per `scale_down_after` interval. Stop at `min + warm_pool`.
- **Cold start** - a tool call arriving with no healthy replicas can
  trigger a synchronous spawn.

Look for structured decision logs like this:

```
level=INFO msg="autoscale decision" server=junos direction=up current=3 target=3 median_in_flight=9 reason=load spawned=2
```

Scale actions also produce trace spans (`mcp.autoscale.spawn`, `mcp.autoscale.reap`)
carrying a `mcp.autoscale.direction` attribute, so the traces UI can filter
scale events.

## Observability

| Surface | What you'll see |
|---------|-----------------|
| `gridctl status --replicas` | New `AUTOSCALE` column: `min/current/max (target=N)` |
| `/api/mcp-servers` | `autoscale` object per server with current / target / median |
| Logs | `"autoscale decision"` (INFO); spawn/reap failures at WARN |
| Traces | Spans under `gridctl.autoscaler` and `mcp.autoscale.*` |

## Operator trade-offs

- **Memory cost scales with `max`.** Three Python replicas cost three Python
  runtimes and three sets of imported libraries. Keep `max` close to the
  peak-demand replica count; a very high `max` is rarely useful and makes
  capacity planning harder.
- **Cold-start latency.** A call that starts a replica waits for container
  boot or process startup and the MCP handshake. Allow for this in client
  timeouts.
- **Warm pool.** Extra replicas absorb brief traffic spikes but can keep
  more processes or containers running while idle.

## Cold start penalty

`idle_to_zero: true` permits `min: 0`. To allow scale-down to zero, set
both `min` and `warm_pool` to zero with that flag enabled. Ordinary
scale-down can reach zero before the scaler has
[enough retained samples](../../docs/scaling.md#cold-start-penalty) for
the `idle_to_zero` decision reason.
A call at zero replicas can add:

| Transport | Cold-start cost (rough) |
|-----------|-------------------------|
| Local process | ~100ms–1s (Go/Python interpreter + imports) |
| SSH | ~1–3s (SSH handshake + process start) |
| Container (stdio) | ~2–10s (container create + attach + init) |
| Container (HTTP) | ~5–30s (container create + readiness poll) |

**Configure client timeouts to tolerate this.** Claude Desktop, Cursor, and
most MCP clients default to a 30–60s tool-call timeout; that's enough for
local/SSH but may be tight for container cold starts. If a container-backed
server can scale down to zero, raise the client's tool-call timeout to
**60s minimum**.

With `idle_to_zero: true` and `min: 0`, set `warm_pool: 1` to protect
one replica from scale-down. A crash or a rejected spawn can still leave
the server without a healthy replica.

## Mutually exclusive with `replicas: N`

A server can't have both `autoscale` and `replicas: N`. `gridctl validate`
rejects that configuration up front:

```
mcp-servers[0]: cannot set both 'replicas' and 'autoscale' on the same server
```

Switching between `replicas: 3` and an `autoscale` block on the same server
is a full restart at hot-reload time (different bookkeeping). Changes
*inside* an existing `autoscale` block are applied as a policy update without
dropping in-flight calls.

If execution intent changes alongside autoscale settings, the server is recreated. Every hardened replica, including a cold start, needs fresh required evidence before routing. Idle-to-zero has no current active evidence, and finite execution limits apply per replica. See [execution controls](../../docs/execution.md).

## Not supported

- External URL servers and OpenAPI servers - they're stateless from gridctl's
  point of view; scale them at the HTTP tier.
- Cross-daemon load balancing - decisions are local to one gridctl daemon.
- Predictive pre-warm - policies are reactive to current load only. Use
  `warm_pool` to keep a buffer above the load floor.
