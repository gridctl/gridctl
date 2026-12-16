# Release Verification

Checksums detect corruption. Authenticated provenance also establishes that the expected workflow signed the exact archive for the expected source commit and tag. Successful verification does not establish harmlessness, reproducibility, or a SLSA level.

## Coverage

No first provenance-covered production version is assigned in advance. The first covered release must be identified in its published release notes after acceptance passes, with its full source SHA and `provenance.sigstore.json` asset. Earlier releases and local/source builds have no guarantee under this policy. Missing legacy evidence is not a reason to relax verification for a covered release.

The installer, and a `gridctl upgrade` that downloads a release, still check SHA256 against the release's checksum file. A later upgrade that reuses a retained copy checks that copy's stored SHA256 and does not download the archive again. Homebrew uses its cask checksum. None automatically enforces this origin policy.

## Published release Quick Start

In `gridctl/gridctl`, an authorized maintainer can select **Actions > Published release Quick Start > Run workflow**. Select the default branch (`main`). Its event commit supplies the test code, even for a release that predates the workflow. This read-only check runs independently of publication. Normally wait for Release to finish. Release checks the public bytes before advancing Homebrew. A tap-only failure is a separate recovery task.

Start with a published candidate, then repeat for stable with its own inputs:

- `tag`: Enter `vMAJOR.MINOR.PATCH-rc.N` or `vMAJOR.MINOR.PATCH` with numeric components and no leading zeros. Versions below `v1.0.0-rc.11` return `V01` BLOCKED (`unsupported_contract`) before tool or asset downloads. Execution stays NOT RUN.
- `source_sha`: Enter the independently reviewed 40-character lowercase hexadecimal commit. For example, in a trusted checkout, run `git rev-parse --verify 'refs/tags/v1.0.0-rc.11^{commit}'` and compare the peeled commit with the approved release source. Do not take the SHA solely from the downloaded inventory or substitute the workflow commit.

Each job independently checks the tag, publication state, release ID, and exact asset set. It downloads public bytes, rechecks asset IDs, sizes, and SHA-256 digests, authenticates every non-bundle subject with the policy below, and checks the checksum file and inventory. This is point-in-time evidence. It does not establish immutability. Bootstrap requires the pinned CLI and SPDX schema downloads from `scripts/release-tools.py` and access to verifier trust roots.

Each job has 15 minutes. Read the Actions summary and `published.json` (schema 1) in each `published-<run>-<attempt>-<runner>` artifact. The runner names are `ubuntu-24.04` and `macos-15`.

Collection has four minutes. The driver gives `apply` and the following readiness probe a shared two minutes because `apply` already waits for the daemon. Other CLI calls have 30 seconds each. An interrupted `apply` without an exit code is BLOCKED with `observed: "unknown"`; check cleanup before retrying. The top-level `user` describes the runner. The execution row's `execution_user` must be `non-root` inside the Linux guest or on the native Mac.

- Require `V01` PASS on both. Match `harness` to the dispatch commit and `requested_source` and `peeled_source` to the reviewed commit. Compare `tag`, `release_id`, and every asset's ID, size, and digest across reports.
- On each platform, match `archive_sha256` to the digest after `sha256:` in the selected archive's `assets` entry. Match `staged_sha256` to the execution row's `installed_sha256`. The two platforms run different executables.
- Require `L01` PASS in the non-root Linux amd64 Node 24 slim guest and `M01/hosted-cli` PASS on native macOS arm64. Check CLI and daemon versions, successful echo, destroy, port release, and lab cleanup. Linux also requires guest removal. The workflow uses Node 24.14.0; review the official `node:24.14.0-bookworm-slim` Linux amd64 manifest digest and the matching arm64 Node patch together when updating pins.
- The executable generates the `demo` scaffold with `init`. The rc.11 README's repository example is absent from the archive. The harness checks the exact scaffold before apply, expects `validate` exit 2 with only `gateway.auth`, overrides the loopback port, and adds structured status to the README sequence. It checks healthy local-process execution, discovery, two pinned tools, and `Echo: hello from gridctl`. The exact `server-everything@2.4.0` selector does not lock transitive dependencies. Review the reported Node, npm, and npx versions.

FAIL indicates a contradiction, such as a confirmed provenance mismatch. BLOCKED means prerequisites or evidence were unavailable, including an inconclusive verifier result. NOT RUN means no attempt. Only a passing `V01` permits extraction and token-free execution. A verified identity can stand alongside failed execution. Check `first_failure` separately from the execution row's `cleanup`, `lab_cleanup` at the report root, and Linux `guest_cleanup`. All applicable cleanup fields must say `confirmed` for a pass. Missing rows, skipped or canceled jobs, timeouts, and missing artifacts cannot qualify a release.

For a transient failure, use **Re-run failed jobs** and confirm the successful sibling remains intact. The rerun uses the original harness and inputs and fetches and verifies the public assets again. Keep earlier attempts. Compare IDs and hashes across attempts before combining results. Escalate a moved tag or changed bytes; never repair a public release in place. Archive reviewed JSON and run URLs before expiration (30 days or the repository limit).

Local fixtures and PR checks do not qualify either channel. Record the candidate and stable hosted runs separately, including failed-job retry evidence when needed. A green pair covers the standalone hosted CLI path only. Interactive first launch, quarantine and privacy prompts, Homebrew installation, linked hosts, and release approval still require separate operator checks.

## Verify Before Installing

Use GitHub CLI 2.87.3 or later, obtained through an independently trusted package manager or the CLI project's authenticated distribution. Version 2.87.3 is the tested minimum on Linux and macOS. Do not bootstrap the verifier or trusted roots solely from the gridctl bundle being checked. Release tooling pins CLI 2.87.3 and its platform download digests in `scripts/release-tools.py`.

Select a tag and independently obtain its full 40-character source SHA from reviewed release announcements and source history. Do not derive expected identities solely from an unverified bundle or inventory. Replace both placeholders below; the example does not select a production release.

For a signed annotated tag, use the peeled commit SHA (`git rev-parse "$tag^{commit}"` in an independently trusted source checkout), not the tag object's SHA. Release validation compares the checked-out commit, peeled event object, and tag target; publication also rechecks the remote tag against that validated commit.

```bash
tag='REPLACE_WITH_RELEASE_TAG'
sha='REPLACE_WITH_FULL_SOURCE_COMMIT_SHA'
os=linux       # darwin for macOS
arch=amd64     # arm64 for Apple Silicon or Linux ARM64
archive="gridctl_${tag#v}_${os}_${arch}.tar.gz"
base="https://github.com/gridctl/gridctl/releases/download/$tag"
curl --fail --location --output "$archive" "$base/$archive"
curl --fail --location --output provenance.sigstore.json "$base/provenance.sigstore.json"
gh attestation verify "$archive" \
  --bundle provenance.sigstore.json \
  --repo gridctl/gridctl \
  --cert-identity "https://github.com/gridctl/gridctl/.github/workflows/release.yaml@refs/tags/$tag" \
  --source-ref "refs/tags/$tag" \
  --source-digest "$sha" \
  --cert-oidc-issuer https://token.actions.githubusercontent.com \
  --predicate-type https://slsa.dev/provenance/v1 \
  --deny-self-hosted-runners
```

The signer is `release.yaml`, not the reusable Gatekeeper validation workflow. Building and signing occur in the same job. In `uname -m` output, `x86_64` means `amd64`, and `aarch64` or `arm64` means `arm64`.

Local `--bundle` verification requires no GitHub account or login. Trust-root retrieval can require networking. Fully offline operation is not claimed; disconnected, empty-cache verification with independently staged roots is a separate requirement.

Only after successful verification, extract and install those same local bytes:

```bash
mkdir verified-gridctl
tar -xzf "$archive" -C verified-gridctl
mkdir -p "$HOME/.local/bin"
install -m 0755 verified-gridctl/gridctl "$HOME/.local/bin/gridctl"
```

Do not invoke the installer or updater to download again. Do not overwrite Homebrew-managed files; use a separate standalone path or remain in Homebrew's update flow.

## Failures

- Missing bundle: check legacy coverage. Checksums are not equivalent origin evidence.
- Wrong repository, workflow, SHA, tag, issuer, or predicate: stop and check independently obtained expected values. Never broaden accepted identity to bypass a mismatch.
- Changed bytes or invalid signature: discard the archive and investigate before retrying.
- Unavailable verifier: install an independently trusted verifier first. Do not execute gridctl to verify itself.
- Network, trust-root, or authentication error: verification infrastructure failed. Preserve the diagnostic and resolve it before retrying; this is not a successful cryptographic check. Local bundle mode should not require login.

Require exit status `0` before installation; any nonzero status stops the procedure. If CLI 2.87.3 hides diagnostic detail in redirected output, rerun verification with `GH_FORCE_TTY=120 NO_COLOR=1` to expose the failure stage without colored output. This does not change the verification policy.

## Inventory Assets

`release-inventory.json` is the readable index recording inventory scope, generator version, archive relationships, and digests. Each archive has a Syft 1.42.0 SPDX 2.3 document named `<archive>.spdx.json`, describing Go components cataloged from its final bytes.

`frontend-build.spdx.json` inventories the installed frontend build tree using npm 11.10.1 and SPDX 2.3, including development tools such as Vite. `--legacy-peer-deps` accommodates transitive packages that declare older React peer ranges; package inventory is not a claim that every peer declaration is satisfied. The npm audit gate remains unchanged. This is not exact browser-bundle attribution or a merged Go/frontend SBOM.

The four archives, five SPDX documents, index, generated cask, and `checksums.txt` are direct provenance subjects. Verify an inventory by substituting its filename in the command above while preserving expected identity and source constraints. Check index digests only after authenticating the index. Bundles are generated last and excluded from their own authenticated checksums to avoid circularity.

## Maintainer Operations

All five exact-commit Gatekeeper jobs are required: backend test/lint/coverage/vulnerability/build/example policies, frontend tests/lint/types/audit/build/web bundle sizes, Docker integration, Podman integration, and MCP conformance. Failed, missing, canceled, and skipped results fail closed. Prior branch or PR runs do not substitute.

The cask generator regression is an explicit Linux-x86_64 check, separate from offline Python test discovery. Install the reviewed GoReleaser 2.14.3 executable through the same digest-verified mechanism as the release workflow, then exercise the production-derived cask configuration without publication credentials from the repository root:

```bash
tools="$(mktemp -d)"
python3 scripts/release-tools.py "$tools" goreleaser
"$tools/goreleaser" check
python3 scripts/check_goreleaser_cask.py --goreleaser "$tools/goreleaser"
```

The cask configuration uses GoReleaser's `custom_block` as a temporary bridge until the pinned generator supports declarative post-install steps natively. Remove the bridge only after a reviewed GoReleaser release can emit the same `postflight_steps` contract without restoring the deprecated hook. The exercise requires that contract and matching archive checksums. The release assembly applies the same validator and `ruby -c` to the actual generated cask before `release.py prepare` copies it byte-for-byte and records that digest in the checksum and provenance subject lists. These checks do not establish Homebrew behavior. Offline `test_*.py` discovery tests validator rejection cases, release ordering, and prepared-byte identity without invoking or downloading GoReleaser.

Homebrew 6.0.13 is the minimum supported version for this steps block. Before documenting that floor, the production-derived cask was loaded without the legacy warning on isolated Homebrew 6.0.13 and 7.0.6 installations. Disposable Homebrew 7.0.6 fixtures also covered macOS install and reinstall, binary execution, quarantine removal, propagated xattr failure, and Linux installation with `/usr/bin/xattr` absent. Changes to the steps block or version floor require this real Homebrew load and installation acceptance again, with exact Homebrew versions, operating systems, and architectures recorded. These local fixtures do not establish public asset availability, provenance identity, or byte-identical production tap publication. Those remain authorized release-workflow gates.

GoReleaser OSS 2.14.3 builds archives and inventories into a draft. Its tap upload is disabled; the generated cask is authenticated with the assets. Linux and macOS jobs verify downloaded draft bytes and rejection cases. Publication checks the tag again and reverifies the draft. The tap advances after public asset download and provenance checks. GoReleaser alone is not an alternative production publication path.

GitHub draft assets require write-capable repository access. The assembly job reads them back and supplies a same-run Actions artifact to read-only Linux/macOS verifier jobs. These jobs authenticate every expected file independently against the repository/workflow/tag/SHA policy, so the transport is not their origin trust anchor. No PR artifacts are reused. The publisher separately downloads and verifies the current draft before publication.

The repository Actions variable `RELEASE_MODE` defaults to `mutable`; this skips the immutable-settings requirement and does not change or assert the repository's actual setting. To declare `immutable`, a maintainer must separately enable GitHub immutable releases and arrange Administration read access for the settings preflight. Workflows never change repository settings. Absent, disabled, unreadable, or malformed prerequisites stop immutable publication. The default workflow token may lack Administration read; never broaden or repurpose the tap-only token to solve this.

Before publication, an authorized maintainer may repair or remove an unpublished draft after reviewing its source and assets, then rerun complete validation. After publication, never replace assets or move the tag; issue a new version. If only the tap update fails, reverify public assets before retrying the authenticated cask update. Do not rebuild the release.

For a tap authentication failure, the separate `Tap authentication diagnostic` workflow can be manually run on production `main` after review and explicit approval. It uses the existing tap secret for GET requests to `gridctl/homebrew-tap/contents/Casks/gridctl.rb` through the release Python helper and the pinned GitHub CLI. It reports HTTP status, fixed error categories, and boolean credential-format checks; credentials, response bodies, and CLI error text are not printed. A failed probe makes the diagnostic job fail. A successful read does not prove write access. The diagnostic does not publish, update the tap, or retry release jobs. Unknown errors remain generic; a credential replacement is not inferred from a 401 alone.

Release maintainers own executable, npm, Python validation, scanner, and schema pins. Actions pins receive weekly Dependabot updates. Each update requires upstream release/license review, independent digest verification, local policy/schema and GoReleaser checks, and hosted Linux/macOS acceptance. GitHub CLI and actions use MIT, Syft uses Apache-2.0, and npm uses Artistic-2.0. Hosted runner labels are not immutable environment pins.
