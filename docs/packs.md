# Packs

Share a [stack](config-schema.md#stack) when teammates need the same servers and call policy. Use a pack when they also need files such as a troubleshooting skill or a set of review rules. You can import the pack and inspect it before applying it to your clients.

## Try a change review pack

Consider this change plan:

> NET-42: Change the description of one uplink on `sfo-leaf-01` from `spare` to `transit` during a 30-minute window. Rollback: restore `spare`.

The plan describes rollback but gives no evidence that anyone tested it.

Put the review checklist, reviewer, and naming rule in one Git commit. Then switch roles and check which files a teammate gets. This exercise needs Gridctl, Git 2.28 or later, and a POSIX shell with `mktemp`. It needs no Gridctl checkout, gateway, credentials, or installed assistant.

The demo imports a tagged revision and shows which files each client receives. The exercise below uses the commit SHA directly.

![A teammate imports the change-review pack, sees that OpenCode drops the agent's tools field, and checks the projected files with gridctl pack status.](../assets/demos/change-review.gif)

### Open a disposable shell

Run the blocks in order, one at a time. The first starts a clean shell with system Git and your installed binary. If a command fails, stop. The shell exits on error. In your file manager, inspect the exact `/tmp/gridctl-review.XXXXXXXX` directory printed at setup, save any edits you need, and delete only that directory. Start over in a fresh shell.

<!-- change-review:setup:start -->
```sh
case "$(command -v gridctl)" in
  /*) env -i PATH=/usr/bin:/bin TERM=dumb REVIEW_BIN="$(command -v gridctl)" GIT_CONFIG_NOSYSTEM=1 /bin/sh -eu ;;
  *) echo "Put the installed gridctl binary on an absolute PATH first" >&2 ;;
esac
```
<!-- change-review:setup:end -->

<!-- change-review:author:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
lab=$(mktemp -d /tmp/gridctl-review.XXXXXXXX)
readonly lab
echo "$lab"
repo="$lab/origin"
mkdir "$lab/author" "$lab/teammate" "$repo"
export HOME="$lab/author" GRIDCTL_HOME="$lab/author"
gridctl() { "$REVIEW_BIN" "$@" </dev/null; }
cd "$repo"
gridctl version
git init -b main
mkdir -p skills/change-check agents rules
cat >gridctl-pack.yaml <<'EOF'
apiVersion: gridctl.dev/v1
kind: Pack
name: change-review
skills: [change-check]
agents: [neteng-reviewer]
rules: [network-style]
wiring: false
EOF
cat >skills/change-check/SKILL.md <<'EOF'
---
name: change-check
description: Check a written network change plan before approval
---
Identify the blast radius. Does the window cover the change and recovery?
Ask for rollback test evidence before recommending approval.
EOF
cat >agents/neteng-reviewer.md <<'EOF'
---
name: neteng-reviewer
description: Review a written network change plan
tools: Read, Grep
---
Use the change-check checklist. Cite missing evidence in the plan.
Do not edit files or contact devices.
EOF
cat >rules/network-style.md <<'EOF'
Use a NET-number ticket and name devices <site>-<role>-<index>, as in sfo-leaf-01.
EOF
git add gridctl-pack.yaml skills/change-check/SKILL.md agents/neteng-reviewer.md rules/network-style.md
git -c user.name=Fixture -c user.email=fixture@example.invalid -c commit.gpgsign=false commit -m "Add change checklist"
rev=$(git rev-parse HEAD)
echo "$rev"
fi
```
<!-- change-review:author:end -->

### Import the reviewed commit

Switch to the teammate's empty home. Creating `.claude` simulates client detection. It doesn't install Claude Code. The preview can cache a clone. Check for exactly one skill, one agent, and one rule.

<!-- change-review:preview:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
cd "${lab:?}/teammate"
export HOME="$PWD" GRIDCTL_HOME="$PWD"
mkdir .claude
echo unrelated >.claude/notes
gridctl pack add "$repo" --ref "$rev" --dry-run
fi
```
<!-- change-review:preview:end -->

Review the files yourself. Trust is local, and preview can miss scan findings. A real import can partially succeed. The first rule can [back up and migrate existing global instructions](global-context.md#rule-fragments-opt-in) before you apply anything. Stop on findings, skips, or unexpected names. In this single-origin home, compare the recorded commit with the author's SHA.

<!-- change-review:import:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
cd "${lab:?}/teammate"
gridctl pack add "$repo" --ref "$rev"
gridctl skill list
grep 'commit_sha:' .gridctl/skills.lock.yaml
test "$(awk '$1 == "commit_sha:" {print $2; exit}' .gridctl/skills.lock.yaml)" = "$rev"
gridctl pack apply change-review --dry-run
fi
```
<!-- change-review:import:end -->

For a team, use a Git remote your teammate can clone. The exercise uses the current tip of `main`. A fresh shallow clone can fail with `unable to checkout ref` for an older SHA after the branch moves. For repeatable installs, tag the reviewed commit, use the tag as `--ref`, and still compare the imported SHA with the reviewed SHA.

A browser directory URL or an uncommitted folder won't work. `--path` narrows discovery but still requires the manifest at the repository root. [Lock external selections](#lock-external-selections) separately.

### Check the installed instructions

Compare the preview with the actual destinations. `--clients` limits gateway wiring only. Rules compose globally. Here, installing the shared skill creates `.agents` before rule detection, so apply can show a Cline row missing from preview. Clients that read both native and shared skill directories may discover the skill twice.

<!-- change-review:apply:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
cd "${lab:?}/teammate"
gridctl pack apply change-review
gridctl pack status change-review
gridctl ctx status
for root in .claude .agents; do
  grep 'rollback test evidence' "$root/skills/change-check/SKILL.md"
done
grep 'missing evidence' .claude/agents/neteng-reviewer.md
grep 'sfo-leaf-01' .claude/rules/gridctl-network-style.md
grep 'sfo-leaf-01' .agents/AGENTS.md
fi
```
<!-- change-review:apply:end -->

Look for the naming rule in both files. Pack status tracks tagged projections. Context status also shows compiled instructions such as the managed block in `.agents/AGENTS.md`. On real machines, compare the commit and file contents rather than expecting identical client lists. You can ask a configured assistant to review `NET-42` separately. The assistant decides how to use these instructions. They don't enforce a decision or authorize a tool call.

### Remove the pack

<!-- change-review:preview-remove:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
cd "${lab:?}/teammate"
gridctl pack remove change-review --dry-run
fi
```
<!-- change-review:preview-remove:end -->

Stop on kept or partial results and preserve any edits. Otherwise remove the pack and check the remaining state.

<!-- change-review:remove:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ]; then
cd "${lab:?}/teammate"
gridctl pack remove change-review
gridctl pack status
for file in .claude/skills/change-check .agents/skills/change-check \
  .claude/agents/neteng-reviewer.md .claude/rules/gridctl-network-style.md; do
  test ! -e "$file" && test ! -L "$file" || exit 1
done
grep unrelated .claude/notes
grep 'sfo-leaf-01' .agents/AGENTS.md
fi
```
<!-- change-review:remove:end -->

`change-review` should be absent from pack status. The unrelated note survives, and so does the compiled rule. In a real home, inspect `gridctl ctx status`. `gridctl ctx sync` refreshes compiled instructions with remaining fragments. When none remain, it reports `fragments mode is active but no fragments exist` and leaves the old text in place.

Use [context removal](global-context.md#removal) with `gridctl ctx unsync cline` only to withdraw all Gridctl-managed context for that client. Pack removal doesn't reverse migration, clear approvals, or undo independent links.

Discard the disposable homes and origin, then return to your original shell:

<!-- change-review:cleanup:start -->
```sh
if [ -n "${REVIEW_BIN:-}" ] && [ "$PWD" = "${lab:?}/teammate" ]; then
cd /
case "$lab" in /tmp/gridctl-review.????????) rm -rf "$lab" ;; esac
exit
fi
```
<!-- change-review:cleanup:end -->

## Prepare a team repository

Use [the portable pack directory](../examples/portable-pack/) as the root of your own Git repository. This is the `network-eng` layout:

```text
gridctl-pack.yaml
stack.yaml
skills/incident-triage/SKILL.md
agents/neteng-reviewer.md
rules/network-style.md
hooks/block-force-push/hook.json
hooks/block-force-push/scripts/block-force-push.sh
```

Review the scripts, include any supporting files, and commit only [shared inputs](concepts.md#what-goes-in-git). The [manifest](../examples/portable-pack/gridctl-pack.yaml) comments out the external source. The [carried command](../examples/portable-pack/stack.yaml) just sleeps. It won't answer MCP calls. Replace it with a reviewed server before expecting live tools, or omit `stack:` if you manage the gateway separately.

### Lock external selections

If you add [external sources](#sources), review each repository and revision, replace any sample SHA, and select the intended skills or agents. Run this at the pack root:

```bash
gridctl pack lock
```

Check the resolved commits, then commit `gridctl-pack.yaml` and `gridctl-pack.lock.yaml` together. Verify the pair:

```bash
gridctl pack lock --check
```

Exit 1 indicates a stale or unresolved lock. [Refresh the lock](#lock-file) after source changes. The lock pins external commits when honored, not runtime dependencies, credentials, or approvals.

## Install a reviewed pack

Review the pack repository and its source lock. The sample requires Gridctl `>=1.0.0-rc.5`. Check that you can access each repository and have the target clients installed. If the pack includes a stack, check its runtime, local values, credentials, and port before starting it.

Replace `<repo-url>` below with your pack's repository URL. Use `--ref` to select the commit you reviewed. For locked sources, add `--locked` to both `pack add` commands so a stale or missing lock stops the import.

```bash
gridctl pack add '<repo-url>' --dry-run
```

Inspect scan findings before writing anything. `--trust` bypasses the import scan gate. Don't use it for unexplained findings. Check the [target formats](hooks.md#projection) and [skill channels](skills.md#how-skills-reach-the-model) first. `wiring: true` requests the gateway entry. Empty `clients: []` selects all detected clients for wiring. Narrow wiring with `--clients` on apply; that flag isn't a general file filter. A missing client won't be installed for you. Check unsupported and missing targets rather than assuming every resource landed.

```bash
gridctl pack add '<repo-url>'
gridctl pack apply network-eng --dry-run
```

Stop on a partial import (exit 1), review skipped items, and check the preview. CLI apply starts a [carried stack](#carrying-a-stack) from its pinned checkout before projection. Without a stack, wiring needs an already running gateway. REST and the web UI neither launch the stack nor write the source lock.

```bash
gridctl pack apply network-eng
gridctl pack status network-eng
```

Check the [per-client status rows](#verbs) against the intended files and wiring. Apply is additive and can partially succeed. Compare with the import report too: a skipped hook may have no status row. Teammates can have different targets, credentials, and approval histories.

### Update local selections

`pack add` runs the same origin pipeline as `gridctl skill add` for skills and agents (security scan, `--trust` gate, drift-safe updates); rule fragments get the same blocking scan and `--trust` gate, and `pack add` refreshes a rule whose content changed upstream, provided you have not edited it locally. A rule you have edited is reported as locally modified and left alone; take the pack's version with `gridctl ctx rm <name>` followed by `pack add`, which discards your copy. Rules installed before gridctl recorded per-rule provenance are treated as locally modified until their next `pack add` records it. `skill update` still does not cover rules; `pack add` is their update path.

`pack apply` drives the same projection engines as `gridctl skill project sync` (see the [Skills guide](skills.md)), `gridctl ctx sync` (see [Global Context Sync](global-context.md)), and `gridctl project sync --kind wiring`, scoped to the pack. When the manifest names a stack, that apply starts the gateway from a pinned checkout first ([Carrying a stack](#carrying-a-stack)). Every projection a pack applies is tagged with the pack name in `~/.gridctl/project.lock.yaml`, which is what makes `pack status` and projection removal exact. `pack remove` also deletes each rule file the pack record lists, including one that was never projected. Per-command flags and exit codes are in the [CLI reference](cli-reference.md#packs). Vocabulary shared with the other guides is in [Concepts](concepts.md).

## Manifest

```yaml
# gridctl-pack.yaml (repo root)
apiVersion: gridctl.dev/v1
kind: Pack
name: network-eng            # required: lowercase letters, digits, hyphens
version: 1.0.0               # optional metadata (plugin.json-aligned)
description: Network engineering team setup
author:
  name: Acme Networks
  url: https://example.com

skills: [incident-triage, bgp-lab]   # names from this repo; empty = all discovered
agents: [neteng-reviewer]            # same
wiring: true                         # ensure the gateway entry in client configs
clients: []                          # wiring scope; empty = all detected clients
rules: [team-style]                  # context fragments from rules/*.md or fragments/*.md (opt-in; empty = none)
hooks: [block-force-push]            # hook definitions from hooks/<name>/ (opt-in; pack repository only; empty = none)
stack: stack.yaml                    # optional stack file in this repository; empty means no gateway
requires:
  gridctl: ">=1.1.0"           # optional semver floor; older releases ignore this key
variables:
  GITHUB_TOKEN:
    required: true
    secret: true
    type: string
    description: Token used by the GitHub tools
    docs: https://docs.github.com/authentication
```

`gridctl.dev/v1alpha1` is the pre-1.0 spelling of the same schema and stays accepted indefinitely, so packs authored before the graduation import unchanged; write `gridctl.dev/v1` in new manifests.

`requires.gridctl` is an optional semver constraint, the same syntax as a stack file ([Requires](config-schema.md#requires)). `pack add` checks it after reading the manifest and before importing anything, including `--dry-run`. An unsatisfied floor exits 1 and names the pack (`pack netops requires gridctl >=1.1.0, running 1.0.0`). That message has no upgrade hint. A constraint that does not parse exits 1 with `pack <name>: requires.gridctl: must be a semver constraint (e.g. ">=1.1.0")`. A floor that passes, including one skipped on a `dev` build, is recorded on the pack in `skills.lock.yaml`. The key does not stamp a new lockfile version. An older reader drops it on the next write. `pack apply` checks that recorded value before projecting skills, agents, wiring, or rules, and before launching a carried stack, including `--dry-run`. A pack imported before this field existed has no recorded floor and applies as before; run `pack add` again to record it. `pack lock` does not enforce the constraint. Preview appends the same refusal to `warnings` and still returns the rest of the document. It starts nothing. A lock error after the floor check, such as `--locked` with a stale or missing lock, returns that error instead, so the warning is not in that response.

Releases before this field ignore `requires` in a pack manifest (fail open). A stack file carried by the pack is also ignored on those releases, so the floor does not protect an older binary; the pack must be used with v1.0.0-rc.3 or later for the floor to apply.

Skills follow the `SKILL.md` convention and agents the `agents/*.md` convention, exactly as plain skill repos do — a pack repo is a skill repo plus a manifest. Rule fragments live under `rules/*.md` or `fragments/*.md` (filename base is the fragment name). Names the manifest selects but the matching repository does not ship are reported as `unresolved` (exit 1) and kept in the pack record so status stays honest. A string entry is matched against the pack repository. A `{name, source}` entry is matched against that source. Unlike skills/agents, an empty `rules:` list means **none** (rules are opt-in). A rule whose name collides with a local fragment of different content is skipped, never overwritten; identical content installs idempotently. A first rule install that activates fragments mode migrates AGENTS.md with an explicit printed message, exactly like `ctx add`. A pack rule update lands as pin drift on `pack apply`, not on `pack add`. `--trust` bypasses the import scan only and does not approve a pin.

Field names follow the Claude Code plugin.json family where the semantics match, so a pack maps onto that ecosystem rather than fighting it. The word "bundle" is deliberately avoided: the MCP ecosystem uses it for `.mcpb`, a single-server archive format.

The optional `variables:` map uses the same value-free declaration fields as
`stack.yaml`: `required`, `secret`, `type`, `description`, and `docs`, with
defaults of false, true, and string for the first three fields. Import records
the declarations and lists unmet required keys with `gridctl var set KEY`
commands. It never imports a value, writes the variable store, or prompts.
A carried stack is pinned and deployed, not edited. Packs without declarations,
a stack record, or an unresolved-detail map retain the version-two lock shape.
Version three is used when declarations must be represented and the file has
no stack record, no unresolved-detail map, and no SSH fields. A source imported with `--ssh-key` raises the stamp to version four when
the file has no stack record and no unresolved-detail map. A resolved
stack, or an unresolved stack that records a detail, stamps version five
on the whole import lockfile, so a reader that only understands SSH fields
refuses the file instead of dropping the stack key or the detail map. That
refusal also blocks unrelated skill updates in the same file. Remove the
pack with this build before downgrading; an older binary cannot, because
it refuses the file. A pack with neither a stack record nor an
unresolved-detail map keeps the previous stamp. A pack that pins external
sources, or a member source recorded for one, stamps version 7 on the whole
import lockfile. An older gridctl refuses that file, including unrelated
skill updates. Remove the pack with this build before downgrading. Packs
without `sources:` keep their previous stamp. A pack lock state, a member
`locked_by`, or a fragment record stamps version 8. See [Lock file](#lock-file).

## Sources

A pack can select skills and agents from other git repositories. Declare each repository once under `sources:`, then point a selection at it with `{name, source}`. A string entry is still a name from the pack repository. Empty `skills:` or `agents:` still means every resource discovered in the pack repository only. That import-all skips a skill that already exists under another source instead of overwriting it. External sources are never import-all. A skill or agent name may appear only once when `sources:` is declared. The error names the name and both owners. Packs without `sources:` are not checked for repeated string names.

```yaml
sources:
  netops:
    repo: git@gitlab.example.com:network/netops-copilot.git
    ref: v2.3.0
    auth:
      method: ssh-key
      ssh_user: git
  skillsbench:
    repo: https://github.com/benchflow-ai/skillsbench
    ref: 1a2b3c4d5e6f7a8b9c0d1e2f3a4b5c6d7e8f9a0b
    path: tasks/dapt-intrusion-detection/environment/skills
skills:
  - incident-triage
  - { name: noc-l2-agent, source: netops }
agents:
  - { name: neteng-reviewer, source: netops }
```

`repo` must be `https://`, `http://`, `ssh://`, or `user@host:path`. `git://`, `file://`, and filesystem paths are refused. One repository URL per source, and one source per repository: two refs of one URL cannot share the clone cache. Source names use the pack name rules. `path` is a relative directory inside that repository. `rules:`, `hooks:`, and `stack:` still come only from the pack repository. A source whose clone root contains `gridctl-pack.yaml` is refused: sources cannot be packs. A mapping selection must include both `name` and `source`; a missing key is a parse error that names the line. Validation errors exit 2 and name the offending key, or the selection line. Accepted `auth.method` values are `ssh-key`, `ssh-agent`, and `token`. A manifest `auth` block cannot carry `ssh_key_path`; that key is refused by name.

`gridctl pack add` clones the pack, then each source in name order (a Go map does not keep manifest order, and order is not a contract). It resolves each selection against the matching clone, scans every clone, and imports the pack repository first. Each external source is then imported with exactly the names resolved for it, which may be none. Text output prints `Sources:` after the import line. A pinned source is `<name> <repo>@<ref> (<short sha>)`, or `<name> <repo> (<short sha>)` when `ref` is empty. A failed source is `<name> <repo>: <error>`, and an authentication failure also prints the same hint as `skill add`. A source that fails to clone, is itself a pack, whose recorded commit cannot be restored, or whose import returns an error becomes `unresolved` (`skill/<name>` or `agent/<name>`). If the clone cache moves between clone and import, the recorded commit is checked out again. A head that still differs is unresolved, and the detail names the expected and actual short SHAs, rather than importing the wrong tree. The rest still import, the pack record is still written with that source listed and empty lists, and the command exits 1. A declared source that fails is exit 1 even when no selection names it. An earlier source's resources stay. A later failure does not roll back earlier sources. Re-run `pack add` to reconcile. Printed source URLs drop embedded userinfo. The lockfile keeps the authored URL, matching the primary pack source.

Auth for each source, first match wins: `--source-auth <name>=vault-key:<KEY>` or `--source-auth <name>=ssh-key:<path>`; stored auth on the member lock source; the manifest `auth` block (`credential_ref` resolves through the variable store, `ssh-key` without a path means ssh-agent with `ssh_user`, and `token` without `credential_ref` is an error for that source); the caller's `--ssh-key` when the source URL is SSH and nothing above applied; otherwise ambient. `--vault-key`, `--auth-token`, and `--auth-token-stdin` apply to the pack repository only. They are never sent to an external host. A persisted member records a vault reference or an ssh key path, never a token or passphrase. An unknown `--source-auth` name is a warning: `source-auth "<name>" does not match a declared source`. The web wizard does not collect per-source credentials; it uses stored member auth and the manifest `auth` block. Pass `sourceAuth` on `POST /api/packs` when a source needs a one-shot override. An unknown name there is the same warning, not an HTTP error.

`pack status` adds a `source` row per pinned source, after the stack row when one exists and before skills, in name order. `in-sync` means pinned as recorded, not verified current. `stale` is attention: the background update cache lists a newer commit for one of that source's skills, and the remediation is `re-run 'gridctl pack add <pack-repo>'` (the pack repository, not the external source). A member pinned by an honored pack lock stays `in-sync` and appends `, locked`, plus `, newer upstream <short>` when that cache knows a newer commit. The cache skips any origin with a `credential_ref` and walks skills only, never agents, so a vault-token source or an agents-only source never reports `stale`. Those rows stay `in-sync` and append `, freshness not checked`. A source that failed at add is still listed that way: the error was on the add output, and the status row does not keep it. Its detail is the repository and ref, with an empty short SHA when the clone never recorded one. `skill update <member-skill>` refreshes the member's recorded names only, even when the external repository ships more. A member pinned by an honored pack lock is refused unless `--ignore-lock`. It does not import the rest of that repository. `skill add <other-repo> --source-name <pack>/<source>` is refused when the repository differs, and the error names the pack. Moving a declared source to a new repository under the same name is the same refusal, including from `pack add`. The member lock source keeps the pinned URL, and status does not advertise the URL that was never pinned. Run `gridctl pack remove <pack>`, then `gridctl pack add`, to point that source at the new repository. A source is still a repository the pack author chose, pinned by commit. There is no index. `GET /api/skills/sources` lists member sources under their `<pack>/<source>` key with `packMember` set. They are not hidden. A full `pack remove` drops those lock sources.

## Verbs

| Command | Purpose |
|---|---|
| `gridctl pack add <repo-url>` | Clone, read the manifest, and import exactly its selection into the registry, including selected hooks (`--ref`, `--path`, `--trust`, `--dry-run`, `--format json`, repeatable `--source-auth`, `--locked`, `--ignore-lock`). A non-zero hook count appears in the import line as `N hooks` (`Imported pack "<name>" (N skills, N agents, N hooks, wiring: yes)`). Rules and hooks are omitted from that line when the count is zero. JSON omits `hooks` when none were imported. A scan finding skips that hook (`Skipped: <name> (hook): security findings detected (use --trust to proceed):`) and the add exits 1; other selected resources still import, and a skipped hook does not stamp version 9. `--trust` imports the hook and prints the finding as `Warning:`. A re-imported hook whose bytes differ from its pin is held: the registry receives the new bytes, the pin stays on the approved ones with status `drift`, a `Warning:` line names `gridctl skill pins approve <name> --kind hook --expect <composite_hash>`, and JSON lists it in `held_hooks` (`{name, composite_hash}`). A held hook does not change the exit code; `pack apply` reports `skipped-pin-drift` for it and exits 1 until approval ([Hooks](hooks.md#re-import-holds-changed-bytes)). `--dry-run` lists the same scan skip or finding warning and writes nothing; it does not report whether a hook would be held. `--path` scopes discovery to a subdirectory, matching the REST `path` field; the manifest is always read from the repository root. A `stack:` entry is resolved against the clone root, not `--path`. Auth flags for the pack repository: `--vault-key <key>`, `--auth-token-stdin`, `--auth-token <pat>`, `--ssh-key <path>`. `--source-auth` is the per-source override. `--locked` and `--ignore-lock` together are exit 2. An unsatisfied or invalid `requires.gridctl` exits 1 and imports nothing, including `--dry-run`. Exit `0` clean, `1` partial (unresolved, skipped, a failed source, or an unsatisfied floor), `2` infrastructure. |
| `gridctl pack apply <name>` | Start a carried stack from its pinned checkout, then project skills and agents through the projection engines, hooks through `pkg/hooksync` (one row per hook and client, including `skipped-unsupported` for detected clients without a hook target and `skipped-unexpressible` for a hook OpenCode, Copilot CLI, or Antigravity cannot carry; those rows are counted in `Applied N/M` and do not by themselves make apply exit 1), rule fragments through `ctx` (pack-tagged), and (when `wiring: true`) the gateway entry through the wiring ownership manager, scoped to `clients:`. Hooks project to Claude Code, OpenCode, Copilot CLI, and Antigravity; Cursor and Windsurf (Devin Local) read the Claude Code projection ([Hooks](hooks.md#projection)). A skill or agent from an external source is projected with the pack tag, the same as one from the pack repository. Wiring for a stack-carrying pack uses that daemon's port and never another running gateway. Packs without `stack:` keep the previous "no running gateway" skip. An unsatisfied or invalid recorded `requires.gridctl` exits 1 and projects nothing, including `--dry-run`. A pack imported before the field existed is not checked until `pack add` records it. Additive, never transactional (`Applied N/M`). `-p` / `--port` (default 8180), `--force` (replaces a same-named daemon whose state file is outside `~/.gridctl/packs/<name>/`; a daemon under that directory is replaced without `--force`), `--dry-run`, `--clients`, `--format json`. |
| `gridctl pack status [name]` | Per-resource state in the shared vocabulary (in-sync, stale, drifted, target-missing, foreign, missing) plus `unresolved` rows. Hook rows come after rules: per-client projection state for a projected hook, a store-presence row (`in-sync`, detail `imported; not projected`) for a hook that was imported and never projected, `missing` with detail `not in the hook registry; re-run 'gridctl pack add'` when the directory is absent, or `drifted` with the parse error when the directory is present but `hook.json` does not validate. A selected name that did not resolve is an `unresolved` row (`hooks:<name>`). A hook skipped at add is not recorded, so status does not list it. A carried stack is the first row: `in-sync`, `stale`, `drifted`, `missing` (not attention), or `target-missing`. An `in-sync` row names `override: <path>` when `~/.gridctl/overrides/<pack>.yaml` exists; the state stays `in-sync`. A pack record left by the removed `stack.extends` support adds `fragment` rows after its base's stack row ([Extending another pack's stack](#extending-another-packs-stack)). A recorded lock adds a `lock` row before sources. Pinned external sources are `source` rows after that, before skills. Exit `0`/`1`/`2`. |
| `gridctl pack remove <name>` | Stop a daemon whose state file is under this pack's checkout, delete `~/.gridctl/packs/<name>/`, then cascade removal: projections unsynced from client trees (hook projections unsynced before the registry entry; a hook whose unsync rows are not all `removed` or `already-gone` is kept, listed in `kept`, and reported with the same refusal as `gridctl skill remove --kind hook`; `--force` clears that hook's drift only), wiring records removed through the ownership manager (entries gridctl did not record are never deleted), then the pack's registry skills, agents, hooks, and installed fragments, then the pack record. Removing a skill resets its content pin. The detail is `registry entry removed, pin reset (<stacks>)` when a pin was reset (stack names sorted and joined with `, `), or `registry entry removed` when it was not. `--dry-run` previews `would reset pin (<stacks>)` for pin files that hold the skill, including a stack the real removal would leave in place, and writes nothing. A pin-directory listing error is logged and does not fail the preview. The approvals log is left in place. A pin-reset problem does not fail the removal. A running daemon is reset through its API. An API refusal, a state file that cannot be read, or a pin file that cannot be loaded leaves that stack's pin file unchanged. The log names `gridctl skill pins reset <name> --stack <stack>` when the API refuses. Rule fragment projections still retract by pack tag. The store file of every rule the pack record lists is removed whether or not a projection existed. A locally modified rule, including one with no recorded provenance, is kept (`skipped-drift`, listed in `kept` as `rule/<name>`, exit 1) unless `--force`. An unreadable rule is kept with an `error` row the same way, including under `--force`. `--dry-run` reports those keeps, and that preview exits 1. A compiled client document is refreshed by the next `gridctl ctx sync`. If that removal leaves the fragment store empty, that sync reports that no fragments exist and leaves the compiled document in place. Hook removal deletes the registry directory, the sidecar, and the pin record, and trims `Hooks` on a partial removal. User groups in the settings file are left in place. `--dry-run` reports that keep instead of `would-remove`, and that preview exits 1. A hook that was never projected is still removed. A full removal also drops member lock sources (`<pack>/<source>`), including names those member records still own after a failed re-add. `--dry-run` adds `would-remove` rows for those sources only when nothing is kept. A drift-kept pack does not report them. A same-named daemon running from anywhere else is left running and gets no stack row on a real remove; the checkout is still deleted. `--dry-run` reports `would-remove` for that checkout and says the daemon is left running. A failed stop, or a remove that cannot stop a running pack-owned daemon, leaves the pack record and checkout in place so remove can be retried. Drifted projections are kept with a remediation hint unless `--force`; a partial removal trims the pack record to what stayed, including each external source's recorded names. `--dry-run`, `--format json`. |
| `gridctl pack lock [path]` | Write `gridctl-pack.lock.yaml` next to the manifest (default `.`). `--check` compares the lock and does not clone or write. Exit `0` written or unchanged, `1` stale or unresolved, `2` infrastructure. See [Lock file](#lock-file). |

## Private pack repositories

A pack is a git repository, so a private one needs credentials the same way an imported skill source does. `gridctl pack add` takes the same flags as `gridctl skill add` for the pack repository. `--vault-key`, `--auth-token`, and `--auth-token-stdin` are never sent to an external source. `--ssh-key` also applies to an SSH source that resolved no other auth. `--source-auth` is the per-source override ([Sources](#sources)).

- `--vault-key <key>`: resolves the token from a `${var:KEY}` vault entry. Prefer this for HTTPS. The reference is persisted, and a later `pack add` with no auth flags reuses it, including wiring-only packs and rules.
- `--auth-token-stdin`: reads the token from stdin, keeping it out of shell history and out of the process list. `--auth-token -` does the same thing. The token is not persisted.
- `--auth-token <pat>`: an ephemeral HTTPS token, kept for CI ergonomics. Passing a literal value prints a warning, because the value lands in your shell history and is visible to anyone who can run `ps`. The token is not persisted.
- `--ssh-key <path>`: an SSH private key path. The absolute path is persisted (never key material), and a later `pack add` with no auth flags reuses it, including wiring-only packs and rules. Set `GRIDCTL_SSH_KEY_PASSPHRASE` if the key is encrypted; the passphrase is re-read from the environment and is not stored.

A pack imported with `--vault-key GIT_TOKEN` records `${var:GIT_TOKEN}` in the import lockfile and in each resource's origin sidecar, never the token value, and a later `gridctl skill update` or `gridctl pack add` with no auth flags re-resolves it. A pack imported with `--ssh-key` records the absolute key path in those same files, never the key or the passphrase. A pack imported with a literal or piped token records neither, by design, so its next update falls back to ambient credentials.

Over REST, `POST /api/packs` and `POST /api/packs/preview` accept the same optional `auth` object the skill source endpoints take. Omit it on a repository that was already imported with a `--vault-key` reference or an `--ssh-key` path and the stored auth is used automatically, which is how the web UI's update dialog previews a private pack without asking for anything. A relative `sshKeyPath` is rejected, because the daemon's working directory is not the caller's. A token in that object is not sent to an external source. `sourceAuth` is the per-source override; omitted sources use stored member auth, then the manifest `auth` block.

### The daemon and ssh-agent

`gridctl apply` and `gridctl serve` daemonize by re-spawning with the environment of the shell that launched them, so the daemon has a usable `SSH_AUTH_SOCK` only if that shell did, and a long-running daemon can outlive the agent it inherited. Every import driven from the web UI or the REST API runs in the daemon's environment, not in the shell of whoever is using the browser. If you rely on an agent, start it before the daemon and restart the daemon after restarting the agent. A gateway installed with `gridctl service install` does not inherit the shell. A `/tmp` agent socket is not written into the unit. See [Run as a service](installation.md#run-as-a-service) and [ssh agent not available](troubleshooting.md#ssh-agent-not-available).

gridctl does not read `~/.ssh/config`. Per-host `IdentityFile` entries have no effect, which is why an SSH URL that works with the `git` CLI can still fail here. For a private pack the dependable options are an HTTPS URL with `--vault-key`, or `--ssh-key` naming the key explicitly.

## Carrying a stack

An optional `stack:` field names a stack file inside the same repository (`stack: stack.yaml`, or the equivalent mapping `stack: {file: stack.yaml}`). A mapping with `extends` is refused ([Extending another pack's stack](#extending-another-packs-stack)). The path is slash-separated, relative, and must stay inside the repo. `pack add` reads it without expanding variables or vault values. An inline credential in a recognized sensitive field, a missing file, or an `extends` chain or source path that leaves the repository is recorded as unresolved (`stack:<path>`) and the rest of the pack still imports. Nothing from the carried stack is expanded against the vault at add time. Relative `file:` paths and volume sources that start with `./` or `../` resolve against the stack file in the pinned checkout when that daemon starts. An absolute `file` path is kept as written and is not rewritten into the checkout. A `~` volume source still resolves against the home directory, not the checkout. `pack add` refuses a config `file` that escapes the repository, is missing (a directory counts as missing), or needs `~` or variable expansion before it can be anchored. That row is unresolved (`stack:<path>`) and the rest of the pack still imports.

When the stack resolves, `pack add` copies the pinned commit to `~/.gridctl/packs/<pack-name>/<commit-sha>/`. `pack apply` starts the daemon from that checkout, never from the shared clone cache. The copy skips symlinks, refuses paths that resolve outside the clone, and fails the import of the stack (not the rest of the pack) if the repository exceeds 5 MiB per file, 5000 files, or 64 MiB total. Directories are mode `0700`; files are `0600`, or `0700` when the source was executable. A later `pack add` of the same commit reuses the checkout when the stack file is still there.

`pack apply` runs the stack step first. It starts the daemon, leaves it unchanged when the running state file already points at the pinned stack, or replaces a daemon whose state file lies under `~/.gridctl/packs/<pack-name>/`. That last case is a path heuristic: the state file records `StackFile` and no pack owner, so a daemon you started yourself with `gridctl apply` on a path inside that directory is replaced too. A same-named daemon running from any other path is skipped (`skipped-running`, detail `stack '<name>' is already running from <path>`) unless you pass `--force`. Required pack variables that are unset skip the launch (`skipped-variables`) and list one `gridctl var set KEY` per key. A locked variable store is not reported as `skipped-variables`. In a terminal the launch prompts for the passphrase once, as `gridctl apply` does; without one it fails and the row is `error` with the locked-store message, because the keys may already be stored ([Vault is locked](troubleshooting.md#vault-is-locked)). `--dry-run` reports `would-start`, `would-replace`, or `unchanged` and does not call the launcher. Deploy writes nothing of its own to stdout; the pack table is the outcome. A failed launch is an `error` row whose detail is the daemon startup error ([daemon failed to become ready](troubleshooting.md#daemon-failed-to-become-ready)).

Wiring uses that daemon's port on `started`, `replaced`, and `unchanged`, and on dry-run `would-start` or `would-replace` when a port is already known. A dry-run start with no known port reports `would-link` and does not call the wiring engine. Every other stack outcome skips wiring with detail `pack stack is not running` and remediation `resolve the stack row above, then re-run 'gridctl pack apply <name>'`.

`pack status` puts the stack row first. `in-sync` means the running `StackFile` is the pinned path. `stale` means it is running from an older checkout under the pack directory (attention; the detail names that commit when known, and the remediation is `re-run 'gridctl pack apply <name>'`). A daemon still running from `~/.gridctl/packs/<name>/composed/` reads `daemon is running from a composed stack left by pack boosters`. `drifted` means a same-named daemon is running from any other path (attention; the detail names that path). `missing` means nothing is running and is not attention. `target-missing` means the checkout or stack file is gone (attention; remediation `re-run 'gridctl pack add'`). A stack-only pack reports applied when the stack is `in-sync` or `stale`. A projected pack without a stack is unchanged.

After a successful replace, other commit directories under that pack that no running daemon references are removed. `pack remove` stops a daemon only when its `StackFile` is under the pack checkout, then deletes `~/.gridctl/packs/<pack-name>/`. A stop or checkout-delete failure returns before the pack record is trimmed, so the next remove can retry. A same-named daemon running from elsewhere is not stopped. A real remove gets no stack row and still deletes the pack checkout, because that daemon's stack file is not under it. `--dry-run` reports `would-remove` for the checkout and says the running daemon is not pack-owned and is left running.

The launcher is CLI-only. `POST /api/packs/{name}/apply` and the web UI return `skipped-unavailable` with detail `stack deploy is not available over this interface` and remediation `run 'gridctl pack apply <name>' from the CLI`. They do not start or stop the gateway, and they do not write `gridctl-pack.lock.yaml`. `DELETE /api/packs/{name}` cannot stop a daemon either. If a pack-owned daemon is running, that row is `skipped-unavailable` with remediation `gridctl destroy <name>`, and the daemon, checkout, and pack record all stay so `gridctl pack remove` can finish the job. A REST dry-run still reports `would-remove` and a stop for that daemon; the preview does not mean REST can perform the stop. Stop the daemon with `gridctl pack remove` before removing the pack from the web UI. A carried stack's own `link:` block is ignored; pack `wiring:` and `clients:` apply instead, and add warns `stack declares link:; pack wiring (wiring:/clients:) applies instead and link: is ignored under pack apply`. `gridctl status`, `gridctl destroy <name>`, `gridctl reload`, and `gridctl logs` work on the pinned checkout the same way they work on a stack you applied yourself. A carried stack still updates through replace, not hot reload. `gridctl enable` and `gridctl disable` on a checkout under a locked pack write `~/.gridctl/overrides/<pack-name>.yaml` instead of the checkout, including with `--no-override`. A different `--override` is refused. `pack apply` starts with that file when it exists. Under `--watch`, gridctl creates `~/.gridctl/overrides/` (mode 0700) if it is missing, then creating or deleting the override file reloads without modifying the checkout. `pack status` stays `in-sync` and names the override in the detail when the file is present. Editing the override and running `gridctl reload` applies the change without modifying the checkout.

## Interplay with the standalone verbs

Packs add bookkeeping, not a second write path. `gridctl skill project sync`, `gridctl skill update`, and `gridctl project sync --kind wiring` keep working on pack-managed resources; a plain re-sync never strips the pack tag. One pack owns a resource at a time: applying a pack over a resource tagged by another pack refuses that resource until one manifest gives it up.

## REST and web UI

Pack import, and skill, agent, hook, rule, and wiring projection, are available over HTTP: `GET /api/packs` (list; `counts.hooks` when hooks were imported), `GET /api/packs/{name}` (detail with per-resource state rows, including per-client hook projection), `POST /api/packs` (add from git, behind the same blocking security scan, which includes hooks and refuses the whole import on any hook finding; also the update path against an already-imported origin, where a hook whose bytes differ from its pin is held and listed in `held_hooks`; a resolved stack is pinned and not started; `locked` and `ignoreLock` match the CLI flags), `POST /api/packs/preview` (read-only manifest resolution, no checkout; `hooks` lists resolved hook definitions and their findings), `POST /api/packs/{name}/apply` (`clients`, `force`, and `dry_run` only; no `port`, no daemon start or replace; hook rows match the CLI, including `skipped-unsupported`), and `DELETE /api/packs/{name}` (cascade preview and removal; no daemon stop; hook projections are unsynced first; a hook whose unsync rows are not all `removed` or `already-gone` is kept instead of deleting the registry hook, sidecar, and pin). Rule fragment projections still retract by pack tag. The store file of every rule the pack record lists is removed whether or not a projection existed. A locally modified rule, including one with no recorded provenance, is kept (`skipped-drift`, listed in `kept` as `rule/<name>`) unless `force` is set. An unreadable rule is kept with an `error` row the same way, including when `force` is set. `dry_run` reports those keeps. A kept rule leaves the pack record in place. A compiled client document is refreshed by the next `gridctl ctx sync`. If that removal leaves the fragment store empty, that sync reports that no fragments exist and leaves the compiled document in place. See the [API reference](api-reference.md#packs). The web UI's Library workspace surfaces installed packs in its Packs segment, lists pinned external sources under the origin (name, repository, ref, and short commit), labels a preview resource from an external source as `<name> from <source>`, and shows stack, fragment, and lock rows with their detail and remediation. Pack detail groups hook rows under Hooks after Rules; a hook's name links to it in the Library, except a hook missing from the registry, which has no link. The pack card shows a hook count, and the remove dialog preview lists hooks with the other resources. The import wizard review step and the update dialog list each security finding under its `kind/name` (with its source and whether it blocks the import) before the trust checkbox, with non-printable characters escaped; the scanner's regex is labeled as a matched rule, not shown as pack content. The review step lists hooks by name and shows `Lock: honored`, `stale`, or `absent` from the preview. The Library Hooks segment is `/library?kind=hook`. It does not collect per-source credentials, and it has no deploy or lock button. The remove dialog preview lists `would-remove` and `skipped-drift` rows only, so an unreadable rule's `error` row is not shown. The aftermath toast's first sentence still says the kept members were locally edited. Its second sentence is the first remediation on a kept row, or `Adopt the edits or remove with overwrite to finish.` when none of those rows has one.

Status rows for rules report per-client projection state once a pack is applied (drift and staleness per fragment-file projection; a compiled client's whole-document state stays in `gridctl ctx status`), with a store-presence row for a rule that was imported but never projected.

## Extending another pack's stack

Pack boosters were removed in `v1.0.0-rc.11`. A manifest that declares `stack.extends` is refused by `pack add` (including `--dry-run`), preview, and `pack lock` with `stack.extends: pack boosters were removed in v1.0.0-rc.11; move the fragment's mcp-servers, resources, and variables into a stack file`. The pack [override file](config-schema.md#override-files) cannot add a server to a pack-carried stack. To keep one gateway, copy the base pack's stack into your own stack file, add the fragment's `mcp-servers`, `resources`, and `variables`, and apply that file yourself. The copy no longer follows updates to the base pack. Alternatively, fork the base pack and add the fragment's entries to its stack.

A pack imported as a booster by an earlier release keeps its record. `pack status` shows a `stale` stack row on it and a `stale` `fragment` row on its base, each with `gridctl pack remove <booster>`. `pack apply <booster>` exits 1 and projects nothing. `pack apply <base>` reports the stack row as `error` and does not touch the daemon until every such record is gone. The base daemon keeps running the composed file until then. Clear it with:

```bash
gridctl pack remove "${BOOSTER:?Set BOOSTER to the old booster name}"
gridctl pack apply "${BASE:?Set BASE to the base pack name}"
```

`pack remove <booster>` never stops or restarts a daemon. It deletes the booster's checkout and, once nothing uses it, `~/.gridctl/packs/<base>/composed/`. `pack apply <base>` then replaces the daemon onto the pinned stack.

## Lock file

`gridctl-pack.lock.yaml` sits next to the manifest. `gridctl pack lock` writes it. `pack add` and every reconcile never do. The digest is `sha256:` over the canonical JSON of `sources` (with `auth` stripped) and an `extends` key that is always empty, kept so existing digests do not change. Comments, formatting, credential references, and every other manifest field do not stale the lock and never appear in it.

```yaml
version: 1
pack: netops-team
manifestDigest: sha256:…
sources:
  netops:
    repo: https://gitlab.example.com/network/netops-copilot.git
    ref: v2.3.0
    commit: 7f3a1b2c…
```

A matching lock is `honored`: each source is cloned at its locked commit, not its ref. A stale lock (digest differs, a source was added or removed, or the file is missing under `--check`) is reported and refs are resolved as today, unless `--locked`, which exits 1 before any write. `--ignore-lock` reports `ignored` and resolves refs. `--locked` and `--ignore-lock` together are exit 2. A lock with `version` greater than 1 is exit 2. An unreachable locked commit is unresolved (`locked commit <short> is not reachable at <repo>`); the lock is not bypassed for that source. A transport failure stays a source error, not unreachable. An `ssh://` URL may include a username and no password (`ssh://git@host/org/repo.git`). That username is a login name, not a credential, and the lock records it. An https URL with userinfo, or an ssh URL with a password, is refused.

`skill update` of a lock-pinned member refuses with `source is locked by <pack>; update the pack lock (gridctl pack lock in the pack repository, then gridctl pack add), or re-run with --ignore-lock`. `--ignore-lock` updates it. `skill update` with no name prints that refusal as a warning and continues. The background update checker is unchanged.

An `extends:` map in an existing lock is ignored.

CI:

```bash
gridctl pack lock --check
```

Exit 1 means the lock is missing, the digest differs, or a source was added or removed. `--check` prints `gridctl-pack.lock.yaml is stale: <reason>`, or `gridctl-pack.lock.yaml is up to date` on exit 0. Run `gridctl pack lock`, commit the file, and `--check` exits 0. Editing a comment, or a credential reference, does not stale the lock.

`skills.lock.yaml` stamps version 9 when a pack record has a non-empty `hooks` list, and version 8 when a pack record has `lock` or `fragment`, or a member source has `locked_by`, and no hooks. Packs without those keep their previous stamp. An older gridctl refuses a version 9 file with the existing newer-gridctl error. A recorded `requires` does not stamp a new version. An older reader drops that key on its next write. An older gridctl refuses a version 8 file, including unrelated skill updates. Remove the pack with this build before downgrading.

## What packs deliberately do not have

No enable/disable state (imported and projected are the only states), no dependency on another pack (sources cannot be packs), no interactive configuration prompts (secrets flow through the existing `${var:KEY}` vault mechanism), no gateway start, stop, or reload from the REST API or the web UI, no hook execution (hooks are projected to Claude Code, to OpenCode as a generated plugin that runs the pinned script, to Copilot CLI as a generated hook file that runs it in exec form, and to Antigravity as one owned key in its shared hooks file; other clients are reported), and no marketplace or index (`pack add` points at a git repo you chose, with the same trust gate as `skill add`, and each external source is pinned by commit).

See `examples/portable-pack/` for a complete pack repo layout.
