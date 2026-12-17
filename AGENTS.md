# AGENTS.md

Guidance for AI coding agents working in this repository. Follows the [agents.md](https://agents.md) open specification: a single, predictable entry point for agent-relevant context. Human-facing onboarding lives in `README.md` and `CONTRIBUTING.md`; agent-specific tooling files (`CLAUDE.md`, etc.) re-export this file rather than duplicating it.

## What gridctl is

gridctl is an MCP (Model Context Protocol) gateway with a built-in skills and agents registry. A user declares a stack of MCP servers (containerized stdio, SSE/HTTP, OpenAPI-backed, local processes, SaaS proxies) in `stack.yaml`, runs `gridctl apply`, and gridctl orchestrates the containers, fans tool calls to the right server, aggregates downstream prompts and resources with registry skills, and surfaces every active `SKILL.md` to upstream clients as an MCP prompt. A projection engine (`pkg/project`, one lockfile at `~/.gridctl/project.lock.yaml`) also places skills, agents, global-context rules, and gateway wiring onto disk for file-reading clients, and packs (`gridctl-pack.yaml`) import skills, agents, rules, and wiring from one git repo, may select skills and agents from declared external git sources pinned by commit (`gridctl pack lock` writes `gridctl-pack.lock.yaml`), and can start an optional carried stack from a pinned checkout under `~/.gridctl/packs/`. The same process embeds a React web UI on `:8180`. Inspired by Containerlab.

Registry skills also expose `io.modelcontextprotocol/skills` through the existing MCP endpoints.
Handshake sessions opt in; stateless discovery declares it while the registry provider is available.
The global skill policy governs manifests and reads, including grouped endpoints. CLI skill lists
report local manifest summaries, including a per-row error when one skill cannot be hashed; status
reports declared extensions. The compatibility baseline is
`tests/integration/skills-extension-baseline.md`.

## Build and run

Task (https://taskfile.dev) is the entry point for development builds and Go/frontend checks; tasks live in `Taskfile.yml`. Run `task --list` for the full catalog and `task --summary <name>` for per-task notes. Install with `brew install go-task/tap/go-task` (or `npm install -g @go-task/cli`, or `go install github.com/go-task/task/v3/cmd/task@latest`). Common tasks:

| Task | Notes |
|---|---|
| `task build` | Builds the web frontend (`web/dist` → `cmd/gridctl/web/dist`), then builds the Go binary with `-tags embed_web` so the UI is embedded. Produces `./gridctl` in the repo root. |
| `task build:go` | Backend only. Skips the embed tag if `cmd/gridctl/web/dist` is absent (UI 404s in that case). |
| `task build:web` | Builds the frontend and stages `web/dist` in `cmd/gridctl/web/dist` for embedding; does not compile Go. |
| `task dev` | Runs the Vite dev server (`web/`) against a separately-running backend. |
| `task test` | `go test -race ./...` with `TMPDIR` normalized to its physical path (unit tests only, same race detector CI runs). Exports `GRIDCTL_HOME` to a fresh empty directory and fails if tests write into it. Human-readable loop; not needed before `task verify`. |
| `task test:verify` | Unit-lane JSON capture plus `cmd/scenarioverify` against `tests/adversarial/index.yaml` (same path Gatekeeper uses). Included in `task verify`. |
| `task verify` | Canonical local gate. Runs `examples:check` first, then `test:verify`, `lint`, `test:frontend`, and the Python policy tests once each and stops at the first failure. Gatekeeper lanes start together and each designated lane prints a slowest-tests summary; raw captures stay on the runner. |
| `task scenarios` | Prints designated scenario IDs and escaped focused `-run` commands. Focused reruns do not replace whole-suite acceptance. |
| `task test:integration` | `go test -tags=integration -race -timeout 45m ./tests/integration/...`. The full suite requires Docker (or Podman); selected HTTP/subprocess suites need no container runtime. All use real dependencies per Article IV of `CONSTITUTION.md`; mocks are disallowed in `tests/integration/`. |
| `task test:frontend` | `cd web && npm test` (Vitest). |
| `task examples:refs` | Checks example stacks for unpinned or unassessed in-scope image and package selectors (`scripts/check-example-refs.sh`). Requires `./gridctl`; `task examples:check` builds it first. |
| `task examples:validate` | Runs `gridctl validate` on every runnable example stack (`scripts/validate-examples.sh`); exit 2 (warnings only) passes. Requires `./gridctl`. |
| `task examples:check` | Runs `build:go`, `examples:validate`, and `examples:refs` in order. Included in `task verify`; Gatekeeper's `test` job runs the same task. Non-stack YAML exclusions live in `scripts/example-stacks.sh`. |
| `task images:python-runtime` | Validates the Python MCP runtime recipe, pins, and OCI workflow policy. Hosted amd64/arm64 image acceptance is separate. |
| `task lint` | `golangci-lint run` plus `npm run lint` in `web/` (both CI-gated). |
| `task generate` | Regenerates `go.uber.org/mock` mocks under `pkg/mcp/` and `pkg/runtime/`. Required after touching the interfaces they're generated from. |
| `task mock:servers` | Builds and runs the example mock MCP servers in `examples/_mock-servers/` (HTTP on PORT, SSE on PORT+1; `PORT=9001` default). Pair with `task mock:clean`. |

Always test local changes with `task build` followed by `./gridctl …`. The `gridctl` binary on `$PATH` is typically a brew-installed release and will not reflect your changes.

`gridctl serve` and `gridctl apply` daemonize by default. If you need a process you can ctrl-C (or that a test script can kill), pass `-f` / `--foreground`.

`task verify` is the local gate before a pull request. It first runs `examples:check` (builds `./gridctl`, validates example stacks, and checks their dependency references, the same task Gatekeeper runs), then the unit-lane capture and scenario verification, backend and frontend lint, frontend tests, and the Python policy tests (prerequisites below), each once, and stops at the first failure. `task test` is the human-readable loop and is not needed before `task verify`. Gatekeeper starts the test, integration, conformance, podman-integration, and frontend jobs together; the required job still aggregates every gate. A new push to the same pull request cancels the in-progress run. Other events, including pushes to main and the release workflow's Gatekeeper call, are not canceled. Each designated lane prints a slowest-tests summary of names and elapsed seconds. A missing capture, a jq failure, or a sort failure prints a one-line notice and does not fail the job. Raw captures stay on the runner and are not uploaded.

Run a single Go test:

```bash
go test -v -run TestFunctionName ./pkg/runtime/...
go test -v -race -tags=integration -run TestToolGroups_Authentication ./tests/integration/...
```

Gateway authentication lifecycle changes also require `go test -race -tags=integration -run 'TestGatewayAuth_RealRestart|TestToolGroups_Authentication' -count=1 -timeout 3m ./tests/integration` (Docker, non-Windows; the restart fixture builds child binaries with `-race`). Real-browser acceptance lives in `web/gateway-auth.browser.mjs`: run `node web/gateway-auth.browser.mjs <path-to-playwright/index.mjs>` from the repository root with Playwright and its Chromium installed separately. Set `PLAYWRIGHT_BROWSERS_PATH` when using a non-default browser cache. It uses isolated local fixtures and is separate from Vitest and `task test`.

OAuth resource-server acceptance also uses `go test -race -tags=integration -run '^TestOAuthResource_Dex$' -count=1 -timeout 4m ./tests/integration` with real digest-pinned Dex containers on Docker. It covers JWT validation, metadata, claim-derived scope, and cross-principal session refusal. It does not establish hosted-issuer compatibility or an actual MCP host login; those remain manual acceptance.

Server Card and public discovery route changes also require `go test -race -tags=integration -run 'TestServerCard' -count=1 -timeout 4m ./tests/integration` (real HTTP and a race-built CLI child; no Docker).

MCP execution changes require the real race-enabled `TestExecution_` integration suites on Docker and Podman. Hardened admission currently needs Linux, a local Unix daemon endpoint, and instance-bound `/proc` and cgroup v2 observations; missing required evidence must refuse routing. Rootless Podman acceptance must actually execute the positive fixtures. Run `node web/execution.browser.mjs <path-to-playwright/index.mjs>` from the repository root for the separate real-browser Execution checks, using an independently installed Chromium and `PLAYWRIGHT_BROWSERS_PATH` when needed.

Shell width, header, and status bar layout changes (`AppShell`, `Header`, `WorkspaceSwitcher`, `StatusBar`, or the status bar badges) require `node web/shell-layout.browser.mjs <path-to-playwright/index.mjs>` from the repository root, with Playwright and Chromium installed separately (`PLAYWRIGHT_BROWSERS_PATH` when needed). It loads the real shell at `/stack` (and `/connections` for the active-pill check) against fixture-owned `/api/` responses (typical, worst-case, and all-alerts-idle status) at 1024, 1100, 1280, and 1366 px, and checks the header and status bar stay inside the window, counters hide whole before alert labels truncate, a focused hidden counter does not scroll, and Stack frames every node. Its header checks cover workspace labels, 32 px targets, and the Create new and Persistence label breakpoints at 1100, 1280, 1300, and 1440 px, and that the header fits at 1024, 768, and 390 px. It is separate from Vitest and `task test`.

Stack canvas layout changes (`lib/graph/butterfly.ts`, `serverOrder.ts`, the full-card height estimate in `lib/graph/utils.ts`, or the full card rows in `CustomNode`) require `node web/stack-layout.browser.mjs <path-to-playwright/index.mjs>` from the repository root, with Playwright and Chromium installed separately (`PLAYWRIGHT_BROWSERS_PATH` when needed, or `CHROMIUM_EXECUTABLE` naming a browser binary when the cache does not match the Playwright version). It loads the real shell at `/stack` at 1440 by 900 against fixture-owned `/api/` responses with 20 and 60 servers in compact and full modes, plus four servers and four linked clients without infrastructure resources at interface sizes 100 and 125. The four-server case places dense HTTP metadata beside another card in two full columns and includes a single-line stdio control. Full-card text fragments and chips must stay inside the padded body, clear of both handles, peer items, other rows, and sampled gateway-to-server paths. Server cards must not intersect. Each full card must render within 0.5 px above and 24 px below its height estimate. The check requires one sampled gateway-to-server edge per server and rejects samples inside non-target server or resource cards. The 20- and 60-server cases also check that attention-state servers fill the first grid slots in bucket order, and they print the fit zoom beside a one-column reference. The four-server case prints its column count and fit zoom. It is separate from Vitest and `task test`.

Capability diagnostic redaction has race coverage in `pkg/mcp`, including real
HTTP overlap and OTLP disclosure checks. The REST observation check uses a real
MCP subprocess without Docker:
`go test -race -tags=integration -run '^TestCapabilityDiagnostics_' -count=1 -timeout 3m ./tests/integration`.
Focused checks supplement the required whole-suite gates.

Deferred tool discovery acceptance uses real HTTP mock subprocesses without Docker:
`go test -race -tags=integration -run '^TestDeferredDiscovery_' -count=1 -timeout 4m ./tests/integration`.
`docs/deferred-discovery-verification.md` records the host procedure. Real-host
interoperability remains required before merge; the fixture suite does not close that gate.

Differential relay acceptance compares one HTTP fixture's own answer with the same
request through the gateway, with no container runtime:
`go test -race -tags=integration -run '^TestDifferential' -count=1 -timeout 4m ./tests/integration`.
The fixture is a stand-in. A third-party stateless server and a real host through
the gateway remain manual acceptance.

README Quick Start, `examples/getting-started/quick-start.yaml`, or `gridctl init` template changes
also require `go test ./cmd/gridctl -run 'QuickStart|InitScaffold|ReadmeHeadline'` and
`go test -race -tags=integration -run '^TestQuickStart_' -count=1 -timeout 8m ./tests/integration`
(Node 22 or later and npm registry access; no container runtime). The README recommends Node 24+.
The integration test runs `gridctl init` in an empty directory. It substitutes a free gateway port
and uses a race-built binary. The manual Published release Quick Start workflow below tests the
public binary in a Linux guest without engine access and on a native macOS runner.

Lint:

```bash
golangci-lint run                # backend (gosec is enabled; see .golangci.yml for the curated exclusions)
cd web && npm run lint           # frontend; zero-error baseline, enforced by the gatekeeper frontend CI job
```

The backend run lints `integration`-tagged files (`run.build-tags` in `.golangci.yml`) and checks gofmt through the `formatters` section, in `task lint` and Gatekeeper alike. `golangci-lint fmt` fixes format findings; the run output reports repeated format messages for at most three files, so use `golangci-lint fmt --diff ./...` or `gofmt -l` for the full list. `scripts/test_lint_config.py` (part of the discovered Python tests) fails if the config drops gofmt or the `integration` tag, or if a Go file outside `web/node_modules` has a `//go:build` constraint that excludes it when `integration` is set.

Release tooling has separate Python policy/scanner tests: `PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py' -v` (Python 3.11+, jsonschema 4.23.0, PyYAML 6.0.3, Bash, jq, and Node.js). These are not included in `task test`. They run once as part of `task verify`. Cask-generation changes also require the explicit pinned GoReleaser exercise on Linux-x86_64; it is intentionally outside discovered `test_*.py` files. Changes to the declarative post-install step or its Homebrew version floor require real Homebrew load and installation acceptance on the declared floor and current stable, including macOS behavior and the Linux platform guard. `.github/workflows/release.yaml` reuses all five exact-commit Gatekeeper jobs, assembles a draft with GoReleaser, validates the generated cask contract and Ruby syntax before preparation and signing, verifies it on Linux/macOS, publishes, and only then advances Homebrew. See `docs/release-verification.md` for the generator command, external verification, immutable-mode prerequisites, and recovery; local fixtures do not replace hosted acceptance. The Python runtime image recipe is validated by `task images:python-runtime`; hosted amd64/arm64 acceptance is `.github/workflows/mcp-runtime-python.yaml`.

The manual `.github/workflows/published-quick-start.yaml` workflow independently verifies an exact public tag and reviewed peeled commit on Linux amd64 and macOS arm64. `scripts/test_published_smoke.py` requires `node` on `PATH` for offline Python discovery. Changes to the `demo` scaffold, including comments, require reviewing the exact `scaffoldHash` in `scripts/published_quick_start.cjs` against supported releases starting at `v1.0.0-rc.11`. Candidate and stable hosted qualification are post-merge maintainer operations in `docs/release-verification.md`.

## Code architecture

The shape of the codebase from the outside in:

```
cmd/gridctl/        Cobra CLI entry points, one file per subcommand (apply, serve, call, tools, link, var, skill, ctx, pack, project, optimize, runs, …).
                    ctx_pins.go is `gridctl ctx pins`. proposals.go is `gridctl propose` and `gridctl proposals`; a skill
                    approve routes through the running daemon's API. embed.go pulls in cmd/gridctl/web/dist via go:embed under the embed_web build tag.
                    doctor.go is `gridctl doctor`. doctor_not_carried.go lists protocol features each server does not get through the gateway.
cmd/scenarioverify/ Repository test utility that checks designated Go test identities against a completed `go test -json` capture. Not a gridctl subcommand.
internal/api/       REST handlers backing the web UI. Variable store routes use `/api/var` (vault.go and var_usage.go).
                    Server.Handler registers `/api/vault` and `/api/vault/` behind gateway auth so the retired
                    collection and subtree return 410 JSON instead of reaching the store or the SPA fallback.
                    TestRetiredVaultRoutes covers both API-only and embedded UI configurations.
                    hooks.go serves `/api/registry/hooks` and `/api/project/hooks`. hookpins.go serves `/api/hook-pins`.
                    proposals.go serves `/api/proposals` over the live pin stores and refreshes the registry router after
                    a skill apply; it also fills the `proposal.pending` security-report view.
                    context_pins.go serves `/api/context/pins`.
                    Python source validation, resolution previews, generated files, and status provenance live in
                    python_sources.go. The Server struct in api.go wires together every pkg/* subsystem the UI needs.
                    Server.Handler assembles HTTP routes and CORS/Host/auth middleware; wrapAuth selects
                    shared-token auth.go or JWT auth_oauth.go to protect operational
                    namespaces, including grouped MCP/SSE. UI files, probes, terminal preflight, the exact
                    state-validated downstream OAuth callback, and the enumerated public discovery GETs
                    (`/mcp/server-card`, `/groups/{name}/mcp/server-card`, `/.well-known/ai-catalog.json`) do not
                    require the gateway token. Those three are GET-only and are not configurable from the stack file.
                    auth_oauth.go adds issuer JWT authentication and public RFC 9728 metadata at
                    `/.well-known/oauth-protected-resource`, its `/mcp` suffix, and `/groups/{name}/mcp` suffix
                    in OAuth mode only. Metadata GET/OPTIONS use wildcard CORS and retain Host validation,
                    including the preflight that terminates before ordinary Host middleware.
                    Gateway credential denials carry Gridctl-Auth-Rejected: 1; reload_errors.go supplies shared
                    restart_required (409) and invalid_candidate (400) envelopes, including save-first callers.
internal/probe/     Ephemeral MCP tool-list probe for the "add server" wizard (not registered with the gateway).
                    An `a2a` key is not a probe source.
internal/scenarioverify/ Post-suite Go JSON execution verifier for tests/adversarial/index.yaml. Not a product API.
pkg/catalog/        MCP server catalog behind `gridctl search` / `gridctl add`: curated embedded entries plus the
                    official MCP Registry, with install-shape mapping into stack.yaml server blocks.
pkg/config/         stack.yaml schema, defaults and validation, variable/env expansion, plan diffing, health-check parsing.
                    `a2a` is a tombstone key that validation refuses. A present value is not
                    container-based for the pre-validation runtime-need read.
                    export.go owns the shared non-resolving ExportStack projection for CLI/API exports, with bounded
                    sensitive-literal rejection and source ancestry for CLI destination checks. A discovered
                    sibling override is named, not merged, unless the caller passes an override path.
                    override.go owns the allowlisted merge, after extends and before expansion. Runtime loaders stay separate.
                    health.go adds Git source and OpenAPI auth warnings in structured validation, including
                    disabled servers. ValidateStackFile, CLI toggles, server appends, and REST telemetry and runs patches pass the entry directory
                    to ValidateWithIssuesInDir only for the SSH knownHostsFile stat. REST previews use the active stack or saved-stacks
                    directory. Validate and ValidateWithIssues take paths as supplied; load resolves paths first.
                    mutablerefs.go is the separate CLI-only advisory path for literal image and npx/uvx selectors.
pkg/depcheck/       Pure literal image and npx/uvx classifier used by advisory mutable-ref diagnostics. No I/O,
                    expansion, secret substitution, or rewriting.
pkg/stackpolicy/    Offline declaration-policy evaluator for `gridctl validate --policy`. Strict versioned policy
                    parsing, root-confined candidate capture, and pure structural rules. No API/UI/runtime hooks.
pkg/execution/      Presence-aware MCP execution declarations, normalized per-replica contracts, and value-free reports.
                    Docker-compatible admission and instance-bound Linux kernel observations live in pkg/runtime/docker/.
                    MCP clients gate dispatch on evidence; retirement closes owned processes and cancels obsolete scaling.
pkg/runtime/        Container orchestration. Orchestrator is the WorkloadRuntime + Builder front; it prepares one desired
                    source image per logical MCP server before reconciling replicas. pkg/runtime/docker is the Docker
                    implementation. Local image cache matches digest and tag-plus-digest references against RepoDigests,
                    and unqualified tags against exact RepoTags plus Podman's localhost-prefixed names. Runtime
                    auto-detected unless --runtime or GRIDCTL_RUNTIME is set. Order is DOCKER_HOST, a unix
                    CONTAINER_HOST as Podman, the Docker context, the default Docker socket, and Podman sockets.
                    On macOS, machine sockets under the temp directory come before the Linux Podman paths,
                    with the default machine first.
pkg/builder/        Image building from git or local Dockerfiles and generated Python builds for exact public PyPI releases
                    or packaged git/local projects, with resolved build plans, isolated Git worktrees, content-addressed
                    image tags, label-verified cache reuse, and non-secret provenance labels. Also owns bounded public-PyPI
                    resolution, static Python package/project metadata inspection, supported-interpreter selection,
                    console-script resolution, and deterministic digest-pinned uv Dockerfile generation.
pkg/mcp/            MCP protocol: gateway (router, tool aggregation, downstream prompt and resource aggregation, handshake tools/list_changed notifications, and stateless subscriptions/listen), stdio/SSE/streamable transports, OpenAPI-as-MCP,
                    autoscaler, code mode sandbox (goja), deferred tool discovery (`search_tools`, `call_tool`), replica sets, schema pinning hooks, live tool discovery,
                    and typed call outcomes for canonical REST/CLI dispatch.
                    In autoscaler.go, Min + WarmPool floors intentional scale-down. Only a zero floor with IdleToZero
                    allows the idle_to_zero reap. Ordinary load-based scale-down can reach zero with less history.
                    With pinning enabled, RegisterAutoscaler installs admitSpawn in pin_verify.go. Scale-down holds spawnMu
                    through reap or restoration so admission sees stable membership. The gateway checks each spawn before
                    AddReplica. In block mode, a modified or added tool on the first replica holds the server;
                    an extra replica with such a change is rejected and reaped. Warn mode does not hold or reject.
                    PinSurfaceTools supplies pins diff, approval, and ReverifyServerPins with the first replica's tools
                    regardless of health, or the nonempty tool cache at zero replicas, matching toolsOf in router.go.
                    not_carried.go is the hand-maintained list of protocol features the gateway does not carry, projected onto server status.
                    bounded_read.go limits downstream HTTP and SSE reads in client.go and listen_client.go to 16 MiB plus
                    64 KiB per JSON response or SSE event after decompression, including framing. Non-200 error excerpts
                    are capped at 64 KiB (4 KiB on the listen stream). The wizard probe uses the same HTTP client.
                    StdioClient and ProcessClient share stdioResponses in stdio.go. The stdout limit is 1 MiB
                    per line including LF, after container demultiplexing. On reader exit, responsesMu protects
                    both recording the failure and draining waiters. New requests and notifications are refused
                    until Connect installs a fresh connection, even if stdin is still writable.
                    stdio_response_bound_test.go covers a real child process and a framed attach pipe, not a live engine.
                    Container, local-process, and HTTP/SSE readers classify peer requests and notifications before response
                    correlation. Stdio and process replies use the same context-bounded, serialized writer as outbound calls.
                    HTTP and SSE replies are a separate POST that closes the response body without reading it and does not
                    update the session. Handshake upstream sessions are notified when their visible tool list
                    changes. The event is a payload-free `notifications/tools/list_changed` on the GET stream,
                    coalesced per session. Stateless clients receive that tool event, plus prompt and resource
                    list-changed events, on `subscriptions/listen`, each tagged with the listen request id.
                    Deferred discovery fingerprints each session and listen subscriber from its effective mode.
                    Downstream handshake notifications on stdio, process, and HTTP POST streams refresh that
                    server and then follow the same path. Stateless HTTP servers that declare `listChanged` are
                    consumed on `subscriptions/listen`, including an SSE URL pinned to stateless. Stateless stdio
                    and process servers are not. HTTP servers are not given a standalone GET listener.
                    capability_allowlist.go filters upstream client capabilities on stateless downstream requests and withholds capabilities and extensions the gateway cannot carry. Tasks is not on the allowlist: it is kept only for the server a per-request carriage grant names (withTasksCarriage in stateless.go: the caller's single visible, single-replica Tasks server, never a code-mode inner call or a listen stream).
                    tool_relay.go keeps a downstream tools/call result's bytes beside the decoded ToolCallResult (unexported carrier, 16 MiB bound, eligibility walk). Gates, observers, spans, logs, and run records read the decoded view; toolResultWire is the only chooser of the bytes an MCP edge writes, and gateway rewrites patch only the top-level keys they changed.
pkg/servercard/     SEP-2127 Server Cards and the draft AI Catalog: build, validate, and a bounded fetch
                    that sends no credentials and refuses redirects. Advisory metadata only; not a trust
                    or credential source. The vendored schema and NOTICE live in testdata/.
pkg/mcpauth/        Downstream OAuth 2.1 brokering for external servers (discovery, dynamic client registration,
                    encrypted token store, and callback handling) behind `gridctl auth`. The optional mcp.AttemptSource
                    binds each HTTP RPC outcome to the token sent. A 401 can trigger a refresh; a challenged 403
                    only checks storage. Both allow at most one replay with a different token. Listen and reply
                    POSTs do not report outcomes. The broker coordinates refresh and backoff per canonical resource;
                    TokenStore.commitRefresh conditionally rotates or retires only the grant exchanged.
pkg/resourceauth/   Inbound OAuth resource-server JWT verification through go-oidc, MCP SDK issuer discovery,
                    cached JWKS, bounded discovery retries, required scopes, and raw identity claims.
                    Server.Close cancels verifier-owned JWKS work. No token issuance, refresh, or user store.
pkg/registry/       Skills registry: discovers SKILL.md files, parses frontmatter, validates, and serves MCP prompts.
                    Tracks content generations; supplies rooted, symlink-refusing manifest reads and deterministic MIME types.
pkg/skillsext/      Registry Skills over MCP provider: generation-cached canonical documents, complete manifests,
                    supporting-file reads, and directory children. pkg/mcp owns global policy, URI validation,
                    handshake opt-in, stateless declaration, and protocol error mapping. No downstream skills aggregation.
pkg/skills/         Skill, agent, and hook import: git import, local directory import, client skill-location import, lockfile, fingerprinting, updater, security scan. Hooks import only through a pack manifest.
pkg/project/        Unified projection engine: one lockfile (~/.gridctl/project.lock.yaml), flock, hashing, backups,
                    drift states, and migrate-on-read. Tenants are skills, agents, hooks (revision 4), context,
                    wiring, and service.
pkg/skillsync/      Projects active registry skills into native client skill directories (`gridctl skill project`).
pkg/agentsync/      Projects imported agents to clients: identity copy for Claude Code, rendered dialects for
                    OpenCode, Copilot, and Gemini CLI (`gridctl skill project sync --kind agent`).
pkg/hooksync/       Projects imported hooks to client targets (`gridctl skill project sync --kind hook`). Claude Code is
                    merge-key: matcher groups are an RFC 6902 patch of ~/.claude/settings.json. OpenCode is
                    dedicated-file: render_opencode.go renders a versioned plugin that spawns the pinned script.
                    Copilot CLI is dedicated-file: render_copilot.go renders a version 1 hook file in exec form.
                    Antigravity is keyed merge-key: key.go patches one gridctl-<name> key into
                    ~/.gemini/config/hooks.json; render_antigravity.go single-quotes each command word.
                    Each (hook, client) owns its script copy (~/.gridctl/hooks/<name>[@<client>]/). The channel
                    comes from the target table, never the lockfile entry. gridctl never executes a hook.
                    Cursor and Windsurf are covered by the Claude Code projection; other clients are reported.
pkg/contexts/       Global agent-context projection (`gridctl ctx`): one canonical file, or opt-in rule fragments
                    with multi-file and compiled per-client assembly. A narrow pinner hook runs before a real
                    sync. Fragments-mode migration renames an AGENTS.md pin to `00-default`.
pkg/wiring/         Key-level ownership of gateway entries merged into client MCP configs (`gridctl project`, link/unlink).
pkg/pack/           gridctl-pack.yaml manifest schema, including named external `sources`, an opt-in `hooks:` list, a scalar or mapping `stack` (`file`; a declared `extends` is refused), optional `requires.gridctl`, and `gridctl-pack.lock.yaml`; pkg/packops owns add, lock honoring, and apply against the lockfile and launcher, including per-source clone and auth, hook import rows, hook projection, and checks `requires.gridctl` on add, apply, and preview. The CLI injects stack launch and stop; REST leaves the launcher nil and does not start or stop a carried daemon, and does not write the pack lock. REST pack apply and remove project and unsync hooks through the same hook manager as the CLI. REST pack status reads that manager, so hook rows are per client when projected.
pkg/pinapprovals/   Approval entries and the versioned approvals log under `pins/approvals/`. Skill, tool, context, and hook pin stores project the log onto each record; the log is the source of truth.
pkg/proposals/      Staged changes to a skill, context fragment (or AGENTS.md), or hook at `~/.gridctl/proposals/<id>.json`:
                    a strict exact-context unified-diff parser and applier, a stateless lock-per-call store, and
                    skill, context, and hook targets. Approve is compare-and-swap on the base hash. The apply path
                    (local skill or fragment, no pin drift) writes, then re-pins through the owning pin store; the
                    record path (imported targets, every hook) writes only the verdict. `schemas.proposals` in `info`.
pkg/hookpins/       TOFU pins over imported hooks at `~/.gridctl/pins/hooks/global.json`. Not stack-scoped. A subdirectory keeps the file disjoint from the tool pin file for a stack named `hooks`. Only the first import and Approve write pinned bytes; a re-import with changed bytes returns ErrPinDrift and holds the pin as drift. History lives in `pins/approvals/hooks/`.
pkg/skillpins/      TOFU pins over skill documents (per-file digests, findings, approval entries); the `gridctl skill pins` store. History lives in `pins/approvals/skills/`.
                    ComputeManifest is the shared complete hash walk for pins and Skills over MCP, excluding links,
                    dotfiles, temporary files, and nested skills. Publication limits live in pkg/skillsext, not hashing.
pkg/ctxpins/        TOFU pins over global context fragments, or the canonical AGENTS.md when fragments mode is off.
                    The `gridctl ctx pins` store at `~/.gridctl/pins/context/global.json`. Stateless between calls.
                    History lives in `pins/approvals/context/`.
pkg/runs/           Metadata-only persisted dispatch records (`gridctl runs`). Opt-in stack-level JSONL with a bounded queue, single writer, retention, and coordinated wipe.
pkg/service/        User-scoped systemd and launchd units (`gridctl service`): render, lockfile ownership (kind `service`), an allowlisted unit environment, and supervisor control.
pkg/limits/         Enforces the `limits:` block: token-bucket rate limits on the tool-call dispatch path.
pkg/toolpolicy/     Enforces the optional `policy:` block: last-match-wins call rules on the tool-call dispatch path, ahead of rate limits.
pkg/provisioner/    LLM-client config writers (claude, claudecode, cursor, windsurf, gemini, antigravity, opencode, grok, goose,
                    cline, anythingllm, lmstudio, roo, zed, continue, vscode). JSON and TOML helpers in json.go / toml.go.
                    Backed by `gridctl link` / `gridctl unlink`. `projectsources.go` discovers project MCP files for `gridctl import`.
pkg/secrets/        Host resolution of `${secret:<provider>/<path>}` at apply and reload. `exec` runs
                    stack-authored argv; `onepassword` runs `op read`. Load, validate, plan, and export
                    do not call it. Resolved values stay in memory except the gateway token already stored
                    in the daemon state file.
pkg/vault/          Variable store with optional encryption (XChaCha20-Poly1305 + Argon2id). The `gridctl var` CLI
                    in cmd/gridctl/ can use a local store or a running gateway's `/api/var` routes.
                    `GRIDCTL_VAULT_PASSPHRASE_FILE` unlocks from a user-owned file; gridctl never creates it.
pkg/varrun/         Explicit stored-variable delivery to child processes, including output redaction and signal forwarding.
pkg/varscan/        Exact stored-secret scanning for working-tree files and staged Git blobs.
pkg/pins/           TOFU schema pinning for tool definitions; drift surfaces in pkg/pins + `gridctl pins`. Approval entries are recorded in `pins/approvals/tools/`.
pkg/secreport/      Passive security evidence report DTO and assembler for `gridctl doctor --security` and GET /api/security-report.
pkg/optimize/       Usage analysis: feeds `gridctl optimize` and the UI's findings panel with token-denominated findings.
pkg/metrics/        In-memory usage accounting and observers, including the OTLP dispatch observer. Token
                    counting and client attribution apply to every call. Read via
                    /api/metrics/tokens and /api/tools/usage.
pkg/telemetry/      Opt-in log, metric, and trace persistence, inventory, and wipe. Inventory is GET
                    /api/telemetry/inventory; DELETE /api/telemetry wipes persisted signals.
pkg/tracing/        OTLP trace exporter, meter provider, semantic attribute keys, and the in-memory trace
                    buffer for `gridctl traces` and the UI traces panel. `gateway.tracing` and
                    `gateway.metrics.otlp` are read at startup.
pkg/reload/         Stack hot-reload (file watcher + diff-and-apply path). security.go owns effective bind/insecure
                    precedence and immutable startup-security comparison. Reload and stackless Initialize run
                    preflight before no-op detection or mutation; rejected saved YAML is retained on disk.
                    Accepted execution transitions retire old routes before source preparation; failed replacement retains
                    desired intent, and execution-only recreation preserves schema pins, including combined pool tuning.
                    External-source handling skips container operations.
                    Handler.Plan compares the stack file with the loaded configuration and does not apply, preflight,
                    or serialize resolved values. Reload resolves `${secret:}` references before preflight and the
                    no-change return. Plan does not.
pkg/controller/     Application composition root: builds the gateway, mounts the API server, embedded UI, and MCP transports
                    (gateway_builder.go), and owns deploy/daemonize orchestration for `gridctl apply` and `gridctl serve`.
                    Foreground apply and serve record a daemon state file so status and destroy see them.
                    passphrase.go owns the locked-store terminal prompt and the bounded `--passphrase-stdin` reader;
                    the daemon parent hands the passphrase to its child on a stdin pipe, never in argv or the environment.
                    Supplies the startup security snapshot and installs manual reload independently of --watch.
                    gateway_builder.go installs the OAuth verifier independently of downstream brokering.
                    OAuth state records auth_type and issuer host, with no token or auth header; CLI requests
                    prefer non-empty GRIDCTL_GATEWAY_TOKEN as Bearer in every auth mode.
                    execution.go binds admission callbacks to the normalized contract, actual container ID, and inspected
                    IPv4 loopback HTTP endpoint.
                    installSchemaPinning wires the pin store when schema pinning is enabled.
pkg/logging/        Shared structured log handlers and redaction, including a process-wide exact-value registry
                    used by the slog handler and RedactString, and typed capability strings in messages,
                    field/group names, and nested JSON-compatible values. Diagnostic copies do not alter policy inputs.
pkg/versions/       Retained upgrade binaries under `<home>/.gridctl/versions` (`gridctl upgrade --rollback`, `--list`, `--keep`). Manifest schema 1, flock, SHA256 verify, and a prune that never drops active or previous. Entries may record advertised schemas; null means those versions are unknown. Upgrade retention is skipped on Windows.
pkg/token/, pkg/format/, pkg/output/, pkg/jsonrpc/, pkg/state/, pkg/git/, pkg/dockerclient/   Supporting libs.

web/                React 19 + Vite + TypeScript. Tailwind v4 (postcss plugin). Zustand stores in src/stores/, route map in
                    src/routes.tsx, feature components grouped under src/components/<workspace>/. Nine workspaces:
                    Stack, Library, Variables (`/vault`), Tools, Metrics, Pins, Logs, Traces (Runs tab), Connections. The Pins
                    workspace has Context and Hooks tabs beside Server and Skills. The Library kind switch has Skills, Agents, Hooks,
                    Packs, Context, and Proposals segments; components/context/ holds the Context segment and registry/proposals/ reviews
                    staged proposals over `/api/proposals`. The Detached*Page
                    files are lazy popout windows that mirror specific panels; each renders through
                    src/components/detached/DetachedWindowFrame.tsx, which owns the window title, toasts, and chrome.
                    src/lib/gatewayRequest.ts owns same-origin, no-redirect credential-bearing fetch.
                    The shell and detached routes do not request `/sse`; status polling is the disconnect signal.
                    credentials.ts owns versioned storage and Fetch header validation;
                    AuthBoundary covers the shell and all six detached routes with generation-guarded re-entry.

tests/adversarial/  Declarative scenario index (`index.yaml`) for mandatory-execution accounting. Not a runner.
tests/integration/  Real-runtime suites (build tag `integration`). `hooks_pack_test.go` covers pack hook import, scan blocking, `--trust`, the version 9 stamp, the skill add hint, the hook pin `--stack` refusal, Claude Code projection against a real settings file, reset of projected hooks, and a held re-import of changed bytes (pack add, named and bulk skill update) through approval, with a race-built CLI child. `hooks_opencode_test.go` (`integration && !windows`) covers the OpenCode plugin projection, per-client script copies, the unexpressible row, pack apply and remove, and reset across both clients. `hooks_copilot_test.go` (`integration && !windows`) covers the same surface for the Copilot CLI hook file, a foreign-file claim, and the example pack's deny contract. `hooks_antigravity_test.go` (`integration && !windows`) covers the Antigravity key: sibling keys and comments preserved, foreign-key claim, drift, an unparsable file, the unquotable refusal, a created file emptied to `{}`, pack apply and remove, reset, and the example pack run through `sh -c` with Antigravity's payload. Cover gateway lifecycle, hot reload, autoscaler,
                    replicas, transports (incl. Podman), private git auth, generated Python source builds,
                    downstream prompt and resource aggregation,
                    the Python MCP runtime base and its derivatives, digest-cache lookup, optimize heuristics,
                    and CLI/REST live tool invocation. Skills extension tests use real HTTP and a race-built foreground
                    daemon for manifests, pin agreement, both protocol generations, reporting, and disk refresh.
                    Grouped auth tests use real HTTP and a subprocess MCP backend.
                    auth_restart_test.go verifies actual process restart, saved/live-state rejection, CLI exits,
                    sessions/streams, preserved Docker identities, and the widened-bind origin refusal, with race-built child binaries.
                    oauth_resource_test.go uses real Dex containers for upstream OAuth, raw subject aliases,
                    handshake/stateless/REST scoping, and principal-bound POST/GET/DELETE sessions.
                    oauth_hot_reload_test.go (`integration && !windows`) adds an OAuth server by reload against a race-built daemon with no secret references, completes login on the mock authorization server, and checks that the server registers without a restart.
                    TestOAuth_RejectedTokenRetry in the same file invalidates the fixture's access tokens before
                    expiry and checks two successful tool calls with one refresh and no second login. No Docker.
                    server_card_test.go checks the public card and catalog GETs, unlisted-origin CORS, and
                    race-built `gridctl add` consume and refusal paths, without Docker.
                    capability_diagnostics_test.go checks REST log/trace/usage/run observations with a real MCP subprocess.
                    capability_allowlist_test.go round-trips a task on a real HTTP mock (CreateTaskResult equal to the direct call, then `tasks/get`), checks that `server/discover` declares Tasks for the caller's single visible server, and that a profile that cannot see the server, or two visible Tasks servers, carries nothing and reports the strip through status and REST.
                    deferred_discovery_test.go checks deferred `tools/list`, `search_tools`, `call_tool`, per-link mode, and both notification generations with real HTTP mock subprocesses.
                    pack_stack_test.go (`integration && !windows`) drives a real pack-carried local-process daemon through add, CLI launch, status, replace, and remove.
                    pack_lock_test.go (`integration && !windows`) covers lock honoring across homes against a local git HTTP fixture.
                    secret_providers_test.go covers exec apply, redaction, export, plan, rotation reload, failure, and recovery with real subprocesses.
                    upgrade_rollback_test.go (`integration && !windows`) upgrades and rolls back two race-built children through a local release server, with no Docker. It also checks a status version mismatch, `--rollback --restart`, and exit 2 when a project lock, tool pin file, approvals log, or proposal file version is hand-bumped, plus `--force` and a target that does not advertise `proposals`. It also builds the pre-OpenCode-target, pre-Copilot-target, and pre-Antigravity-target binaries from pinned commits (fetched when absent) to check how they read, and fail to unsync, `opencode`, `copilot`, and `antigravity` hook records. A locked-store case checks that `--restart` refuses an unlocked daemon without a terminal or against a pre-`--passphrase-stdin` target and leaves it running.
                    vault_session_test.go (`integration && !windows`) hands a store passphrase to a race-built daemon child over `--passphrase-stdin`, checks `unlock_source`, argv, and `/proc` environ, and covers the empty and held-open pipe refusals, runs `var list`, `get`, `set`, `export`, `sets list`, `run`, and `delete` through that unlocked daemon with no passphrase variable (and the locked-store message after `destroy`), and drives `var lock` and `var unlock` through the CLI against two daemons (`POST /api/var/relock`, `status` VARS, and `doctor`), with no Docker.
                    proposals_test.go (`integration && !windows`) drives `propose` and `proposals` with a race-built CLI child against a real registry, context store, and pin stores: apply and record paths, stale base, pin drift, findings, refusals, fragment render normalization, a newer proposal file, and a skill approve routed through a real foreground daemon with no Docker.
                    differential_test.go compares one HTTP fixture's own answer with the gateway's for declared rewrites and recorded gaps, including a task round trip and `tasks/get`. It is not a completeness proof for the not-carried table.
                    response_bound_test.go (TestResponseBound, no Docker) checks early refusal of a streamed HTTP result
                    on both MCP generations and REST, then a successful small call. The integration lane requires it
                    as `downstream-response-bound`.
                    request_meta_test.go registers the stdio fixture with `-echo-params` as a local process on both generations and checks the `tools/call` params it received: vendor `_meta` keys and large-integer arguments arrive unchanged, the gateway withholds the client's `progressToken` and strips gateway-owned keys (including case-variant and `_META` spellings), and a stateless server gets the gateway's protocol keys. Trace propagation is pinned off for the test, so an earlier test's global propagator cannot return a client `traceparent` through the gateway span. It also checks the fixture's default tool list is unchanged without the flag. No Docker.
                    schema_pinning_autoscale_test.go (`integration && !windows`) checks first-spawn pinning and a cold-start
                    hold with a real stdio process, then runs CLI diff and approval at zero replicas without another spawn.
                    quick_start_test.go (`integration && !windows`) runs the README Quick Start command lines verbatim through a shim over a race-built binary, compares their output with the README's marked blocks, and checks the server runs as a local process. It needs Node (designated in the integration lane, which installs Node 24) and does not prove a host with no container engine.
examples/           Example stack YAMLs grouped by surface (getting-started, transports, openapi, mcp-apps, registry, secrets-vault,
                    code-mode, platforms, tracing, access-control, autoscale, declarative-link, gateways, portable-stack,
                    portable-pack, python-sources, python-runtime, execution, security-evidence, stack-configs, stack-declaration-policy, runs).
                    examples/portable-pack ships hooks/block-force-push (hook.json and a PreToolUse script) with requires.gridctl >=1.0.0-rc.5.
                    examples/_mock-servers/ is the source for `task mock:servers`.
                    The README Quick Start uses `gridctl init`. Keep the example's gateway and server settings in sync with the `init` template. The `<!-- quick-start:... -->` markers identify the README commands, expected results, and separate cleanup block for cmd/gridctl/quickstart_test.go and tests/integration/quick_start_test.go.
scripts/            Build/test helpers and release tooling: release.py owns gate, inventory, verification, draft/public,
                    and tap policy; release-tools.py pins executables and the SPDX schema; check_goreleaser_cask.py runs
                    the explicit production-derived cask generator regression, while validate_generated_cask.py owns its
                    output contract; release-acceptance.py exercises authorized sandbox releases. mcp_runtime_python.py
                    owns the Python runtime image recipe, tag, and evidence policy. published_smoke.py authenticates
                    public assets and reports the token-free published_quick_start.cjs observations. Discovered test_*.py files cover local
                    policy and validator regressions without invoking GoReleaser.
                    example-stacks.sh is the sourced helper that lists runnable example stacks and holds the non-stack exclusions.
                    validate-examples.sh runs gridctl validate on each; check-example-refs.sh enforces pinned or excepted
                    example image and package selectors, including unassessed in-scope references. Both run in task examples:check.
                    run-verified-tests.sh captures go test JSON and runs cmd/scenarioverify for designated Gatekeeper lanes.
                    npm-audit-gate.py gates the Gatekeeper frontend audit at high severity over `npm audit --json`, with
                    dated per-advisory exceptions in web/audit-exceptions.json (expired or unused entries fail).
                    web-bundle-report.py reports the built web UI's initial and per-route JavaScript sizes and,
                    with `--check`, fails when a route in web/bundle-budgets.json exceeds its raw-kB budget or
                    its static closure contains a forbidden chunk prefix. Gatekeeper's frontend job runs it after Build.
docs/               User-facing documentation (cli-reference, config-schema, api-reference, concepts, skills, hooks, packs, tools-workspace,
                    global-context, scaling, usage-observability, installation, release-verification,
                    project-status, troubleshooting, proposals, execution, mcp-runtime-python, security/threat-model, security-evidence,
                    stack-declaration-policy, adversarial-regression-gates,
                    deferred-discovery-verification,
                    security/practical-guide).
images/             OCI recipes that are not the gateway binary. images/mcp-runtime-python is the Python 3.12 runtime base.
```

End-to-end request flow for an upstream HTTP MCP tool call: client → HTTP listener built by `pkg/controller` (gateway_builder.go) → `internal/api.Server.Handler` (CORS, Host validation, configured auth, and route/group selection) → `pkg/mcp` Streamable HTTP transport (Host/Origin checks and protocol handling) → `mcp.Gateway` router → per-server `mcp.AgentClient` (process/stdio/SSE/HTTP/OpenAPI) → response, with telemetry, tracing, optional run recording, schema pinning, and (optional) output-format conversion attached on the way back. Legacy SSE routes return a negotiation hint rather than dispatching tools.

End-to-end for `gridctl call` and `gridctl tools search`: CLI → non-empty `GRIDCTL_GATEWAY_TOKEN` as Bearer, otherwise state-recorded credentials, on the selected daemon origin (redirects refused) → `POST /api/tools/call` or `GET /api/tools/discover` on `internal/api.Server.Handler` → `mcp.Gateway` canonical dispatch or `DiscoverTools` → versioned envelope. Discovery does not dispatch tools. REST success is not proof of upstream MCP protocol negotiation.

In OAuth mode, the verified raw identity claim controls client scope on MCP and REST tool paths. Exact raw profile aliases precede normalized matches; declared client values stay display-only. Handshake sessions bind to their creator, and a different principal receives 404 `session expired` on POST, GET, or DELETE without changing the session. Run access labels, traces, and usage use the principal subject to existing observation bounds. Bearer/API-key and unauthenticated identity resolution remain self-declared. All five OAuth fields join the restart-only security snapshot.

OAuth client rate limits use the resolved profile key, with exact raw alias
precedence, while GateCall retains the raw access ID. Unlisted principals match
no client-scoped bucket; server and tool limits still apply.

Gateway diagnostics redact recognizable typed capability strings from logs,
traces, usage, and run records on failed calls. Code-mode failure logs contain
a category without source excerpts or thrown values, while the caller still
receives the error. See `docs/usage-observability.md` (Diagnostic redaction).

End-to-end for the web UI: component or React store action → shared gatewayRequest transport beneath endpoint parsers in `src/lib/api.ts` → `/api/...` handler in `internal/api/` → method on `Server` → call into the relevant `pkg/*` subsystem → JSON response → current-generation component or store state update → component re-render. Credential drafts verify against protected `/api/status` before active replacement/persistence. Gateway rejection pauses protected reads; verification resumes eligible reads without replaying mutations. The Stack spec view's Export YAML action calls `/api/stack/export` and downloads the non-resolving projection; raw spec retrieval and editing remain separate and may contain authored credentials. Verbose apply uses bounded controller diagnostic summaries, not resolved stack JSON.

## Constitution

`CONSTITUTION.md` is binding for every change. Articles that most often catch a refactor by surprise:

- **III (Test-first):** every exported behavior gets a test before merge; bug fixes need a regression test. A trivial accessor or pass-through needs no test of its own when the behavior it exposes is covered.
- **IV (Integration tests use real dependencies):** anything under `tests/integration/` uses real dependencies (containers, network connections, or subprocesses as applicable) and must pass `-race`. Mocks are unit-test only. A real process or HTTP server standing in for an external service that cannot run in CI is allowed when the transport and process boundary are real; the PR names the manual acceptance that remains.
- **V (No panics in `pkg/` or `internal/`):** return errors. CLI init in `cmd/` is the only place panic is allowed.
- **VI (Context propagation):** any I/O, blocking, or external call takes `context.Context` as the first arg and respects cancellation.
- **VIII (Semantic versioning):** breaking means a previously valid stack file or documented invocation fails, or a machine-readable contract changes: stack schema, `--format json` and other structured output, exit codes, REST shapes, MCP wire behavior, and documented file formats such as exports and lockfiles. Human-readable text, log wording, and the UI are not versioned. A fix that matches existing documentation is a bug fix and says so in its changelog entry. During a release-candidate series, such changes ship in the next candidate.
- **IX (Stack YAML back-compat):** new `stack.yaml` fields are optional with a default that preserves existing behavior. Renames and removals are breaking changes.
- **X (Machine-readable CLI output):** structured commands need machine-readable output (`--format json` or equivalent) and meaningful exit codes: `0` for success, nonzero for failure. Check each command's contract; export uses `0`/`1`, while several command families distinguish `0`/`1`/`2`.
- **XII (Secure defaults):** loopback bind by default. A listener reachable beyond loopback requires authentication and an explicit origin allowlist, and startup refuses without them unless the named insecure override is set. The allowlist governs credential-bearing requests; an enumerated public discovery document (OAuth protected resource metadata, an MCP server card) may be served to any origin when it carries no credential, session, or user data. Encrypted stores load locked. The tool schema pin action is a written exception: an omitted action defaults to `warn`, which records drift and keeps serving the changed definitions. `block` is opt-in, and the exception must be revisited before version 2.0 is released.
- **XIV (Structured logging):** use `log/slog` in library code; no `fmt.Println` / `log.Printf`.
- **XV (Changelog discipline):** every user-visible change lands an entry under `[Unreleased]` in `CHANGELOG.md` in the same PR.
- **XVI (Ownership before mutation):** client destinations (skill directories, context files, client configs) are claimed in the lockfile before any write, hand-edited drift is changed only by an explicit user command, and no credential material lands on a managed path. A file the user hands gridctl as input (a stack file, an override file, a lock file in their own checkout) is not a client destination: an explicit command may rewrite it in place, preserving what it does not understand; reconciliation may not.

`CONTRIBUTING.md` covers branch prefixes, commit format, and the PR/CI process; follow it rather than re-deriving conventions.
