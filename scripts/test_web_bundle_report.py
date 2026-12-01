"""Check the web bundle report against a synthetic dist and the Gatekeeper wiring."""

import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts/web-bundle-report.py"


def load_module():
    spec = importlib.util.spec_from_file_location("web_bundle_report", SCRIPT)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def write_dist(root, files, html=None):
    assets = root / "assets"
    assets.mkdir(parents=True)
    for name, text in files.items():
        (assets / name).write_text(text)
    if html is None:
        html = (
            '<script type="module" crossorigin src="/assets/index-aaa.js"></script>\n'
            '<link rel="modulepreload" crossorigin href="/assets/shared-bbb.js">\n'
        )
    (root / "index.html").write_text(html)
    return root


def chunk(*imports, dynamic=(), body="x"):
    parts = [f'import{{a}}from"./{name}";' for name in imports]
    parts.extend(f'import("./{name}");import(`./{name}`);' for name in dynamic)
    parts.append(body)
    return "".join(parts)


def run_report(dist, budgets=None, summary=None):
    command = [sys.executable, str(SCRIPT), str(dist)]
    if budgets is not None:
        command.extend(["--check", str(budgets)])
    env = None
    if summary is not None:
        env = {**os.environ, "GITHUB_STEP_SUMMARY": str(summary)}
    return subprocess.run(command, capture_output=True, text=True, env=env, timeout=30)


class ClosureTests(unittest.TestCase):
    def test_static_specifiers_ignore_dynamic_imports_and_string_mentions(self):
        module = load_module()
        source = (
            'import{a}from"./kept-aaa.js";'
            'import"./side-bbb.js";'
            'import("./skipped-ccc.js");'
            'import(`./skipped-ddd.js`);'
            'const listed=["assets/skipped-eee.js"];'
        )
        self.assertEqual(module.static_specifiers(source), ["kept-aaa.js", "side-bbb.js"])

    def test_route_name_keeps_a_hash_that_contains_a_hyphen(self):
        module = load_module()
        self.assertEqual(module.route_name("StackWorkspace-C_ORy-Ab.js"), "StackWorkspace")
        self.assertEqual(module.route_name("DetachedMetricsPage-BKHZBj3Y.js"), "DetachedMetricsPage")
        self.assertIsNone(module.route_name("vendor-charts-Cd9xgix5.js"))
        self.assertIsNone(module.route_name("OtherPage-abc.js"))

    def test_static_import_cycle_terminates(self):
        module = load_module()
        graph = {"a-aaa.js": ["b-bbb.js"], "b-bbb.js": ["a-aaa.js"]}
        self.assertEqual(module.closure(["a-aaa.js"], graph), ["a-aaa.js", "b-bbb.js"])

    def test_dynamic_import_is_outside_the_route_closure(self):
        module = load_module()
        with tempfile.TemporaryDirectory() as tmp:
            dist = write_dist(Path(tmp), {
                "index-aaa.js": chunk("shared-bbb.js"),
                "shared-bbb.js": "shared",
                "StackWorkspace-ccc.js": chunk("shared-bbb.js", dynamic=["lazy-fff.js"]),
                "ConnectionsWorkspace-ddd.js": chunk("shared-bbb.js"),
                "lazy-fff.js": "lazy" * 100,
                "vendor-charts-eee.js": "charts",
            })
            report = module.build_report(dist)
            self.assertNotIn("lazy-fff.js", report["routes"]["StackWorkspace"]["closure"])
            self.assertIn("shared-bbb.js", report["initial"]["chunks"])
            self.assertNotIn("shared-bbb.js", [
                name for name in report["routes"]["StackWorkspace"]["closure"]
                if name not in report["initial"]["chunks"]
            ])
            # The shared chunk is initial, so it is subtracted from the extra size.
            stack_only = (dist / "assets" / "StackWorkspace-ccc.js").stat().st_size
            self.assertEqual(report["routes"]["StackWorkspace"]["bytes"], stack_only)

    def test_modulepreload_counts_without_a_static_import_from_the_entry(self):
        module = load_module()
        with tempfile.TemporaryDirectory() as tmp:
            dist = write_dist(Path(tmp), {
                "index-aaa.js": "entry",
                "shared-bbb.js": "preloaded",
            })
            report = module.build_report(dist)
            self.assertEqual(set(report["initial"]["chunks"]), {"index-aaa.js", "shared-bbb.js"})

    def test_cycle_in_a_built_dist_exits_0(self):
        with tempfile.TemporaryDirectory() as tmp:
            dist = write_dist(Path(tmp), {
                "index-aaa.js": 'import"./left-lll.js";',
                "shared-bbb.js": "shared",
                "left-lll.js": 'import"./right-rrr.js";',
                "right-rrr.js": 'import"./left-lll.js";',
            })
            result = run_report(dist)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertIn("initial", result.stdout)


class CheckTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.dist = write_dist(Path(self.tmp.name) / "dist", {
            "index-aaa.js": chunk("shared-bbb.js"),
            "shared-bbb.js": "s" * 1000,
            "StackWorkspace-ccc.js": chunk("vendor-charts-eee.js", "shared-bbb.js"),
            "ConnectionsWorkspace-ddd.js": chunk("shared-bbb.js", body="c" * 2000),
            "vendor-charts-eee.js": "v" * 4000,
            "lazy-fff.js": "nope" * 500,
        })
        # Give Stack a dynamic import that must not add lazy-fff.js to the closure.
        stack = self.dist / "assets" / "StackWorkspace-ccc.js"
        stack.write_text(stack.read_text() + 'import("./lazy-fff.js");')

    def tearDown(self):
        self.tmp.cleanup()

    def budgets(self, document):
        path = Path(self.tmp.name) / "budgets.json"
        path.write_text(document if isinstance(document, str) else json.dumps(document))
        return path

    def test_budget_violation_exits_1_and_names_the_route(self):
        path = self.budgets({"routes": {"ConnectionsWorkspace": {"max_kb": 0.1}}})
        result = run_report(self.dist, path)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("ConnectionsWorkspace", result.stderr)
        self.assertIn("over the 0.1 kB budget", result.stderr)
        self.assertIn("ConnectionsWorkspace", result.stdout)

    def test_forbidden_chunk_exits_1_and_names_the_prefix(self):
        path = self.budgets({
            "routes": {
                "StackWorkspace": {"max_kb": 100, "forbid": ["vendor-charts"]},
            },
        })
        result = run_report(self.dist, path)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("StackWorkspace", result.stderr)
        self.assertIn("vendor-charts", result.stderr)
        module = load_module()
        report = module.build_report(self.dist)
        self.assertNotIn("lazy-fff.js", report["routes"]["StackWorkspace"]["closure"])

    def test_within_budget_exits_0(self):
        path = self.budgets({
            "routes": {
                "initial": {"max_kb": 100},
                "StackWorkspace": {"max_kb": 100},
                "ConnectionsWorkspace": {"max_kb": 100},
            },
        })
        result = run_report(self.dist, path)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotIn("FAIL", result.stderr)

    def test_missing_inputs_exit_2(self):
        missing = Path(self.tmp.name) / "no-such-dist"
        result = run_report(missing)
        self.assertEqual(result.returncode, 2)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)
        self.assertIn("missing", result.stderr)

        empty = Path(self.tmp.name) / "empty"
        empty.mkdir()
        result = run_report(empty)
        self.assertEqual(result.returncode, 2)
        self.assertIn("index.html", result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)

        no_entry = Path(self.tmp.name) / "no-entry"
        write_dist(no_entry, {"index-aaa.js": "entry"}, html="<html></html>\n")
        result = run_report(no_entry)
        self.assertEqual(result.returncode, 2)
        self.assertIn("entry script", result.stderr)

        dangling = Path(self.tmp.name) / "dangling"
        write_dist(
            dangling,
            {"shared-bbb.js": "shared"},
            html='<script type="module" src="/assets/index-aaa.js"></script>\n',
        )
        result = run_report(dangling)
        self.assertEqual(result.returncode, 2)
        self.assertIn("entry script", result.stderr)

    def test_malformed_budgets_exit_2(self):
        cases = [
            "{",
            json.dumps({"routes": {"initial": {"max_kb": 1}}, "extra": True}),
            json.dumps({"routes": {"initial": {"max_kb": "10"}}}),
            json.dumps({"routes": {"initial": {"max_kb": 1, "note": "no"}}}),
            json.dumps({"routes": {"initial": {"max_kb": 1, "forbid": ["vendor-charts"]}}}),
            json.dumps({"routes": {"StackWorkspace": {"max_kb": 1, "forbid": [""]}}}),
            json.dumps({"routes": {}}),
            '{"routes": {"initial": {"max_kb": 700}, "initial": {"max_kb": 1}}}',
            '{"routes": {"initial": {"max_kb": 1}, "initial": {"max_kb": 700}}}',
            '{"routes": {"initial": {"max_kb": 1, "max_kb": 700}}}',
            '{"routes": {"initial": {"max_kb": ' + ("9" * 400) + "}}}",
        ]
        for raw in cases:
            with self.subTest(raw=raw[:80]):
                result = run_report(self.dist, self.budgets(raw))
                self.assertEqual(result.returncode, 2, result.stderr)
                self.assertEqual(len(result.stderr.strip().splitlines()), 1)
                self.assertNotIn("Traceback", result.stderr)

    def test_duplicate_key_cannot_loosen_a_budget(self):
        # Last-wins would read this as 700 kB and exit 0. A repeated key is malformed.
        raw = '{"routes": {"initial": {"max_kb": 1}, "initial": {"max_kb": 700}}}'
        result = run_report(self.dist, self.budgets(raw))
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("duplicate key", result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)

    def test_unreadable_index_html_exits_2(self):
        index = self.dist / "index.html"
        index.write_bytes(index.read_bytes() + b"\xff")
        result = run_report(self.dist)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("unreadable", result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)
        self.assertNotIn("Traceback", result.stderr)

    def test_unreadable_chunk_exits_2(self):
        chunk = self.dist / "assets" / "shared-bbb.js"
        chunk.chmod(0)
        try:
            result = run_report(self.dist)
        finally:
            chunk.chmod(0o644)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertIn("unreadable", result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)
        self.assertNotIn("Traceback", result.stderr)

    def test_budget_for_an_absent_route_exits_2(self):
        path = self.budgets({"routes": {"MissingWorkspace": {"max_kb": 10}}})
        result = run_report(self.dist, path)
        self.assertEqual(result.returncode, 2)
        self.assertIn("MissingWorkspace", result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)

    def test_step_summary_is_appended(self):
        summary = Path(self.tmp.name) / "summary.md"
        summary.write_text("earlier\n")
        result = run_report(self.dist, summary=summary)
        self.assertEqual(result.returncode, 0, result.stderr)
        text = summary.read_text()
        self.assertTrue(text.startswith("earlier\n"))
        self.assertIn("| Route | Raw kB | Gzip kB |", text)
        self.assertIn("| initial |", text)
        self.assertIn("| ConnectionsWorkspace |", text)
        self.assertIn("| StackWorkspace |", text)
        # Route rows are sorted by name; Connections comes before Stack.
        self.assertLess(text.index("ConnectionsWorkspace"), text.index("StackWorkspace"))

    def test_step_summary_records_violations(self):
        summary = Path(self.tmp.name) / "summary.md"
        path = self.budgets({"routes": {"ConnectionsWorkspace": {"max_kb": 0.1}}})
        result = run_report(self.dist, path, summary=summary)
        self.assertEqual(result.returncode, 1, result.stderr)
        text = summary.read_text()
        self.assertIn("| ConnectionsWorkspace |", text)
        self.assertIn("FAIL ConnectionsWorkspace is", text)
        self.assertIn("over the 0.1 kB budget", text)

    def test_step_summary_failure_still_prints_the_table(self):
        missing = Path(self.tmp.name) / "missing-dir" / "summary.md"
        result = run_report(self.dist, summary=missing)
        self.assertEqual(result.returncode, 2, result.stderr)
        self.assertEqual(len(result.stderr.strip().splitlines()), 1)
        self.assertIn("step summary", result.stderr)
        self.assertIn("initial", result.stdout)
        self.assertIn("ConnectionsWorkspace", result.stdout)

    def test_summary_failure_does_not_hide_a_budget_violation(self):
        missing = Path(self.tmp.name) / "missing-dir" / "summary.md"
        path = self.budgets({"routes": {"ConnectionsWorkspace": {"max_kb": 0.1}}})
        result = run_report(self.dist, path, summary=missing)
        self.assertEqual(result.returncode, 1, result.stderr)
        self.assertIn("over the 0.1 kB budget", result.stderr)
        self.assertIn("step summary", result.stderr)
        self.assertIn("ConnectionsWorkspace", result.stdout)


class WiringTests(unittest.TestCase):
    def test_gatekeeper_runs_the_report_after_build(self):
        workflow = yaml.safe_load((ROOT / ".github/workflows/gatekeeper.yaml").read_text())
        steps = workflow["jobs"]["frontend"]["steps"]
        names = [step.get("name") for step in steps]
        self.assertIn("Bundle size report", names)
        self.assertLess(names.index("Build"), names.index("Bundle size report"))
        step = next(step for step in steps if step.get("name") == "Bundle size report")
        self.assertEqual(step["working-directory"], "web")
        self.assertNotIn("continue-on-error", step)
        self.assertIn("../scripts/web-bundle-report.py dist --check bundle-budgets.json", step["run"])

    def test_committed_budgets_match_the_shape(self):
        module = load_module()
        path = ROOT / "web/bundle-budgets.json"
        raw = json.loads(path.read_text())
        self.assertEqual(set(raw), {"routes"})
        self.assertEqual(
            set(raw["routes"]),
            {"initial", "StackWorkspace", "ConnectionsWorkspace"},
        )
        self.assertNotIn("forbid", raw["routes"]["initial"])
        self.assertEqual(raw["routes"]["StackWorkspace"]["forbid"], ["vendor-charts"])
        self.assertEqual(raw["routes"]["ConnectionsWorkspace"]["forbid"], ["vendor-charts"])
        parsed = module.load_budgets(path)
        for name, entry in parsed.items():
            self.assertGreater(entry["max_kb"], 0)
            self.assertEqual(entry["max_kb"] % 5, 0)


if __name__ == "__main__":
    unittest.main()
