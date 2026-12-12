# Concepts

I can review a stack and a skill in the same commit. Applying the stack starts the gateway. Getting the skill into an assistant depends on the registry, client capabilities, and the delivery channel. Git alone changes neither the running gateway nor installed files.

The agent runtime decides what work to do. Gridctl manages the servers and checks calls that pass through its gateway.

## Stack

A stack is the YAML file (`stack.yaml`, or any path you pass to `gridctl apply`) that declares MCP servers, the gateway, and optional controls. The `policy:` key is the per-tool call policy. The `skills:` key is an exposure policy, not skill bodies. `enabled: false` parks a server or resource without removing it, and an optional override file can change that flag and a short allowlist of fields without editing a shared base ([Override files](config-schema.md#override-files)). `gridctl apply` starts the workloads and the gateway, and `gridctl plan` previews deployment changes, not agent work ([Stack](config-schema.md#stack), [Skills (exposure policy)](config-schema.md#skills-exposure-policy)).

## Pack

A pack is a git repository with a `gridctl-pack.yaml` manifest: a versioned selection of skills, agents, hooks, rule fragments, gateway wiring, and an optional stack file, pinned on add at `~/.gridctl/packs/<name>/<commit>/`. `gridctl-pack.lock.yaml`, written by `gridctl pack lock`, records external source commits. A matching lock selects those revisions on import. `gridctl pack add` imports that selection, and `gridctl pack apply` starts a carried stack from the CLI only, then projects skills, agents, hooks, rules, and wiring. Hook targets are Claude Code, OpenCode, Copilot CLI, and Antigravity ([projection formats](hooks.md#projection)). REST and the web UI project skills, agents, rules, and wiring. They project, report, and unsync hooks with the same rows as the CLI. They do not start, stop, or reload the daemon ([Packs](packs.md), [Carrying a stack](packs.md#carrying-a-stack), [Lock file](packs.md#lock-file)).

## Skill

A skill is Agent Skills prose at `~/.gridctl/registry/skills/<name>/SKILL.md`, written in an editor or the Library workspace. `gridctl skill` imports, lists, validates, pins, updates, and removes skills, and `gridctl activate` promotes a draft once a gateway is running ([What a skill looks like](skills.md#what-a-skill-looks-like)).

## Agent

An agent is an imported definition at `~/.gridctl/registry/agents/<name>/AGENT.md`, copied from `agents/*.md`, and it is not the removed Agent IDE. `gridctl skill list --kind agent` and `gridctl skill project sync --kind agent` act on that kind ([Agent definitions](skills.md#agent-definitions)).

## Rule fragment

A rule fragment is one markdown file in the opt-in library at `~/.gridctl/context/fragments/*.md`, and a pack ships the same kind of file from `rules/*.md` or `fragments/*.md`. `gridctl ctx add`, `ctx list`, and `ctx rm` manage the local library ([Rule fragments](global-context.md#rule-fragments-opt-in)). Content pins record a digest of each fragment, or of the single `AGENTS.md` when fragments mode is off, and report changes. Source drift warns and projection proceeds. A hand edit at a managed destination is separate: review it before explicitly overwriting it ([Fragment pins](global-context.md#fragment-pins)).

## Hook

A hook is a directory `hooks/<name>/` in a pack repository, holding `hook.json` and the scripts that file names. `gridctl pack add` imports the names listed under `hooks:` into `~/.gridctl/registry/hooks/<name>/`, scans them, and pins the bytes on first import. A later import with changed bytes is held as pin drift until `gridctl skill pins approve`. `gridctl skill project sync --kind hook` and `gridctl pack apply` copy scripts per client. Claude Code gets matcher groups in settings, OpenCode a plugin, Copilot CLI a hook file, and Antigravity an owned key in its shared hooks file. The client runs the hook. See [formats and paths](hooks.md#projection).

## Global context

Global context is the user-level instruction file at `~/.gridctl/context/AGENTS.md`, in the [agents.md](https://agents.md) convention; fragments mode replaces that file with the library above. `gridctl ctx` projects it into client locations that have a writable global file, and per-project `AGENTS.md` files stay in their repositories ([The canonical file](global-context.md#the-canonical-file)).

## Wiring

Wiring is the gateway entry `gridctl link` writes into a client MCP config, with ownership (path, name, and a value hash) recorded in `~/.gridctl/project.lock.yaml`. `gridctl project sync --kind wiring` reapplies recorded links, and `gridctl unlink` removes one ([Wiring ownership](cli-reference.md#wiring-ownership-project)).

## Registry

The registry is the local store at `~/.gridctl/registry/` for skills, agents, and hooks, and it is not declared in stack YAML. Hooks enter only through `gridctl pack add`. Skills enter through `gridctl skill add` (a git repo, or a local directory), `gridctl skill import`, `gridctl import <client> --kind all`, a pack, the Library workspace, or the REST API; local-directory import, client-home import, and `--kind` are included in v1.0.0-rc.2. `~/.gridctl/skills.yaml` is a display list only, and `gridctl skill update` does not read it ([Skills](skills.md), [Skill sources](config-schema.md#skill-sources)).

## Projection

Projection writes or links selected content and wiring on client disks and records each destination in `~/.gridctl/project.lock.yaml`. A rewrite stamps revision 4, which adds hook entries. A higher revision is kept. Named skills use `gridctl skill project`, imported agents use `gridctl skill project sync --kind agent`, imported hooks use `gridctl skill project sync --kind hook` (Claude Code, OpenCode, Copilot CLI, and Antigravity), global context uses `gridctl ctx sync`, and wiring uses `gridctl project sync --kind wiring`. Linking runs none of these commands ([Projecting skills into clients](skills.md#projecting-skills-into-clients), [Hooks](hooks.md#projection)).

## Group

A group is a named subset of tools under `groups:` in the stack file, served at `/groups/{name}/mcp`. `gridctl groups` lists them, and `gridctl link <client> --group <name>` points a client at that endpoint ([Groups](config-schema.md#groups-tool-bundles)).

## Client profile

A client profile is an allow-list under `clients.profiles` in the stack file that limits which servers and tools a connecting client can see. OAuth mode selects the profile using the verified identity claim, with raw subjects mapped through aliases. In other modes, `gridctl link --client-id <id>` embeds a self-declared profile selector on the gateway URL; in OAuth mode it is display-only. Without `clients:`, profile restrictions are absent. Inventory filters, groups, discovery modes, and holds still apply ([Clients](config-schema.md#clients-per-client-access-scoping)).

## Call policy

A call policy is the optional top-level `policy:` block. It allows or blocks a listed tool by canonical name and does not remove the tool from listings. It is not the offline `gridctl validate --policy` check, and it is not the `skills:` exposure policy ([Policy](config-schema.md#policy-per-tool-call-policy)).

## Link

Link writes the gateway URL into one installed client's MCP config, with `gridctl link` or a `link:` block that `gridctl apply` reconciles, and it does not install skills, agents, or rules. A link can choose full or deferred discovery (`--discovery` or `link.discovery`). An explicit `gridctl link <client>` fails when that client is not installed; a declared `link:` entry warns and skips ([LLM clients](cli-reference.md#llm-clients), [Link (declared clients)](config-schema.md#link-declared-clients)).

## Service

A service is a user-scoped supervisor unit written by `gridctl service install`, recorded in `~/.gridctl/project.lock.yaml` as kind `service` before the file is written. It runs `gridctl apply --foreground` and is not created by `gridctl apply` itself. Linux uses a systemd user unit. macOS uses a launch agent that starts at login, not at boot. There is no start or stop API for it. `POST /api/reset` removes installed units with the rest of a reset ([Run as a service](installation.md#run-as-a-service)).

## What goes in Git

| Commit for review | Keep on the host |
|---|---|
| Stack YAML with [references to local values](../examples/portable-stack/) | Values, tokens, daemon state, and machine-specific client configs |
| Skill directories (`SKILL.md` plus required files), agent definitions, rules, and reviewed hook sources | Imported copies, `skills.lock.yaml`, and `project.lock.yaml` |
| Optional `gridctl-pack.yaml` and, for locked external sources, `gridctl-pack.lock.yaml` | Pin stores and approval logs under `~/.gridctl/pins/` |

The pack lock fixes external commits when honored. It doesn't pin every runtime dependency or transfer approvals. Each host needs a compatible binary, workload runtimes, credentials, and installed clients for the selected resources.

## How they compose

I run `gridctl apply stack.yaml` to start the [stack](cli-reference.md#stack-lifecycle). Once healthy, apply reconciles any declared `link:` entries. Without those entries I can run `gridctl link` and choose installed clients. Either route writes endpoint wiring. I separately [project selected active skills](skills.md#projecting-skills-into-clients) or [sync global instructions](global-context.md#write-strategies) to supported targets.

`gridctl pack add` imports the manifest's selection and pins a carried stack checkout under `~/.gridctl/packs/<name>/<commit>/`. `gridctl pack apply` starts that stack from the CLI and projects the selected skills, agents, hooks, rules, and wiring. REST and the web UI project those resources, including hooks. They do not start or stop the daemon, and they do not write the pack lock. See [Carrying a stack](packs.md#carrying-a-stack).

For a teammate, follow the [pack handoff](packs.md#install-a-reviewed-pack) and check per-client results.
