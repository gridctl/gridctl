"""Capture Gridctl output in disposable homes. Run from the repository root."""

import json
import shlex
import shutil
import socket
import subprocess as sp
import sys
import tempfile
import time
import urllib.request
from contextlib import contextmanager
from pathlib import Path

root = Path.cwd()
here = Path(__file__).resolve().parent
out = Path(sys.argv[1]).resolve()
out.mkdir(exist_ok=True, parents=True)


def run(command, expected=0):
    start = time.monotonic()
    p = sp.run(
        shlex.split(command),
        check=False,
        env=env,
        cwd=home,
        stdin=sp.DEVNULL,
        stdout=sp.PIPE,
        stderr=sp.STDOUT,
        text=True,
        timeout=90,
    )
    text = p.stdout.rstrip()
    print(f"{time.monotonic() - start:.2f}s  $ {command}\n{text}", flush=True)
    if p.returncode != expected:
        raise RuntimeError(f"{command} exited {p.returncode}")
    return text


def api(path):
    with urllib.request.urlopen(url + path, timeout=2) as r:
        return r.read()


def wait(condition):
    for _ in range(300):
        try:
            if condition():
                return
        except OSError:
            pass
        time.sleep(0.1)
    raise TimeoutError("Gateway did not reach expected state")


@contextmanager
def gateway(stack=None):
    global port, url
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    url = f"http://127.0.0.1:{port}"
    if stack:
        (home / "stack.yaml").write_text(stack)
    command = f"gridctl apply stack.yaml --port {port} -q"
    output = run(command)
    try:
        wait(lambda: api("/ready"))
        yield command, output
    finally:
        run("gridctl destroy stack.yaml")


def fixture(servers):
    return """version: "1"
name: network-lab
gateway:
  security:
    schema_pinning:
      action: block
mcp-servers:
""" + "".join(
        f"  - name: {name}\n    command: {json.dumps(['python3', str(here / 'server.py'), mode])}\n"
        for name, mode in servers.items()
    )


def dashboard():
    names = ["github", "monday", "playwright", "zapier"]
    tools = json.loads((out / "catalog.json").read_text())["tools"]
    servers = {}
    for name in names:
        prefix = name + "__"
        path = home / (name + ".json")
        path.write_text(
            json.dumps(
                [
                    {
                        "name": t["name"].removeprefix(prefix),
                        "description": t.get("description", ""),
                    }
                    for t in tools
                    if t["name"].startswith(prefix)
                ]
            )
        )
        servers[name] = str(path)
    with gateway(fixture(servers)):
        for directory in [".claude", ".grok", ".config/opencode", ".gemini/config"]:
            (home / directory).mkdir(parents=True, exist_ok=True)
        for client in ["claude-code", "opencode", "grok", "antigravity"]:
            run(f"gridctl link {client} --port {port}")
        assert sum(c["linked"] for c in json.loads(api("/api/clients"))) == 4
        assert b"<html" in api("/stack")
        sp.run(["node", here / "dashboard.mjs", url, out], check=True, timeout=150)


def quick():
    data = {}
    data["init"] = run("gridctl init")
    with gateway() as apply:
        data["apply"] = apply
        data["status"] = run("gridctl status")
        data["echo"] = run(
            """gridctl call everything__echo '{"message":"hello from gridctl"}'"""
        )
    with (home / "stack.yaml").open("a") as f:
        f.write(
            '\npolicy:\n  default: allow\n  rules:\n    - match: "everything__get-sum"\n      action: block\n'
        )
    with gateway():
        data["policy"] = run("tail -5 stack.yaml")
        data["search"] = run("gridctl tools search everything")
        data["allowed"] = run("""gridctl call everything__echo '{"message":"hello"}'""")
        data["denied"] = run("""gridctl call everything__get-sum '{"a":2,"b":3}'""", 1)
    (out / "quick.json").write_text(json.dumps(data))


def pins():
    data = {}
    with gateway(fixture({"inventory": "lab"})):
        data["initial"] = run("gridctl pins list")
    with gateway(fixture({"inventory": "updated"})):
        data["held"] = run("gridctl pins list")
        data["blocked"] = run("gridctl call inventory__list_sites", 1)
        data["diff"] = run("gridctl pins diff inventory", 1)
        data["hash"] = json.loads(run("gridctl pins diff inventory --format json", 1))[
            "servers"
        ][0]["live_server_hash"]
        data["approve"] = run("gridctl pins approve inventory --expect " + data["hash"])
        data["result"] = run("gridctl call inventory__list_devices")
    (out / "pins.json").write_text(json.dumps(data))


def pack():
    repo = home.parent / "change-review"
    repo.mkdir()
    (home / ".claude").mkdir()
    (home / ".config/opencode").mkdir(parents=True)
    # Use only the four published fixture files, never execute Markdown as shell.
    source = (root / "docs/packs.md").read_text()
    for name in [
        "gridctl-pack.yaml",
        "skills/change-check/SKILL.md",
        "agents/neteng-reviewer.md",
        "rules/network-style.md",
    ]:
        (repo / name).parent.mkdir(parents=True, exist_ok=True)
        (repo / name).write_text(
            source.split(f"cat >{name} <<'EOF'\n", 1)[1].split("\nEOF", 1)[0] + "\n"
        )

    def git(*args):
        return sp.check_output(["git", *args], cwd=repo, env=env, text=True).strip()

    git("init", "-b", "main")
    git("add", ".")
    git(
        "-c",
        "user.name=Fixture",
        "-c",
        "user.email=fixture@example.invalid",
        "commit",
        "-m",
        "Review checklist",
    )
    git("tag", "v1")
    data = {}
    data["manifest"] = run("cat ../change-review/gridctl-pack.yaml")
    data["add"] = run("gridctl pack add ../change-review --ref v1")
    assert git("rev-parse", "HEAD") in (home / ".gridctl/skills.lock.yaml").read_text()
    data["apply"] = run("gridctl pack apply change-review")
    data["status"] = run("gridctl pack status change-review --plain")
    (out / "pack.json").write_text(json.dumps(data))


with tempfile.TemporaryDirectory(prefix="grid-demo-") as temp:
    base = Path(temp)
    (base / "gridctl").symlink_to(
        out / "gridctl" if (out / "gridctl").is_file() else root / "gridctl"
    )
    for take in sys.argv[2:] or ["quick", "pins", "pack", "dashboard"]:
        home = base / ("quick-start" if take == "quick" else take)
        home.mkdir()
        env = {
            "HOME": str(home),
            "PATH": f"{base}:{Path(shutil.which('node')).parent}:/usr/bin:/bin",
            "NO_COLOR": "1",
            "TERM": "dumb",
            "DOCKER_HOST": f"unix://{base}/unused.sock",
            "GIT_CONFIG_NOSYSTEM": "1",
            "LANG": "C.UTF-8",
        }
        {"quick": quick, "pins": pins, "pack": pack, "dashboard": dashboard}[take]()
