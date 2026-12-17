# Troubleshooting Guide

Common issues and resolutions for gridctl.

Start with `gridctl doctor`: it runs most of the environment checks below automatically (runtime detection, socket reachability, version floor, gateway port, `npx` and `uvx` availability, state hygiene, and vault status) and prints a verdict with a remediation hint for each. For a passive configuration and pin evidence report, use `gridctl doctor --security --source …` as described in [Security Evidence Report](security-evidence.md); that mode does not run these environment probes and exit zero is not a secure verdict.

---

## Validation reports an unknown field

`gridctl validate` rejects a key the schema does not declare. The message
names the path, the key, and the line, for example
`mcp-servers[0].headerz: unknown field "headerz" (line 31)`. The same text
is in `gridctl validate --format json` as an issue with `line`, and in the
`invalid_candidate` `errors` list from `POST /api/reload` and
`POST /api/stack/initialize`. An unknown key in an `extends` parent is
reported as `extends[<file>].<path>`, and the line is that file's line, not
the child's.

Remove the key, or rename it to a field the schema accepts. `headers:` and
`description:` are accepted. `headers:` is only valid on external URL and
OpenAPI servers. A group `tools:` or `overrides` entry that names a tool
hidden by that server's `tools:` whitelist is also an error. Drop the
reference, or add the tool back to the whitelist. A profile `tools:` entry
or a group `exclude` entry that names a hidden tool is a warning.

Leftover removed fields (`gateway.default_model`, a per-server `model:`,
top-level `client_models:`, and `limits.budgets`) fail the same way. Delete
them. `gridctl validate --policy` does not run this check.

This check is included in v1.0.0-rc.3. A stack that validated
before it because an unknown key was ignored will now fail until that key
is fixed or removed.

A release before v1.0.0-rc.3 does not know `requires:` and ignores it along
with any other unknown key, so the floor is not enforced there. Upgrade that
gridctl to v1.0.0-rc.3 or later before adding the key. On a standalone
install, the pre-swap floor check in [Rollback refused](#rollback-refused)
applies only to a retained target that advertises schemas and refuses the
rollback when that target does not satisfy the floor (`--force` prints the
refusal as a warning and continues). A target that advertises none, which
includes every release before v1.0.0-rc.3, prints the compatibility-unknown
warning and still rolls back. A release before v1.0.0-rc.3 then ignores the
key. `gridctl upgrade --version`, Homebrew, and a manually installed
archive do not check the floor. See [Requires](config-schema.md#requires).

## Rollback refused

`gridctl upgrade --rollback` exits 2, before the confirmation prompt, when the
retained binary would not accept the files this install has written. Each
problem is one line. `--force` prints the same lines as warnings and continues
(exit 0). A target whose manifest entry has `schemas: null` prints
`warning: compatibility unknown: <tag> was retained by a release that does not advertise schemas`
and continues; that release did not record what it can read. A refusal
starts with `Rollback to <tag> refused:` and ends with
`Pass --force to roll back anyway.`

Daemon state. A file under `~/.gridctl/state/` has `schema_version` above the
target's `daemon_state`, or above the version this gridctl reads. Destroy that
stack with the current build (`gridctl destroy <name>`) before rolling back.
The check reads the state directory itself, so a file this binary cannot load
is still a refusal. It does not print `auth_token`.

Tool pins. `~/.gridctl/pins/<stack>.json` has a `version` above the target's
`tool_pins`. Delete or move the pin file, or destroy the stack, before rolling
back. The daemon for that stack will not start otherwise. A missing pin file
is compatible. An empty file version is version 0. A value that is not an
integer is a warning, not a refusal. When the target advertises schemas but
leaves `tool_pins` empty, and the pin file exists, rollback prints
`warning: <tag> does not advertise a tool pin version; pin compatibility for <stack> is unknown`
and continues.

This release writes tool pin files as version 3, which rc.3 through rc.10
read as newer. The check finds pin files through daemon state files, so a
version 3 pin file for a stack with no state file is not checked. After such a
rollback, the older daemon refuses to start that stack with
`pin file written by a newer gridctl`. Upgrade again, or move the pin file
aside and accept a fresh first pin for that stack. An older `gridctl` on
`PATH` also refuses the file for `gridctl pins` commands.

Skill pins. `~/.gridctl/pins/skills/<stack>.json` is the same check against
`skill_pins`, including the unknown-advertisement warning.

Approval logs. `~/.gridctl/pins/approvals/skills/<stack>.json` and
`~/.gridctl/pins/approvals/tools/<stack>.json` are the same check against
`pin_approvals`, including the unknown-advertisement warning. A missing log
is compatible.

Context pins. `~/.gridctl/pins/context/global.json` is checked once, against
`context_pins`, and a mismatch is a warning, not a refusal. An absent file is
silent. An unreadable or unparsable file, a target that does not advertise
`context_pins`, or a non-integer advertisement each print one warning that
context pin compatibility is unknown. A target that advertises a lower integer
than the file's version warns that the older binary will not read the context
pin file. None of these stop the daemon.

Proposals. Each `*.json` file under `~/.gridctl/proposals/` has a `version`
above the target's `proposals`. Delete or move the proposal file before
rolling back. The directory is checked once, not per stack. An absent or
empty directory is silent. A file that cannot be read or parsed, or whose
version is not an integer, is a warning. A target that advertises schemas but
leaves `proposals` empty, or advertises a non-integer, prints one warning that
proposal compatibility is unknown and continues. Only the first 10,000 files
are read; a larger directory prints a warning that the rest were not checked.

Project lock. `~/.gridctl/project.lock.yaml` has `version` above the target's
`project_lock`. Restore the copy under `~/.gridctl/project-migration-backup/`
first.

Import lock. `~/.gridctl/skills.lock.yaml` has `version` above the target's
`import_lock`. Remove packs with the current build (`gridctl pack remove <name>`)
before rolling back.

Stack or pack floor. A stack file named by a daemon state, including a parent
reached only through `extends`, or a `requires` string recorded on a pack in
the import lock, is a constraint the target tag does not satisfy. The line is
`stack <name> (<file>) requires gridctl <constraint>; <tag> does not satisfy it`
or `pack <name> requires gridctl <constraint>; <tag> does not satisfy it`. A
`requires.gridctl` string that does not parse is also a refusal
(`cannot confirm <tag> satisfies it`). The reader follows
`extends` itself, up to 10 files, and does not expand variables, open the vault,
or fetch a URL parent. A parent that is a URL, already in the chain, missing,
unparsable, or past that depth is a warning; later floors in that chain are not
checked. A stack file that is missing or does not parse is a warning, not a
refusal. `gridctl-pack.lock.yaml` inside a pack checkout is not checked here.
`pack add` and `pack lock` on the older binary still refuse a newer pack lock
with their existing error.

## Daemon version does not match

`gridctl status` prints one stderr line per running daemon whose recorded
`binary_version` differs from this CLI:

`warning: <stack> runs gridctl <version>; this CLI is <version>. Restart it: <command>`

`--json` includes `binary_version` and does not print that warning. An empty
VERSION column is an older state file, not a mismatch. `gridctl doctor`
reports the same mismatch as `daemon.version` warn:
`<stack> runs <version>, CLI is <version>; restart it (gridctl upgrade --restart or the command in gridctl status)`.
If the state directory cannot be read, the check warns
`could not read state files` and has no restart hint. Pass `--restart`
on the upgrade or rollback that replaces the binary. See
[Updating](installation.md#updating).

## Gateway security requires a restart

`restart_required` for a security change means the saved candidate differs from the listener's effective startup authentication, bind, Host/Origin allowlists, or insecure override. The active credential and accepted configuration remain unchanged, including when ordinary edits were saved alongside security changes. The edited file is not rolled back. Repeating reload cannot activate it.

The same code is also returned when a reload changes a restart-only gateway field (`gateway.code_mode`, `gateway.code_mode_timeout`, `gateway.name`, `gateway.description`, `gateway.public_url`, `gateway.tracing`, `gateway.metrics`, `gateway.tokenizer`, `gateway.tokenizer_api_key`, or `gateway.security.schema_pinning.enabled`). `changed_fields` names those fields. The saved file is kept, running workloads are unchanged, and the settings stay on the startup values until the daemon is restarted. Stackless initialization does not return this code for those fields. A daemon started with `--code-mode` ignores a `gateway.code_mode` edit and does not list that field. Security preflight still runs first and keeps its own message. Compare `code` and `changed_fields`, not the message text.

For a foreground gateway, stop the process using its normal signal handling, then run `apply` on the saved stack with the same original startup options. For a daemon managed by a service manager, stop that gateway service and start it again with the original options. A daemon's graceful SIGTERM shutdown followed by `apply` on the same saved stack activates new credentials and ends old process-owned sessions and streams. Existing external downstream processes remain running. `gridctl stop` applies only to stackless `serve`; `destroy` and `apply --replace` can remove workloads and are not generic authentication-recovery commands. Do not overwrite edited YAML or reconstruct secret-bearing command lines. Preserve bind and insecure CLI overrides when restarting because they take precedence over YAML.

In the browser, select the configured mode and header. API-key mode defaults to raw `Authorization`, without a Bearer prefix. A verified-window-only notice means refresh and new detached windows need credential re-entry; other windows may still use the previous saved credential. Origin scripts can read localStorage. A downstream repository 401 needs repository credentials, while a gateway rejection requests gateway re-verification. Connection, TLS/CORS, server, abort, malformed-response, and redirect failures are not evidence of an invalid token. In the prompt, 401 ("rejected"), 403 ("Host header refused"), and 5xx ("gateway error") read differently. A rejection points at the running stack's `gateway.auth` block. A Host refusal names `gateway.allowed_hosts` and does not mention Origin. A gateway error says it is not a credential problem.

Remote authentication still requires HTTPS or an encrypted tunnel with a private backend. A shared token does not encrypt remote HTTP, bind a group/client selector to an identity, or implement the full MCP OAuth profile.

## Gateway refuses to start on a widened bind

A listener on `0.0.0.0`, or any other non-loopback address, refuses to start in two cases. Authentication is checked first.

1. Neither a shared `gateway.auth` token nor OAuth mode is configured. The error is the unauthenticated-exposure refusal. Set `gateway.auth`, drop `--bind`, `--bind-all`, and `gateway.bind` so the listener stays on loopback, or pass `--insecure-allow-unauthenticated` (or set `gateway.insecure_allow_unauthenticated: true`).
2. Auth is configured, but `gateway.allowed_origins` is empty or contains `*`. The error names `gateway.allowed_origins`, loopback, and `insecure-allow-unauthenticated`. Set `gateway.allowed_origins` to the origins that will load the UI. `"*"` is not an allowlist on a widened bind.

One override covers both refusals. With the override set, startup continues, the wildcard stays in place, and each refusal that was skipped logs one warning. A non-loopback start with `gateway.public_url` unset also logs one warning that the server card advertises an endpoint only for Hosts in `gateway.allowed_hosts`. Loopback binds do not refuse and do not log those warnings.

`gridctl serve --bind 0.0.0.0` with no stack file is the same check. It refuses on authentication unless the override is set. With the override it starts, keeps the wildcard, and logs the auth warning, the origin warning, and the server-card warning.

This is a startup refusal, not `restart_required`. The saved file is not changed. Fix the stack or the flags and start again.

## Container Runtime

### Docker socket not found

**Symptoms:**

```
docker runtime requested but Docker socket not found or not responding

Checked:
  - /var/run/docker.sock

Install Docker: https://docs.docker.com/get-docker/
```

**Causes:**

- Docker Desktop or the Docker daemon is not running
- The socket file is missing or has wrong permissions
- Your user is not in the `docker` group

**Resolution:**

1. Start Docker:
   ```bash
   # Linux (systemd)
   sudo systemctl start docker

   # macOS
   open -a Docker
   ```

2. Verify the socket exists:
   ```bash
   ls -la /var/run/docker.sock
   ```

3. If permission denied, add your user to the `docker` group:
   ```bash
   sudo usermod -aG docker $USER
   # Log out and back in for group changes to take effect
   ```

### Podman socket not found

**Symptoms:**

```
podman runtime requested but Podman socket not found or not responding

Checked:
  - /run/podman/podman.sock
  - /run/user/<uid>/podman/podman.sock
```

**Causes:**

- Podman socket service is not running
- Rootless Podman socket is at a non-standard path

**Resolution:**

1. Enable and start the Podman socket:
   ```bash
   # Rootless (recommended)
   systemctl --user enable --now podman.socket

   # Rootful
   sudo systemctl enable --now podman.socket
   ```

2. Verify the socket is active:
   ```bash
   podman info --format '{{.Host.RemoteSocket.Path}}'
   ```

3. If the socket is not at one of the paths above, set `CONTAINER_HOST`:
   ```bash
   export CONTAINER_HOST=unix://$XDG_RUNTIME_DIR/podman/podman.sock
   ```

   This error reads `CONTAINER_HOST` and does not read `DOCKER_HOST`. When `CONTAINER_HOST` is set, the checked list names it first, on every OS. A non-unix scheme is labeled `non-unix scheme, unsupported`.

**On macOS:**

Podman runs in a machine VM. The Linux socket paths above are inside that VM, not on the host. The checked list then also names `$TMPDIR/podman/*-api.sock` when no machine socket is present, and the error suggests starting the machine:

```
podman runtime requested but Podman socket not found or not responding

Checked:
  - /var/folders/.../T/podman/*-api.sock (no Podman machine socket found)
  - /run/podman/podman.sock
  - /run/user/<uid>/podman/podman.sock

On macOS, start the Podman machine with 'podman machine start', or set CONTAINER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}').
```

Start the machine:

```bash
podman machine start
```

gridctl then probes `$TMPDIR/podman/*-api.sock`. If the shell's temp directory differs from the one the machine used (some sandboxed shells), set `CONTAINER_HOST`:

```bash
export CONTAINER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')
```

### No container runtime available

**Symptoms:**

```
no container runtime available

Sockets checked:
  - /var/run/docker.sock
  - /run/podman/podman.sock
```

That detection error does not list workloads. A later `gridctl apply` ping failure does: `A container runtime is required but not available` names workloads that need a runtime and those that can run without one (external URL, local process, SSH, and OpenAPI sources). A leftover `a2a:` server fails validation before apply and does not need a container runtime.

On macOS the same error names `$TMPDIR/podman/*-api.sock` when no machine socket is present. When `CONTAINER_HOST` is set, the sockets list names it. A non-unix scheme is labeled `non-unix scheme, unsupported`. Start the machine, then point gridctl at it if the shell temp directory differs:

```bash
podman machine start
export CONTAINER_HOST=unix://$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}')
```

**Resolution:**

Install Docker or Podman. If your stack only uses external URL or local process servers, no container runtime is needed - check your `stack.yaml` for servers that require containers (those with `image:` or `source:`). `gridctl status` prints no runtime warning for a container-free stack. `gridctl doctor` reports `runtime.detect` as a warning, not a failure, and exits 0 when no other check fails.

### Status omits containers, or destroy finds none

**Symptoms:**

`gridctl status` exits 0. When auto-detection finds nothing, `--runtime` is not set, and the command does not fall back to the default Docker endpoint, it warns that container status is not shown only when a recorded stack in scope needs a runtime or cannot be classified, or when state files cannot be read. The warning names those stacks (or `unknown (state files unreadable)` when the files cannot be read) and says to run `gridctl doctor`. Text mode prints it on stdout; `--json` prints it on stderr. A container-free stack produces no warning. With no gateways and no containers, text mode prints `No managed gateways found (container runtime not reachable; containers not checked)`. When the query succeeds, that line stays `No managed gateways or containers found`. `--json` still has `containers: []`.

`gridctl destroy` exits 0. When a state file existed, the stack declares container workloads, and the resolved runtime reports no containers, it warns that none were found on that runtime and socket (or on the default Docker endpoint). If the engine was auto-detected, the state file is kept. That file is the only pointer to containers and the network on the other engine. The kept file is written again after the gateway exits, including a detached daemon, a foreground `apply -f`, and a daemon stopped through its supervisor, so it survives the gateway's own shutdown delete. The kept record has `pid` 0 and no gateway credential. If the recorded process is still running after the stop attempt and the state file is still on disk, the file is left unchanged and the warning says it was left as is, not kept. When a supervised daemon has already deleted the file and is still running, the warning says the file is already gone and names the by-path rerun; it does not say the file was left as is. A failed rewrite warns with the error and prints the no-containers warning that does not say the file was kept. Applying the stack again before the rerun removes it (`apply` and foreground `serve` drop a state file whose PID is dead or zero). The warning says to rerun with `--runtime docker` or `--runtime podman` before the next apply, and names `gridctl --runtime <docker|podman> destroy <stack file>` when the record has a stack file path. When destroy stopped a supervised unit, the warning also says that unit is still enabled and that its next start clears the kept file; `gridctl service uninstall <name>` prevents that. An explicit `--runtime` or `GRIDCTL_RUNTIME` still warns and deletes the state file. `gridctl destroy stack.yaml` with no state file does not print that warning.

**Causes:**

- No engine answered auto-detection, `GRIDCTL_RUNTIME` is unset, and `DOCKER_HOST` is unset or a `unix://` value. On Linux and macOS the commands report that detection error instead of dialing the default socket again (a warning for `status` when a stack in scope needs a runtime, cannot be classified, or state files cannot be read, and for `destroy` and `reset`; an error for `logs --server` and for `gridctl pack remove` of a stack that needs a container runtime). Windows falls back to the default Docker endpoint, as `apply` does.
- `GRIDCTL_RUNTIME` names a runtime that is down. The commands then use the default Docker endpoint, the same fallback `apply` uses. The same fallback runs when detection fails and `DOCKER_HOST` is `tcp://` or `ssh://`, which detection does not probe. A later ping failure is reported as the runtime being unavailable.
- Two engines are installed, and `destroy` without `--runtime` checked the one that does not hold the stack's containers. The warning is conditional: the command cannot tell a leak from a stack that had none. On an auto-detected engine the state file is kept so a rerun with `--runtime` can still find those containers. The kept file survives the gateway's shutdown (detached, foreground, and supervised), has no PID and no gateway credential, and the warning names `gridctl --runtime <docker|podman> destroy <stack file>` when a path was recorded. If the recorded process is still running after the stop attempt and the state file is still on disk, the file is left unchanged and the output does not say it was kept. When a supervised daemon has already deleted the file and is still running, the warning says the file is already gone and names the by-path rerun. A unit left enabled clears that file when it next starts. Applying the stack again first also deletes that file and leaves the other engine's containers with no state entry. `gridctl doctor` lists a kept record under `state.stale`. Neither a plain `gridctl destroy <name>` nor `gridctl reset` removes the other engine's containers. Reset also deletes the kept file. The rerun with `--runtime` is the cleanup.

**Resolution:**

1. Run `gridctl info`.
2. Select a runtime with `--runtime`, `GRIDCTL_RUNTIME`, `DOCKER_HOST`, or a unix `CONTAINER_HOST`, and rerun the command.
3. A ping failure uses the same one-line status warning, still only when a stack in scope needs a runtime or cannot be classified, or when state files cannot be read. Destroy keeps its container-removal warning. The underlying ping text is `container runtime not accessible`. Fix the engine that was selected. Do not read it as a sign to try the other runtime.

---

## Port Conflicts

### Address already in use

**Symptoms:**

```
failed to start server on port 9000: listen tcp :9000: bind: address already in use
```

**Causes:**

- Another process is using the port
- A previous gridctl instance is still running
- The OS has the port in a TIME_WAIT state

**Resolution:**

1. Find what is using the port:
   ```bash
   # macOS
   lsof -i :9000

   # Linux
   ss -tlnp | grep 9000
   ```

2. If a previous gridctl instance is running, stop it first (`destroy` takes the stack file or the name shown in `gridctl status`; a stackless daemon is stopped with `gridctl stop`):
   ```bash
   gridctl destroy stack.yaml
   ```

3. Start on a different port: `--port` sets the gateway/web UI port (default `8180`), `--base-port` sets the MCP server host-port allocation base (default `9000`):
   ```bash
   gridctl apply stack.yaml --port 8181 --base-port 9100
   ```

4. If the port is in TIME_WAIT, wait a few seconds or use a different port.

---

## Skills, Agents, and Packs

### ssh agent not available

**Symptoms:**

```
ssh agent not available: SSH_AUTH_SOCK is unset in this gridctl process, which
inherits an agent only from the shell that started it
```

Over REST this arrives as HTTP 422 with `"code": "ssh_agent_unavailable"` and, for an SSH URL, an `httpsEquivalent` field naming the HTTPS URL for the same repository.

**Causes:**

Importing a skill, agent, or pack from an SSH URL when the gridctl process has no reachable ssh-agent socket. Note the wording: your shell almost certainly does have an agent. The process doing the clone may not.

- `gridctl apply` and `gridctl serve` daemonize by re-spawning with the launching shell's environment, so a daemon started from a shell without an agent never had one, and a long-running daemon can outlive the agent it did inherit.
- Every import from the web UI or the REST API runs in the daemon's environment, not in your terminal's.
- gridctl does not read `~/.ssh/config`, so a per-host `IdentityFile` entry that makes plain `git clone` work does nothing here.

**Resolution:**

1. Use the HTTPS URL with a credential, which needs no agent at all:
   ```bash
   gridctl pack add https://github.com/acme/pack --vault-key GIT_TOKEN
   ```

2. Or start an agent and restart the daemon so it inherits the socket. Restarting the agent alone is not enough; the daemon captured its environment at start:
   ```bash
   eval "$(ssh-agent -s)" && ssh-add
   gridctl serve --foreground
   ```

A service installed with `gridctl service install` does not inherit the shell's `SSH_AUTH_SOCK`. A socket under `/tmp` is skipped because it does not survive reboot, and install prints the path. A socket under `$XDG_RUNTIME_DIR`, `/run/user/`, or `.ssh/` in the resolved home or `$HOME` is kept. For a private git source, import it with `--ssh-key` (the path is stored) or use an HTTPS URL with a stored credential, then pass `--passphrase-file` on the service. `gridctl service install` has no `--ssh-key` flag.

3. Or name the key directly, which bypasses the agent:
   ```bash
   gridctl pack add git@github.com:acme/pack.git --ssh-key ~/.ssh/id_ed25519
   # the absolute path is stored; a later pack add or skill update reuses it
   ```

---

## Services

### Gateway is gone after a reboot

**Symptoms:** `gridctl status` is empty after a reboot, even though `gridctl apply` succeeded yesterday.

**Causes:** `gridctl apply` daemonizes a process. That process does not come back at boot. A user service does.

**Resolution:**

```bash
gridctl service install --stack stack.yaml
gridctl service status
```

On macOS the launch agent starts at login, not at boot. Log in after a reboot. On Linux, enable linger if the service should run with nobody logged in (see below).

### Service stops at logout

**Symptoms:** the gateway runs while you are logged in and stops when you log out.

**Causes:** a systemd user service stops at logout unless linger is enabled. Install never runs `loginctl enable-linger`.

**Resolution:**

```bash
loginctl enable-linger "$USER"
gridctl service status
```

`service.linger` in `gridctl doctor` warns when services are installed and linger is off.

### Store is locked when the service starts

**Symptoms:** the service restarts, and the log says the variable store is locked or a vault key is missing.

**Causes:** the unit does not inherit `GRIDCTL_VAULT_PASSPHRASE`. If the stack references stored variables (`${var:}` or `${vault:}`), uses `secrets.sets`, or has a `source.auth.credential_ref` store reference, a locked store cannot start it.

**Resolution:** create a passphrase file you own and point the unit at it. gridctl does not create the file.

```bash
umask 077
printf '%s\n' 'your passphrase' > ~/.gridctl-passphrase
gridctl service install --stack stack.yaml --passphrase-file ~/.gridctl-passphrase
```

The file must be a regular file, mode `0600` or stricter, owned by you, and at most 4 KiB. A `0644` file, a file owned by someone else, a symlink, a directory, or a file larger than 4 KiB is refused, and the error does not echo the contents. The other option is a plaintext store (`gridctl var ...`), which leaves values readable on disk.

`gridctl apply -f` and `gridctl serve -f` honor `GRIDCTL_VAULT_PASSPHRASE_FILE` the same way. Apply refuses a bad file. Serve logs it and starts with the store locked. With a locked store and neither variable set, `apply`, `plan`, and `reload` fail with `variable store is locked; could not resolve: <KEYS>` for any stored reference. See [Vault is locked](#vault-is-locked).

### macOS permission is lost after an upgrade

**Symptoms:** a local-process server run by a `gridctl service` on macOS loses access to a protected resource (Reminders, Calendar, Contacts, or files under Desktop, Documents, or Downloads, for example) after gridctl is upgraded. A tool call can stall, waiting on a macOS prompt that nobody has answered, instead of returning an error. System Settings may show an entry for an older path such as `/opt/homebrew/Caskroom/gridctl/<old version>/gridctl`. A new prompt naming "gridctl" appears for a permission that was already allowed. In some setups no prompt appears and access is denied.

**Causes:** under a launch agent, macOS attributes a server's privacy requests to the gridctl binary that started it and records the grant against that binary's resolved path and code signature. The unit names the stable `gridctl` symlink, but macOS records the file it points to. A Homebrew upgrade moves the binary to a new versioned path, and each release is a different build, so the earlier grant no longer applies. A standalone install keeps its path, but `gridctl upgrade` replaces the build, and the grant is lost the same way. macOS keeps one record per path, so System Settings accumulates a `gridctl` row for each version that was granted, and rolling back to an earlier version uses that version's own grant. A gateway started from a terminal is attributed to the terminal application instead, which is why the same server can work there.

**Resolution:** after an upgrade, restart the service, call a tool that uses the protected resource, and allow the prompt that names "gridctl". Such prompts were seen for Files and Folders, Automation, and Reminders on macOS 27.2.1. Expect one prompt per permission, repeated after every upgrade. The call waits until the prompt is answered. Rerunning the original install command restarts a running service through launchd:

```bash
gridctl service install --stack stack.yaml
# or, for a pack-carried service
gridctl service install --pack "${PACK:?Set the pack name}"
```

Repeat every flag the service was installed with (`--port`, `--watch`, `--passphrase-file`, and so on). Install rewrites the unit from the flags it is given, so a flag left off is dropped from the service. The same applies to the `--dry-run` command below.

For a permission that System Settings lets you add by hand (Full Disk Access is one), add the binary's current resolved path, the one in effect after the upgrade, and restart the service. The path printed when the service was first installed is the old one, and the old entry in System Settings no longer applies to the upgraded binary. To print the current path, rerun the original install command with `--dry-run`. It writes nothing and prints the note again with the new path:

```bash
gridctl service install --stack stack.yaml --dry-run
# or, for a pack-carried service
gridctl service install --pack "${PACK:?Set the pack name}" --dry-run
```

If no prompt appears and access is denied, run the gateway from a terminal with `gridctl apply` instead. macOS then attributes requests to the terminal application, whose grant is tied to the application and survives gridctl upgrades. The trade-off is that the gateway does not start at login. Old `gridctl` rows in System Settings can be removed by hand.

To diagnose, `codesign -dvvv <resolved binary>` shows the binary's signature, and `log stream --predicate 'process == "tccd"'` shows which program macOS attributes a request to.

gridctl releases are not yet signed with a stable identity, so this recurs on each upgrade.

---

## Container Startup

### MCP execution admission

An execution failure is separate from an MCP application failure. Inspect `gridctl status --replicas`, `gridctl status --json`, or the server's Execution evidence disclosure for the requested revision and per-control sources. `gridctl doctor` checks runtime availability, not enforcement for a particular replica.

| Diagnostic | Resolution |
|------------|------------|
| `execution.runtime: daemon-host observation requires a local Unix endpoint` | Run gridctl in a supported Linux environment with safe access to the actual daemon workload's kernel state. A TCP/SSH endpoint or VM socket does not supply instance-bound local evidence |
| `execution.resources: required cgroup v2 controllers unavailable` | Check the actual daemon's cgroup v2/controller support and rootless delegation. An accepted engine resource flag does not establish enforcement |
| `execution.runtime: trusted kernel field unavailable` | Check whether the actual workload's `/proc` and cgroup files are safely observable. gridctl refuses missing evidence rather than requesting extra privileges |
| `execution.inspect: required control mismatch` | Compare per-control evidence with desired settings. Correct the declaration or runtime drift, then reconcile using the recovery procedure below; matching names and labels do not establish compliance |
| `execution.mounts: declare mounts here instead of volumes` | Replace legacy mounts with explicit plain engine-local data volumes in `execution.mounts`; host binds and engine sockets are not supported |
| `execution.lookup: absolute executable required` | Use an absolute first command argument, or explicitly select `lookup: ambient_path` to permit the gateway's PATH |

Read-only or permission failures require declared writable data/scratch and permissions appropriate for the selected UID/GID. Keep code and dependencies read-only. Do not use privileged mode, `chmod 777`, recursive code ownership changes, or automatic network access. `npx`/`uvx` may need explicitly supplied cache, HOME, or PATH settings; bootstrap gets no automatic relaxation. Local execution still has the operator's filesystem and network authority.

The [Python MCP runtime base](mcp-runtime-python.md) is a foundation image, not a ready server. Registry pull failures, missing execution evidence, and application errors are separate from permission failures.

After an execution transition is accepted, replacement failure leaves the new desired revision visible and old routes retired. An unchanged reload is not guaranteed to retry an already accepted failed revision. To rerun reconciliation, correct the failure, stop the gateway process using normal foreground signal handling or its service manager, and run `gridctl apply stack.yaml` on the saved stack with the original startup options. A second apply while that gateway is running is refused. Restoring weaker execution requires an explicit configuration change. Execution-only recreation does not require resetting schema pins. See [execution controls](execution.md) for supported environments and the post-start observation window.

### Generated Python source fails before build

**Symptoms:**

```text
No Dockerfile or Python project metadata was found in <path>. Add a Dockerfile, pyproject.toml, or setup.py.
This package installs no commands. Set the server command explicitly.
This package provides commands: <candidates>. Set the server command to one of them.
Package requires Python <range>, which is incompatible with image selection <selection>. Set source.python to a compatible version from 3.10 through 3.13, or use a custom Dockerfile.
No PyPI project named <package>.
<version> is not a published version of <package>. Latest is <latest>.
<version> of <package> is yanked on PyPI. Choose a non-yanked version.
```

**Resolution:**

1. For git or local generation, set `source.runtime: python`, omit
   `source.dockerfile`, and point `source.path` (git) or
   `source.project_path` (local) at a packaged project containing a static
   `pyproject.toml` or `setup.py`.
2. Set the MCP server's top-level `command` when metadata has no console script
   or has several possible scripts. Candidate names in the error are sorted.
3. For PyPI, use an exact public release in `source.ref`; `latest`, version
   ranges, yanked releases, and private indexes are rejected.
4. If package metadata requires an unsupported interpreter, choose a compatible
   `source.python` from 3.10 through 3.13, or provide a custom Dockerfile.

Generated contexts are temporary and do not modify the source tree. Build
phases and image-build diagnostics are logged at INFO with `server` and `phase`
fields in the gateway daemon log; follow it with `gridctl logs [stack] -f` and
filter the structured `server` field when diagnosing one build. The
`--server <name>` form switches to the started container's stdout and stderr
instead. When `source.dockerfile` is
non-empty, the INFO log
`Found configured Dockerfile; building from it.` confirms that gridctl selected
the custom Dockerfile instead of generation; a missing configured file fails
before the image build.

Use `gridctl plan <stack.yaml> --show-dockerfile` to inspect the generated file
before applying. Plan output also names the exact resolved source, desired
image tag, and whether the image is cached. During apply, structured INFO logs
name the current phase in the `phase` field, ending with `starting_container`
and `connecting_server`.

### Image pull failures

**Symptoms:**

```
pulling image nginx:latest: manifest not found
pulling image gcr.io/private/image:tag: unauthorized
```

**Causes:**

- Image name or tag is incorrect
- Private registry requires authentication
- Network connectivity issues

**Resolution:**

1. Verify the image exists:
   ```bash
   docker pull "${IMAGE:?Set the full image reference including its tag or digest}"
   ```

2. For private registries, authenticate first:
   ```bash
   docker login "${REGISTRY:?Set the registry hostname}"
   ```

3. Check your `stack.yaml` for typos in image names.

Digest and tag-plus-digest references match locally cached `RepoDigests`, including familiar names such as `alpine` versus `docker.io/library/alpine`. Tag-only lookup is unchanged. A cache hit is not publisher verification.

### Container exits immediately

**Symptoms:**

The Stack node is red, or amber while backoff is running. The health strip may show both an exit summary and a retry line, such as `exited 3; restarting (attempt 1, retry in 4s)`, with `, OOM killed` when the runtime set that flag. An in-flight tool call fails with `connection lost`. Later calls fail with `server <name>: no healthy replicas` until a replica is healthy again. The container may already be gone from `docker ps`.

**Resolution:**

1. Read gridctl's own record before the runtime logs. `gridctl status --replicas` appends `; exited <code>` and ` (OOM)` when the health check could inspect the container. `gridctl status --json` carries `replicas[].exit`, `lastError`, and `stderrTail` on the unhealthy server. `exit.status` is the runtime string. Docker and Podman both reported `exited` for a process that exited 3. Reconnect does not attach to a container that is not running, so the exit code stays available on the next health tick. For a managed stdio container that is not autoscaled, the health monitor restarts that container and re-attaches, using the server's `restart` policy (`always` when the field is absent). Container HTTP/SSE servers are not started by this path. `replicas[].containerRestarts` counts those monitor-initiated attempts. `restartExhausted: true` with `state: unhealthy` means automatic restarts have stopped; `lastError` says why (policy `no`, a clean exit under `on-failure`, a spent `on-failure:N` budget, or a container the runtime no longer has). A removed container is not recreated. Re-apply, or `POST /api/mcp-servers/{name}/restart` when the container still exists. The Logs workspace source filter, `GET /api/logs`, and `GET /api/mcp-servers/{name}/logs` show WARN `server stderr` lines captured after attach. A line longer than 1 MiB is truncated in the ring and later lines are still captured. The Stack inspector lists exit fields, the exhausted reason, and recent stderr under Health in the Status section, and omits a healthy replica that has no exit record. Execution evidence is a separate collapsed section.
2. If the container is still present, `gridctl logs --server <name>` and `docker logs` can show output from before the gateway attached. Those commands stop working once the container is removed. The ring does not replay pre-attach output, and a verbose server can crowd out older lines.
3. An OOM exit (`oomKilled: true`, often code 137) needs a larger memory limit. A non-zero exit without OOM is the process's own failure; the stderr tail is the first place to look.
4. A server that stops after the gateway rejects its request leaves a DEBUG line, not a stderr line. `server request rejected` (stdio, local process, HTTP, and SSE) and `server notification dropped` (stdio and local process) and `server notification skipped` (HTTP and SSE notifications) appear only when the daemon was started with `--log-level debug`. A handshake-era `notifications/tools/list_changed` is `server notification handled` and schedules a tool refresh; it is not dropped or skipped. A stateless HTTP server that declares `tools.listChanged`, `prompts.listChanged`, or `resources.listChanged` is consumed on `subscriptions/listen`, including an SSE URL pinned to `protocol_generation: stateless`. Downstream `listen stream opened` is an INFO line with `server` and `attempt`, written when the acknowledgement arrives. `listen stream reconnecting` is INFO with the same fields before a later attempt. A second consecutive failure to acknowledge is WARN `listen stream reconnect failed`. Reconnect waits 1 second, then doubles, capped at 30 seconds, and resets to 1 second after an acknowledged stream. While that stream is down, `subscriptionStream` is `closed`. A schema-pin block does not open a stream, so the field stays `closed`. Handshake-generation HTTP and SSE POST streams answer server requests the same way stdio does. A stateless server request is logged as `server request skipped` and is not answered. Unsolicited requests on the GET listener stream, including keepalive pings, are still unhandled. Params are not logged.

### Container fails to start

**Symptoms:**

Container is created but immediately stops or shows `error` status in `gridctl status`.

**Causes:**

- Missing required environment variables
- Insufficient disk space
- The container's entrypoint crashes on startup

**Resolution:**

1. Check container logs:
   ```bash
   docker logs "${CONTAINER:?Set the container name or ID}"
   ```

2. Verify environment variables in your `stack.yaml`:
   ```yaml
   mcp-servers:
     - name: my-server
       image: my-image:latest
       env:
         REQUIRED_VAR: "value"
   ```

3. Check available disk space:
   ```bash
   df -h
   docker system df
   ```

---

## MCP Connections

### Protocol generation mismatch

**Symptoms:**

```
server negotiated protocol version "...", which this gridctl supports in neither the handshake nor the stateless generation
protocol_generation is pinned to stateless but the server did not answer server/discover as a stateless-era peer
```

**Causes:**

- The server speaks only a protocol revision gridctl does not support
- A `protocol_generation:` pin in stack.yaml disagrees with what the server actually speaks
- A redeployed server changed generations and the pin was never updated
- A legacy server answers the `server/discover` probe with an auth challenge or a 5xx; the gateway rejects registration rather than guessing at the generation (pin `protocol_generation: handshake` for such servers)

**Resolution:**

1. Inspect per-server negotiated generations:
   ```bash
   gridctl doctor
   gridctl status --json
   ```
2. Remove any `protocol_generation:` pin so the gateway auto-negotiates (probe `server/discover`, fall back to `initialize`).
3. If a lax server misbehaves under the probe, pin it explicitly:
   ```yaml
   mcp-servers:
     - name: quirky
       url: https://example.com/mcp
       protocol_generation: handshake
   ```

The gateway serves both generations concurrently and bridges mixed fleets; a mixed-generation stack is normal and reported by `gridctl doctor`, not an error. The one deliberate gap is cross-generation MRTR: a handshake-era client calling a stateless-era tool that needs additional input receives a clear error instead of an interim result.

### A server behaves differently through the gateway

`gridctl doctor` prints one `info` row, `mcp.not_carried`, for each running server that does not get a known protocol feature through the gateway. The row names the stack, the server, and the entries. `-q` hides the row with every other `info` row. `--json` adds `not_carried` when any server has entries, and omits it otherwise. Each element is `stack`, `server`, and `items`. An older daemon that omits the field produces no row. `gridctl status --json` includes the same items as `notCarried` on `mcp_servers` and does not print a human line. The list covers known gaps and is not exhaustive. A server with no row is not a claim that the gateway carries everything that server declared. The changes the gateway makes on purpose, and the known gaps in that relay, are in [What the gateway changes on purpose](#what-the-gateway-changes-on-purpose).

`skills` means the server declared `io.modelcontextprotocol/skills`. The gateway serves skills from its own registry. It does not relay that server's declaration or that server's skill documents.

`instructions` means the server sent a non-empty instructions string. The gateway writes its own instructions from the stack and does not copy the downstream text. Status records only that the string was sent, never the text.

`resources_subscribe` means the server declared `resources.subscribe`. The gateway never advertises that capability and has no `resources/subscribe` handler. `resources/subscribe` returns method-not-found (`-32601`) through the gateway. Resource list-changed is not an entry: the gateway advertises `resources.listChanged` on the stateless generation.

`tasks` means the server declared `io.modelcontextprotocol/tasks` and the stripped list below does not already name Tasks. The row says `task status notifications (not relayed on subscriptions/listen)`: the gateway relays task creation and the task methods, but it does not relay task status notifications on `subscriptions/listen`, so a client has to poll with `tasks/get`. If the stripped list names Tasks, that stripped entry replaces this one. A server never shows both. See [Tasks through the gateway](#tasks-through-the-gateway) and [POST /mcp](api-reference.md#post-mcp).

`extension` means the server declared an extension other than Tasks, skills, and the UI extension (`io.modelcontextprotocol/ui`). Those other extensions are not relayed. The UI extension is left off this list because the gateway has a carry path for it (`protocol_extensions`); the list does not say whether that path carried it. An identifier is printed only when it is one to 128 characters of ASCII letters, digits, `.`, `_`, `/`, and `-`. Anything else is `extension (unprintable identifier)`, and the identifier is not printed. At most eight extension entries are listed, then a count of the rest (`N more extensions`). That cap is for extension entries only.

`server_requests` means the server's generation is handshake. The gateway does not relay server-initiated requests on that generation. Elicitation, sampling, and roots from the server are not forwarded to the client. A stateless server does not get this entry: that generation relays the client's elicitation, sampling, and roots declarations, and additional input travels inside the tool result.

`progress` appears on both handshake and stateless servers. The row reads `progress notifications (token withheld, notifications not relayed)`. The gateway removes the client's `progressToken` from request `_meta` on every downstream request, so the server sees no token and sends no progress. The gateway does not relay progress notifications on either generation. If your client relies on progress to extend a request timeout, set a longer timeout when calling through the gateway.

`stripped` means the gateway withheld a client capability from this server. A name is printed only under the same character rules. A name outside that pattern, including the strip store's `(invalid name)`, is not printed; the label is `stripped (unprintable name)`. The gateway's own `(more)` overflow becomes `more stripped capabilities` rather than the raw token. The strip store already keeps at most 32 names, so this list does not apply the eight-entry cap. When the list names Tasks, that stripped entry replaces the static `tasks` entry.

File uploads are not implemented. A server that declares that extension shows as an `extension` entry. There is no separate file-uploads row.

The cross-generation MRTR gap is described at the end of [Protocol generation mismatch](#protocol-generation-mismatch): a handshake-era client calling a stateless-era tool that needs additional input receives a clear error instead of an interim result.

### Tasks through the gateway

The gateway carries the Tasks extension (`io.modelcontextprotocol/tasks`) for one server per caller. A stateless client is offered Tasks in `server/discover`, and its Tasks declaration reaches a server, only when the client can see exactly one server that declares Tasks and that server has one replica. The server's `CreateTaskResult` comes back unchanged, and `tasks/get`, `tasks/update`, and `tasks/cancel` go to the same server. Every other stateless downstream request has Tasks removed from the client capabilities, and status lists `extensions/io.modelcontextprotocol/tasks` as stripped for that server.

A caller may not be offered Tasks for these reasons:

- A client profile or group hides the Tasks server from that caller.
- The caller can see two or more servers that declare Tasks. A bare task handle cannot be routed without gateway-side task state, which gridctl does not keep, so neither server receives the declaration. The task methods fail with `-32602` that names the cause.
- The Tasks server has more than one replica. A task created on one replica could be polled on another. The task methods still route to that server, without the declaration, and a compliant server refuses them with `-32021`. See [Scaling](scaling.md).
- The server is held for schema-pin approval. A held server is hidden, so a task created before the hold cannot be polled through the gateway until the server is approved.
- The client uses the handshake generation, or the call runs inside code mode. Neither can poll a task.

A `tools/call` that returns a task the gateway did not negotiate for that caller becomes an `isError` result. Its text says the server started a task this caller cannot poll through the gateway and that the operation may still be running. The gateway does not cancel the task and keeps no record of it, so check the server before retrying a tool that is not idempotent. The run record for that call is `transport_error` with completion `unknown`.

A result retrieved through `tasks/get` is relayed as the server sent it. It is not truncated, converted, metered, or recorded as a run. Task status notifications on `subscriptions/listen` are not relayed.

### What the gateway changes on purpose

The table lists deliberate changes to requests and responses. The G05 note below explains a compatibility limit on tool errors. Row IDs match the differential suite. See [POST /mcp](api-reference.md#post-mcp) for the tool-name, title, and list-cache rules.

| ID | What changes | When |
|---|---|---|
| R01 | Tool and prompt names are prefixed `server__name`, and the name is rewritten back on the downstream request. On `tools/list`, each description is wrapped with the server name and the prefixed tool name, and `title` becomes the prefixed name when the server sent no title or a title equal to the bare tool name | `tools/list`, `tools/call`, `prompts/list`, `prompts/get`, unless a group rename replaces the name |
| R02 | An MRTR `requestState` is wrapped in a routing envelope on the way up and unwrapped on the way down | stateless client and stateless server, interim results and retries |
| R03 | `instructions` is the gateway's own text, not the server's | `initialize`, `server/discover` |
| R04 | A handshake server's result gains `resultType: complete` for a stateless client. `prompts/get` and `resources/read` also gain `ttlMs: 0` and `cacheScope: private` | stateless client, handshake server |
| R05 | List cache metadata is aggregated across the fleet rather than copied from one server. A group, deferred mode, or code mode forces `cacheScope` to `private`. The handshake edge drops `ttlMs`, `cacheScope`, and `resultType` | list results, `server/discover` |
| R06 | A group rename replaces the exposed name, patches the quoted name in the routing wrapper, and retitles a synthesized title to the alias. A description override replaces the description | group endpoints |
| R07 | Deferred mode replaces the tool list with `search_tools` and `call_tool`. Code mode replaces it with `search` and `execute` | that mode is on |
| R08 | A text block whose text is JSON is converted to the configured output format | `output_format` is set, and is not `json` or `text` |
| R09 | A client capability the gateway cannot carry is removed on the downstream request. Tasks is removed unless the target is the caller's single visible, single-replica Tasks server | stateless downstream requests |
| R10 | Text above the result limit (64 KB by default) is cut to a prefix plus a truncation marker. Oversized `structuredContent` is dropped and a text notice is added | every `tools/call` |
| R11 | `serverInfo`, the capability object, `protocolVersion`, and `supportedVersions` are the gateway's. A group endpoint suffixes the name | `initialize`, `server/discover` |
| R12 | An unknown tool is a `-32602` error on the stateless edge and an `isError` result on the handshake edge | a name that routes nowhere |
| R13 | A handshake client receives an `isError` result instead of a result whose `resultType` is neither absent nor `complete` (`input_required`, a task, or an unknown type) | handshake client, stateless server |
| R14 | The gateway withholds `progressToken` and removes the client's values for six request `_meta` keys before writing its own: `io.modelcontextprotocol/protocolVersion`, `io.modelcontextprotocol/clientInfo`, `io.modelcontextprotocol/clientCapabilities`, `traceparent`, `tracestate`, and `baggage`. All seven names match case-insensitively, the way a Go server binds them. A stateless server then receives the gateway's protocol version, `clientInfo` (`gridctl-gateway`), and the filtered client capabilities; a handshake server receives none of the three. For the trace keys the gateway writes its own, and only when a sampled span is present. On `tools/call` that span continues the client's trace, including its `tracestate` and baggage, when the client sent a valid `traceparent`. Every other client `_meta` key reaches the server unchanged | every relayed method with client params (`tools/call`, `prompts/get`, `resources/read`, and the task methods), both generations |
| R15 | A `tools/call` with no `arguments` reaches the server as `arguments: {}` | every `tools/call` |

Truncation (R10), output conversion (R08), the MRTR envelope (R02), and the synthesized `resultType` (R04) are key-level rewrites of the server's `tools/call` result. Each replaces only the top-level keys it changed, so keys the gateway does not model, and the number and string literals inside them, reach the client unchanged. A result with a duplicate top-level key, a top-level key that differs from a modeled key only by case (including a non-ASCII case fold), or a duplicate key inside a content block is not relayed as sent. It is re-encoded from the gateway's decoded view, which drops keys the gateway does not model and rounds an integer above 2^53 inside the result `_meta`. On the MCP edges, rounding occurs only in that fallback. `POST /api/tools/call` and `gridctl call` always return the decoded view, which omits top-level keys the gateway does not model and rounds an integer above 2^53 inside the result `_meta`.

`tools/call` arguments reach the server with their number literals as written, including an integer above 2^53, `1.0`, and a literal outside the `float64` range such as `1e400`. Key order and duplicate keys inside `arguments` are not preserved: the arguments object is re-encoded with sorted keys, and a duplicated key keeps its last value.

G05 is a compatibility limit in 1.x. On both MCP generations, gridctl turns a downstream JSON-RPC `error` on `tools/call` into a `result` with boolean `isError: true`. Check that flag rather than parsing the text. The original error code and `data` are unavailable as structured error fields. For example, a client cannot use the [2025-11-25 URL elicitation error](https://modelcontextprotocol.io/specification/2025-11-25/client/elicitation#error-handling) (`-32042`) to start recovery through this path.

The flag alone does not tell you whether the tool ran. Check the downstream state before retrying an operation with side effects. A tool can also return `isError: true` directly. Gateway errors can still arrive as JSON-RPC errors, such as `-32602` for an unknown tool on the stateless endpoint. `prompts/get` and `resources/read` relay downstream error codes, messages, and data.

The suite does not compare key order, whitespace, or the JSON-RPC `id` and `jsonrpc` members. It does not compare HTTP headers. It does not cover stdio, process, or SSE downstream transports, notifications and streams (including progress), `resources/templates/list`, `completion/complete`, `ping`, `logging/setLevel`, or REST and CLI calls. It does not compare a `tools/call` result above the 16 MiB relay limit: such a result becomes an `isError` result that names the limit. No part of the result is relayed. On HTTP and SSE, the refusal includes the result size only if the result and its framing fit within 16 MiB plus 64 KiB. It does not compare the refusal of a task result the gateway did not negotiate; unit tests cover that. The fixture is a stand-in. A third-party server and a real host through the gateway are manual checks.

### Downstream response too large

For container stdio and local processes, `downstream stdout line exceeds 1048576 bytes including LF` means the server exceeded the 1 MiB line limit. Look for `downstream stdout scan failed` with `category=line_too_long` in the gateway logs. Reduce the page size or have the server return fewer fields so the JSON-RPC envelope and newline also fit.

The reader stops, pending calls fail, and the gateway refuses further writes on that connection. A tool may already have run. Check for side effects before retrying; the gateway does not replay calls. After a failed health check, the monitor can reconnect an eligible server subject to backoff. Check `gridctl status` for recovery before sending another call.

An MCP tool error beginning with `Error calling tool:` and naming the `16842752-byte limit` means the gateway stopped reading a JSON response or a single SSE event. The same limit applies during registration and probing. On `subscriptions/listen`, look for `listen event too large` in the gateway logs. The gateway reconnects, but the warning can recur if the server sends the same oversized event.

Reduce the page size or request fewer fields where the server supports it. Keep the whole tool result within 16 MiB and allow room for framing under the [message limit](api-reference.md#downstream-response-limits). Compression and `gateway.maxToolResultBytes` cannot raise either limit. If `gridctl call` reports `downstream transport error`, check whether the tool already ran before repeating a call with side effects.

### Timeout waiting for MCP server

**Symptoms:**

```
timeout waiting for MCP server
timeout waiting for response from container
```

**Causes:**

- The MCP server inside the container is slow to initialize
- The server crashed after starting
- Network misconfiguration preventing the gateway from reaching the container

**Resolution:**

1. Check if the container is running:
   ```bash
   gridctl status
   ```

2. Check container logs for startup errors:
   ```bash
   docker logs "${CONTAINER:?Set the container name or ID}"
   ```

3. Verify the server's port matches the `port` field in `stack.yaml`.

4. For stdio transport servers, ensure the container's entrypoint writes valid JSON-RPC to stdout.

### Connection lost

**Symptoms:**

An in-flight tool call fails with `connection lost` after working initially. If every replica in a static set is unhealthy, calls fail with `server <name>: no healthy replicas`.

For container stdio and local processes, closing stdout can cause `connection lost` even if the server still accepts input. An unexpected read error instead reports `downstream stdout read failed; reconnect`. Check the gateway logs for `downstream stdout scan failed` with `category=read_failed`. For `line_too_long`, see [Downstream response too large](#downstream-response-too-large). Once the reader stops, further calls on that connection fail without a write. Check whether pending calls ran before retrying.

**Causes:**

- The container was killed (OOMKilled, manual stop)
- The container process crashed
- Docker/Podman daemon restarted

**Resolution:**

1. Check gridctl before the runtime. `gridctl status --json` includes `lastError` and `replicas[].exit` (`code`, `oomKilled`, `finishedAt`, `status`) when a stopped container was inspected, plus `stderrTail` on the unhealthy server. It also includes `restartPolicy` for a managed stdio container that is not autoscaled, plus `containerRestarts` and `restartExhausted` when those are set. An autoscaled server omits `restartPolicy`. The Logs source filter and `GET /api/mcp-servers/{name}/logs` show WARN `server stderr` captured while the gateway was attached. The Stack node shows amber `restarting` with the attempt count and next retry while backoff is running, and red `error` once `restartExhausted` is set. See [Container exits immediately](#container-exits-immediately) for the exit annotation and debug peer lines.
2. If the container still exists, confirm it with the runtime:
   ```bash
   docker ps -a | grep gridctl
   ```
3. If OOMKilled, increase the container's memory limit.
4. Wait one health-check cycle (30 seconds by default). For a managed stdio container that is not autoscaled, the monitor starts the stopped container, re-attaches, and runs `initialize` again, with the same exponential backoff as a reconnect. Container HTTP/SSE servers are not started by this path. `restart: always` (the default) does this for any non-running container, including one stopped with `docker stop` or `podman stop`, and keeps doing it once per health interval if the process exits after every handshake. `restart: no`, a clean exit under `on-failure`, a spent `on-failure:N` budget, or a container the runtime reports as missing stops that loop and sets `restartExhausted`. Re-apply to recreate a removed container. If the server needs a manual kick and the container still exists, restart just that server:
   ```bash
   curl -X POST "http://localhost:8180/api/mcp-servers/${SERVER:?Set the server name}/restart"
   ```
   (`gridctl reload` applies resolved stack changes; it does not force a connection restart. A rotated stored gateway token can require a gateway restart even when the file text is unchanged.)

### Server was not running when gridctl started

**Symptoms:**

`gridctl status` shows a server as failed with `ready timeout after 30s`, and its tools are missing from the gateway, even though the server is running now. Typical with external URL servers started by hand after `gridctl apply`, or after a reboot where gridctl came up before its backends.

**Causes:**

The server was unreachable during gridctl's registration attempt. Registration is retried automatically: the failed server enters a retry loop driven by the health monitor, with exponential backoff capped at 30 seconds, and the status message shows when the next attempt is due (`retrying in 8s`).

**Resolution:**

1. Start the backend server. The gateway registers it automatically within one retry cycle; no gridctl restart and no config change is needed.
2. To force an attempt immediately, use the Restart button in the web UI or:
   ```bash
   curl -X POST "http://localhost:8180/api/mcp-servers/${SERVER:?Set the server name}/restart"
   ```
3. The registration loop stops on an unresolved authorization challenge or a missing grant. For a broker-managed server, see [Downstream OAuth](#downstream-oauth). For a raw 401 from a server with no `auth:` block, add `auth: {type: oauth}` or the correct static credentials to that server in stack.yaml. The loop also stops on configuration errors (fix stack.yaml and reload) and for container HTTP/SSE servers whose container was removed after the readiness timeout (reload after a config change or re-apply).

### OAuth server stays unregistered after login

On v1.0.0-rc.3 through v1.0.0-rc.9, a hot reload of a stack with no `${secret:}` references does not publish the reloaded stack to the post-login hook. After login, an OAuth server added by reload stays unregistered, a server whose `url` or `auth` block was edited by reload is registered again from its pre-reload definition, and a server that was disabled at startup and enabled by reload stays unregistered. Restart the daemon with `gridctl destroy` then `gridctl apply`, or upgrade to v1.0.0-rc.10 or later, which registers the reloaded server after login. See [Downstream OAuth](#downstream-oauth).

### Client shows "gridctl-gateway" instead of my config entry name

**Symptoms:**

The tool list in VS Code / GitHub Copilot labels a gridctl connection `gridctl-gateway` even though the entry in the client's config file has a different name (for example `gridctl-local`). With several gridctl entries linked, all of them show the same label.

**Causes:**

The entry key written by `gridctl link --name` / `--group` is a client-local alias and never reaches the gateway. Some clients instead display the identity the gateway reports in its MCP `initialize` response (`serverInfo.name`), which defaults to `gridctl-gateway` for every gridctl endpoint.

**Resolution:**

1. Set a distinct announced name per gateway in `stack.yaml`:
   ```yaml
   gateway:
     name: acme-stack
   ```

2. Group endpoints (`/groups/<name>/mcp`) automatically announce a suffixed identity such as `acme-stack/<group>`, so linked groups are distinguishable without configuration.

3. Stop the gateway process and start it again with `gridctl apply` and the original startup options; connected clients pick up the new name on their next initialize. Applying while the daemon is still running is not a process restart. See [gateway restart recovery](#gateway-security-requires-a-restart).

---

## Secret provider exited

`apply` or `reload` prints `secret <provider>/<path>: provider exited <n>` when the declared command exits nonzero. The message does not include stdout or stderr.

**Resolution:**

1. Run the provider command by hand with the same environment the gateway has. A daemonized gateway inherits the launching shell. A supervised gateway has the unit allowlist and needs `token_file` for 1Password. `token_file` `~/` expands against the user home directory, not `GRIDCTL_HOME`.
2. Confirm `secrets.providers` names the provider and that an `exec` command contains `{{path}}`. The command is not resolved against the stack file directory.
3. Fix the provider, then run `gridctl reload` or wait one health interval (default 30 seconds). The failed server starts without a daemon restart.

Other failures use the same `secret <provider>/<path>: <category>` shape. The categories are listed under [Providers](config-schema.md#providers).

---

## Removed `a2a` server

A stack that still declares `a2a:` fails `gridctl validate`, `gridctl apply`, export, and reload with `the experimental A2A adapter was removed in v1.0.0-rc.11; remove this server`. Remove the server. `experimental.a2a` warns, and `GRIDCTL_EXPERIMENTAL_A2A` is ignored. See [Removed: `a2a`](config-schema.md#removed-a2a).

## Hot Reload

### Network configuration changed

**Symptoms:**

```
network configuration changed - full restart required (run gridctl destroy && gridctl apply)
```

**Causes:**

Network changes cannot be applied via hot reload because containers must be recreated with new network settings.

**Resolution:**

Perform a full restart (`destroy` takes the stack file or the name shown in `gridctl status`):

```bash
gridctl destroy stack.yaml
gridctl apply stack.yaml
```

### Partial reload failure

**Symptoms:**

Some servers reload successfully while others fail. The reload result shows errors for specific servers.

**Causes:**

- One server's image pull failed
- Port conflict on a new server
- Invalid configuration for the changed server

**Resolution:**

1. If the failure was transient (the backend was briefly unreachable), no action is needed: failed registrations are retried automatically by the health monitor and the server joins once it is reachable.
2. If source preparation or an image build failed without an execution transition, resolve the cause and run `gridctl reload` again. The failed declaration remains pending, so an unchanged file is retried while the old workload stays active. An accepted execution transition instead retires old workloads before preparation; follow [execution recovery](#mcp-execution-admission).
3. For other configuration problems, fix the server's configuration in `stack.yaml` and run `gridctl reload`.
4. Servers that reloaded successfully are unaffected.

---

## Stack Export

### Export rejects a sensitive field

**Symptoms:**

```text
Error: export: gateway.auth.token: recognized sensitive field contains an inline literal; use an authored variable reference
```

Or an error names a `sensitive default/replacement operand`. The CLI exits `1` without a document; the REST endpoint returns HTTP 500, and the web Export YAML action shows the failure without downloading a file.

**Resolution:**

Store the value separately (for example, `gridctl var set GATEWAY_TOKEN` prompts for hidden input), then edit the reported source field to use `${var:GATEWAY_TOKEN}` without a literal fallback. Recipients must supply their own value. Export never creates a variable or edits the source for you. Environment errors and header-value errors use zero-based indexes into alphabetically sorted keys, such as `mcp-servers[0].env[1]` or `mcp-servers[0].headers[0]`, rather than printing potentially sensitive names or values. Every header value is treated as sensitive, not only credential-looking names.

The rule recognizes sensitive fields and environment-key spellings, not proven secrets; it can reject nonsecret literals under sensitive-looking keys. Unlocking the store does not fix this error, because export never reads variable values. Review unclassified literals and mixed reference/literal strings before sharing, and do not use raw spec/editor content as a sanitized substitute. See [export semantics](cli-reference.md#export-semantics).

### Export refuses an output destination or inherited path

Choose a different `-o` directory if output would overwrite the stack or any parsed ancestor, including a symlink or hard-link alias. Do not redirect stdout onto the source: shell redirection bypasses those destination checks and can truncate it before export starts. If an inherited path cannot retain its anchor, declare that workload in the child stack with an appropriate path instead. Review anchored absolute paths and preserve or adjust child-relative paths before applying the export elsewhere.

If a filesystem write fails, the error lists already-written artifacts and the attempted file that may be incomplete. Check those files before retrying; directory export is not a multi-file transaction.

---

## Variables (vault)

### Vault is locked

**Symptoms:**

`gridctl apply`, `gridctl plan` against a running daemon, `gridctl reload`, or `GET /api/stack/plan` fails with:

```
variable store is locked; could not resolve: MY_TOKEN
  To fix: set GRIDCTL_VAULT_PASSPHRASE, or point GRIDCTL_VAULT_PASSPHRASE_FILE at a passphrase file you own
  Diagnose: gridctl var explain <KEY>
```

When `gridctl apply` has no terminal on stdin, it adds one line:

```
  Or run gridctl apply in a terminal to be prompted
```

A `var` subcommand run without a terminal, without either passphrase variable, and with no running gateway that holds the store unlocked fails with:

```
vault is locked. Set GRIDCTL_VAULT_PASSPHRASE or GRIDCTL_VAULT_PASSPHRASE_FILE, start the stack with gridctl apply, or run this command in a terminal to be prompted
```

Commands outside the `var` family that read the store (`gridctl skill`, `gridctl import`, and `gridctl add`) do not use a running gateway and keep the shorter `vault is locked. Set GRIDCTL_VAULT_PASSPHRASE, or run this command in a terminal to be prompted`.

Or via the API:

```json
{"error": "vault is locked"}
```

A store reference that is also set in the environment loads from the environment while the store is locked, and the daemon logs `variable resolved from the environment because the variable store is locked`. A stack with `secrets.sets` logs `secrets.sets injected nothing because the variable store is locked`.

**Resolution:**

An encrypted store loads locked in every new process. Do not run `gridctl var set` for a key that is already stored; that overwrites it. Give the process that loads the stack the passphrase instead.

Run `gridctl apply` in a terminal. When the stack references the store and neither passphrase variable is set, it prompts once (`Variable store is locked. Passphrase: `), hands the passphrase to the daemon over a stdin pipe, and the daemon keeps the store unlocked for its life. `GET /api/var/status` on that daemon reports `"unlock_source": "stdin"`. ctrl-C at the prompt prints `passphrase entry cancelled` and leaves the terminal as it was.

A wrapper or script can pipe the passphrase instead with `--passphrase-stdin` on `apply` or `serve`:

```bash
printf '%s\n' "$PASS" | gridctl apply stack.yaml --passphrase-stdin
```

If the line never arrives, the command exits with `no passphrase arrived on stdin within 10s`; on a terminal it refuses with `--passphrase-stdin requires piped input`.

For unattended `gridctl apply` and `gridctl serve`, set the passphrase in the environment:

```bash
export GRIDCTL_VAULT_PASSPHRASE="your-passphrase"
```

Or keep it in a file you own and point `GRIDCTL_VAULT_PASSPHRASE_FILE` at it:

```bash
umask 077
printf '%s\n' 'your passphrase' > ~/.gridctl-passphrase
export GRIDCTL_VAULT_PASSPHRASE_FILE=~/.gridctl-passphrase
```

The file rules are the same as for the service (see below). The other option is a plaintext store, which leaves values readable on disk.

The `var` subcommands (`var list`, `var get`, and the rest) read `GRIDCTL_VAULT_PASSPHRASE`, then `GRIDCTL_VAULT_PASSPHRASE_FILE`, then use a running gateway for this home that holds the store unlocked, then prompt in a terminal. After `gridctl apply` has unlocked a daemon, `var set`, `get`, `list`, `delete`, `import`, `export`, `sets`, `run`, and `scan` work through that daemon with no passphrase; run with `--log-level debug` to see which gateway was used. A gateway that is unreachable, answers 401 (an OAuth-mode gateway without `GRIDCTL_GATEWAY_TOKEN`), or reports the store locked is skipped. Any other gateway failure fails the command as `gateway <name>: <status> <message>` instead of prompting; fix or stop that gateway, or set `GRIDCTL_VAULT_PASSPHRASE`, which is always tried first.

`gridctl var unlock` verifies the passphrase against the local store and then unlocks the store in every running gateway for this home, printing one line per gateway (`unlocked`, `already unlocked`, or `failed: <reason>`). Nothing is written to disk. With no gateway running it prints `No running gateway. Passphrase verified; gridctl apply will prompt for it when a stack needs the store.`, and nothing stays unlocked. `gridctl status` shows each gateway's state in the VARS column (`unlocked (cli)` after `var unlock`), and `gridctl doctor` lists which gateways hold the store unlocked. An OAuth-mode gateway that refuses the CLI reports `failed: unauthorized; set GRIDCTL_GATEWAY_TOKEN`; set that variable to a token from the issuer and run it again.

To end the session without stopping the stack, run `gridctl var lock` on the encrypted store, or use the Lock action in the web UI. The UI asks for confirmation unless the store was unlocked through the API. Each running gateway drops the passphrase and variables from memory (`POST /api/var/relock`); the file is not rewritten and no passphrase is asked for. `gridctl var lock` no longer re-encrypts an encrypted store; use `gridctl var change-passphrase` to rotate the passphrase.

Unlocking from the web UI lasts for the daemon's lifetime. A restarted daemon loads the store locked unless its environment carries `GRIDCTL_VAULT_PASSPHRASE` or `GRIDCTL_VAULT_PASSPHRASE_FILE`.

`gridctl upgrade --restart` keeps an unlocked daemon unlocked: with neither variable set it prompts once on a terminal before stopping anything. Without a terminal, or when the target binary predates `--passphrase-stdin` (a rollback, for example), it prints `Not restarted: <name> (...)`, leaves that daemon running, and exits 1. Set `GRIDCTL_VAULT_PASSPHRASE_FILE` to restart it unattended.

A user service does not inherit either variable. Point install at a file you own with `--passphrase-file`. See [Store is locked when the service starts](#store-is-locked-when-the-service-starts).

### Wrong passphrase

**Symptoms:**

```
wrong passphrase or corrupted vault
```

**Causes:**

- Incorrect passphrase entered
- The store file was corrupted (rare - disk error or interrupted write)

**Resolution:**

1. Try the correct passphrase. The store uses Argon2id key derivation - there is no way to recover a forgotten passphrase.

2. If the store file is corrupted, check for a backup:
   ```bash
   ls -la ~/.gridctl/vault/
   ```

3. If recovery fails, stop gateways using this store. Move the vault directory to a private backup location before recreating variables. The first `gridctl var set` creates a new store. Repeat for each key using the original values from your source of record.

   If more than the vault is wedged, prefer `gridctl reset` over hand-run
   `rm -rf`: it removes only what gridctl created (projections, wiring
   entries, containers), writes a backup first, and is safe to re-run.

---

## Podman-Specific Issues

### Rootless networking

**Symptoms:**

Containers cannot resolve each other by name in rootless Podman mode (DNS resolution fails, `nslookup` exits non-zero).

**Causes:**

On Linux, rootless Podman inter-container DNS requires `netavark` (the network backend) and `aardvark-dns` (the DNS resolver). These are separate from `pasta`/`slirp4netns`, which are egress transports used only for container-to-internet traffic, not container-to-container communication. A Podman machine does not use this host check. gridctl does not warn about missing host netavark or aardvark-dns for a machine.

gridctl automatically creates named netavark bridge networks (`gridctl apply` calls `EnsureNetwork` before starting containers). On Linux, if `netavark` or `aardvark-dns` is missing on the host, container name resolution will fail even though containers start successfully.

**Resolution:**

Install netavark and aardvark-dns:

```bash
# Fedora/RHEL
sudo dnf install netavark aardvark-dns

# Debian/Ubuntu
sudo apt install netavark aardvark-dns
```

Then verify Podman is using the netavark backend:

```bash
podman info --format 'network_backend={{.Host.NetworkBackend}}'
# Expected: network_backend=netavark
```

If the backend shows `cni`, configure Podman to use netavark by editing `/etc/containers/containers.conf`:

```ini
[network]
network_backend = "netavark"
```

> **Note:** `pasta` and `slirp4netns` provide container-to-host (egress) connectivity only. Inter-container networking uses netavark bridge networks - these are separate concerns.

### SELinux volume mount errors

**Symptoms:**

```
Permission denied
```

when a container tries to read mounted volumes on SELinux-enabled systems.

**Causes:**

SELinux labels on mounted files prevent container access.

**Resolution:**

gridctl auto-detects SELinux and appends the `:Z` label to volume mounts. If you still see errors:

1. Check SELinux status:
   ```bash
   getenforce
   ```

2. Verify the file context:
   ```bash
   ls -Z /path/to/mounted/file
   ```

3. If needed, relabel manually:
   ```bash
   chcon -Rt svirt_sandbox_file_t /path/to/mounted/dir
   ```

### Host alias differences

Podman uses `host.containers.internal` (Podman 4.7+) instead of Docker's `host.docker.internal`. gridctl handles this automatically for connected workloads. Hardened `execution.network: none` deliberately omits gridctl's host alias and network attachment. If a connected workload cannot reach the gateway, ensure you are on Podman 4.7 or later:

```bash
podman --version
```

---

## Web UI

### UI not loading

**Symptoms:**

Browser shows a blank page or connection refused when accessing the gateway URL.

**Resolution:**

1. Verify the gateway is running:
   ```bash
   gridctl status
   ```

2. Check that you're using the correct port (default: 8180):
   ```
   http://localhost:8180
   ```

3. The web UI requires a modern browser - Chrome, Firefox, Safari, or Edge - and a window at least 480 px wide.

### Window too narrow

**Symptoms:**

The workspace area shows "Window too narrow" and a "Continue anyway" button. The header and status bar are still visible.

**Cause:**

The browser window is narrower than 480 px, the minimum width the web UI supports. Browser zoom counts: a 720 px window at 200% zoom is 360 px wide to the page.

**Resolution:**

1. Widen the window, or reduce the browser zoom. The message goes away on its own once the window is 480 px or wider.
2. Click "Continue anyway" to use the workspace at the current width. Some layouts may be cramped or need horizontal scrolling. The message stays hidden until you reload the page.

### A workspace says a feature is unavailable

**Symptoms:**

Pins, the Library skills list, Tools, Variables, Connections, Stack, Metrics, run history, Traces, or Logs shows a title ending in "unavailable" and a Retry control. Every one of them except Connections may instead show a banner above data that is already on screen. This is not a blank page, and it is not the authentication prompt.

The Library skills list says "Skills unavailable" on a failed first load. The Library Agents, Hooks, Packs, Context, and Proposals segments and a pack detail use the same failed state ("Agents unavailable", "Pack unavailable", "Global context unavailable", and so on), and so does the context pin review ("Pin record unavailable"). A skill's file tree, the Global Context fragment rail, a proposal detail, and the Create new wizard's variable picker show the error with Retry inline: in place of the list when nothing is loaded, or above content that is already on screen.

The detached Library window shows "Library unavailable" when its first load fails, and a banner above the loaded skills when a later refresh fails. The detached inspector shows "Gateway unavailable" when it cannot load status. A node that is not in the running stack is a different state: the inspector reads `Node "<name>" not found` and asks you to choose another node.

The detached inspector, Library, Logs, Metrics, and Traces windows also show a banner under the header when their own status check fails. It names the error (or reads "Gateway unavailable. Showing the last loaded data.") and the window keeps its data on screen. The banner is held back while the window already shows its own failure state, and while the credential prompt is open. The detached editor never shows it.

**Causes:**

The request for that workspace failed. `gridctl apply` restarts the daemon and is a common trigger. An unconfigured registry still shows "No skills registered", the same empty state as a registry with no skills. An unconfigured variable store still shows "Your variables home", the same empty state as a store with no variables. Pinning that is off still shows "No MCP servers pinned yet" on the MCP servers tab in Pins. A gateway reporting no clients shows "No clients available" with a Retry control, only after the health fetch succeeds. A machine with no detected clients instead shows the rail with the "Not detected on this machine" group expanded. None of those empty states is a failure. On the Library segments, the skill file tree, the fragment rail, the context pin review, and the variable picker, an empty message ("No supporting files", "No fragments yet", or "No pin record for <name>.") appears only after a successful load; before then the pane shows its loading line or the failure. The variable picker reads "Variables locked. Unlock them in the Variables workspace, then retry." when the variable store is locked. While the Connections health fetch is in flight, the pane says "Loading connections…". A failed fetch says "Connections unavailable" and keeps that title while Retry runs.

**Resolution:**

1. Use Retry on that workspace. Pins, the Library skills list, Tools, and Stack retry through the shell poller, which refreshes status and inventory. Variables, Connections, Metrics, run history, Traces, and Logs retry their own fetch. The detached logs window uses the same Retry as Logs. The detached Library window retries its own fetch. In the detached inspector, Retry and the header Refresh both fetch status and inventory again. Retry on a detached window's gateway banner runs one status check. The Library Agents, Hooks, Packs, Context, and Proposals segments, pack and proposal details, the skill file tree, the context pin review, and the variable picker also retry their own fetch. These load failures do not raise a toast.
2. If Retry fails the same way, confirm the gateway is running:
   ```bash
   gridctl status
   ```
3. Read the text under the title. On Pins, the Library skills list, Tools, and Stack, a connection failure says "Gateway connection unavailable". On Variables, Connections, and Logs, a connection failure says "Gateway connection failed. Check connectivity, TLS, and browser access policy." An HTTP failure on Variables and Connections says `API error: <status> <statusText>`. Logs says `Logs fetch failed: <status> <statusText>`. Run history shows "Run history unavailable" with the server's error message (or `API error: <status> <statusText>` when the response has none) whenever no rows are on screen, so a failed read is not an empty history. Stack adds "The gateway may have been shut down or restarted. It will reconnect automatically when available." when the shell has lost its connection. A credential rejection does not use this state on those workspaces. The Library segments, details, and dialogs listed above name it inline instead, for example "Load global context paused. Verify your gateway credential to resume."
4. A banner means the last refresh failed and the previous data is still on screen. On run history and Traces it stays up while Retry runs and clears when a load succeeds. On Traces the full "unavailable" state appears only when nothing has loaded yet; on run history it appears whenever no rows are on screen. An unsaved Tools whitelist edit stays mounted. On Logs, Stack, Metrics, and Traces the banner also shows "Last updated" with the time of the last successful load; the time does not count up. Log rows stay scrollable, expandable, and exportable. Stack greys out the graph but leaves it interactive, and the spec and Access Lens editors keep full color. Run history keeps its rows after a failed Refresh or Load older. When the failed load was for different filters, run history and Traces show the full state instead, so rows from other filters are never shown. Metrics shows the loading state, not the previous range's error, while a new time range loads. The MCP servers tab and Skills tab in Pins fail independently. Connections does not poll wiring. After clients have loaded, only the sessions axis changes until the next health refresh (a mount, a mutation, or Retry). If that refresh fails before any wiring rows have loaded, the Ownership badge and the Wiring summary say "unavailable", and the Wiring body reads "Wiring status could not be loaded." Retry keeps that text until the new result arrives.

### A workspace says "Reload needed"

**Symptoms:**

A workspace, dialog, or popout window shows the heading "Reload needed", the text "The web UI changed since this tab was loaded. Reload the page to continue.", and a Reload button.

**Causes:**

The gateway was upgraded or rebuilt while the tab was open, so the files this tab expects are no longer served. The tab reloads itself once when this happens. The page stays on "Reload needed" when that reload did not go through, for example because an unsaved editor's leave prompt was answered with Stay, or because the tab already reloaded for the same reason in the last 30 seconds.

**Resolution:**

1. Use the Reload button, or reload the page in the browser. Save or discard any unsaved edits first if the browser asks before leaving.
2. A tab that was still running a release before this fix shows the older "Something went wrong" page with a module URL such as `Failed to fetch dynamically imported module: http://localhost:8180/assets/<name>.js`, and its Try again button does not help. Reload the page in the browser once. Automatic recovery applies to upgrades after this release.

### Grouped MCP requests return 401

With `gateway.auth` configured, grouped endpoints now require the same credential as `/mcp` and `/api/`. Clients that previously reached `/groups/{name}/mcp` or `/groups/{name}/sse` without a credential must attach it to every request, including SSE negotiation, stream reconnection, and DELETE. Use `Authorization: Bearer <token>` for `type: bearer`, or the raw token in the configured header for `type: api_key` (default: `Authorization`). A session ID or replay ID does not replace the credential.

The UI shell and assets, `/health`, `/ready`, terminal CORS preflight, and the exact state-validated downstream OAuth callback remain accessible without the gateway token. A working health probe therefore does not prove that an MCP client's authentication is configured correctly. A valid token also does not override Host or MCP Origin rejection (HTTP 403); native clients may omit Origin.

Use HTTPS or an encrypted tunnel for remote connections. Do not troubleshoot by sending the credential over plain remote HTTP, disabling auth, or widening CORS. See [gateway authentication](config-schema.md#auth) for the route boundary and [the remote gateway example](../examples/gateways/gateway-remote.yaml) for transport guidance.

### Authentication prompt loop

**Symptoms:**

The UI keeps showing the authentication prompt after entering a valid token.

**Causes:**

- The credential or selected mode/header does not match the running gateway
- Saved security edits have not been activated by a gateway process restart
- Another window changed saved credentials, requiring verification in this window

**Resolution:**

1. Check the configured mode and header, and whether those settings have been activated by a restart. For example, this stack uses Bearer mode:
   ```yaml
   gateway:
     auth:
       type: bearer
       token: ${AUTH_TOKEN}
   ```

2. Enter the credential without a `Bearer ` prefix; the prompt adds it only in Bearer mode. For API-key mode, select API key and enter the configured Credential header (default: `Authorization`). Mode/header changes preserve your draft. Check variable availability in the gateway's startup environment without printing its value; changing another shell's environment does not change a running daemon.
3. If reload reports `restart_required`, follow [restart recovery](#gateway-security-requires-a-restart). The old credential remains active until restart. Repeated reloads and clearing browser storage cannot activate the saved credential.
4. Read the verification error before replacing credentials. HTTP 403, server errors, connection/TLS/CORS failures, malformed responses, and redirect refusal do not mean the gateway rejected the token. The prompt says so: a 403 ("Host header refused") names `gateway.allowed_hosts` and does not mention Origin, and a 5xx ("gateway error") says the failure is not a credential problem. A 401 ("rejected") is the credential mismatch. Open the final gateway URL directly if a proxy redirects requests. Do not put credentials in the URL.

Unsupported or corrupt saved metadata is not interpreted as a credential. Re-enter and verify; if the entry cannot be replaced safely, the visible window-only notice explains refresh and detached-window limits. Protected reads resume after verification, but saves and other mutations are not automatically repeated. See [browser credentials](config-schema.md#browser-credentials).

---

## Gateway OAuth

For `gateway.auth.type: oauth`, CLI commands need an issuer-minted token in `GRIDCTL_GATEWAY_TOKEN`. A marked 401 reports `set GRIDCTL_GATEWAY_TOKEN to a token issued by <issuer host>`. `status` keeps the gateway row and exits successfully with a warning; commands such as `call` and `runs` fail. A non-empty variable overrides saved credentials in every mode, including API-key mode, and always sends Bearer. Unset it when returning to state-recorded shared credentials.

In the browser, select Bearer and paste the token without the prefix. gridctl does not refresh it. A 401 `invalid_token` can mean expiry, wrong issuer or audience, rejected signature/type, or a missing identity claim. A 403 `insufficient_scope` means the token lacks a configured required scope; request a token with all required scopes rather than changing CORS. Inspect the `WWW-Authenticate` challenge to distinguish scope rejection from Host/Origin refusal.

A 503 `authorization server unavailable` without a challenge means verification infrastructure is unavailable. Check issuer discovery and JWKS reachability and the exact configured issuer. The daemon retries failed discovery with backoff capped at 60 seconds. Public resource metadata and health probes can still work during this failure.

OAuth issuer, audience, JWKS URL, required scopes, and identity claim are restart-only. Follow [restart recovery](#gateway-security-requires-a-restart) after changing them. A different principal cannot reuse an existing handshake session: POST, GET, and DELETE return 404 `session expired`; initialize a new session with the intended principal. See [OAuth configuration](config-schema.md#oauth-resource-server-mode) for issuer setup and limitations.

## Downstream OAuth

A successful login registers an enabled server, including one added, edited, or enabled by hot reload, with no daemon restart and no second reload. A login for a name with no enabled server in the applied stack logs `authorized server is not an enabled server in the applied stack; not registering` and does not register. On v1.0.0-rc.3 through v1.0.0-rc.9, see [OAuth server stays unregistered after login](#oauth-server-stays-unregistered-after-login).

### Authorization shows `authorized` but tools are unavailable

`gridctl auth status <name>` checks the stored grant. Use `gridctl status` to check registration and health. A server can reject an access token before it expires or even when it has no expiry.

- `HTTP 401: access token rejected; check server health and authorization`: check that the provider still allows access to this server. Gridctl [limits repeated refresh attempts](cli-reference.md#server-authorization-oauth). A later health check can succeed without a new login.
- `HTTP 403: access denied; check granted scopes and permissions`: compare the granted scopes with the server's requirements and check account permissions. Gridctl can use a different stored token but does not refresh or request more access in response to a 403.
- A token refresh error ending in `retry later` leaves the grant in place. Check the authorization server's availability and retry later.

If gridctl asks for authorization, run `gridctl auth login <name>`. Without a refresh token or usable replacement, one 401 makes the running gateway stop sending the rejected token. The stored token may still show `authorized` until it expires. A refresh rejected with `invalid_grant` or `invalid_client` also requires a new login.

### Redirect goes to localhost behind a proxy

**Symptoms:**

Authorize in the proxied web UI, or `gridctl auth login`, opens an authorize URL whose `redirect_uri` is `http://localhost:<port>/oauth/callback`. After consent the provider redirects the browser there. Off the daemon host that address is unreachable, the pending flow times out, and the server stays in `needs_auth`.

**Causes:**

`gateway.public_url` is unset, so the downstream OAuth callback stays on the loopback listener. A reload that changes `public_url` returns `restart_required`, applies nothing, and leaves the callback on the startup value until the daemon is restarted.

**Resolution:**

Set `gateway.public_url` to the absolute URL clients use to reach the gateway, including any path prefix. The redirect becomes `<public_url>/oauth/callback`. The proxy must strip that prefix before forwarding to the daemon. A non-loopback `http` value is accepted and logs one warning that the redirect is not TLS; providers may still refuse it. A pre-registered `client_id` must allow that redirect URI on the provider. Restart the daemon process after setting or changing `public_url`. A reload that changes `public_url` returns `restart_required`, applies nothing, and leaves the callback on the startup value until the daemon is restarted. Stop the process and start it again with the saved stack, as in [gateway restart recovery](#gateway-security-requires-a-restart). If the provider rejects a fresh registration for an issuer that already has a cached client, run `gridctl auth reset <name>` and log in again.

See [gateway configuration](config-schema.md#gateway).

### Login keeps failing after provider-side app rotation

**Symptoms:**

`gridctl auth login <name>` (or the UI's Authorize button) fails repeatedly for a server that used to authorize fine, often with an invalid-client or unauthorized-client error from the provider.

**Causes:**

- The provider rotated, deleted, or re-created the OAuth app that gridctl dynamically registered. gridctl still presents the cached client registration, which the provider no longer recognizes.

**Resolution:**

Reset the server's authorization state, which deletes both the stored grant and the cached client registration, then log in again:

```bash
gridctl auth reset "${SERVER:?Set the server name}"
gridctl auth login "$SERVER"
```

The next login re-discovers the authorization server and registers a fresh client. Plain `gridctl auth logout <name>` only removes the grant and keeps the (stale) client, so `reset` is the right tool here.

### Where OAuth tokens live, and what protects them

Tokens are stored encrypted at rest under `~/.gridctl/oauth/`, keyed by server URL so one login serves every connected client. The encryption key is a per-machine key stored adjacent to the ciphertext, not the passphrase-protected variable vault: it protects against casual file exposure (backups, copied home directories) but not against an attacker with code execution as your user, who could read the key just as gridctl does. Treat the directory's contents as credentials: keep it out of shared volumes and dotfile repositories, and use `gridctl auth logout` or `reset` to revoke and remove grants you no longer need.

---

## Pins and Poisoning Scan

### A legitimate tool is flagged with scan findings

The poisoning scan is a set of local heuristics, and some legitimate tools trip them. Common cases: a shell or database tool whose description honestly says it executes commands or drops tables fires `P003` (which is why P003 is info-tier), a security tool that documents attack phrases fires `P001` in downgraded form (quoted matches drop to info severity with low confidence), and a workflow tool that names another server's distinctively named tool fires `P006`. Generic tool names (`search`, `fetch`, `query`, and similar) in ordinary prose do not fire `P006` unless the description also names the owning server, and a bare mention of another server's name is reported at info severity only, so it never lights the findings chip or toast.

Findings never block anything: drift still requires the same approve decision, exit codes are unchanged unless you pass `--fail-on-findings`, and the Approve button stays enabled (the web UI asks for confirmation before approving over a warn or critical finding). If a specific code keeps firing on a legitimate stack, suppress it:

```yaml
gateway:
  security:
    schema_pinning:
      scan_ignore: [P004]
```

Set `scan: false` to disable the scanner: stack-time findings, API decoration, and add-server wizard probe findings all honor it, as does `scan_ignore`. If tool schema pinning itself is disabled, the wizard probe still scans candidate servers with default settings, since the pin store is not installed. Both settings are advisory-only knobs; they never affect fingerprinting or drift detection.

### A finding reports "hidden characters" I cannot see

That is the point of the finding: zero-width characters, bidi controls, and Unicode Tags-block sequences render invisibly in most UIs but are read by the model. Every gridctl surface escapes them as visible sequences (`\u200b`, `\u202e`) so they become visible, and when a Tags-block sequence decodes to ASCII the smuggled message is shown as evidence. Treat a decoded hidden message in a tool description as hostile until proven otherwise; reset or remove the server rather than approving.

### A fragment shows pin drift

Pin drift means the fragment (or `AGENTS.md`, when fragments mode is off) changed since its content pin. Projection still wrote the new bytes. Review the change, then approve the reviewed hash or drop the record.

```bash
gridctl ctx pins diff style
```

`diff` prints the byte-count summary and the exact approve line, including `--expect`. Pass `--reason` when the fragment carries advisory findings. Repeat `--evidence` with an opaque reference. A credential-shaped reference is refused and nothing is written.

Five cases:

- **Drift.** `gridctl ctx pins diff <name>` shows the old and new documents. `gridctl ctx pins approve <name> --expect <composite_hash>` re-pins that content. A stale `--expect` is refused and the record is unchanged.
- **Approve with `--expect`.** Copy `composite_hash` from `gridctl ctx pins diff <name> --format json`. Approval without `--expect` is allowed when you accept the current bytes, and still requires `--reason` when findings are present.
- **Reset.** `gridctl ctx pins reset <name>` deletes the pin. The approvals log is kept. The next `gridctl ctx sync` re-pins the fragment silently.
- **Missing.** The name is still pinned but the fragment file is gone (for example after `gridctl ctx rm`). `verify` lists it as missing and exits 0 when nothing else drifted. `reset` drops the record. Do not treat missing as drift.
- **Unreadable.** A pinned fragment that cannot be read fails closed as drift, not as missing and not as pinned. `gridctl ctx pins diff <name>` exits 2 and says the content could not be hashed. Fix the file mode before approving.

### What the scan cannot catch

Static heuristics are one layer. Published benchmarks put signature-only detection near two thirds recall, and attacks carried in runtime tool output (a tool that returns a fake error asking the model to read a credential file) are invisible to any pin-time check by construction. The scan makes the approve decision informed; it does not make a malicious server safe.

---

## Skills

### Where imported skill sources are cached

`gridctl skill add` clones each source repo into `~/.gridctl/cache/repos/<hash>/`, where `<hash>` is derived from the repo URL. The cache holds only clones; everything user-facing lives elsewhere (installed skills in `~/.gridctl/registry/skills/`, tracking in `~/.gridctl/skills.lock.yaml`). Deleting the cache directory is always safe: the next `skill add` or `skill update` that needs a repo re-clones it.

A pack-carried stack does not run from that cache. `pack add` copies the pinned commit to `~/.gridctl/packs/<name>/<commit>/`, and `pack apply` starts the daemon from that checkout. Deleting the clone cache does not stop that daemon. Deleting the pack checkout makes `pack status` report `target-missing` until the next `pack add`.

Git-sourced MCP server image builds use a separate builder namespace. Each active build plan gets an isolated checkout under `~/.gridctl/cache/builder/worktrees/`, resolved to the fetched commit, and removes that checkout when the plan closes. Deleting leftover builder worktrees is safe when no build is running; the next apply creates a fresh checkout.

### `skill update` does not pick up an upstream change

`skill update` fetches the source and installs whatever the pinned ref (or the default branch, for unpinned sources) now points at. A source pinned by an honored pack lock is refused (`source is locked by <pack>`) unless `--ignore-lock`. A bulk update warns and continues. Update the pack lock with `gridctl pack lock` in the pack repository, then `gridctl pack add`, to move that pin. Sources pinned to a version tag or full commit SHA are deliberately skipped by a bulk `gridctl skill update`; update them explicitly by name, or re-pin. A skill with local edits (drift) is also skipped so your changes are not overwritten; resolve the drift or pass `--force` to discard local edits and reinstall upstream (a backup of the edited `SKILL.md` is kept beside the skill). If a drifted skill was previously skipped during a web UI sync, its reviewed upstream version was recorded as seen, so a plain update reports up to date; `gridctl skill update --force <name>` installs it. When the fetch fails (the remote is unreachable, or authentication fails), that source is reported as an error instead of "already up to date". A named `gridctl skill update <name>` exits 1. A bulk `gridctl skill update` warns for the failed source, continues with the others, and exits 0. `skill add` re-clones still serve cached content with a warning when a fetch fails. A local directory source is re-read from its path and never calls git. A missing path is `source path /x no longer exists; remove the source or re-add it`. A path that now resolves inside the gridctl home is `source /x now resolves into the gridctl home (projected by gridctl); nothing to update`. Those are the same per-entry failures: named exits 1, bulk warns and exits 0. The background checker does not record local origins, so a cached "update available" badge will not appear for them.

### "written by a newer gridctl version" on ctx, skill project, or project commands

The unified projection lockfile (`~/.gridctl/project.lock.yaml`) carries a schema version, and an older gridctl refuses to touch a file written by a newer one rather than risk corrupting it. A rewrite now stamps revision 4. That is the additive tier: an older gridctl of the same schema version still reads the file, and a higher revision is kept. The refusal above is the schema version, not the revision. Upgrade gridctl on this machine, or restore the pre-migration state from `~/.gridctl/project-migration-backup/` if you need to stay on the older version.

### "import lockfile was written by a newer gridctl version"

`~/.gridctl/skills.lock.yaml` stamps version 9 when a pack record has a non-empty hook selection, version 8 when a pack record has `lock` or `fragment`, or a member source has `locked_by`, and no hooks, version 7 when any imported pack pins external sources or any source is a pack member and no version-8 key is present, version 6 when any source is a local directory import and no version-7 key is present, and version 5 when any imported pack has a resolved stack record or an unresolved-detail map and no local source or pack source is present. The stamp covers the whole file, so an older gridctl refuses skill and pack commands that read it, not only the stack pack. A pack with neither a stack record nor an unresolved-detail map, and no external sources, lock state, or fragment, keeps the previous stamp: version 2, version 3 when variable declarations must be represented, or version 4 when a source has an SSH key path. A recorded pack `requires` string does not stamp a new version. An older reader drops that key on its next write. Remove the pack that stamped version 9 or version 8, any stack-carrying pack, any pack that pins external sources, and any local directory sources, with this build before downgrading. An older binary cannot remove them, because it refuses the file.

---

## Recovering from reset

`gridctl reset` writes a tar.gz backup before deleting anything: under
`~/.gridctl/backups/` for the default tier, or beside the removed
directory (`~/.gridctl-backup-reset-<timestamp>.tar.gz`) for `--purge`.
The backup is a safety copy, not an undo; gridctl has no restore
command, and copying projection files back by hand leaves the lockfile
out of sync (everything shows as drifted).

The supported recovery path is forward: re-run the imports that created
the state. A pack-carried daemon is stopped with the other stacks. The
default tier keeps `~/.gridctl/packs/` and the import lockfile, so
`gridctl pack apply <name>` starts it again. `--purge` removes that
checkout; `gridctl pack add` then `gridctl pack apply` recreates it.
Re-project hooks with `gridctl pack apply <name>` or `gridctl skill project sync --kind hook`.
A purge that leaves groups in Claude Code settings or an OpenCode hook
plugin, including a purge from an older build, makes them foreign once
the lockfile is gone. Clear them with `gridctl pack add`, then
`gridctl skill project sync --kind hook --force`, then
`gridctl skill project unsync --kind hook --all`.

```bash
gridctl apply "${STACK_FILE:?Set the stack path}"
gridctl pack add "${PACK_REPO:?Set the pack repository URL}"
gridctl pack apply "${PACK:?Set the pack name}"
gridctl skill project sync --kind hook  # re-project imported hooks
gridctl skill add "${SKILL_REPO:?Set the skill repository URL}"
gridctl link "${CLIENT:?Set the client slug}"
```

Manual fallback: extract the archive from the home directory it was
made in (`tar -xzf <backup> -C ~`). Paths inside are relative to that
home. After a manual extract of projection files, run
`gridctl project status` and adopt or re-sync anything reported as
drifted. The purge-tier archive deliberately excludes oauth tokens and
daemon state (re-authorize with `gridctl auth login`) and
cache/logs/telemetry (recreated as needed); it does include the vault,
pins, registry, context store, saved stacks, and lockfiles.

Reset does not remove built container images or named Docker volumes;
they are not gridctl-owned the way labeled containers are. If leftover
`gridctl-*` images or volumes bother you, clear them with
`docker image prune` and `docker volume prune`.

## Cleaning up a removed model routing policy

`gridctl models` is gone. Synced LiteLLM and OpenCode files keep working,
because gridctl was never on the inference path. `gridctl reset` no longer
removes those targets. `--purge` deletes `~/.gridctl/models/` and the
project lockfile, but not the LiteLLM config, `gridctl-models.yaml`, or
`opencode.json`.

On the previous release, before upgrading, run:

```bash
gridctl models unsync
```

Add `--force` when a target was hand-edited. After upgrading, clean up by
hand:

1. Remove the `include:` line that points at `gridctl-models.yaml` from the LiteLLM config.
2. Delete `gridctl-models.yaml` next to that config.
3. Remove the `provider.<id>` subtree from `opencode.json` (or `providers.<id>` on the v2 shape).
4. Delete `~/.gridctl/models/`.
5. Optionally delete `kind: models` entries from `~/.gridctl/project.lock.yaml`. Left in place, they are inert.

## Code-mode error details are missing from logs

Code-mode failure logs use `code_execution_failed` or another safe local category
and duration. Parser source excerpts and thrown values are intentionally omitted,
including errors raised before any inner tool call. Inspect the error returned to
the requesting client to debug the code; console output is also caller-delivered.
Treat that output as potentially sensitive when saving or sharing it.

For diagnostic correlation, use generated attempt/trace IDs and outcome
categories. Recognizable typed capability strings in recorded names, labels,
and errors are masked, so raw-name joins can differ. This diagnostic-output
change is included in v1.0.0-rc.2; log wording is not a versioned contract.
See [diagnostic privacy and migration](usage-observability.md#diagnostic-privacy-and-migration).

## daemon failed to become ready

`gridctl apply` in daemon mode waits up to 60 seconds for `/ready`. `gridctl serve`, and `gridctl apply` with no stack file, wait up to 30 seconds for `/health`. A failure has two outcomes. The exit code is 1 either way. The wait budget is unchanged, and a process that is still running is not stopped. `--quiet` still prints the error. `gridctl pack apply` puts the same text in the stack row detail.

### The daemon exited during startup

The first line is `gateway daemon exited during startup (PID N, exit status S)`. Apply and serve print this as soon as the child exits, instead of waiting out the budget. `S` is the process exit code, including `0` when the child exited cleanly during startup, or `unknown` when the status could not be read. When the log can be read and is non-empty, the next line is `Last lines of <log path>:` followed by at most 20 lines and 4096 bytes. Registered secrets are masked. A value this command never loaded can still appear, because the tail repeats text already on disk. Then:

```text
Check logs at ~/.gridctl/logs/<name>.log
Run 'gridctl logs <name>' for the full log
```

`<name>` is the stack name. For `gridctl serve`, and for `gridctl apply` with no stack file, the name is `gridctl` (`Check logs at ~/.gridctl/logs/gridctl.log` and `gridctl logs gridctl`).

The child removes its state file on exit, so the next apply is not blocked by "already running". Read the tail before retrying. A permission error on `~/.gridctl/pins/<stack>.json` is one cause: the child cannot load the pin file, writes `pins: reading pin file: ... permission denied` to the log, and exits within about a second. A gateway port already in use exits the child the same way. The tail includes `bind: address already in use`, and the parent does not wait out the budget. See [Address already in use](#address-already-in-use) to find the other process.

### The daemon is still running

The first line stays `daemon failed to become ready: readiness check timed out after 1m0s` for apply, or `daemon failed to start: health check timed out after 30s` for serve and for apply with no stack file. The next lines are:

```text
The gateway process is still running (PID N, port P); last readiness response: 503 MCP server not initialized: <server>
It may still become ready; check with 'gridctl status' or 'gridctl logs <name> -f'
To stop it: gridctl destroy <stack path>
Check logs at ~/.gridctl/logs/<name>.log
```

A server that is still registering produces that 503 body. If the child never answered, the response is `no response`. Serve, and apply with no stack file, say `last health response`, `gridctl logs gridctl -f`, and `To stop it: gridctl stop`. `gridctl logs` uses the stack name. Destroy uses the path passed to apply. That path is not quoted.

The gateway is left running. A slow external server can become ready after the budget. Check status before destroying it. Applying again while that process is up reports that the stack is already running and names the same destroy command.

## General

### Getting help

If your issue isn't covered here:

1. Run `gridctl doctor` for automated environment checks with remediation hints
2. Check `gridctl status` for the current state of your stack
3. Tail the gateway daemon log: `gridctl logs [stack] -f`
4. Review an MCP server's container logs: `gridctl logs --server <name>` (or `docker logs gridctl-<stack>-<name>`)
5. Run with verbose logging: `gridctl apply <stack.yaml> --verbose`
6. Open an issue at [github.com/gridctl/gridctl/issues](https://github.com/gridctl/gridctl/issues)
