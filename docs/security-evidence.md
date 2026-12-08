# Security Evidence Report

`gridctl doctor --security` produces a passive, value-free evidence report. It does not scan, probe, build, pull, resolve secrets, or change pins. Exit zero means no established failures among the documented fail predicates, not that the stack is secure. The report is not a certification, trust score, or complete security assessment.

## Source selection

Source selection is explicit and has no discovery or fallback:

```text
gridctl doctor --security --source file:stack.yaml --json
gridctl doctor --security --source snapshot:security-report.json --json
gridctl doctor --security --source gateway:http://localhost:8180 --json
```

`--source` is rejected unless `--security` is set. Ordinary `gridctl doctor` flags, text, quiet behavior, and JSON schema are unchanged. `--security --json` uses `schema_version: gridctl.security-report.v1` and has no `ok` field.

| Kind | Behavior |
|------|----------|
| `file:` | Offline parse of authored stack YAML without environment expansion, secret resolution, builds, or registry lookups. Local `extends` may be followed. Optional producer snapshots (pins, execution, startup) are unknown. Context pins are unknown here, the same as skill pins. |
| `snapshot:` | Offline re-render of a `gridctl.security-report.v1` DTO. Unknown fields, invalid enums, duplicate check IDs, and malformed verified claims are rejected. Original timestamps and typed facts are preserved. The result is supplied historical evidence, not a fresh verification. Imported `verified` claims are treated as declared source assertions. |
| `gateway:` | Authenticated GET of `/api/security-report` only. Redirects, credential-bearing URLs, and URL query or fragment values are rejected. Recorded daemon credentials attach only when the selected base is a loopback control-plane origin; they are never sent to another host. |

Unreadable, invalid, or unsupported primary input exits `2`. Missing optional evidence yields unknown checks and partial coverage, not an empty stack substitute.

For a loopback `gateway:` source, non-empty `GRIDCTL_GATEWAY_TOKEN` overrides recorded credentials as Bearer, including in OAuth mode. It is not sent to remote report origins. OAuth reports `auth_type: oauth` as configured in the file-declared view and enabled in the startup view without requiring a stored token. This does not prove issuer reachability or token acceptance.

`--json -q` still emits the full DTO. Human quiet output keeps failures, warnings, unknowns, source identity, and coverage.

## Predicate inventory

Coverage "complete" refers only to this named inventory, not to complete security knowledge.

| Predicate | What it reports |
|-----------|-----------------|
| `pin.schema.store` | Pin store snapshot availability and declared enablement |
| `pin.schema.baseline` | Stored pin record presence (absence is a configuration fact, not a policy violation) |
| `pin.schema.continuity` | Stored pin status. Drift is a known negative observation |
| `pin.schema.scheme` | Current versus legacy hash scheme coverage. `h3:` hashes are current; `h2:` and unprefixed hashes are legacy, so a server reads `scheme_legacy` or `scheme_mixed` until its first verification after an upgrade rewrites its clean pins |
| `pin.scan.coverage` | Declared scan configuration; scan time/ruleset may be unknown |
| `pin.scan.findings` | Stored advisory findings, including historical rows when scanning is later disabled or findings are suppressed. No findings without coverage is unknown, not a clean scan |
| `skill.pin.baseline` | Skill pin presence, scoped to skill subjects |
| `skill.pin.continuity` | Skill pin drift |
| `skill.pin.approval` | Whether an explicit skill approval entry exists. Pass with `approval_recorded` or `approval_unrecorded`. Not a fail predicate. The report carries the bound hash only |
| `context.pin.baseline` | Context pin presence, scoped to context subjects. Pass with an empty store is a configuration fact, not a policy violation. Unknown when the view is unavailable |
| `context.pin.continuity` | Context pin drift. Fail when stored status is drift. Unknown when the view is unavailable. Not applicable when the store is empty |
| `pin.schema.approval` | Whether an explicit tool-schema approval entry exists. Pass with `approval_recorded` or `approval_unrecorded`. Not a fail predicate. The report carries the bound hash only |
| `source.declared` | Authored source or image identity |
| `source.build_digest` | Declared build-input digest (not authenticated verification) |
| `source.image_observed` | Observed image reference when a snapshot supplies it |
| `source.manifest` | Registry manifest digest when a bound producer supplies it |
| `source.signature` | Downstream signatures; missing evidence is unknown, not unsigned |
| `var.completeness` | Set membership completeness. Nil membership is unknown, not empty |
| `var.references` | Reference-site and consumer counts without resolving values |
| `gateway.auth.declared` | Auth/bind declarations. A saved token does not prove route enforcement |
| `gateway.auth.startup` | Active startup snapshot when available |
| `gateway.origins.startup` | Startup origin mode (`loopback-wildcard`, `loopback-allowlist`, `allowlist`, or `wildcard-override`) and the sanitized discovery-route list. Counts and modes only; origin strings are not included. Brace characters are stripped, so the group pattern is listed as `/groups/name/mcp/server-card`. Unknown when no startup snapshot is available. Not a fail predicate |
| `execution.availability` | Per-replica execution evidence availability |
| `execution.enforcement` | Recorded execution outcome. Container predicates are N/A for non-container subjects |
| `policy.declared` | Whether a per-tool `policy:` block is declared. Pass with `policy_declared` or `policy_undeclared`. Not a fail predicate. A declared policy is name-based; tool output is not inspected |
| `proposal.pending` | How many proposals under `~/.gridctl/proposals/` wait for review (`pending_proposals` fact). Pass with `proposals_pending` when the count is positive, pass with `no_pending_proposals` and a count of `0` otherwise, unknown (`store_unavailable`) when the store cannot be listed. `--source file:` reports it unknown. Not a fail predicate: a pending proposal is a held, unapplied change, not a finding. Target names, diffs, reasons, and evidence are not included |

Fail predicates (exit `1`): `pin.schema.continuity` when stored status is drift, `skill.pin.continuity` when stored status is drift, `context.pin.continuity` when stored status is drift, and `execution.enforcement` when recorded outcome is failed, refused, or ineligible. Heuristic findings are warnings. Pins are not explicit approvals unless an approval entry is recorded. `skill.pin.approval`, `pin.schema.approval`, and `proposal.pending` are not fail predicates, so pending proposals never change the exit code. There is no `context.pin.approval` predicate.

Subject kinds are `gateway`, `server`, `skill`, `replica`, and `context`. Context pin checks use subject kind `context`. Per-fragment checks link to View context pins (`view_context_pins`) at `/pins?kind=context&fragment=<name>`.

A leftover `a2a:` server fails validation before a security report is a deploy artifact. The report does not fetch an Agent Card. See [Removed: `a2a`](config-schema.md#removed-a2a).

## Allowlisted output

Every fact, message, location, and action is allowlisted. Bounded identifiers (subject names, tool names, package/version, producer names, digest/revision identifiers) may still contain operator-authored secrets; this report cannot detect them. Truncation bounds length; it is not redaction.

Excluded from output and action links: raw config, credential fields and default operands, expansion-bearing source fields (the operand is omitted, not copied), command arrays, scan snippets and decoded text, raw errors and free text, URL userinfo/query/fragment values, approver names, approval reasons, evidence references, and arbitrary provenance URLs. Limitation text is reconstructed from a known catalog. Actions are links to existing review surfaces such as View pins and View context pins (`/pins?kind=context&fragment=<name>`). There is no approval, auto-fix, or generated secret-bearing command.

## API and UI

`GET /api/security-report` is protected by configured gateway authentication and Host rules. It assembles in-memory and stored snapshots without container inspect, scanners, secret getters, or pin mutation. The UI shows the report on existing gateway and server detail surfaces, including SourceProvenance. Unknown and N/A rows stay visible with details collapsed. Full identifiers wrap and are keyboard-accessible. Refresh re-reads this passive report and does not imply evidence was re-observed.

See the [partial-state examples](../examples/security-evidence/).
