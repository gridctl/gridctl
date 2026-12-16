# 🎬 Contributing to gridctl

Thank you for your interest in contributing to gridctl! This guide will help you get started.

## 📒 Code of Conduct

Please read and follow our [Code of Conduct](CODE_OF_CONDUCT.md). We expect all contributors to be respectful and constructive.

## 🚦 Getting Started

### Prerequisites

- **Go** 1.26 or later (the version in `go.mod`)
- **Node.js** 22 or later (the frontend is pinned to 22 via `.nvmrc` and `web/package.json` engines; tests do not start on 20)
- **Docker or Podman** (for running containers and integration tests)
- **Git** with commit signing configured
- **Task** (`brew install go-task/tap/go-task`, `npm install -g @go-task/cli`, or another [install method](https://taskfile.dev/docs/installation))

### Development Setup

1. **Fork and clone the repository:**

   ```bash
   git clone https://github.com/YOUR_USERNAME/gridctl.git
   cd gridctl
   ```

2. **Install dependencies:**

   ```bash
   task deps
   ```

3. **Build the project:**

   ```bash
   task build
   ```

4. **Verify the build:**

   ```bash
   ./gridctl version
   ```

5. **Run tests:**

   ```bash
   task test
   ```

### Build Commands

Tasks live in `Taskfile.yml`; `task --list` shows the full catalog. The most common:

| Command | Description |
|---------|-------------|
| `task build` | Build frontend and backend |
| `task build:web` | Build React frontend only |
| `task build:go` | Build Go binary only |
| `task dev` | Run Vite dev server for frontend development |
| `task test` | Human-readable unit tests (race detector on, matching CI). Not needed before `task verify` |
| `task test:verify` | Unit-lane JSON capture and scenario verification (included in `task verify`) |
| `task verify` | Canonical local gate: example checks, unit-lane capture, lint, frontend tests, and policy tests, each once |
| `task examples:check` | Build `./gridctl`, then validate example stacks and check their dependency references (included in `task verify`) |
| `task scenarios` | Print designated scenario IDs and focused `-run` commands |
| `task test:coverage` | Run tests with coverage report |
| `task test:frontend` | Run frontend tests (Vitest) |
| `task test:integration` | Run integration tests (requires Docker or Podman) |
| `task lint` | Lint backend (golangci-lint) and frontend (ESLint) |
| `task generate` | Regenerate mocks under `pkg/mcp/` and `pkg/runtime/` |
| `task clean` | Remove build artifacts |

> The `gridctl` binary on your `$PATH` is typically a released build. Test local changes with `task build` followed by `./gridctl …`.
>
> The old `make` targets were removed; running `make` prints a pointer to Task and exits nonzero.

## 🔧 Making Changes

### Branch Naming

Create a branch with a descriptive name using one of these prefixes:

| Prefix | Use Case |
|--------|----------|
| `feature/` | New functionality |
| `fix/` | Bug fixes |
| `refactor/` | Code restructuring |
| `docs/` | Documentation changes |
| `chore/` | Maintenance, CI, dependencies |

Example: `feature/add-ssh-transport` or `fix/container-timeout`

### Code Conventions

**Go:**
- Use standard library when possible
- Return errors instead of panicking
- Use `log/slog` for logging
- Pass `context.Context` for cancellation
- Write table-driven tests
- Define interfaces for external dependencies to enable mocking

**TypeScript/React:**
- Functional components with hooks
- Zustand for state management
- Tailwind CSS for styling

### Testing Requirements

- New functionality, features, and behavior changes must include tests - not just new exported functions
- Use the `TestFunctionName_Scenario` naming pattern
- Table-driven tests are preferred for multiple test cases
- Maintain existing coverage levels

On macOS, run unit tests through `task test`, which resolves `TMPDIR` to its physical path; raw `go test` with the default `TMPDIR` under the `/var` symlink fails path-safety tests.

Run the local gate before submitting:

```bash
task verify                # Local gate: example checks, unit capture, lint, frontend tests, policy tests
task test                  # Human-readable unit tests (not needed before task verify)
task test:integration      # Integration tests (requires Docker or Podman)
task examples:check        # Build ./gridctl, validate example stacks, check image and package pins
```

`task verify` runs `examples:check` first (the same task Gatekeeper runs), then the unit-lane capture, lint, frontend tests, and policy tests once each and stops at the first failure. `task test` is the human-readable loop. Designated Gatekeeper jobs capture `go test -json -count=1 -race` and check identities in `tests/adversarial/index.yaml`. The test, integration, conformance, podman-integration, and frontend jobs start together; the required job still aggregates every gate. Each designated lane prints a slowest-tests summary of names and elapsed seconds. Raw captures stay on the runner and are not uploaded. `task scenarios` prints focused reproduction commands. Those reruns are diagnostic; whole-suite CI remains acceptance. See [adversarial regression gates](docs/adversarial-regression-gates.md). Rename a required test in the same change as its index entry.

### Example dependency references

Runnable example stacks and public setup snippets pin real container images to a reviewed multi-platform index digest (preferably with a readable version tag) and pin direct `npx`/`uvx` selectors to an exact release. Do not invent digests or replace illustrative private-image placeholders with unrelated software.

`gridctl validate --check-mutable-refs` is an opt-in local diagnostic. Default `validate`, REST validation, health counts, and apply stay unchanged. Exact package versions are not a transitive lock, and a digest is content-addressed, not publisher-verified.

Maintenance owner: repository maintainers. Cadence: when adding or changing runnable examples or public setup snippets; review pins when promoting a new upstream release, and at least quarterly. Documented placeholder exceptions live in `examples/reference-exceptions.txt`. `task examples:check` builds `./gridctl` and runs `scripts/check-example-refs.sh` after `scripts/validate-examples.sh`; `task verify` and Gatekeeper both run it. Unexpected exits and validation errors fail. Unpinned selectors and unassessed in-scope image or package references fail unless listed in `examples/reference-exceptions.txt`. Local-development command wrappers and local paths are permitted. Unrelated existing example warnings stay non-fatal. The CLI diagnostic itself remains informational for unassessed selectors.

### Experimental Feature Flags

Risky or unfinished features ship dark behind a flag in the `pkg/flags`
registry, enabled per stack via the `experimental:` block in stack.yaml.
The registry is the single source of truth for what is experimental; the
user-facing flag table lives in `docs/config-schema.md` and must be updated
in the same PR as any registry change.

Lifecycle:

1. **Born experimental, off by default.** Register the flag with a
   `Description`, `Since` (the release introducing it), and `GraduatesBy`
   (the release by which a decision is forced). Name the flag in snake_case,
   spelled identically to the stable config key it will graduate to, so
   graduation is a promotion rather than a rename. Everything the flag
   gates must default to off (Article IX).
2. **Graduation.** Promote the behavior to a real config block (or make it
   unconditional), flip the registry entry's stage to graduated, and add a
   `Message` telling users what to do with the stale entry, naming the
   release the change shipped in (e.g. "graduated in 0.2.0; remove the
   entry, the feature is now always on"). A stack.yaml still setting the
   flag keeps working and warns with that message — never an error.
3. **Removal.** Two minor releases after graduation (or when an experiment
   is abandoned), flip the stage to removed. The entry stays in the
   registry forever: one map entry is the price of a specific migration
   message instead of a generic unknown-key warning.
4. **The graduation clock.** `TestNoBuiltinFlagOverdue` in `pkg/flags`
   fails when a flag's `GraduatesBy` is at or before the most recent
   release in CHANGELOG.md. Fix it by graduating the flag or by extending
   the deadline deliberately in a reviewed diff — flags never rot silently.

Every flag addition, graduation, and removal gets a CHANGELOG entry
(Article XV).

## 📋 Commit Guidelines

### Commit Message Format

Use [conventional commits](https://www.conventionalcommits.org/):

```
<type>: <subject>
```

**Types:**
- `feat` - New feature
- `fix` - Bug fix
- `docs` - Documentation only
- `style` - Code style (formatting, semicolons, etc.)
- `refactor` - Code change that neither fixes a bug nor adds a feature
- `test` - Adding or correcting tests
- `chore` - Maintenance tasks
- `perf` - Performance improvement

**Rules:**
- Use imperative mood ("add feature" not "added feature")
- Keep subject under 50 characters
- No period at the end

**Examples:**
- `feat: add SSH transport support`
- `fix: resolve container timeout on slow networks`
- `docs: update stack configuration examples`

### Commit Signing

All commits must be signed. If you haven't set up GPG signing, see [GitHub's guide on signing commits](https://docs.github.com/en/authentication/managing-commit-signature-verification/signing-commits).

## 📜 Pull Request Process

1. **Create a feature branch** from `main`
2. **Make your changes** following the guidelines above
3. **Run the local gate** (`task verify`) and ensure it passes
4. **Push your branch** to your fork
5. **Open a pull request** against the `main` branch

### PR Requirements

Your pull request should:
- Have a clear description of the changes
- Reference any related issues
- Pass all CI checks (linting, tests, build)
- Add an entry under `[Unreleased]` in [CHANGELOG.md](CHANGELOG.md) for any user-visible change
- Follow the [PR template](.github/pull_request_template.md) checklist

[CONSTITUTION.md](CONSTITUTION.md) is binding for every change and covers the rules that most often catch a refactor by surprise: test-first development, real dependencies in integration tests, no panics in `pkg/` or `internal/`, context propagation, stack YAML back-compat, and changelog discipline.

### CI Checks

Binary releases reuse these exact-commit gates before draft verification and publication. See [release verification and maintainer operations](docs/release-verification.md) for inventory scopes, credential boundaries, pin ownership, and recovery.

Release-tooling changes also require the Python policy and scanner regressions. `task verify` runs that discovery once. It is not part of `task test`. With Python 3.11+, `jsonschema==4.23.0`, `PyYAML==6.0.3`, Bash, jq, and Node.js on `PATH`, run from the repository root:

```bash
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py' -v
```

The backend CI job runs these fixtures before the binary build and example validation. Discovery invokes Node.js to test the Quick Start driver offline. After merge, maintainers run [Published release Quick Start](docs/release-verification.md#published-release-quick-start) separately for a public candidate and stable release. Local fixtures do not replace hosted acceptance.

Changes to Homebrew cask generation also require the pinned Linux-x86_64 GoReleaser exercise. It is separate from Python discovery and must be invoked explicitly; follow the command and evidence limits in [release verification and maintainer operations](docs/release-verification.md#maintainer-operations).

Changes to the declarative post-install step or its minimum Homebrew version also require real Homebrew load and installation acceptance on the declared floor and current stable. Cover the macOS step and Linux platform guard, and record exact Homebrew versions, operating systems, and architectures. Local fixtures do not replace the hosted release gates.

Pull requests are automatically checked for:
- Go linting and formatting (`golangci-lint` with `gosec` and the `gofmt` formatter), covering `integration`-tagged files; run `golangci-lint fmt` to fix format findings; the lint output reports repeated format messages for at most three files, so use `golangci-lint fmt --diff ./...` or `gofmt -l` for the full list
- Vulnerability scanning (`govulncheck`, `npm audit`). The frontend audit fails on any high or critical advisory. `web/audit-exceptions.json` may accept a named advisory that has no patched release, with a reason and an expiry at most 30 days ahead; `scripts/npm-audit-gate.py` fails on an expired entry and on an entry the audit no longer needs, so remove an entry in the same pull request that clears its advisory
- Unit tests with race detection, plus overall and per-package coverage thresholds
- Integration tests against both Docker and Podman
- Frontend type check, lint, tests, and build. After the build, `scripts/web-bundle-report.py` checks `web/bundle-budgets.json` and fails the job when a listed route exceeds its raw-kB budget or its static closure contains a forbidden chunk prefix
- Example stack validation
- Successful binary build

The five Gatekeeper jobs start together. The required check finishes when the slowest job finishes. A new push to the same pull request cancels the in-progress Gatekeeper run. Other events, including pushes to main and the release workflow's Gatekeeper call, use a group unique to that run and are not canceled. Each designated lane prints its 25 slowest top-level tests. A missing capture, a jq failure, or a sort failure prints a one-line notice and does not fail the job. Raw JSON captures remain on the runner and are not uploaded.

## 🚧 Issue Guidelines

### Bug Reports

Use the [bug report template](.github/ISSUE_TEMPLATE/1-bug-report.yml) and include:
- Clear description of the issue
- Steps to reproduce
- Expected vs actual behavior
- Environment details (OS, version, etc.)

### Feature Requests

Use the [feature request template](.github/ISSUE_TEMPLATE/2-feature-request.yml) and include:
- Problem statement
- Proposed solution
- Alternatives considered

Before opening an issue, please search existing issues to avoid duplicates.

## 🪾 Project Structure

```
gridctl/
├── cmd/gridctl/           # CLI entry point
├── internal/              # Internal packages
├── pkg/                   # Public packages
│   ├── config/            # Stack YAML parsing
│   ├── runtime/           # Container orchestration
│   ├── mcp/               # MCP protocol implementation
│   ├── registry/          # Skills registry (agentskills.io spec)
│   ├── skills/            # Remote skill and agent management (import, update)
│   ├── project/           # Unified projection engine and lockfile
│   └── pack/              # gridctl-pack.yaml manifest schema
├── web/                   # React frontend
├── examples/              # Example stacks
└── tests/integration/     # Integration tests
```

[AGENTS.md](AGENTS.md) carries the full package-by-package map and the end-to-end request flow.

## 🪪 License

By contributing to gridctl, you agree that your contributions will be licensed under the [Apache License 2.0](LICENSE).
