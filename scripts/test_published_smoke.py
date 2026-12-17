"""Offline fixtures only. No workflow dispatch, registry, or release access."""

import copy
import io
import json
import os
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import yaml
import published_smoke as smoke


TAG, SHA = "v1.0.0-rc.11", "a" * 40
SECRET = "/private/home?token=sentinel"
ROOT = Path(__file__).resolve().parents[1]


class Identity(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.record = dict(id=12, tag_name=TAG, draft=False, prerelease=True,
                           published_at="2026-12-12T12:00:00Z", assets=[
                               dict(name=name, id=i+1, size=3, digest="sha256:"+"b"*64)
                               for i, name in enumerate(smoke.release.expected_assets(TAG))])

    def test_selection(self):
        for tag in ("v1.0.0", TAG, "v1.0.0-rc.100", "v1.0.1-rc.1"):
            smoke.select(tag, SHA)
        for tag, sha in [("v01.2.3", SHA), ("main", SHA), ("latest", SHA), (TAG+"\n", SHA),
                         (TAG, SHA.upper()), (TAG, SHA[:8]), ("v1.2.3-rc.01", SHA)]:
            with self.assertRaises(smoke.Stop):
                smoke.select(tag, sha)
        with patch.object(smoke.release, "api") as api, patch.object(smoke, "run") as run, \
                patch.object(smoke, "download") as download:
            with self.assertRaisesRegex(smoke.Stop, "unsupported_contract") as error:
                smoke.collect(self.root, {}, "v1.0.0-rc.10", SHA)
            self.assertEqual(error.exception.result, "BLOCKED")
            api.assert_not_called()
            run.assert_not_called()
            download.assert_not_called()

    def test_public_snapshot(self):
        # The commits endpoint peels the full ref, including annotated tags.
        with patch.object(smoke.release, "api", side_effect=[{"sha": SHA}, self.record]) as api:
            before = smoke.snapshot(TAG, SHA)
            self.assertEqual(api.call_args_list[0].args[1], "commits/refs%2Ftags%2F"+TAG)
        with patch.object(smoke.release, "api", return_value={"sha": "f"*40}):
            with self.assertRaisesRegex(smoke.Stop, "source"):
                smoke.snapshot(TAG, SHA)
        assets = self.record["assets"]
        for change in [dict(draft=True), dict(published_at=None), dict(prerelease=False),
                       dict(assets=assets[:-1]), dict(assets=assets[1:]),
                       dict(assets=assets+[assets[0]]), dict(assets=assets+[dict(name="extra")]),
                       dict(assets=[dict(assets[0], digest=None)]+assets[1:])]:
            with patch.object(smoke.release, "source"), \
                    patch.object(smoke.release, "release_record", return_value=self.record | change):
                with self.assertRaises(smoke.Stop):
                    smoke.snapshot(TAG, SHA)
        for key, value in (("id", 100), ("size", 9), ("digest", "sha256:"+"e"*64)):
            after = copy.deepcopy(before)
            after["assets"][assets[0]["name"]][key] = value
            with self.assertRaisesRegex(smoke.Stop, "changed"):
                smoke.recheck(before, after, self.root)
        with patch.object(smoke, "LIMIT", 2), patch("urllib.request.urlopen", return_value=io.BytesIO(b"abc")):
            with self.assertRaises(smoke.Stop):
                smoke.download(self.root, TAG, "checksums.txt", 2)
        (self.root / assets[0]["name"]).write_bytes(b"abc")
        with self.assertRaisesRegex(smoke.Stop, "digest"):
            smoke.recheck(before, before, self.root)

    def test_manifests(self):
        names = smoke.release.expected_assets(TAG)
        for name in names:
            (self.root / name).write_bytes(b"abc")
        digest = lambda name: smoke.release.digest(self.root / name)
        index = dict(repository=smoke.REPO, tag=TAG, sourceSHA=SHA, schemaVersion=1,
                     archives=[dict(name=n, sha256=digest(n)) for n in names[:4]])
        for change in ({}, dict(sourceSHA="b"*40), dict(repository="fork"), dict(archives=[])):
            (self.root / "release-inventory.json").write_text(json.dumps(index | change))
            checksums = self.root / "checksums.txt"
            checksums.write_text("".join(f"{digest(n)}  {n}\n" for n in names[:-2]))
            if not change:
                smoke.manifests(self.root, TAG, SHA)
                checksums.write_text(checksums.read_text()+"bad  ../../name\n")
            with self.assertRaises(smoke.Stop):
                smoke.manifests(self.root, TAG, SHA)

    def test_private_verifier(self):
        for message, result in [("expected SourceRepositoryDigest", "FAIL"),
                                ("invalid signature", "FAIL"), ("trust root unavailable", "BLOCKED"),
                                ("Sigstore verification failed", "BLOCKED")]:
            with patch.dict(os.environ, GITHUB_TOKEN=SECRET, GITHUB_ENV=SECRET), \
                    patch.object(smoke, "run", return_value=(1, (message+SECRET).encode())) as run:
                with self.assertRaises(smoke.Stop) as error:
                    smoke.authenticate(self.root, TAG, SHA, {}, [])
                self.assertEqual(error.exception.result, result)
                self.assertNotIn(SECRET, str(run.call_args))
                self.assertNotIn(SECRET, str(error.exception))
        with patch.object(smoke, "run", return_value=(0, b"")) as run:
            smoke.authenticate(self.root, TAG, SHA, {}, [])
            self.assertEqual(run.call_count, 12)
            self.assertEqual([call.kwargs["timeout"] for call in run.call_args_list], [90]+[30]*11)

    def test_bounded_runner(self):
        with patch.dict(os.environ, GITHUB_ENV=SECRET, GH_TOKEN=SECRET):
            status, output = smoke.run([sys.executable, "-c", "import os; print(dict(os.environ))"],
                                       smoke.private(self.root))
            self.assertEqual(status, 0)
            self.assertNotIn(SECRET.encode(), output)
            status, output = smoke.run([sys.executable, "-c",
                                        "import sys; print('warning', file=sys.stderr); print('{}')"],
                                       {}, stdout_only=True)
            self.assertEqual((status, output), (0, b"{}\n"))
            with self.assertRaisesRegex(smoke.Stop, "output_limit"):
                smoke.run([sys.executable, "-c", "print('x'*2000000)"], {})
            with self.assertRaisesRegex(smoke.Stop, "timeout"):
                smoke.run([sys.executable, "-c", "import time; time.sleep(2)"], {}, 0.05)

    def test_handoff(self):
        # Real manifest and hash checks with synthetic public bytes.
        payload = self.root / "fixture"
        payload.mkdir()
        names = smoke.release.expected_assets(TAG)
        for name in names:
            (payload / name).write_bytes(b"abc")
        (payload / "release-inventory.json").write_text(json.dumps(dict(
            repository=smoke.REPO, tag=TAG, sourceSHA=SHA, schemaVersion=1,
            archives=[dict(name=n, sha256=smoke.release.digest(payload / n)) for n in names[:4]])))
        (payload / "checksums.txt").write_text("".join(
            f"{smoke.release.digest(payload / n)}  {n}\n" for n in names[:-2]))
        for asset in self.record["assets"]:
            path = payload / asset["name"]
            asset.update(size=path.stat().st_size, digest="sha256:"+smoke.release.digest(path))

        def download(root, tag, name, size):
            (root / name).write_bytes((payload / name).read_bytes())

        for variant in ("pass", "mismatch", "unsupported", "setup"):
            temp = self.root / variant
            temp.mkdir()
            tag = TAG if variant != "unsupported" else "v1.0.0-rc.10"
            verify = (1, b"invalid signature") if variant == "mismatch" else (0, b"")
            with patch.dict(os.environ, RUNNER_TEMP=str(temp), SMOKE_TARGET="linux",
                            SMOKE_TAG=json.dumps(tag), SMOKE_SHA=json.dumps(SHA),
                            SMOKE_READY="false" if variant == "setup" else "true",
                            GITHUB_STEP_SUMMARY=str(temp / "summary"), GITHUB_TOKEN=SECRET,
                            GITHUB_RUN_ID="123", GITHUB_RUN_ATTEMPT="1", GITHUB_SHA=SHA), \
                    patch.object(smoke, "host"), patch.object(smoke.release, "source"), \
                    patch.object(smoke.release, "release_record", return_value=self.record), \
                    patch.object(smoke, "download", side_effect=download), \
                    patch.object(smoke, "run", side_effect=[(0, b"Installed gh v2.87.3 (Linux)")] + [verify]*12) as run, \
                    patch.object(smoke, "execute", return_value=dict(
                        result="PASS", cleanup="confirmed", steps=[dict(name=n) for n in smoke.COMMANDS])) as execute:
                self.assertEqual(smoke.main("collect"), variant in ("pass", "setup"))
                self.assertNotIn(SECRET, str(run.call_args_list))
                self.assertEqual(smoke.main("finish"), variant == "pass")
                self.assertEqual(execute.call_count, int(variant == "pass"))
                rows = json.loads((temp / "published.json").read_text())["rows"]
                expected = {"pass": ["PASS", "PASS"], "mismatch": ["FAIL", "NOT RUN"],
                            "unsupported": ["BLOCKED", "NOT RUN"], "setup": ["PASS", "BLOCKED"]}
                self.assertEqual([r["result"] for r in rows], expected[variant])
                self.assertFalse((temp / "published-lab").exists())

    def test_archive(self):
        for i, entries in enumerate([["gridctl"], ["gridctl", "gridctl"], ["../gridctl"],
                                     ["gridctl", "/etc"], ["link"], ["bin/gridctl", "gridctl"]]):
            archive = self.root / "archive"
            with tarfile.open(archive, "w:gz") as tar:
                for name in entries:
                    info = tarfile.TarInfo(name)
                    if name == "link":
                        info.type = tarfile.SYMTYPE
                    info.size = 3
                    tar.addfile(info, io.BytesIO(b"abc"))
            if not i:
                smoke.stage(archive, self.root / "bin")
                self.assertEqual((self.root / "bin").read_bytes(), b"abc")
            else:
                with self.assertRaises(smoke.Stop):
                    smoke.stage(archive, self.root / str(i))

    def test_failed_identity_report(self):
        with patch.dict(os.environ, RUNNER_TEMP=str(self.root), SMOKE_TARGET="linux",
                        SMOKE_TAG=json.dumps(TAG), SMOKE_SHA=json.dumps(SHA), GITHUB_STEP_SUMMARY=str(self.root / "summary"),
                        GITHUB_RUN_ID="123", GITHUB_RUN_ATTEMPT="1", GITHUB_SHA=SHA), \
                patch.object(smoke, "host"), patch.object(smoke, "collect", side_effect=OSError(SECRET)), \
                patch.object(smoke, "stage") as extract, patch.object(smoke, "execute") as execute:
            self.assertFalse(smoke.main("collect"))
            self.assertFalse(smoke.main("finish"))
            execute.assert_not_called()
            extract.assert_not_called()
            text = (self.root / "published.json").read_text()
            self.assertEqual([row["result"] for row in json.loads(text)["rows"]], ["BLOCKED", "NOT RUN"])
            self.assertNotIn(SECRET, text+(self.root / "summary").read_text())
            self.assertFalse(smoke.passed([]))


class Observation(unittest.TestCase):
    def test_execute(self):
        with tempfile.TemporaryDirectory() as directory, patch.dict(os.environ, {}, clear=True), \
                patch.object(Path, "home", return_value=Path(directory)), \
                patch.object(tempfile, "gettempdir", return_value=directory), \
                patch.object(smoke.shutil, "which", return_value="/bin/node"), \
                patch.object(smoke, "run") as run:
            root = Path(directory)
            archive = root / "archive"
            with tarfile.open(archive, "w:gz") as tar:
                info = tarfile.TarInfo("gridctl")
                info.size = 3
                tar.addfile(info, io.BytesIO(b"abc"))
            report = dict(target="mac", archive=archive.name, archive_sha256=smoke.release.digest(archive),
                          tag=TAG, peeled_source=SHA)
            with self.assertRaisesRegex(smoke.Stop, "archive_changed"):
                smoke.execute(root, report | dict(archive_sha256="b"*64))
            binary = root / "gridctl"
            socket = root / ".docker/run/docker.sock"
            socket.parent.mkdir(parents=True)
            socket.touch()
            with self.assertRaisesRegex(smoke.Stop, "engine_socket"):
                smoke.execute(root, report)
            socket.unlink()
            binary.unlink()
            with patch.dict(os.environ, DOCKER_HOST="remote"), self.assertRaisesRegex(smoke.Stop, "engine_remote"):
                smoke.execute(root, report)
            run.assert_not_called()
            digest = smoke.release.digest(binary)
            row = dict(result="PASS", cleanup="confirmed", cli=TAG[1:], daemon=TAG[1:], commit=SHA[:7],
                       execution_user="non-root", installed_sha256=digest, node="24.14.0", npm="11.9.0", npx="11.9.0",
                       steps=[dict(name=n, observed=2 if n == "validate" else 0) for n in smoke.COMMANDS])
            for problem in ("", "commit_mismatch", "invalid", "executable_changed"):
                binary.unlink()

                def driver(command, env, timeout, stdin, cwd, stdout_only):
                    self.assertEqual(command, ["/bin/node", "-", binary, digest, TAG[1:], SHA, "mac"])
                    self.assertTrue(stdout_only)
                    self.assertEqual(stdin, (ROOT / "scripts/published_quick_start.cjs").read_bytes())
                    if problem == "executable_changed":
                        binary.unlink()
                        binary.write_bytes(b"other")
                    if problem == "invalid":
                        return 0, b"not JSON"
                    return 0, json.dumps(row | (dict(commit="b"*7) if problem == "commit_mismatch" else {})).encode()

                run.side_effect = driver
                if problem == "invalid":
                    with self.assertRaises(ValueError):
                        smoke.execute(root, report)
                elif problem:
                    with self.assertRaisesRegex(smoke.Stop, problem):
                        smoke.execute(root, report)
                else:
                    self.assertEqual(smoke.execute(root, report)["result"], "PASS")

    def test_guest_boundary(self):
        guest = b"b"*64
        with patch.object(smoke.shutil, "which", return_value="/bin/docker"), \
                patch.object(smoke.os, "readlink", return_value="net:[123]"), \
                patch.object(smoke, "run", side_effect=[(0,b""), (0,guest), smoke.Stop("timeout"),
                                                        (1,b""), (0,b"")]) as run:
            report = {}
            with self.assertRaisesRegex(smoke.Stop, "timeout"):
                smoke.linux("/lab/gridctl", [], b"driver", {}, report)
            create = run.call_args_list[1].args[0]
            self.assertEqual(create.count("--mount"), 1)
            self.assertIn("type=bind,src=/lab/gridctl,dst=/gridctl,readonly", create)
            for flag in ("--user=1000:1000", "--network=bridge", "--cap-drop=ALL", smoke.IMAGE):
                self.assertIn(flag, create)
            self.assertRegex(smoke.IMAGE, r"^node:24\..*-slim@sha256:[a-f0-9]{64}$")
            for flag in ("--privileged", "--env", "docker.sock", "--network=host", "--volume"):
                self.assertNotIn(flag, " ".join(create))
            self.assertEqual(run.call_args_list[2].args[3], b"driver")
            self.assertTrue(run.call_args_list[2].kwargs["stdout_only"])
            self.assertLessEqual(smoke.COLLECTION_SECONDS + sum(
                call.args[2] for call in run.call_args_list), 15*60-75)
            self.assertEqual(run.call_args.args[0], ["/bin/docker","rm","-f",guest.decode()])
            self.assertEqual(report["guest_cleanup"], "confirmed")
        with patch.object(smoke.shutil, "which", return_value=None):
            with self.assertRaises(smoke.Stop) as error:
                smoke.linux("", [], b"", {}, {})
            self.assertEqual(error.exception.result, "BLOCKED")

    def test_native_host(self):
        for arch, translated, valid in (("arm64", b"0", True), ("arm64", b"1", False), ("x86_64", b"0", False)):
            with patch.object(smoke.platform, "system", return_value="Darwin"), \
                    patch.object(smoke.platform, "machine", return_value=arch), \
                    patch.object(smoke.os, "getuid", return_value=501), patch.dict(os.environ, RUNNER_TEMP="."), \
                    patch.object(smoke, "run", side_effect=[(0,b"15.4"), (0,translated)]):
                report = dict(target="mac")
                if valid:
                    smoke.host(report)
                    self.assertFalse(report["translated"])
                else:
                    with self.assertRaises(smoke.Stop):
                        smoke.host(report)

    def test_driver_main(self):
        # Exercise stdin dispatch, lab setup, and the between-call digest check.
        fixture = r"""
Object.defineProperty(process, 'platform', {value:'darwin'})
Object.defineProperty(process, 'arch', {value:'arm64'})
Object.defineProperty(process.versions, 'node', {value:'24.14.0'})
process.getuid = () => 501
require('node:fs').existsSync = () => false
require('node:child_process').spawnSync = (command, args, options) => {
  if (command === 'npm' || command === 'npx') return {status:0,stdout:'11.9.0'}
  if (args[0] !== 'version') throw Error('unexpected call')
  require('node:fs').writeFileSync(command, 'changed')
  return {status:0,stdout:'gridctl v1.0.0-rc.11\n  commit: aaaaaaa'}
}
"""
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            binary = root / "fixture"
            binary.write_bytes(b"abc")
            driver = (ROOT / "scripts/published_quick_start.cjs").read_text()
            result = subprocess.run(["node", "-", binary, smoke.release.digest(binary), TAG[1:], SHA, "mac"],
                                    input=fixture+driver, text=True, capture_output=True, cwd=root, timeout=15)
            self.assertEqual(result.returncode, 0, result.stderr)
            raw = json.loads(result.stdout)
            self.assertEqual((raw["result"], raw["failure"], raw["execution_user"]), ("FAIL", "init", "non-root"))
            self.assertEqual([step["name"] for step in raw["steps"]], ["version"])
            self.assertEqual(list(root.iterdir()), [binary])

    def test_driver(self):
        readme = (ROOT / "README.md").read_text()
        blocks = {name: readme.split(f"<!-- quick-start:{name}-output -->\n```text\n")[1].split("```")[0]
                  for name in ("status", "pins", "call")}
        template = (ROOT / "cmd/gridctl/initcmd.go").read_text().split("const stackTemplate = `")[1]
        scaffold = template.split("`\n\n// skillTemplate")[0].replace("%[1]s", "demo").replace(
            '` + "`', '`').replace('`" + `', '`')
        driver = (ROOT / "scripts/published_quick_start.cjs").read_text()
        program = driver.split("// Entry point")[0] + """
const assert = require('node:assert/strict')
const scaffold = """ + json.dumps(scaffold) + """
const blocks = """ + json.dumps(blocks) + """
const version = '1.0.0-rc.11'
const source = 'a'.repeat(40)
const secret = '/private/home?token=sentinel'
process.env.GITHUB_TOKEN = secret
process.env.GITHUB_ENV = secret
assert(!JSON.stringify(childEnv('/lab')).includes(secret))
assert.throws(() => isolated({DOCKER_HOST: 'tcp://host'}, () => false))
assert.throws(() => isolated({}, () => true))
const warning = {field:'gateway.auth',severity:'warning',
                 message:'no authentication configured \\u2014 gateway is publicly accessible'}
const replicaFailures = ['unhealthy','missingHealth','noReplica','extraReplica','runtime','noExecution']
for (const problem of ['', 'version','commit','scaffold','exit0','exit1','errors','missing','extra',
                       'different','timeout','status','daemon','tool','pins','echo','destroy',
                       'registry','apply','killed',...replicaFailures]) {
  const calls = []
  const bad = name => problem === name
  const replica = {
    healthy:bad('missingHealth') ? undefined : !bad('unhealthy'),
    execution:bad('noExecution') ? undefined : {runtime:bad('runtime')?'docker':'process'}
  }
  const run = (name, args, timeout) => {
    calls.push(name)
    assert.equal(timeout,name==='apply'?120000:30000)
    if (name==='apply' && bad('killed')) return {status:null,stdout:'',stderr:''}
    const responses = {
      version:`gridctl v${bad('version')?'0':version}\\n  commit: ${bad('commit')?'bbbbbbb':'aaaaaaa'}\\n`,
      validate: JSON.stringify({valid:true,errorCount:+bad('errors'),warningCount:1,
        issues:bad('missing')?[]:bad('extra')?[warning,warning]:bad('different')?[{...warning,field:'x'}]:[warning]}),
      status:bad('status')?'unhealthy':blocks.status,
      structured:JSON.stringify({gateways:[{name:'demo',port:9001,status:'running',binary_version:bad('daemon')?'0':version}],
        mcp_servers:[{name:'everything',stack:'demo',localProcess:true,private:secret,
          healthy:bad('unhealthy') ? true : undefined,
          replicas:bad('noReplica') ? undefined : bad('extraReplica') ? [replica,replica] : [replica]}]}),
      search:bad('tool')?'':'1 matched, 1 shown (substring match)\\n  everything__echo  Echoes input',
      pins:bad('pins')?'':blocks.pins,
      echo:bad('echo')?'wrong':blocks.call
    }
    const status = name==='validate'?(bad('exit0')?0:bad('exit1')?1:2):
      +(name==='apply' && (bad('registry')||bad('apply')) || name==='destroy' && bad('destroy'))
    return {status,stdout:responses[name]||'',stderr:bad('registry')?'registry.npmjs.org EAI_AGAIN':secret}
  }
  const report = {steps:[]}
  observe(report,version,source,9001,run,()=>bad('scaffold')?'evil':scaffold,()=>!bad('timeout'),()=>true)
  assert.equal(report.result,!problem?'PASS':bad('registry')||bad('killed')?'BLOCKED':'FAIL',problem)
  if (replicaFailures.includes(problem)) {
    assert.equal(report.failure,'structured')
    assert(!calls.includes('search'))
    assert.equal(report.cleanup,'confirmed')
  }
  if (bad('killed')) {
    assert.equal(report.failure,'apply')
    assert.equal(report.steps.at(-2).observed,'unknown')
    assert.equal(report.cleanup,'confirmed')
  }
  assert.equal(calls.includes('destroy'),calls.includes('apply'))
  if (bad('scaffold')) assert(!calls.includes('apply'))
  assert(!JSON.stringify(report).includes(secret))
  if (!problem) console.log(JSON.stringify(report))
}
"""
        result = subprocess.run(["node", "-e", program], capture_output=True, text=True, timeout=15)
        self.assertEqual(result.returncode, 0, result.stderr)
        row = json.loads(result.stdout)
        row.update(node="24.14.0", npm="11.9.0", npx="11.9.0", installed_sha256=SHA+"a"*24,
                   execution_user="non-root")
        self.assertEqual(smoke.observation(row, TAG, "a"*64)["execution_user"], "non-root")
        for user in (SECRET, "unknown", "root"):
            with self.assertRaises(smoke.Stop):
                smoke.observation(row | dict(execution_user=user), TAG, "a"*64)
        self.assertEqual(smoke.observation(row, TAG, "a"*64)["result"], "PASS")
        for change in (dict(steps=[]), dict(cleanup="unknown"), dict(node=SECRET), dict(installed_sha256="b"*64)):
            with self.assertRaises(smoke.Stop):
                smoke.observation(row | change, TAG, "a"*64)


class Workflow(unittest.TestCase):
    def test_contract(self):
        text = (ROOT / ".github/workflows/published-quick-start.yaml").read_text()
        doc = yaml.safe_load(text)
        trigger = doc.get("on", doc.get(True))
        self.assertEqual(list(trigger), ["workflow_dispatch"])
        inputs = trigger["workflow_dispatch"]["inputs"]
        self.assertEqual(set(inputs), {"tag", "source_sha"})
        self.assertTrue(all(i["required"] and i["type"] == "string" for i in inputs.values()))
        self.assertEqual(doc["permissions"], {})
        job, = doc["jobs"].values()
        self.assertEqual(job["permissions"], {"contents": "read"})
        self.assertFalse(job["strategy"]["fail-fast"])
        self.assertEqual(job["strategy"]["matrix"]["runner"], ["ubuntu-24.04", "macos-15"])
        self.assertEqual(job["timeout-minutes"], 15)
        self.assertNotIn("needs", job)
        for word in ("continue-on-error", "secrets.", "publish ", "release.py ", "cancel-in-progress"):
            self.assertNotIn(word, text)
        for word in ("gridctl/gridctl", "default_branch", "GITHUB_REF", "github.run_attempt",
                     "github.run_id", "matrix.runner", "always()"):
            self.assertIn(word, text)
        steps = job["steps"]
        self.assertIn("exit 1", steps[0]["run"])
        self.assertEqual(steps[1]["with"], {"ref": "${{ github.sha }}", "persist-credentials": False})
        self.assertEqual(text.count("GITHUB_TOKEN"), 1)
        self.assertEqual(steps[2]["env"], {"GITHUB_TOKEN": "${{ github.token }}"})
        self.assertIn("published_smoke.py collect", steps[2]["run"])
        self.assertLessEqual(smoke.COLLECTION_SECONDS + 60*steps[3]["timeout-minutes"] +
                             smoke.DRIVER_SECONDS, 60*(job["timeout-minutes"]-1))
        self.assertEqual(steps[3]["with"], {"architecture": "arm64", "node-version": "24.14.0",
                                            "package-manager-cache": False, "token": ""})
        # Status functions are valid in step conditions, not in step env.
        # Keep reporting after collection or setup failure, but skip execution.
        ready = steps[4]["env"]["SMOKE_READY"]
        self.assertNotRegex(ready, r"(?i)\b(?:cancelled|always|success|failure)\s*\(")
        self.assertEqual(steps[4]["if"], "${{ !cancelled() && steps.harness.outcome == 'success' }}")
        self.assertEqual(ready, "${{ steps.identity.outcome == 'success' && "
                                "(matrix.runner == 'ubuntu-24.04' || steps.node.outcome == 'success') }}")
        self.assertEqual(steps[-1]["if"], "always()")
        self.assertIn("published_smoke.py finish", steps[4]["run"])
        for step in steps:
            self.assertNotIn("${{ inputs.", step.get("run", ""))
            self.assertNotRegex(step.get("run", ""), r"\bgh\s")
            if "uses" in step:
                self.assertRegex(step["uses"], r"^actions/(checkout|setup-node|upload-artifact)@[0-9a-f]{40}$")
        upload = steps[-1]["with"]
        for key in ("github.run_id", "github.run_attempt", "matrix.runner"):
            self.assertIn(key, upload["name"])
        self.assertEqual(upload["if-no-files-found"], "error")
        self.assertEqual(upload["retention-days"], 30)
        self.assertNotIn("overwrite", upload)
        self.assertTrue(upload["path"].endswith("/published.json"))
