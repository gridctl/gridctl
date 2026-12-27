# Practical Security Guide

Start with a private gateway, enable authentication, and give each downstream server only the credentials and host access its work requires. gridctl operates with your authority over local files and the container runtime. Treat an imported server, skill, or pack as software you are choosing to run.

This guide is for a single operator. A shared gateway token, tool group, or client selector does not provide isolation between mutually distrustful users. The [threat model](threat-model.md) records the trust boundaries and source/test evidence; [SECURITY.md](../../SECURITY.md) explains private vulnerability reporting.

## Baseline and availability

The [stable 1.0 release](https://github.com/gridctl/gridctl/releases/tag/v1.0.0) includes the controls below. The table records when they became available to users of earlier candidates.

Initial guide revision: September 15, 2026, reviewed against source commit [`a146ddb877f145ab98a32a2b90b052a5548b39af`](https://github.com/gridctl/gridctl/tree/a146ddb877f145ab98a32a2b90b052a5548b39af).

Diagnostic privacy guidance was updated on September 18, 2026, against
implementation commit `f9a198b`. Capability sanitation and sensitive-observation
primitives are included in v1.0.0-rc.2. Diagnostic wording changed in that
release; log and trace text is not a versioned contract.

The finite baseline covers installation, listener access, workload authority, secrets, content review, diagnostic privacy, and declaration checks implemented at that revision. It does not wait for every roadmap feature. Check `gridctl version`, the [changelog](../../CHANGELOG.md), and your release's documentation before using a command below.

| Availability at this baseline | Capabilities |
|---|---|
| Included in `v1.0.0-rc.1` | Grouped-route authentication, non-resolving stack export, scoped variable delivery, internal-credential filtering, and authenticated binary-release tooling |
| Included in v1.0.0-rc.2 | Restart-required authentication preflight and browser credential verification, opt-in execution profiles, passive security evidence reports, mutable-reference diagnostics, offline declaration policy, opt-in persisted run records, live CLI/REST tool invocation, and the Python MCP runtime base recipe |
| Included in v1.0.0-rc.3 | Upstream OAuth resource-server mode with external issuer JWTs and claim-derived client profiles. Hosted-issuer and actual MCP host login acceptance remain manual. |
| Outside this baseline | A published, supported gridctl Python MCP runtime image. This guide provides no GHCR tags or pull commands for that image. See [Python MCP runtime base](../mcp-runtime-python.md). |

Implementation in a checkout does not establish release publication or runtime support. Follow the [execution support requirements](../execution.md#evidence-and-lifecycle) for your actual host and daemon.

## Install bytes you have verified

Use the [release verification procedure](../release-verification.md#verify-before-installing) before extracting or executing a provenance-covered archive. Obtain the verifier independently, choose the expected tag and full source commit independently of the downloaded bundle, and require successful verification of the repository, workflow, tag, source digest, and artifact bytes. Install those same verified local bytes.

The installer, a downloaded upgrade, and the Homebrew flow check archive checksums. An upgrade that reuses a retained copy checks that copy's stored digest instead. A newly downloaded binary is executed once during retention as `info --json` to record schema versions, with a 10 second timeout and an environment limited to `PATH`, `HOME`, and `GRIDCTL_HOME`. A failed probe does not block the update. A reused copy is not executed for that probe. None of those checks enforces the origin policy. A checksum can detect changed bytes against a trusted expected digest; an attacker who replaces both the archive and its unauthenticated checksum defeats that check. Authenticated provenance establishes the expected build origin, not harmless code or complete dependency coverage. Earlier releases and local builds are outside the release policy's guarantee.

For downstream servers, review publisher and dependency choices separately. Prefer reviewed image digests and locked build inputs. A digest identifies content; it does not authenticate its publisher. An exact `npx` or `uvx` package version does not lock all transitive dependencies. Use the repository's [pinned examples](../../examples/) as starting points, then review each update rather than replacing pins with floating tags.

## Keep the listener private and authenticate clients

The gateway binds to `127.0.0.1` by default. Authentication is opt-in on loopback, so another process on the same host can otherwise call its operational API. Configure authentication even for a local gateway when access should require a credential.

Merge this fragment into the existing `gateway` block. Supply `GRIDCTL_GATEWAY_TOKEN` through the launching process's environment, using your secret-management workflow; do not put its value in the file or shell history. The reserved `GRIDCTL_` prefix keeps this environment credential out of downstream local-process inheritance.

```yaml
gateway:
  bind: 127.0.0.1
  auth:
    type: bearer
    token: "${GRIDCTL_GATEWAY_TOKEN}"
```

Supply the credential separately through each client's authentication settings. Linking a client selects an endpoint but does not provision credentials. Bearer auth uses `Authorization: Bearer <token>`; API-key auth sends the raw value in the configured header. See the [authentication schema](../config-schema.md#auth).

With shared-token auth configured, a request to `/api/status` without a credential should return `401`. OAuth mode also returns `401` once discovery is available; unavailable discovery returns `503`. Run this read-only check against your selected local port:

```bash
curl --silent --output /dev/null --write-out '%{http_code}\n' \
  http://127.0.0.1:8180/api/status
```

Verify authenticated access through your configured client as well. A successful `/health`, `/ready`, or UI-shell request does not test authentication: those surfaces are public. The public discovery GETs included in v1.0.0-rc.3 (`/mcp/server-card`, `/groups/{name}/mcp/server-card`, and `/.well-known/ai-catalog.json`) are also public and do not test authentication. Grouped MCP routes require the same gateway credential. Possession of that shared credential also grants operational API access; selecting a group is not a management-access restriction.

For remote use, keep the backend private to a TLS-terminating proxy or encrypted tunnel. Restrict who can reach the proxy and management surface, and set `gateway.allowed_origins` to the browser origins that load the UI. A non-loopback bind without shared-token or OAuth authentication, or with no explicit origin list (including `["*"]`), refuses to start. That origin-allowlist refusal is included in v1.0.0-rc.3. Plain remote HTTP exposes credentials in transit. The refusal is a guardrail, not TLS. `--insecure-allow-unauthenticated` bypasses both the missing-auth refusal and the missing-allowlist refusal, and should not be used to resolve a setup failure.

Host validation helps defend loopback arrivals against DNS rebinding. CORS controls browser response access, not authorization. On a loopback bind, unset origins default to a wildcard. On a non-loopback bind, an explicit list is required and `"*"` is not an allowlist. An unlisted REST Origin does not prevent handler execution. Neither replaces a gateway credential or a private listener. Downstream OAuth login is a separate authorization flow and does not authenticate upstream clients.

### Change credentials through a process restart

Authentication, bind, Host/Origin allowlists, and the insecure override are fixed at startup. A `restart_required` response rejects the entire reload, including ordinary edits submitted with the security change. Saved YAML can differ from live settings; repeated reloads do not activate the new token.

Follow [restart recovery](../troubleshooting.md#gateway-security-requires-a-restart) with the original startup options. Verify the new credential works and the old credential is rejected after restarting. Applying while the old daemon is still running is not a process restart.

For shared-credential modes, the CLI's daemon state contains the resolved token in a `0600` file. OAuth state records the issuer host without a token; supply an issuer-minted token through `GRIDCTL_GATEWAY_TOKEN`. A non-empty value overrides state credentials in every mode and sends Bearer. Browser credentials are verified before persistence and stored in same-origin localStorage; origin scripts can read them. Protect the state directory, workstation, browser profile, and scripts served on that origin. See [browser credentials](../config-schema.md#browser-credentials) for custom-header and storage limits.

OAuth configuration changes require the same restart, but replacing an expired caller token does not. In the browser, use Bearer with the issuer token. Compatible MCP hosts discover the issuer through public RFC 9728 metadata and complete login themselves. gridctl does not issue or refresh these tokens. See [OAuth configuration](../config-schema.md#oauth-resource-server-mode) for issuer registration, key-cache limits, and per-request validation. A valid OAuth token grants operational API access as well as its permitted tools.

## Restrict downstream authority

Review the server's executable or image, credentials, writable state, network destinations, and exposed tools before applying a stack. Per-server tool lists, groups, and client policies reduce the tool surface. OAuth mode selects client profiles using the verified identity claim; map raw, case-sensitive subjects with profile aliases. Client names, selectors, `gridctl call --as`, and the REST `client` field are display-only in OAuth mode. In other modes they select profiles without authenticating as that client. Rate limits are opt-in call-rate controls, not workload memory or CPU limits.

Use `policy:` to block or allow a listed tool by canonical name after the inventory check and before rate limits. It does not hide the tool, and it does not inspect output. `block_destructive` uses the downstream server's own annotations from the last refresh, so a never-started server has none yet. See [Policy](../config-schema.md#policy-per-tool-call-policy).

To let an assistant list Vault paths without reading secrets, give the MCP server a Vault identity with list permission and no read permission. That restriction still applies to direct connections. At the gateway, a name rule can distinguish the two operations only if the server exposes separate tools. It doesn't inspect arguments or returned secrets.

| Symptom | What to check |
|---|---|
| One name missing, call reports unknown tool | Check the exact name, server `tools:` list, group, and client scope. For an empty list check the running stack, discovery mode, and hold state. |
| Name listed, CLI exits 1 with `tool blocked by policy` | Read `policy:` in order. The last matching rule wins. [Try a denial and recovery](../../examples/access-control/README.md#block-one-listed-tool). |
| All of one server's tools missing, STATE says `held` | Inspect the [server diff](#review-a-changed-server) before deciding whether to trust it. |

Omitting `execution` preserves compatibility behavior. Read the [execution guide](../execution.md) before selecting a profile:

| Server type | Operator choice | What to verify |
|---|---|---|
| Container | Opt into `execution.mode: hardened`; choose nonzero numeric UID/GID appropriate to the image | Actual per-replica admission evidence, including read-only state, capabilities, seccomp, finite resource limits, and networking. Linux instance-bound observations of the actual daemon workload are required. |
| Local command | Opt into `execution.mode: local`; inherit only needed environment names and use absolute executable lookup | The executable and any bootstrap code remain trusted local software with your filesystem and network authority. Environment hygiene is not a sandbox. |
| External URL, OpenAPI, or SSH | Review the remote service and its deployment controls separately | Local gateway checks cannot establish remote confinement or prove remote descendants stopped. |

Hardened containers default to network none, read-only root, all capabilities dropped, and bounded scratch. HTTP/SSE needs the explicit connected-network exception. Connected networking is not destination filtering or host isolation. Read-only mounts can disclose secrets, persistent volumes are not storage-bounded, and mounted sockets can carry authority even without IP networking. Runtime restrictions do not constrain image pulls or build downloads. Supporting resource containers are outside these profiles.

A saved declaration, successful container creation, or healthy MCP connection does not prove the requested controls are effective. Check per-replica execution reports through `gridctl status --json` or server details. Missing required evidence refuses routing. Observations are snapshots; a process can act before post-start verification, and checks cannot undo those actions. Do not remove restrictions merely to turn a refused or unknown state green.

### Removed outbound A2A adapter

The experimental outbound adapter was removed in v1.0.0-rc.11. A leftover `a2a:` server fails validation. Remove the server. The September 21, 2026 real-agent rehearsal is retired and is not re-run. See [Removed: `a2a`](../config-schema.md#removed-a2a).

## Handle secrets and shared configuration deliberately

The variable store supports plaintext operation. Enable encryption using the [variable commands](../cli-reference.md#variables) when you need encryption at rest, and check its lock state. An encrypted store loads locked; an unlocked daemon and an authorized recipient still hold plaintext values. In a terminal, `gridctl apply` prompts for the passphrase once and the daemon keeps the store unlocked until it stops; scripts can pipe it with `--passphrase-stdin` instead of exporting `GRIDCTL_VAULT_PASSPHRASE`. A user service does not inherit `GRIDCTL_VAULT_PASSPHRASE`. Pass `--passphrase-file` when the stack needs the store. The file is yours (mode 0600 or stricter, at most 4 KiB); gridctl never creates it. See [Run as a service](../installation.md#run-as-a-service). Downstream OAuth grants use separate storage with a machine-local key; copying both key and ciphertext exposes the grants.

Use references such as `${var:GITHUB_TOKEN}` in authored stack files. Select only necessary variables or sets for each workload. `gridctl var explain GITHUB_TOKEN` helps inspect resolution and consumers without printing its value. Variable declarations document prerequisites; they do not themselves supply values or enforce deployment admission.

For an arbitrary command, `var run` requires explicit selection. Prefer `--only` or a scoped set to broad delivery. Its default exact-secret redaction applies to non-interactive output; interactive output is raw, and transformed values or network transmissions are not prevented. Trust the recipient before delivering a secret.

Before committing, `gridctl var scan --staged` checks staged blobs for eligible exact current stored secrets. Inspect skips and completeness. It does not replace a general secret scanner or a history review, and it cannot discover arbitrary or transformed credentials.

`${secret:<provider>/<path>}` resolves an external provider at apply and reload, not from the variable store. `exec` runs the stack-authored command on the host and is trusted as that command. `onepassword` runs `op read` and can take a `token_file` when the daemon environment does not carry a 1Password token, which is the usual case for a user service. Resolved values are not written to the stack, the API, or export. The daemon state file still stores the resolved gateway token at mode 0600. `gridctl var scan --file <stack>` can scan for those resolved values. See [Providers](../config-schema.md#providers).

For sharing, use [stack export](../cli-reference.md#export-semantics) or the Stack view's Export YAML action. Export preserves references without resolving environment or stored values and rejects recognized inline credentials. Review remaining authored literals manually: bounded field classification cannot guarantee arbitrary text is secret-free. Referenced `configs` files are not bundled; copy them beside the exported stack. A resolved `${var:KEY}` in `configs` content is written into the container layer and is readable by anyone with engine access. Raw stack files, spec retrieval/editing, `var export`, and a stack export have different disclosure boundaries. The Variables workspace Export button downloads `gridctl-variables-<timestamp>.json` with keys and metadata only and never includes a value. `gridctl var export --plain` includes values. Do not substitute a raw spec download when export refuses a credential.

## Review pins, findings, and imported content

### Review a changed server

In `block` mode, adding a tool can put the entire server on hold. This example shows how to review the change and approve the exact definitions you inspected.

![gridctl blocks inventory after list_devices appears. The operator reviews the diff, approves the matching hash, and calls the new tool.](../../assets/demos/schema-review.gif)

For a rehearsal, use the gridctl CLI, operator access to a running test gateway, and one ordinary server whose definitions you control. Replace `lab` and `lab__echo` below with your server and tool, and use arguments from its help. If you're investigating an existing hold, start at **Inspect the hold**. You don't need Go or a checkout.

**Establish a baseline.** Pinning is enabled by default. First contact is trusted, so check the source before connecting. The default `warn` logs drift, keeps serving, and pins additions on sight. For this test set the following in the stack before starting, and check that pinning isn't disabled for the server:

```yaml
gateway:
  security:
    schema_pinning:
      action: block
```

```bash
gridctl pins list
gridctl tools search lab
gridctl call lab__echo --help
gridctl call lab__echo '{"message":"hi"}'
```

Record the list and result. Change only the tool description on the controlled server and reconnect it with the same stack, server name, and gridctl home. Checks run on events such as reconnects and tool list changes, not continuous polling. Pins cover selected fields including descriptions and input schemas, not every metadata field or the implementation.

**Inspect the hold.** A changed pinned field or a newly listed addition holds the whole server under `block`. A filtered-out addition may never enter the inventory. Removal alone warns. The gateway withholds that server's tools, prompts, and resources from client lists; the operator can still inspect the full inventory. Status counts don't measure client visibility.

```bash
gridctl status
gridctl status --json
gridctl tools search lab
gridctl call lab__echo '{"message":"hi"}' --format json
gridctl pins verify
gridctl pins diff lab
gridctl pins diff lab --format json
```

Run these individually. Expect `held` in STATE and `pinHeld: true` in JSON. The call exits 1 with `outcome.reason` set to `schema_pin`. Verification and both diffs exit 1 for drift. Exit 2 on the pin checks means a check failed, not evidence of drift.

In the test stack, changing just the description of `echo` took all four tools out of CLI search. The CLI uses REST. A separate check of the stateless MCP endpoint showed an empty `tools/list` result and `isError: true` for `tools/call`. The test didn't cover prompts, resources, or how a particular client displays a hold.

**Decide and verify.** Compare every change and finding against the intended update. Leave unexplained changes held. Only if the entire server diff is acceptable, substitute that server's `live_server_hash` from `servers[]` in the reviewed JSON below. If the hash no longer matches, review again.

```bash
gridctl pins approve lab --expect '<live_server_hash>'
gridctl pins verify
gridctl status --json
gridctl tools search lab
gridctl call lab__echo '{"message":"hi"}'
```

Check that verification exits 0 and the server no longer reports `pinHeld: true`. Repeat discovery and the call over MCP as well as the CLI. In the test stack, all four tools returned after approval and both calls produced `Echo: hi`.

See the [pin commands](../cli-reference.md#pins-tofu-schema-pinning), [hold status](../config-schema.md#what-a-hold-looks-like), and [autoscale exceptions](../config-schema.md#autoscale). Re-verification uses the first replica's tools regardless of health, or the cached list at zero replicas. Without either, or if re-verification fails, the server stays held.

### Interpret the evidence

Context fragments use the same observation model on a stackless store. `gridctl ctx pins verify` reports pin drift (exit 1) without blocking projection, and `gridctl ctx pins diff <name>` shows the pinned and current documents plus the `composite_hash` an approval must echo. Approving that hash records consent. It does not establish that the fragment is safe to load. See [Fragment pins](../global-context.md#fragment-pins).

Approving a pin accepts a new baseline; it does not establish publisher identity, implementation safety, or trustworthy tool results. An approval may record a reason and opaque evidence references. Those references are not fetched. The recorded approver is attribution, not authentication, and a credential-shaped approver name is refused before it is stored. See [schema pinning](../config-schema.md#security) for exact behavior.

If `pins verify` reports drift but the diff is clean, check the [autoscaler logs](../scaling.md#autoscaling). In block mode, the gateway rejects an extra replica with modified or added tools. Approval cannot accept definitions seen only on that replica. Check which version the new process ran before changing the baseline.

Poisoning findings are advisory heuristics. Review suspicious descriptions and cross-server references, but treat clean scans and unchanged schemas as limited observations. They cannot prevent a model from following hostile runtime output.

Review a hook script before `--trust`. A finding of any severity skips the hook unless you pass it. A pack update that changes a hook's bytes is held: `pack add` names the hook and its `composite_hash`, and `pack apply` skips it with `skipped-pin-drift` until you review `gridctl skill pins diff <name> --kind hook` and approve. Approving pin drift requires `gridctl skill pins approve <name> --kind hook --expect <composite_hash>` and a `--reason` when findings remain. After a pack update, check `gridctl skill project status` before assuming the projected groups still match the registry. Review a skill or pack's supporting scripts, agents, rules, and wiring before import and projection. A carried stack is started by `gridctl pack apply`, including any local-process command or image it declares. Import refuses recognized inline credentials and an `extends` chain that leaves the repository; that check does not review those commands. The web UI does not start or reload the gateway. Import-time scan gates differ from advisory skill-pin observations. `--trust` bypasses the import scan gate; it is not a remedy for an unexplained finding. Projection ownership and drift records protect against accidental overwrites, not hostile code. Force and adopt operations are explicit ownership decisions. The [skills](../skills.md) and [packs](../packs.md) guides describe these workflows.

## Use diagnostics without overstating their evidence

The following checks are available in gridctl 1.0 and were introduced in v1.0.0-rc.2.

| Check | Useful result | Boundary |
|---|---|---|
| `gridctl validate stack.yaml --check-mutable-refs` | Literal image and package selector diagnostics | No registry lookup or rewriting. Unassessed references remain visible; exit zero is not complete coverage. |
| `gridctl validate stack.yaml --policy policy.yaml --format json` | Captured declarations evaluated against explicitly selected rules | No runtime admission, secret resolution, or enforcement on later apply/API/reload. Keep the checker, policy, and CI workflow independently trusted from candidate input. |
| `gridctl doctor --security --source file:stack.yaml --json` | Passive authored-configuration evidence | No expansion, probes, scans, or pin mutation. Runtime producers can be unknown. |
| `gridctl doctor --security --source gateway:http://localhost:8180 --json` | Passive evidence already held by the selected gateway | No silent fallback and no fresh container inspection. Recorded credentials attach only to loopback origins. |

Read the [declaration policy](../stack-declaration-policy.md) and [security evidence report](../security-evidence.md) contracts before automating exit handling. Policy exits are `0` accepted without warnings, `1` errors/rejection/indeterminate, and `2` accepted with warnings. Security-report exits are `0` no established failure among named predicates, `1` an established fail predicate, and `2` source/report failure. Security exit zero permits warnings and unknowns; it is not a secure verdict. An imported snapshot is historical supplied evidence, not a fresh authenticated observation.

## Protect operational evidence

Logs, traces, metrics, run records, exports, and screenshots can disclose operational data. Review tracing configuration and exporter destinations before enabling external collection. Apply access and retention controls at those destinations. Redaction of recognized patterns or registered values does not cover every transformed or unknown secret, and truncation limits size rather than sensitivity. Run records omit argument and result values, but names and caller-declared labels may still be sensitive. Upstream baggage is forwarded to every downstream transport and is not copied into traces, logs, or run records. OTLP header values are redacted in logs. Exported labels can still carry a tool name. See [trace context](../usage-observability.md#trace-context).

Recognizable typed capability strings are now masked in gateway diagnostic
names, labels, and errors. Code-mode logs omit source excerpts and thrown values;
the requesting client still receives execution errors and console output.
Correlate by generated attempt/trace IDs and outcome categories. Token counting
and client attribution apply to every call. See [Diagnostic redaction](../usage-observability.md#diagnostic-redaction).

Security reports exclude raw credentials and payloads, but operator-authored identifiers may themselves contain sensitive text. Review reports before sharing. Logs, traces, and run records are not a complete or tamper-proof security audit trail; do not use them to claim every attempt was recorded or that a downstream real-world effect succeeded.

For a suspected compromise, restrict access to the affected gateway, revoke exposed credentials with their issuers, and review the server or imported content before resuming. Preserve only the diagnostic evidence needed for investigation under appropriate access controls. Send vulnerability details through [private reporting](../../SECURITY.md#reporting-a-vulnerability), not a public issue containing raw logs or secrets.

## Keep the guide current

Security-relevant PRs should update this guide or its linked canonical documentation in the same PR. Record changes to release availability, defaults, credential custody, enforcement, and known limits. Completing this initial baseline does not imply completion of the remaining roadmap or certify a deployment.
