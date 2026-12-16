"""Read-only public release collection and token-free Quick Start handoff."""

from datetime import datetime, timezone
import json
import os
from pathlib import Path
import platform
import re
import selectors
import shutil
import signal
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request

import release


REPO = "gridctl/gridctl"
PUBLIC = f"https://github.com/{REPO}"
HERE = Path(__file__).resolve().parent
NUMBER = r"(0|[1-9][0-9]*)"
TAG = rf"v{NUMBER}\.{NUMBER}\.{NUMBER}(?:-rc\.{NUMBER})?"
LIMIT = 128 * 1024 * 1024
IMAGE = ("node:24.14.0-bookworm-slim@sha256:"
         "4bd6219054c8bebcd26a66bfd8ca0bd6e1024b4b97474c59bb7ee3bbcbef4fe8")
UNKNOWN = "unknown"
# Linux: 240 collection + 60 pull + 15 create + 480 driver + 30 removal.
# Reserve 75 seconds of the job for checkout, staging, reporting, and upload.
COLLECTION_SECONDS = 240
DRIVER_SECONDS = 480  # 11 ordinary calls, 120s startup, 10s port release, 20s overhead


class Stop(Exception):
    def __init__(self, reason, result="FAIL"):
        super().__init__(reason)
        self.result = result


def require(condition, reason, result="FAIL"):
    if not condition:
        raise Stop(reason, result)


def select(tag, sha):
    match = re.fullmatch(TAG, tag)
    require(match and len(tag) <= 100 and re.fullmatch("[a-f0-9]{40}", sha), "invalid_input")
    major, minor, patch, rc = match.groups()
    version = (int(major), int(minor), int(patch), rc is None, int(rc or 0))
    require(version >= (1, 0, 0, False, 11), "unsupported_contract", "BLOCKED")


def run(command, env, timeout=30, stdin=b"", cwd=None, *, stdout_only=False):
    """Bound private output. Discard diagnostics for machine-readable stdout."""
    with tempfile.TemporaryFile() as data, selectors.DefaultSelector() as selector:
        data.write(stdin)
        data.seek(0)
        stderr = subprocess.DEVNULL if stdout_only else subprocess.STDOUT
        with subprocess.Popen(command, stdin=data, stdout=subprocess.PIPE, stderr=stderr,
                              cwd=cwd, env=env, start_new_session=True) as child:
            deadline = time.monotonic() + timeout
            selector.register(child.stdout, selectors.EVENT_READ)
            output = bytearray()
            try:
                while True:
                    left = deadline - time.monotonic()
                    require(left > 0 and selector.select(left), "timeout", "BLOCKED")
                    chunk = os.read(child.stdout.fileno(), 65536)
                    if not chunk:
                        return child.wait(timeout=max(0, deadline-time.monotonic())), bytes(output)
                    output.extend(chunk)
                    require(len(output) <= 1024*1024, "output_limit", "BLOCKED")
            finally:
                if child.poll() is None:
                    os.killpg(child.pid, signal.SIGKILL)


def positive(value):
    return type(value) is int and 0 < value < 2**63


def snapshot(tag, sha):
    try:
        release.source(REPO, "refs/tags/"+tag, sha)
    except ValueError as error:
        if str(error).startswith("release tag/source mismatch"):
            raise Stop("source_mismatch") from None
        raise
    record = release.release_record(REPO, tag)
    require(record.get("draft") is False and record.get("published_at"), "unpublished", "BLOCKED")
    require(record["tag_name"] == tag and record["prerelease"] is ("-rc." in tag)
            and positive(record["id"]), "release_mismatch")
    published = record["published_at"]
    require(re.fullmatch(r"[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z", published),
            "publication_time", "BLOCKED")
    names = release.expected_assets(tag)
    actual = [a["name"] for a in record["assets"]]
    require(not set(actual)-set(names) and len(set(actual)) == len(actual), "unexpected_assets")
    require(names[-1] in actual, "missing_bundle", "BLOCKED")
    require(set(actual) == set(names), "missing_assets")
    assets = {}
    for asset in record["assets"]:
        require(positive(asset["id"]) and positive(asset["size"]), "asset_metadata")
        require(asset.get("digest"), "missing_digest", "BLOCKED")
        require(re.fullmatch("sha256:[a-f0-9]{64}", asset["digest"]), "asset_digest")
        assets[asset["name"]] = {key: asset[key] for key in ("id", "size", "digest")}
    require(len({a["id"] for a in assets.values()}) == len(names), "duplicate_asset_id")
    return dict(release_id=record["id"], published_at=published, assets=assets, peeled_source=sha)


def download(root, tag, name, size):
    require(size <= LIMIT, "download_limit", "BLOCKED")
    deadline = time.monotonic()+90
    url = f"{PUBLIC}/releases/download/{tag}/{name}"
    with urllib.request.urlopen(url, timeout=20) as response, (root / name).open("xb") as out:
        while True:
            chunk = response.read(min(65536, size+1))
            require(time.monotonic() <= deadline, "download_timeout", "BLOCKED")
            if not chunk:
                break
            size -= len(chunk)
            require(size >= 0, "asset_size")
            out.write(chunk)
        require(size == 0, "asset_size")


def recheck(before, after, root):
    require(before == after, "identity_changed")
    for name, asset in before["assets"].items():
        path = root / name
        require(path.stat().st_size == asset["size"] and
                "sha256:"+release.digest(path) == asset["digest"], "digest_mismatch")


def authenticate(root, tag, sha, env, exits):
    _, policy = release.verification_policy(tag, sha, REPO, ".github/workflows/release.yaml")
    names = release.expected_assets(tag)
    for i, name in enumerate(names[:-1]):
        # The first subject can require a cold trust-root download.
        code, output = run([root / "tools/gh", "attestation", "verify", root / name,
                            "--bundle", root / names[-1], *policy], env, timeout=90 if i == 0 else 30, cwd=root)
        exits.append(code)
        if code:
            diagnostic = output.lower()
            mismatch = (b"expected sourcerepository", b"expected issuer", b"expected san",
                        b"no matching certificate identity", b"invalid signature", b"no matching subject",
                        b"no attestations found with predicate type")
            if code == 1 and not any(x in diagnostic for x in (b"trust root", b"trusted root", b"tuf:")) \
                    and any(x in diagnostic for x in mismatch):
                raise Stop("provenance_mismatch")
            raise Stop("verifier_inconclusive", "BLOCKED")


def manifests(root, tag, sha):
    names = release.expected_assets(tag)
    expected = [f"{release.digest(root / n)}  {n}" for n in names[:-2]]
    require(sorted((root / "checksums.txt").read_text().splitlines()) == sorted(expected),
            "checksum_mismatch")
    try:
        index = json.loads((root / "release-inventory.json").read_text())
    except ValueError:
        raise Stop("inventory_mismatch") from None
    require(isinstance(index, dict) and index.get("repository") == REPO and index.get("tag") == tag
            and index.get("sourceSHA") == sha and index.get("schemaVersion") == 1 and index.get("archives") == [
                dict(name=n, sha256=release.digest(root / n)) for n in release.archive_names(tag)],
            "inventory_mismatch")


def private(home):
    return dict(HOME=str(home), PATH="/usr/bin:/bin:/usr/sbin:/sbin", NO_COLOR="1")


def collect(root, report, tag, sha):
    select(tag, sha)
    report.update(channel="candidate" if "-rc." in tag else "stable",
                  release_url=f"{PUBLIC}/releases/tag/{tag}")
    steps = report["rows"][0]["steps"]
    before = snapshot(tag, sha)
    steps.append("source")
    report.update(before)
    home = root / "verifier"
    home.mkdir()
    env = dict(private(home), GH_CONFIG_DIR=str(home), XDG_CACHE_HOME=str(home),
               GH_HOST="github.com", GH_FORCE_TTY="120", GH_NO_UPDATE_NOTIFIER="1")
    code, output = run([sys.executable, HERE / "release-tools.py", root / "tools", "gh"], env, 150)
    require(code == 0, "bootstrap_unavailable", "BLOCKED")
    match = re.search(rb"Installed gh v([0-9]+\.[0-9]+\.[0-9]+) ", output)
    require(match, "verifier_version", "BLOCKED")
    report["gh"] = match[1].decode()
    steps.append("bootstrap")
    for name in release.expected_assets(tag):
        download(root, tag, name, before["assets"][name]["size"])
    steps.append("public_assets")
    try:
        after = snapshot(tag, sha)
    except Stop as error:
        if str(error) in ("missing_bundle", "unpublished"):
            raise Stop("identity_changed") from None
        raise
    except urllib.error.HTTPError as error:
        if error.code == 404:
            raise Stop("identity_changed") from None
        raise
    recheck(before, after, root)
    steps.append("recheck")
    identity = report["rows"][0]
    identity["expected_verifier_exits"] = [0] * (len(before["assets"])-1)
    authenticate(root, tag, sha, env, identity["verifier_exits"])
    steps.append("provenance")
    manifests(root, tag, sha)
    steps.append("manifests")
    suffix = "_linux_amd64.tar.gz" if report["target"] == "linux" else "_darwin_arm64.tar.gz"
    name, = [n for n in release.archive_names(tag) if n.endswith(suffix)]
    report.update(archive=name, archive_sha256=release.digest(root / name))


def stage(archive, target):
    seen = set()
    total = 0
    with tarfile.open(archive, "r:gz") as source:
        for member in source:
            total += member.size
            require(member.isreg() and re.fullmatch(r"[A-Za-z0-9_-][A-Za-z0-9._-]*", member.name)
                    and member.name not in seen and 0 < member.size and total <= 3*LIMIT,
                    "unsafe_archive")
            seen.add(member.name)
        require("gridctl" in seen, "missing_executable")
        with source.extractfile("gridctl") as binary, target.open("xb") as out:
            shutil.copyfileobj(binary, out)
    target.chmod(0o555)
    return release.digest(target)


COMMANDS = ("version", "init", "validate", "apply", "status", "structured", "search", "pins", "echo", "destroy")
FAILURES = COMMANDS + ("runtime", "scaffold", "readiness", "registry", "isolation", "port_release", "lab_cleanup")


def observation(raw, tag, digest):
    """Project only bounded fields from the driver, never CLI output."""
    result = raw.get("result")
    require(result in ("PASS", "FAIL", "BLOCKED"), "missing_result")
    ok = result == "PASS"
    failure = raw.get("failure", "none")
    require(failure == "none" if ok else failure in FAILURES, "invalid_failure")
    cleanup = raw.get("cleanup")
    require(cleanup == "confirmed" if ok else cleanup in ("not_needed", "confirmed", "failed"), "cleanup")
    row = dict(result=result, failure=failure, cleanup=cleanup, steps=[])
    user = raw.get("execution_user", UNKNOWN)
    require(user == "non-root" or (not ok and user == UNKNOWN), "execution_user")
    row["execution_user"] = user
    for key in ("node", "npm", "npx"):
        value = raw.get(key, UNKNOWN)
        require((not ok and value == UNKNOWN) or re.fullmatch(r"[0-9]{1,4}(\.[0-9]{1,4}){2}", value),
                "runtime_version")
        row[key] = value
    for key, expected in (("daemon", tag[1:]), ("cli", tag[1:]), ("installed_sha256", digest)):
        value = raw.get(key, UNKNOWN)
        require(value == expected or (not ok and value == UNKNOWN), "version_or_digest")
        row[key] = value
    commit = raw.get("commit", UNKNOWN)
    require((not ok and commit == UNKNOWN) or re.fullmatch("[0-9a-f]{7,40}", commit), "commit")
    row["commit"] = commit
    steps = raw.get("steps", [])
    require(len(steps) <= len(COMMANDS), "unexpected_steps")
    for step in steps:
        name, observed = step["name"], step["observed"]
        require(name in COMMANDS and (observed == UNKNOWN or type(observed) is int and -255 <= observed <= 255),
                "invalid_step")
        expected = 2 if name == "validate" else 0
        require(not ok or observed == expected, "unexpected_exit")
        row["steps"].append(dict(name=name, expected=expected, observed=observed))
    if ok:
        require(tuple(s["name"] for s in row["steps"]) == COMMANDS and row["node"] == "24.14.0",
                "missing_steps")
    return row


def host(report):
    target = report["target"]
    system, machine = platform.system(), platform.machine()
    report.update(os=system if system in ("Linux", "Darwin") else UNKNOWN,
                  architecture=machine if machine in ("x86_64", "arm64") else UNKNOWN,
                  runner_image=typed("ImageVersion", r"[0-9.]{1,32}"))
    require(os.getuid() != 0, "root_user")
    if target == "linux":
        require((system, machine) == ("Linux", "x86_64"), "platform")
        distro = platform.freedesktop_os_release()
        require(distro["ID"] == "ubuntu" and distro["VERSION_ID"] == "24.04", "linux_version")
        report["distribution"] = "ubuntu-24.04"
        report["image"] = IMAGE
    else:
        require(target == "mac" and (system, machine) == ("Darwin", "arm64"), "platform")
        env = private(Path(os.environ["RUNNER_TEMP"]))
        code, value = run(["/usr/bin/sw_vers", "-productVersion"], env)
        require(code == 0 and re.fullmatch(rb"15(\.[0-9]+){0,2}", value.strip()), "macos_version")
        report["sw_vers"] = value.decode().strip()
        code, value = run(["/usr/sbin/sysctl", "-n", "sysctl.proc_translated"], env)
        require(code == 0 and value.strip() in (b"0", b"1"), "translation_unknown", "BLOCKED")
        report["translated"] = value.strip() == b"1"
        require(not report["translated"], "translated")
    report["user"] = "non-root"


def linux(binary, args, driver, env, report):
    docker = shutil.which("docker")
    require(docker, "docker_unavailable", "BLOCKED")
    code, _ = run([docker, "pull", IMAGE], env, 60)
    require(code == 0, "image_unavailable", "BLOCKED")
    command = [docker, "create", "-i", "--network=bridge", "--user=1000:1000", "--cap-drop=ALL",
               "--security-opt=no-new-privileges", "--workdir=/tmp",
               "--mount", f"type=bind,src={binary},dst=/gridctl,readonly",
               "--entrypoint=/usr/local/bin/node", IMAGE, "-", "/gridctl", *args, os.readlink("/proc/self/ns/net")]
    code, output = run(command, env, 15, stdout_only=True)
    require(code == 0 and re.fullmatch(rb"[0-9a-f]{64}", output.strip()), "guest_create", "BLOCKED")
    guest = output.strip().decode()
    report["guest_cleanup"] = "failed"
    try:
        return run([docker, "start", "-ai", guest], env, DRIVER_SECONDS, driver, stdout_only=True)
    finally:
        try:
            code, _ = run([docker, "rm", guest], env, 15)
            if code:
                code, _ = run([docker, "rm", "-f", guest], env, 15)
            if code == 0:
                report["guest_cleanup"] = "confirmed"
        except Exception:
            pass


def execute(root, report):
    tag, sha = report["tag"], report["peeled_source"]
    archive = root / report["archive"]
    require(release.digest(archive) == report["archive_sha256"], "archive_changed")
    binary = root / "gridctl"
    try:
        digest = stage(archive, binary)
    except tarfile.TarError:
        raise Stop("invalid_archive") from None
    report["staged_sha256"] = digest
    args = [digest, tag[1:], sha, report["target"]]
    driver = (HERE / "published_quick_start.cjs").read_bytes()
    env = private(root)
    if report["target"] == "linux":
        code, output = linux(binary, args, driver, env, report)
    else:
        require(not any(os.getenv(k) for k in ("DOCKER_HOST", "CONTAINER_HOST", "DOCKER_CONTEXT",
                                               "CONTAINER_CONNECTION", "GRIDCTL_RUNTIME")), "engine_remote")
        require(not any((Path(tempfile.gettempdir()) / "podman").glob("*-api.sock"))
                and not (Path.home()/".docker/run/docker.sock").exists(), "engine_socket")
        node = shutil.which("node")
        require(node, "node_unavailable", "BLOCKED")
        code, output = run([node, "-", binary, *args], env, DRIVER_SECONDS, driver, cwd=root, stdout_only=True)
    require(code == 0, "driver_exit", "BLOCKED")
    row = observation(json.loads(output), tag, digest)
    if row["commit"] != UNKNOWN:
        require(sha.startswith(row["commit"]), "commit_mismatch")
    if release.digest(binary) != digest and row["result"] == "PASS":
        raise Stop("executable_changed")
    return row


def typed(key, pattern, encoded=False):
    value = os.getenv(key, "")
    if encoded:
        try:
            value = json.loads(value)
        except ValueError:
            return UNKNOWN
    return value if isinstance(value, str) and len(value) <= 100 and re.fullmatch(pattern, value) else UNKNOWN


def now():
    return datetime.now(timezone.utc).isoformat(timespec="seconds")


def initial():
    target = typed("SMOKE_TARGET", "linux|mac")
    run_id = typed("GITHUB_RUN_ID", "[0-9]+")
    attempt = typed("GITHUB_RUN_ATTEMPT", "[0-9]+")
    report = dict.fromkeys(("release_id", "release_url", "peeled_source", "assets", "channel", "archive",
                            "archive_sha256", "staged_sha256", "gh", "architecture", "os", "runner_image",
                            "user", "lab_cleanup"), UNKNOWN)
    report.update(schema=1, started=now(), run_id=run_id, attempt=attempt,
                  run_url=f"{PUBLIC}/actions/runs/{run_id}/attempts/{attempt}",
                  harness=typed("GITHUB_SHA", "[a-f0-9]{40}"), target=target,
                  tag=typed("SMOKE_TAG", TAG, True), requested_source=typed("SMOKE_SHA", "[a-f0-9]{40}", True),
                  rows=[dict(id="V01", result="NOT RUN", expected="authenticated public assets",
                             failure="none", steps=[], expected_verifier_exits=UNKNOWN, verifier_exits=[]),
                        dict(id="L01" if target == "linux" else "M01/hosted-cli", result="NOT RUN",
                             expected="healthy local process, two pins, Echo: hello from gridctl",
                              failure="none", steps=[], cleanup=UNKNOWN, execution_user=UNKNOWN, cli=UNKNOWN, daemon=UNKNOWN,
                             installed_sha256=UNKNOWN, node=UNKNOWN, npm=UNKNOWN, npx=UNKNOWN)])
    return report


IDENTITY_STEPS = ["source", "bootstrap", "public_assets", "recheck", "provenance", "manifests"]


def passed(rows):
    return (len(rows) == 2 and rows[0]["id"] == "V01" and rows[1]["id"] in ("L01", "M01/hosted-cli")
            and all(row["result"] == "PASS" for row in rows)
            and rows[0]["steps"] == IDENTITY_STEPS
            and rows[0]["verifier_exits"] == rows[0]["expected_verifier_exits"]
            and tuple(step["name"] for step in rows[1]["steps"]) == COMMANDS
            and rows[1]["cleanup"] == "confirmed")


def render(temp, report):
    report["ended"] = now()
    rows = report["rows"]
    report["first_failure"] = next((r["failure"] for r in rows if r["failure"] != "none"), "none")
    ok = passed(rows)
    report["next_action"] = ("Compare platform evidence and archive reports." if ok else
                             "Investigate first failure and cleanup. Escalate identity changes before retry.")
    text = json.dumps(report, indent=2)
    (temp / "published.json").write_text(text+"\n")
    with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as summary:
        print(f"## Published Quick Start: {report['tag']} ({report['target']})", file=summary)
        for row in rows:
            print(f"- {row['id']}: {row['result']} ({row['failure']})", file=summary)
        print(f"\n{report['next_action']}\n\n```json\n{text}\n```", file=summary)
    return ok


def deadline(signum, frame):
    raise Stop("collection_timeout", "BLOCKED")


def main(mode):
    os.umask(0o077)
    temp = Path(os.environ["RUNNER_TEMP"])
    root = temp / "published-lab"
    state = temp / "published-state.json"
    report = initial()
    if mode == "collect":
        row = report["rows"][0]
        try:
            signal.signal(signal.SIGALRM, deadline)
            signal.alarm(COLLECTION_SECONDS)
            root.mkdir()
            host(report)
            require(UNKNOWN not in (report["harness"], report["run_id"], report["attempt"]), "run_metadata")
            collect(root, report, report["tag"], report["requested_source"])
            row.update(result="PASS")
        except Stop as error:
            row.update(result=error.result, failure=str(error))
        except Exception:
            row.update(result="BLOCKED", failure="collection_unavailable")
        finally:
            signal.alarm(0)
        state.write_text(json.dumps(report))
        return row["result"] == "PASS"

    try:
        report = json.loads(state.read_text())
    except (OSError, ValueError):
        report["rows"][0].update(result="BLOCKED", failure="missing_collection")
    identity, row = report["rows"]
    if identity["result"] == "PASS" and (identity["steps"] != IDENTITY_STEPS or
                                         not identity["verifier_exits"] or
                                         identity["verifier_exits"] != identity["expected_verifier_exits"]):
        identity.update(result="BLOCKED", failure="incomplete_identity")
    if identity["result"] == "PASS":
        try:
            require(os.getenv("SMOKE_READY") == "true", "setup_unavailable", "BLOCKED")
            row.update(execute(root, report))
        except Stop as error:
            row.update(result=error.result, failure=str(error))
        except Exception:
            row.update(result="BLOCKED", failure="execution_unavailable")
    try:
        if root.exists():
            shutil.rmtree(root)
        report["lab_cleanup"] = "confirmed"
    except OSError:
        report["lab_cleanup"] = "failed"
    if "failed" in (report["lab_cleanup"], report.get("guest_cleanup")):
        failed = identity if row["result"] == "NOT RUN" else row
        if failed["failure"] == "none":
            failed.update(result="FAIL", failure="cleanup")
    return render(temp, report)


if __name__ == "__main__":
    try:
        success = main(sys.argv[1])
    except Exception:
        print("Published Quick Start: evidence unavailable", file=sys.stderr)
        success = False
    sys.exit(0 if success else 1)
