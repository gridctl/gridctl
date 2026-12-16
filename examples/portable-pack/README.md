# Portable pack template

For a first run, [try the change review pack](../../docs/packs.md#try-a-change-review-pack) without starting a stack or installing a hook.

[Prepare a separate Git repository](../../docs/packs.md#prepare-a-team-repository) with this directory's contents at its root. The GitHub directory URL is not a pack source. The stack runs `sleep` and cannot answer MCP requests. Replace it with a reviewed server or omit `stack:` and disable wiring before applying.

Follow [Install a reviewed pack](../../docs/packs.md#install-a-reviewed-pack) to preview, import, and apply your repository. Check `gridctl pack status network-eng` before removing it with `gridctl pack remove network-eng`.

## Hook behavior

The [manifest](gridctl-pack.yaml) opts into `block-force-push` and requires gridctl `>=1.0.0-rc.5` for hook projection. The `incident-triage` skill lists it under `metadata.requires.hooks`. gridctl scans, stores, and installs the script. The client runs it after `pack apply` or `skill project sync --kind hook`.

The `PreToolUse` hook denies `git push --force` and `git push -f`, including when the flag follows the remote. It allows `--force-with-lease` and `--force-if-includes`. On a match it follows the [portable deny recipe](../../docs/hooks.md#portable-deny-recipe), writes the reason to stderr, and exits 2. Otherwise it exits 0 without output.

OpenCode, Copilot CLI, and Antigravity drop the Claude Code handler's `if` condition. The script checks each `shell`, `Bash`, or `run_command` call itself. It matches Antigravity's command under `toolCall.args.CommandLine` in the raw payload.

## Lock file

Before enabling the commented `sources:` example, replace its SHA with a commit you reviewed. Token flags on `pack add` apply only to the pack repository.

`gridctl pack lock` writes `gridctl-pack.lock.yaml` next to the manifest. This example's `sources:` block is commented out, so the lock has no sources. The file becomes meaningful once sources are declared: two machines that add the same pack commit then record the same source commits. `gridctl pack lock --check` exits 1 when the lock is missing or the source set changed, and 0 when it matches.

The `rules:` selection is opt-in (an empty list means none). Installing a pack with rules activates the global-context fragments mode if it is not already on; an existing canonical AGENTS.md is migrated to `fragments/00-default.md` with a backup and an explicit message. Removal retracts projections tagged with this pack's name and removes the store file of every rule the pack record lists, whether or not a projection existed. A locally modified rule is kept unless `--force`. An unreadable rule is kept even with `--force`. Your own skills, agents, and fragments are never touched.
