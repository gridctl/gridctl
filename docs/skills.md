# Skills

To import a single skill, start at the root of a team repository containing `skills/incident-triage/SKILL.md`. Review the instructions and supporting files first. `gridctl init` doesn't create this directory.

```bash
gridctl skill add ./skills/incident-triage
gridctl skill list
```

In a gridctl checkout, substitute `./examples/portable-pack/skills/incident-triage` for the directory above. Importing that skill alone doesn't install its `block-force-push` hook. Projection and status report `requires hook block-force-push: not enforced` without changing the exit code. See [hook requirements](hooks.md#requireshooks).

`gridctl skill project sync incident-triage --clients claude-code` installs just that skill for Claude Code. `pack apply` handles the pack's full selection. To undo the standalone installation, run `gridctl skill project unsync incident-triage` to withdraw its projections across clients, then `gridctl skill remove incident-triage` to remove the registry entry.

Check the state. A fresh import normally activates the skill. For a draft, review the body and run `gridctl activate incident-triage` with the gateway running. Activation makes it eligible for exposure. Linking a client only sets up the connection. Check the [channel matrix](#how-skills-reach-the-model) before choosing MCP delivery or a local file.

For shared distribution see [Packs](packs.md). For instructions that apply across projects check [global context coverage](global-context.md#write-strategies).

## What a skill looks like

A skill is one directory under `~/.gridctl/registry/skills/<name>/`. `SKILL.md` is the only required file (frontmatter on top, markdown body below), and a prose skill needs nothing else. A skill may also ship any other files and directories the body refers to. `scripts/`, `references/`, and `assets/` are organizing conventions from the Agent Skills specification. They limit what gridctl installs only when a git skill's `SKILL.md` sits at the clone root.

```markdown
---
name: incident-triage
description: Walk an SRE through the first 10 minutes of a production incident
state: active
---

# Incident triage

When an alert fires, work through this checklist in order. Don't skip steps even if you think you know the cause.

1. Confirm the alert is real. ...
2. Identify the blast radius. ...
3. Decide on a mitigation. ...
```

The frontmatter follows the [agentskills.io spec](https://agentskills.io/specification). gridctl adds one optional extension: `state:` (`draft` / `active` / `disabled`), which controls whether the registry serves the skill. Only `active` skills surface to MCP clients.

`description` must be nonempty. Validation warns when the decoded description exceeds 1,024 Unicode code points. The warning alone does not block import. The validator counts spaces and combining marks separately, so `é` (U+00E9) counts as one code point and `e` followed by U+0301 counts as two.

The Library editor's counter and input limit use UTF-16 code units. A character outside the Basic Multilingual Plane takes two units in the editor but counts as one code point during validation.

Frontmatter keys gridctl does not model (client extensions like `argument-hint` or `disable-model-invocation`) are preserved through import, sync, and editor saves. gridctl never interprets them; they ride along so projected skills keep working in the clients that read them. Values and types are preserved; key ordering, comments, and scalar formatting (quoting, numeric representation) may normalize when gridctl rewrites the file.

## How skills reach the model

Three channels, complementary and per-client.

**MCP prompts (always on).** The registry implements the MCP `prompts/list` and `prompts/get` endpoints. A connected client that renders prompts can present each active skill allowed by exposure policy as a prompt the user can invoke; `prompts/get` returns the post-frontmatter body verbatim. Prompts are user-invoked: the model does not discover them on its own. When the stack declares a `skills:` exposure policy, denied skills are filtered from both prompt and resource surfaces; see [Skill pins and exposure policy](#skill-pins-and-exposure-policy).

Downstream MCP servers that declare `prompts` or `resources` are aggregated beside the registry. Their prompts are named `<server>__<prompt>`. A prompt name that matches a registry skill keeps the registry entry and drops the downstream prompt. Resource URIs are not rewritten. Reads of `skills://registry/` and legacy `prompt://` still go to the registry. Client and group scoping apply to downstream servers, not to registry skills.

**File projection (opt-in).** `gridctl skill project sync <skill>` places selected active skills into native client skill directories, where a client can use the description to decide when to load them. See [Projecting skills into clients](#projecting-skills-into-clients).

**Skills over MCP (always on with registry content).** The gateway declares
`io.modelcontextprotocol/skills` with `directoryRead: true` beside `resources`
on `server/discover`. Handshake clients receive the declaration on `initialize`
only if they declare that extension themselves. Such clients can call
`skills/list`, `skills/get`, and `resources/directory/read`. The stateless
generation supports these methods without session negotiation. The extension
disappears when the registry client is removed.

`skills/list` returns active, policy-visible skills in name order. Each entry
contains `uri`, the served document's `frontmatter`, and a `resources` manifest
of file URIs, SHA-256 digests, and byte sizes. A skill whose manifest cannot
be built is omitted, with one daemon warning per skill per registry generation,
and the other skills are still listed. `skills/get`, directory reads, and file
reads for that skill return the error. Denied skills are filtered before any
manifest hash. Read
`skill://registry/<name>/SKILL.md` and its supporting files with `resources/read`;
this read path also works for handshake clients without extension negotiation.
`resources/list` includes this document alongside `skills://registry/<name>`.
The global `skills:` policy applies on every call, including group endpoints;
per-client registry scoping is not supported. No resource-change notifications are
advertised or sent.

Served `SKILL.md` bytes are the canonical `registry.RenderSkillMD` rendering
with `state` removed, matching the skill pin's canonical hash. Frontmatter
includes preserved extension keys and `acceptance_criteria`. Supporting files
use their raw bytes. Dot-prefixed components, `.tmp` files, symlinks, irregular
files, and nested skill trees are excluded. Files are read-only, and relative
references in the body are not rewritten.

Nested skills have two deviations from the extension specification. A child's
URI is `skill://registry/<child>/SKILL.md`, rather than the spec's prefix-based
`skill://registry/<parent>/<child>/SKILL.md`. Its files are absent from the
parent's manifest, although the spec requires their inclusion. Hosts must take
the child's URI from `skills/list`; the child's directory cannot be browsed
under its parent's URI.

The [compatibility baseline](../tests/integration/skills-extension-baseline.md)
records these deviations, retained legacy resource entries, and the tested
conformance version.

A manifest exceeding 512 entries (including `SKILL.md`) or 16,777,216 bytes
becomes `"resources": "dynamic"`. Files remain readable and fully hashed for
pins, but conforming hosts may decline to load a dynamic skill. The daemon
warns once per skill per registry generation, and `gridctl skill list` prints
a warning after its table. `gridctl skill list --json` adds `manifest.digest`
(the composite hex used by `skill pins approve --expect`), `manifest.files`,
`manifest.bytes`, and `manifest.dynamic` when the manifest can be hashed. An
unreadable skill keeps its row, omits `manifest`, sets `manifest_error`, and
does not fail the command. `GET /api/status` and each gateway
entry in `gridctl status --json` report declared `extensions`.

Not every linked client can use every channel. Skills over MCP support in the
following clients is unverified; server conformance alone does not establish
host support:

| Client | MCP prompts | Projected files | Skills over MCP |
|---|---|---|---|
| Gemini CLI, Cursor, Windsurf | ✓ (slash commands / picker) | No projection target in v1 | Unverified |
| Claude Code | ✓ | ✓ (`~/.claude/skills/`) | Unverified |
| Zed, Goose, OpenCode, VS Code, Grok Build | varies | ✓ (`~/.agents/skills/`) | Unverified |
| Antigravity | ✗ (tools-only MCP client) | ✓ (`~/.gemini/config/skills/`) | Unverified |
| Claude Desktop | partial (prompt attachments) | ✗ (skills are account-level uploads) | Unverified |
| AnythingLLM | ✗ (tools-only) | ✗ (plugin-based skills, no SKILL.md) | Unverified |
| LM Studio | unverified (no documented prompt UI in chat) | ✗ (no skills directory; system prompt is per-chat) | Unverified |

For Antigravity and Grok Build, projection remains the documented skill delivery path.

There is no template expansion, no variable substitution, no execution layer. The body is the artifact. If you write `{{servername}}` in your skill, it surfaces to the client as the literal string `{{servername}}`; the client may choose to fill it in, but gridctl never does.

## Authoring in the Library workspace

The web UI's Library tab (⌘2 in the unified shell, also available as the detached `library-window` page) is the primary authoring surface.

- **List** every skill in the registry. Filter by state (`active` / `draft` / `disabled`) or search by name and description.
- **Create** a new skill: gridctl prompts for the name, populates default frontmatter, and opens the editor on the body.
- **Edit** the body and frontmatter inline. The SkillEditor renders a side-by-side YAML form (for frontmatter) plus a markdown editor (for the body), with validation against the agentskills.io schema. Each open loads the stored body, including a reopen of the skill just saved; until it arrives, the body field is read-only and Save is disabled. After an editor save, Take upstream, or a sync, the inspector's Instructions tab reloads the body in place. Closing with unsaved body or frontmatter edits asks before discarding them. Reload or tab close prompts while those edits are pending. While the editor is open, the shell's workspace shortcuts, pills, command palette, and status bar are inactive; a toast's View action asks before discarding the edits, and "Discard & leave" closes the editor and opens the requested page. A skill that has just loaded its body is not treated as dirty. An acceptance criterion opens as GIVEN, WHEN, and THEN fields only when it is exactly `GIVEN ... WHEN ... THEN ...`; any other criterion opens as one multi-line text field and is saved unchanged unless you edit it. A GIVEN/WHEN/THEN row with only some fields filled is marked incomplete and is not saved, so Save and Fork ask before dropping it. Validation checks the same object a save sends (`POST /api/registry/skills/validate` with `skill`), and clicking the validation indicator lists every error and warning. Deleting a supporting file from the editor asks first. That delete removes the file and does not write a backup.
- **Activate / disable** a skill via the state badge. Disabled skills stay on disk but are dropped from `prompts/list` responses.
- **Delete** a skill: removes the directory from the registry.

The search field is named "Search skills". It filters as you type, matches the name and description, and keeps the query in `q`. A query with no matches names the query and offers Clear search; that is not the first-use empty state. Agents, Hooks, and Packs use the same field, named for that segment. Proposals use the same field and match the target, id, kind, and path. Context has no search field.

On `/library`, `/` focuses that search field and selects its text. `j` and `k` move the open item in on-screen order in Skills, Agents, Hooks, Packs, and Proposals. With nothing selected, `j` opens the first visible item and `k` the last. Arrow keys, Home, and End do the same when focus is on the page or inside the list. `n` opens a new skill, and only in Skills. These keys do nothing while typing in a field or while a dialog is open, including the skill editor. Context does not use them. Movement changes which item is open. It does not change a Skills multi-selection. The detached Library window does not bind these keys.

A Skills multi-selection can include skills the current filter hides. The bulk bar then says how many are not shown by the current filter. Disable and Delete each confirm first, list every selected name, and, when any are hidden, say how many of these are not shown by the current filter. A hidden name is marked "not shown". Enable does not confirm. If every delete succeeds, the selection is cleared. If some fail, the error names up to three of them and then how many more, and every skill that was not deleted stays selected. The reason for each failure is available on hover. A cancellation is not counted as deleted or as failed, and that skill stays selected. If the open skill was deleted, it is dropped from `selected`.

Clicking a supporting file, in the inspector's Files tab or the editor's Files section, shows its contents as read-only text under the tree. Close preview, or clicking the open file again, dismisses it. A file larger than 256 KB, or one whose type is not previewed (images, PDF, archives, fonts, and similar), is not fetched. A file that contains a NUL character reads "Binary file, no preview." Markup is shown as text, not rendered. A failed preview shows the error and Retry. Changing skills closes the preview.

A failed registry fetch is not an empty skills list. With no skills loaded, the list says "Skills unavailable" and offers Retry. When skills are already listed, a banner names the failure and the grid stays. An unconfigured registry still shows "No skills registered". On `/library` that empty state reads "Create a skill or import one from a git repository." and offers New skill and Import from git. The detached Library window keeps "No skills registered" and "Create a SKILL.md to get started", without those buttons. A skill's file tree shows "No supporting files" only after its file list loads; a failed fetch shows the error with Retry. Agents, Hooks, Packs, and Proposals use the same pattern with their own titles ("Agents unavailable", and so on). Context says "Global context unavailable". The detached Library window still says "Library unavailable". See [a workspace says a feature is unavailable](troubleshooting.md#a-workspace-says-a-feature-is-unavailable).

The Library is backed by the REST endpoints under `/api/registry/skills/*` (see [`docs/api-reference.md`](./api-reference.md)). Everything you can do in the UI you can also do over HTTP.

The main Library and detached editor share [gateway credential re-entry](config-schema.md#browser-credentials). If a save succeeds but its follow-up registry refresh is rejected, the detached editor stays open for verification. Verification resumes the read without repeating the save. A close that does run, including after save or discard, does not show a browser leave prompt.

## Managing skills on the CLI

The CLI imports, lists, validates, activates, pins, updates, and removes skills. It does not create or edit a skill body; that is done in an editor or the Library workspace. Use these when scripting or working without the UI.

| Operation | Command |
|---|---|
| List skills | `gridctl skill list` |
| Show a skill's metadata | `gridctl skill info <name>` |
| Activate a draft skill | `gridctl activate <name>` |
| Validate a skill's frontmatter | `gridctl skill validate <name>` |
| Import skills from a git repo or local directory | `gridctl skill add <repo-url-or-directory>` |
| Import skills from a client home directory | `gridctl skill import <client>` (or `gridctl import <client> --kind skills,agents`) |
| Update imported skills (alias `sync`) | `gridctl skill update [name]` |
| Try a skill temporarily before importing | `gridctl skill try <repo-url>` |
| Pin an imported skill to a ref | `gridctl skill pin <name> <ref>` |
| Remove a skill | `gridctl skill remove <name>` |

See [`docs/cli-reference.md`](./cli-reference.md) for the full flag set.

## Git-imported skills

Skills don't have to be authored locally. `gridctl skill add <repo-url>` clones a remote repository, walks it for `SKILL.md` files, and pulls each one into the local registry. Pin to a ref with `gridctl skill pin`; refresh with `gridctl skill update` (also available as `gridctl skill sync` for parity with the Library page's "Sync sources" action). With no name argument, every imported skill is checked; pinned sources (tags like `v1.0.0` or full commit SHAs) are skipped unless updated explicitly. Updating a skill, agent, or hook imported from a pack repository also re-imports that pack's hooks under the same scan and `--trust` gate. A skipped hook is named, and a named update that skips one exits 1. A hook whose bytes differ from its pin is printed as `Held hook` and waits for pin approval. See [Hooks](hooks.md#re-import-holds-changed-bytes). Updating one skill that came from a pack external source refreshes that member's recorded skill and agent names only, even when the external repository ships more. It does not re-import the pack repository's hooks. A source pinned by an honored pack lock is refused unless `--ignore-lock`; a bulk update warns and continues. See [Lock file](packs.md#lock-file). `gridctl skill add <other-repo> --source-name <pack>/<source>` is refused when the repository differs: `source "<pack>/<source>" belongs to pack "<pack>" and records <repo>; refusing to re-key it to <other>; run 'gridctl pack remove <pack>' and add the pack again to point this source at a new repository`. The same refusal applies when `pack add` sees a source name whose pinned repository changed. Sync preserves each skill's enable/disable state and refuses to overwrite locally-edited SKILL.md files unless `--force` is passed.

Import installs the skill's other files beside the rendered `SKILL.md`. A skill that lives in its own directory (the usual `skills/<name>/SKILL.md` layout, every local-directory import, and every client-home import, including when that path is `.`) is copied whole: root helpers, vendored trees, and the conventional `scripts/`, `references/`, and `assets/` directories all install. Symlinks, irregular files, root names starting with `SKILL.md.`, nested skill directories, and dot-prefixed entries are skipped, each with a warning. A git skill whose `SKILL.md` sits at the clone root keeps the three-directory allowlist plus top-level `LICENSE`, `NOTICE`, and `COPYING` files, because the clone root holds the repository's own files. Dot-prefixed entries are not installed in that layout either: one inside an allowlisted tree is named, and one at the clone root, including `.git`, is left out and not named. One warning names up to five other root entries that were not installed (`repository-root skill: N entries outside scripts/, references/, and assets/ were not installed`). Per-file size (5 MiB), per-skill file count (500), and total size (50 MiB) are capped. A skill whose files exceed a cap is skipped with the cap named, including files that used to sit outside the allowlist and were ignored.

Re-importing an own-directory skill replaces the installed directory except `SKILL.md`, its `SKILL.md.*` backups, and dot-prefixed files such as `.origin.json`. A directory that contains its own `SKILL.md`, at any depth, is a separate registry skill. Re-import leaves that directory in place and does not name its files as removed. A file deleted upstream is removed and named in a warning (`<skill>: <path>: removed (no longer in source)`). A file you add by hand beside `SKILL.md`, or under any installed directory that is not a nested skill, is replaced on the next sync, since the registry has no per-file manifest to tell a hand-added helper from an imported one. A repository-root skill still replaces only `scripts/`, `references/`, `assets/`, and the license metadata files, reports those removals the same way, and leaves everything else alone.

Supported auth flows for private repos:

- `--vault-key <key>`: resolves the token from a `${var:KEY}` entry. The reference is persisted and re-resolved on a later update, which makes it the right form for a long-running daemon.
- `--auth-token-stdin`: reads an HTTPS personal access token from stdin, keeping it out of shell history and out of the process list. `--auth-token -` is equivalent. The token is not persisted.
- `--auth-token <pat>`: the same token as a literal argument, kept for CI ergonomics. A literal value prints a warning, because it lands in shell history and is visible to anyone who can run `ps`. The token is not persisted.
- `--ssh-key <path>`: SSH private key path. The absolute path is persisted (never the key material) and reused on a later update. Set `GRIDCTL_SSH_KEY_PASSPHRASE` for an encrypted key; the passphrase is re-read from the environment on every use and is not stored.

gridctl does not read `~/.ssh/config`, and a daemonized gridctl inherits `SSH_AUTH_SOCK` only from the shell that started it, so an SSH URL that works with the `git` CLI can still fail. A user service does not inherit the shell agent. See [troubleshooting](troubleshooting.md#ssh-agent-not-available) and [Run as a service](installation.md#run-as-a-service).

The Library import wizard is the web form of `skill add` for git sources and absolute local directories. Its source field accepts any `scheme://` URL, `git@host:path`, or an absolute path (starting with `/` or a Windows drive such as `C:\`); anything else is refused inline before a request is sent. The daemon decides whether the value is a git repository or a local directory on its host, and a local directory takes no ref or path. When a selected skill has scan findings or the name of an existing skill, Browse leads to a Configure step (the footer button reads Next); otherwise Install imports the selection from Browse as `active`. On Configure, each skill row has its own "Activate after import" checkbox, and a skill left unticked imports as `draft` through the `noActivateSkills` request field. Every flagged selected skill is listed with its findings in one block, and Install stays disabled until that block's acknowledgment is ticked. The wizard sends `trust` only from a ticked skill or agent acknowledgment, and trust covers every skill and agent in the import, as `--trust` does. Changing the skill or agent selection clears the matching acknowledgment. A skill with no findings is labeled "no findings", which is not a claim that it is safe. When at least one skill or agent was imported, the result offers View in Library (which selects the item when exactly one was imported) and Import another, which returns to the source step with an empty URL; when nothing was imported, it offers Back to selection and Close. See [`POST /api/skills/sources`](api-reference.md#post-apiskillssources).

### Reconciling local edits (web UI)

A `SKILL.md` imported from git can be edited in the Library workspace. An edited
file is "drifted" from its installed snapshot, and the same protection the CLI
applies (`gridctl skill update` refuses to overwrite a drifted skill unless
`--force`) now applies to the web API:

- `GET /api/skills/sources` reports drift: each source carries `driftedSkills`
  and each skill entry carries `hasLocalEdits`.
- `POST /api/skills/sources/{name}/update` and `POST /api/skills/sources/update`
  accept an optional body `{ "force": bool, "skills": [..] }`. Without `force`, a
  drifted skill is skipped (reported as `skipped: "local edits"`) while its
  version tracking is advanced to the latest upstream commit, so it stops showing
  as an available update but its on-disk content and drift status are preserved.
  With `force: true`, the current `SKILL.md` is copied to `SKILL.md.pre-<sha>`
  next to it before being overwritten.
- `GET /api/skills/sources/{name}/skills/{skill}/diff` returns the local vs
  upstream `SKILL.md` (plus a unified diff) without writing anything to disk.
- `POST /api/skills/sources/{name}/skills/{skill}/detach` removes the skill's
  origin sidecar and lock entry so it becomes local-only.
- `POST /api/skills/sources/{name}/skills/{skill}/reset` backs up and
  force-restores a single skill to its upstream content.

The Library shows that explanation on the skill card, on Modified in the inspector, and on the editor's Local edits chip: a sync will skip the skill unless you overwrite.

A local-directory source uses the same skip text and does not advance hashes. `--force` backs that file up as `SKILL.md.pre-local`. See [Local directories and client imports](#local-directories-and-client-imports).

Skill content is never changed by any of this beyond the explicit overwrite a
`reset` or `force` sync performs. Note that import and save do normalize
frontmatter formatting (field order, quoting) while preserving every key and
value, so the registry copy is not byte-identical to the upstream file.

## Local directories and client imports

`gridctl skill add <dir>` imports a directory that is not a git repository root. Discovery, validation, the security scan, size caps, and `--trust`, `--force`, `--no-activate`, and `--rename` behave as they do for git. A path that does not exist, or a file, is still treated as a git URL. A git repository root keeps the clone path. The directory is resolved to an absolute path. A path inside the gridctl home (`~/.gridctl`) is refused: `refusing to import from inside the gridctl home: <path>`. `--ref`, `--path`, and the auth flags are an error on this path (`local directories do not accept --ref, --path, or auth flags`).

The lock key defaults to the directory basename. Importing a known location root (a path in the table below, not a child of one) uses that row's source name instead. If another source already owns the name, the import fails before it writes: `source "skills" already records /other/path; pass --source-name to import this directory under another name`. `--source-name` chooses the key, including for a git URL whose derived name is already a local source. An explicit name that differs from the key already tracking that same directory is an error. Pack import has no equivalent flag and fails the collision before it writes.

Local origins record `kind: local`, the resolved path, and a content hash. They have no ref and no commit. `gridctl skill update` re-reads that path, including agents in a source that also has skills. An unchanged tree reports already up to date. `--dry-run` on a change reports `update available (local content changed)`. A changed `SKILL.md` or any installed file is re-imported. A missing path, or a path that now resolves inside the gridctl home, is a per-entry error: a named update exits 1, and a bulk update warns and exits 0. Local sources are never pinned: `gridctl skill pin` exits 1 with `local sources have no refs to pin`. The background checker skips them, so a cached update badge does not cover a local directory.

When a skill's frontmatter name differs from its directory name, the local path installs under the directory name and warns: `name mismatch: frontmatter "x", directory "y"; installed as "y"`. The same fixture imported from git still installs under the frontmatter name. `gridctl skill list` shows `local-dir` in the Source column and the path in Repo. JSON adds `kind` (`git` or `local`) on imported rows. A skill with no origin stays `local` in that column and omits `kind`. `gridctl skill info` prints the path, content hash, and import time, plus `Client` and `Location` when the import recorded them.

`gridctl skill import <client>` reads home-scoped locations only. Project directories such as `.claude/skills` are not scanned; pass that path to `skill add`. `gridctl import <client> --kind skills,agents` runs the same importer, and `--kind all` also takes servers and context. `--trust` and `--no-activate` are accepted on both. Name-level `--select` and `--force` stay on `gridctl skill import`. A non-interactive `gridctl import` run without `--all` or `--yes` says to pass those flags.

| Client | Kind | Path | Source name |
|---|---|---|---|
| `claude-code` | skill | `~/.claude/skills` | `claude-code` |
| `claude-code` | agent | `~/.claude/agents` | `claude-code-agents` |
| `opencode` | skill | `~/.config/opencode/skills` | `opencode` |
| `opencode` | skill | `~/.claude/skills` | `claude-code` |
| `opencode` | skill | `~/.agents/skills` | `agents` |
| `opencode` | agent | `~/.config/opencode/agents` | listed and skipped |
| `agents` | skill | `~/.agents/skills` | `agents` |

Shared locations keep that row's source name whichever client you name. OpenCode agent files are skipped (`OpenCode agent dialect is not imported in this release`). Directories named `synced` or `anthropic-skills` under `~/.claude/skills` are skipped (`claude.ai sync directory`). A copy under the gridctl home, a path recorded in `project.lock.yaml`, or a directory that already carries `.origin.json` is skipped (`gridctl projection`). A dangling symlink is skipped (`dangling symlink`). A symlinked agent whose resolved parent is not named `agents` is skipped (`agent symlink target is not under an agents/ directory`). The same resolved skill or agent seen from a second client location is skipped (`duplicate`). A symlinked skill whose target is a direct child of a known skill location joins that root. Any other resolved skill target is its own root. External roots that share a basename are named `<name>-` plus the first eight hex characters of the path hash, and that name stays stable on re-import. `--dry-run` fills `source` with that key, including for an external root. An agent whose frontmatter `name` differs from the file name is selected by the file and installed under the frontmatter name.

```bash
gridctl skill add ~/skills/pcap-analysis
gridctl skill import claude-code --dry-run
gridctl skill import opencode --all
```

Text columns are `KIND NAME LOCATION ACTION`, with actions `imported`, `skipped: <reason>`, or `would import`. The summary counts distinct roots that imported something, not entries. `--dry-run` enumerates without writing or prompting. Without a terminal, pass `--all` or `--select`. Exit 0 means imported, dry-run, or nothing enumerated, including an all-skipped `--all` scan. Exit 1 means an unknown client, an unknown kind, a cancelled selection, an absent selected name, a source-name conflict, or every explicitly selected entry skipped on a real import. Exit 2 is an infrastructure error, including a newer lockfile. JSON (`--format json`) carries `schema_version`, `client`, `dry_run`, `entries` (`kind`, `name`, `location`, `source`, `action`, and `reason` when skipped), and `warnings`. `source` is the root's lock key and can differ from the client you named. Dry-run includes that key for external roots.

Importing a projection target, or a direct child of one (`~/.claude/skills`, `~/.agents/skills`, `~/.gemini/config/skills`, `~/.claude/agents`, `~/.config/opencode/agents`, `~/.copilot/agents`, `~/.gemini/agents`), or a path recorded in the project lock, prints one hint: `hint: projecting these to <client> would replace the originals; run 'gridctl skill project sync --client <client>' only after reviewing 'gridctl skill project status'`. A directory outside those roots does not. `~/.config/opencode/skills` is not a projection target, so importing it does not print that hint unless the path is also recorded.

A lockfile that contains a local source is stamped version 6. A lockfile without one keeps its previous stamp. An older gridctl refuses the whole file. Remove the local sources with this build before downgrading. A lockfile that records pack external sources, or a pack member marker, is stamped version 7. An older gridctl refuses that file too, including unrelated skill updates. Remove the pack with this build before downgrading. A pack lock state, a member `locked_by`, or a fragment record stamps version 8. A non-empty hook selection stamps version 9. An older gridctl refuses that file as well. Remove the pack with this build before downgrading. Files without those keys keep their previous stamp. A YAML `gridctl export --output` omits local sources from `skills.yaml` and prints `export: N local skill source(s) omitted from skills.yaml (local paths are not portable)`. JSON and stdout exports have no sidecar. `POST /api/skills/sources` accepts an absolute directory on the daemon host, and the Library import wizard sends an absolute path to that endpoint.

## Projecting skills into clients

If `incident-triage` is active and the exposure policy allows it, install it in Claude Code and check the result:

```bash
gridctl skill project sync incident-triage --clients claude-code
gridctl skill project status
```

The client decides when to read the files. The examples below are alternatives.

Nothing is projected by default. Name the skills to build an explicit projection set. `--kind hook` projects imported hooks instead: matcher groups into Claude Code settings, a generated plugin per hook for OpenCode, a generated hook file per hook for Copilot CLI, and one owned key per hook in Antigravity's shared hooks file, each with its own script copy. See [Hooks](hooks.md#projection). Hooks have no adopt.

```bash
gridctl skill project sync incident-triage                      # every available target
gridctl skill project sync                                      # re-sync the recorded set
gridctl skill project status                                    # SKILL / CLIENT / CHANNEL / STATE / TARGET
gridctl skill project unsync incident-triage                    # remove one skill's projections
gridctl skill project unsync --all                              # remove everything
```

Three targets in v1:

| Slug | Directory | Channel | Notes |
|---|---|---|---|
| `agents` | `~/.agents/skills/` | symlink | Vendor-neutral interop dir (Zed, Goose, OpenCode, VS Code, Grok Build). Always available; created on first projection. |
| `claude-code` | `~/.claude/skills/` | symlink | Requires `~/.claude` to exist. |
| `antigravity` | `~/.gemini/config/skills/` | copy (forced) | Symlink discovery is unverified in Antigravity, so this target always copies. |

`skill project status` lists only recorded projections, unlike `gridctl ctx status`, which enumerates every known client including never-synced ones. The asymmetry is deliberate: the context canon targets all clients by default, while skill projection is an explicit allow-list, so an empty table here means "nothing projected", not "nothing detected".

Skill projection is CLI-only: there is no `/api/project/skills` REST surface. Agent projection does have one (`/api/project/agents/*`, see the [API reference](api-reference.md#agent-projection)); the skills half stays on the CLI and the daemon's own reconcile loop.

Skills are projected by symlink where possible: the link points into the registry, so registry edits propagate instantly and a projected skill can never drift. `--copy` materializes copies instead (and copy-forced targets always do); copies get tree-hash drift detection, and a hand-edited copy is skipped on sync until you decide with `--force` (overwrite after a timestamped backup) or `unsync` (remove it).

Ownership is tracked in `~/.gridctl/project.lock.yaml`, the unified projection lockfile shared with `gridctl ctx` (older installs migrate their `skillsync.lock.yaml` automatically on the next sync). A destination gridctl did not create (a skill installed by `npx skills`, or by hand) is never clobbered silently: sync skips it with guidance, `--force` backs it up first, and `unsync` refuses to touch it at all. Backups land under `~/.gridctl/skillsync-backups/<client>/<skill>/`, never inside the client's skills directory, so a backup can never surface in a client as a phantom skill. While the daemon runs, the projection set reconciles automatically after registry changes: deactivating, deleting, or updating a projected skill removes or refreshes its projections without a manual re-sync.

### Model preferences

Skill and agent authors can declare a model preference in frontmatter (top-level `model:`, or `metadata.preferred-model`/`metadata.model` for spec-portable placement). gridctl surfaces the declaration in `gridctl skill list`, the REST API, and the Library (and, for rewritten projections, in `skill project status` as the `copy (model policy)` channel label and the JSON `model_value` field), together with a per-target honor matrix: Claude Code honors `model` on both skills (an inline, turn-scoped session override) and agents (a resolution input below the `CLAUDE_CODE_SUBAGENT_MODEL` env var and per-invocation parameters); the `agents` interop dir is consumer-dependent; Antigravity ignores it; rendered agent dialects drop the author's value and carry only an explicit per-client stack value (`model_preferences.agents.clients`), which the Library agent inspector shows on that target's honor row as `stack value <value>`. A preference is exactly that: a durable default, never enforcement.

The stack-level [`model_preferences:` block](config-schema.md#model-preferences) adds policy: per-scope defaults and per-name overrides (raise or lower), applied when projections sync with `rewrite: true`. The rewrite lands in projected files only; the registry canonical never changes, so skill pins cannot drift from policy. Because a symlink cannot carry a rewrite, an affected skill projection is forced to copy channel and status names the reason (`copy (model policy)`); removing the policy (or `rewrite: false`) restores the symlink on the next policy-aware sync. The daemon applies the loaded stack's policy on every reconcile; on the CLI, pass `--stack <path>` to `skill project sync`. A sync without stack context never reverts a rewritten projection; status shows `model policy: unknown (no stack loaded)` until a policy-aware sync decides. For rendered agent targets the stack sets a value per client in that client's vocabulary (`clients.opencode.default: anthropic/claude-sonnet-5-5`, for example); gridctl never translates a Claude alias, so a rendered target without a client value carries no `model:` key.

Pack interaction: packs re-import canonical skills and agents, and the next policy-aware projection re-stamps the operator's overrides, so a team default survives every pack update without hand-patching. Pack manifests do not carry model policy themselves; that stays operator stack config. Hooks have no model preference and no adopt.

### Adopt a hand edit

`--force` is not the only way out of a drifted copy. When the edit is worth keeping, pull it back into the registry instead:

```bash
gridctl skill project adopt incident-triage --client antigravity
```

Adopt reads the projected copy, backs up the registry's current `SKILL.md` as `SKILL.md.pre-<sha>` (the same convention forced updates use), writes the changed files into the registry skill, and re-syncs that one (skill, client) pair so it returns to in-sync. Other clients projecting the skill go stale until the next `gridctl skill project sync`, which is correct: the canon changed. Note the singular `--client` flag: adopt operates on exactly one pair, unlike sync/unsync's `--clients`.

Adopted files count as local edits in the update flow: `gridctl skill update` sees the registry copy diverging from its import origin and refuses to overwrite it without `--force`, exactly as if the edit had been made in the registry directly. One hand-edit vocabulary, whichever side the edit landed on.

Symlinked projections have nothing to adopt (the registry copy is the source of truth; edits made through the link are already in the registry), and adopt refuses empty or invalid projected content rather than truncating a skill. Exit codes follow the family convention: `0` adopted, `1` nothing to adopt, `2` infrastructure error. Hooks have no adopt. `gridctl skill project adopt --kind hook` exits 1 with a fixed refusal. Use `--force` to rewrite a drifted hook, or unsync to remove it.

Projections carrying a model policy rewrite adopt safely: the model keys are policy-owned, so adopt restores them to the author's canonical declaration before write-back. A copy whose only delta is the policy rewrite adopts nothing, and a real edit adopts without ever writing the policy-resolved value into the registry.

Two caveats. Projecting the same skill to both `claude-code` and `agents` makes clients that scan both roots (Goose, OpenCode, VS Code) discover it twice; sync warns when you do this. And projection places the whole skill directory, including `scripts/`, on paths agents actively load, so only project skills whose supporting files you trust. The security scan runs at `skill add` and `skill update` time, not at projection time, and it is a pattern scan rather than a sandbox: it reads the `SKILL.md` body and every text file being installed, by content sniff, not by extension, blocking on high-severity matches and reporting the rest as warnings. Treat installing a skill the way you would treat installing software: review what a package ships before projecting it.

## Skill pins and exposure policy

A skill gives the client instructions. A skill pin reports changed content while serving continues under the exposure policy. A changed hook is [held on re-import](hooks.md#re-import-holds-changed-bytes) until approved.

**Pins.** When the daemon first observes a skill, it silently records per-file SHA-256 digests over the whole document set: the canonical `SKILL.md` (hashed on its parse-rendered form, so frontmatter normalization from imports and editor saves never manufactures drift) plus every supporting file. Any later content change flips the skill to **pin drift**, which persists until a human approves (re-pins) or resets — the daemon never auto-clears it. Pin drift is a different fact from the Library's sync drift (local edits vs the last git import); both can be true at once. Pins live at `~/.gridctl/pins/skills/<stack>.json`, and pinning has no toggle: silent first-pinning is its only effect until something changes.

**Advisory findings.** The poisoning heuristics that scan tool descriptions (P001–P005) also run over skill names, descriptions, and bodies, and persist on the pin record. Findings are advisory, never a gate: heuristic scanners are demonstrably bypassable, so the content hash detects changes and findings inform the human reviewing it. Prose trips heuristics more often than tool schemas do (a security-tutorial skill legitimately quotes attack phrasing); approving a skill that carries unresolved findings requires a `--reason`, persisted on the record. `--reason` is accepted on every approval, not only over findings. Repeat `--evidence` with an opaque reference (a pull request URL, an issue, a review, a local report path). References are stored as text and never fetched. A credential-shaped reference, reason, or approver name (URL userinfo, or a value that matches a default redaction pattern) is refused before any file write. An approver name longer than 256 bytes is refused the same way. The `gateway.security.schema_pinning.scan` / `scan_ignore` knobs govern this scanner too. In the Library inspector, a Findings row that reports one or more advisory findings includes Review in Pins, which opens `/pins?kind=skill&skill=<name>&view=findings`. The Pin row's Review in Pins link, shown on pin drift, is unchanged and opens `/pins?kind=skill&skill=<name>&view=drift`. That drift review states that pin drift does not stop the skill from being served.

Context source drift warns and projection proceeds. See [Fragment pins](global-context.md#fragment-pins).

A change can also be staged for review before it lands. `gridctl propose` stores a diff against a skill with its base hash, evidence, and reason, and `gridctl proposals approve` applies it to a locally authored skill and re-pins it in one step, with the proposal cited in the approvals log. See [Proposals](proposals.md).

**Review.** `gridctl skill pins list|verify|diff|approve|reset` mirrors the `gridctl pins` contract: `--format json` with a `schema_version`, exit codes `0` (clean) / `1` (pin drift) / `2` (infrastructure), an opt-in `--fail-on-findings warn|critical` gate for CI, and `approve --expect <composite_hash>` to bind an approval to the reviewed diff. `list` reports pin status against the current registry content without writing, so a change shows as drift before the daemon syncs; the `LAST VERIFIED` column and `last_verified_at` are the time of the daemon's last sync. Each approval appends an entry (time, approver, bound hash, reason, and references) to `~/.gridctl/pins/approvals/skills/<stack>.json`. The record's `approvals` list is rebuilt from that log, newest first, and keeps the last 10 entries. Reset deletes the pin record and leaves the log, so a later pin still shows the prior entries. Removing a skill resets its pin and leaves the approvals log in place. The CLI resets a running daemon through its API. REST and the Library leave another running daemon's pin in place and name `gridctl skill pins reset <name> --stack <stack>`. A state file or pin file that cannot be read is left in place. `approved_by` is local attribution, not authentication, and a credential-shaped or overlong name is refused before it is stored. The same surface exists at `/api/skill-pins`, where `GET` returns the status recorded by the daemon's last sync. Not to be confused with `gridctl skill pin <name> <ref>` (singular), which pins a git *source* to a ref.

Pins and extension manifests use the same file set: dot-prefixed components,
`.tmp` files, symlinks, special filesystem nodes, and nested skill trees are
excluded. Skipping symlinks changes existing pins that included them. After
upgrading, run `gridctl skill pins verify`, inspect affected skills with
`gridctl skill pins diff <skill> --json`, and approve only the reviewed composite
with `gridctl skill pins approve <skill> --expect <composite_hash>` (plus
`--reason` when required). Copy a needed link target into a regular supporting
file inside the skill directory before reviewing if it must remain served.

**Exposure policy.** An optional `skills:` block in stack.yaml globally filters which registry skills are exposed and projected — see the [config schema](./config-schema.md#skills-exposure-policy). Denied skills disappear from `prompts/list`/`resources/list` and are skipped by projection sync, but they keep their registry state, stay visible in the Library and API flagged with the matching rule, and `gridctl apply` warns for every active skill the policy hides. Denial is never silent.

## Agent definitions

The import pipeline also understands Claude Code subagent definitions. `gridctl skill add` discovers any `agents/*.md` files (an `agents/` directory at the repo root or at any subdirectory root, the layout Claude Code plugin repos already use) alongside `SKILL.md` discovery, so a repo shipping `skills/` plus `agents/` imports as a unit:

```bash
gridctl skill add https://github.com/acme/agents
gridctl skill list --kind agent
```

Each imported agent lands verbatim at `~/.gridctl/registry/agents/<name>/AGENT.md` with the same `.origin.json` sidecar, lockfile tracking, and security scan skills get; the scan covers the agent body and frontmatter values (hooks and command strings live there), and findings gate the import behind the same `--trust` flow. An agent file must carry frontmatter with a `description`; the name comes from the `name` key or the filename stem, and must be lowercase letters, digits, and hyphens (no colons, which Claude Code refuses). Frontmatter beyond `name` and `description` (`tools`, `model`, `hooks`, `mcpServers`, `permissionMode`, vendor keys) passes through untouched: the stored file is byte-identical to the source. That `hooks` key is the Claude Code frontmatter passthrough. It is still passed through on the identity target and dropped on rendered targets. It is not a pack hook. Pack hooks live in `hooks/<name>/hook.json` and are projected separately. See [Hooks](hooks.md).

Projection is per-kind and always a copy of the single file:

```bash
gridctl skill project sync --kind agent          # all imported agents
gridctl skill project sync --kind agent reviewer # or by name
```

Four targets exist, gated by client detection. `claude-code` is the identity target: the canonical bytes land verbatim at `~/.claude/agents/<name>.md`. (Cursor reads that directory too, so it gets agents for free and needs no target of its own. Verified against the shipped Cursor bundle rather than documentation: a path predicate matching `.claude/agents/` feeds Cursor's subagent descriptors, and gates their `deletable` flag off, so Cursor lists the agents but treats the files as read-only. Client behavior changes, so re-check that predicate before relying on it.) The `opencode` (`~/.config/opencode/agents/<name>.md`), `copilot` (`~/.copilot/agents/<name>.agent.md`: VS Code Copilot does not read `~/.claude/agents`; its global agents live here), and `gemini` (`~/.gemini/agents/<name>.md`) targets render the definition into each client's dialect. Renders are deterministic and lossy: frontmatter keys the dialect cannot express (Claude `tools` on OpenCode, `hooks`, `mcpServers`, `model`, vendor keys) are dropped and reported in sync output and the status RENDER column. The author's `model` is always dropped; a stack's `model_preferences.agents.clients` value for that client is written in its place under `rewrite: true` (see [Model Preferences](config-schema.md#model-preferences)). Adopt is refused on rendered targets (adopt the `claude-code` projection instead, or unsync the pair and hand-maintain the client file). Ownership follows the dedicated-file model from `gridctl ctx`: a pre-existing hand-authored file at the destination is refused without `--force` (and backed up under `~/.gridctl/project-backups/agent/` with it), a hand-edited projection shows as drifted in `gridctl skill project status`, and `gridctl skill project adopt --kind agent <name> --client claude-code` pulls the edit back into the canonical store (backing up the prior `AGENT.md` as `AGENT.md.pre-<sha>`) instead of overwriting it. `gridctl skill update` then treats the adopted content as a local edit and refuses to clobber it without `--force`.

One Claude Code quirk worth knowing: it only watches agent directories that existed when the session started. If `~/.claude/agents` did not exist before the first `sync --kind agent`, restart Claude Code once to pick the agents up; subsequent syncs hot-reload.

The rendered dialects were verified against each client's documentation as of August 2026. They track formats gridctl does not own, so a client changing its format shows up as drift or a failed load in that client, never as damage to the canonical store.

### Agents in the web UI

The Library workspace carries Skills, Agents, Hooks, Packs, Context, and Proposals segments (agents at `/library?kind=agent`, hooks at `/library?kind=hook`, context at `/library?kind=context`, proposals at `/library?kind=proposal`). The Agents segment lists imported agents grouped by source with per-client projection chips, and each agent's inspector shows its frontmatter (with `tools` and `model` called out as per-client-translated), its body, and a Projection tab with the same state vocabulary the CLI prints: sync, unsync, and drift review per client (no diff is shown; the review names the client file to compare with `AGENT.md`), adopt on the identity target, and the lossy-render refusal spelled out with its alternatives when a rendered copy was hand-edited. Editing in the UI saves the whole file byte-verbatim behind the same blocking security scan imports run. Cmd+S or Ctrl+S saves the agent editor. While it has unsaved edits, reload or tab close shows the browser's leave warning, and a toast's View action asks before discarding them, as in the skill editor. The import wizard discovers agents alongside skills and lists them by name in the review step. The Hooks segment is described in [Hooks](hooks.md#hooks-in-the-web-ui), the Context segment in [Global Context Sync](global-context.md#quick-start), and the Proposals segment in [Proposals](proposals.md#review).

## What gridctl deliberately does not do

A short list of choices worth knowing about.

**Hook execution.** gridctl never executes content it projects and never interposes in a client's hook lifecycle. A pack hook is scanned before installation, content-pinned, and projected only from approved bytes. The guarantees are the scoped lint rule that denies `os/exec` under `pkg/hooksync` and `pkg/hookpins`, the reconcile regression test, and the designated scenarios in [adversarial regression gates](adversarial-regression-gates.md). See [Hooks](hooks.md#what-gridctl-deliberately-does-not-do).

**Execution.** gridctl 0.1.x removed the typed-skill execution surface (TS sandbox, Go plugins, run ledger, approval gates, agent IDE). Skills are prose; upstream clients are responsible for using them. If you need an agent runtime, reach for LangGraph / CrewAI / AutoGen / OpenAI Agents SDK and let gridctl be the MCP gateway underneath. The retired surfaces were `gridctl agent {init,dev,build,validate}`, `gridctl run`, the Agent IDE run ledger, `/api/agent/*`, `/api/playground/*`, and the Stage / Runs / Playground UI workspaces, while today's `gridctl runs` is the separate metadata-only record included in v1.0.0-rc.2, described in [Run records](usage-observability.md#run-records).

**`kind:` in the frontmatter.** File presence used to be the discriminator between flavors. With execution removed, skills are instruction documents delivered through the channels above; a `kind:` field does not select an execution mode. (Agents are a separate registry kind with their own `AGENT.md` convention, not a skill flavor.)

**Template expansion in the body.** The agentskills.io spec is permissive about body content; clients are free to interpret `{{...}}` placeholders however they like. gridctl does not template-expand them server-side; that policy belongs in the client, where the model and the conversation context live.

**A marketplace.** `gridctl skill add <git-repo>` is the closest thing, a per-repo distribution mechanism. There is no central index, by design; if you want to share skills, publish them as a git repo and others can `skill add` from it.

## References

- [agentskills.io specification](https://agentskills.io/specification): the SKILL.md schema gridctl reads.
- [`docs/api-reference.md`](./api-reference.md): the REST surface backing the Library workspace.
- [`docs/cli-reference.md`](./cli-reference.md): the CLI subcommands.
- [`docs/project-status.md`](./project-status.md): current stability tiers for skill features.
