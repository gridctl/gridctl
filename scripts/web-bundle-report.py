#!/usr/bin/env python3
"""Report the web UI's initial and per-route bundle sizes, and check budgets.

The initial set is the entry script plus every modulepreload target in
index.html, closed under static imports between assets/*.js chunks. Each
*Workspace-*.js and Detached*Page-*.js chunk has the same closure, and its
extra size is that closure minus the initial set. Dynamic imports are not
followed. A static import cycle is walked once.

Raw kB is file bytes divided by 1000, printed to one decimal. Gzip kB is the
sum of each chunk compressed on its own, in the same unit.

Exit codes:
  0 = report printed; with --check, every listed route is within budget
  1 = a listed route exceeds its raw-kB budget, or its static closure
      contains a chunk whose name starts with a forbidden prefix
  2 = the dist directory, index.html, or entry script is missing or
      unreadable, a chunk cannot be read, a static import cannot be resolved,
      or the budgets file is unreadable, malformed, or names a route the build
      does not contain

A step-summary write failure is exit 2 as well, after the table has been
printed. A budget violation still exits 1 when the summary cannot be written.
"""

import argparse
import gzip
import json
import math
import os
import re
import sys
from html.parser import HTMLParser
from pathlib import Path

ROUTE_WORKSPACE = re.compile(r"^(?P<name>.+?Workspace)-[A-Za-z0-9_-]+\.js$")
ROUTE_DETACHED = re.compile(r"^(?P<name>Detached.+?Page)-[A-Za-z0-9_-]+\.js$")
# Static imports only. import("./x.js") and import(`./x.js`) do not match:
# the specifier must be a quoted ./chunk.js immediately after import or from.
STATIC_IMPORT = re.compile(
    r"""(?:(?<![.\w])import|(?<![.\w])from)\s*(["'])(\./[^"']+?\.js)\1"""
)


class InputError(Exception):
    """The dist directory or the budgets file cannot be trusted."""


class _IndexHTML(HTMLParser):
    def __init__(self):
        super().__init__()
        self.entry = None
        self.preloads = []

    def handle_starttag(self, tag, attrs):
        attr = {key.lower(): value or "" for key, value in attrs}
        if tag == "script" and attr.get("type") == "module" and attr.get("src") and self.entry is None:
            self.entry = attr["src"]
        if tag == "link" and attr.get("rel") == "modulepreload" and attr.get("href"):
            self.preloads.append(attr["href"])


def asset_name(url):
    """Return the assets/*.js basename for an index.html URL."""
    path = url.split("?", 1)[0].split("#", 1)[0]
    name = path.rsplit("/", 1)[-1]
    if not name.endswith(".js"):
        raise InputError(f"chunk URL {url} is not a JavaScript file")
    return name


def static_specifiers(source):
    """Return static import basenames, in source order. Dynamic imports are skipped."""
    found = []
    for match in STATIC_IMPORT.finditer(source):
        specifier = match.group(2)
        if not specifier.startswith("./"):
            raise InputError(f"static import {specifier} is not a relative chunk")
        name = specifier[2:]
        if "/" in name or not name.endswith(".js"):
            raise InputError(f"static import {specifier} is not a chunk in assets")
        found.append(name)
    return found


def route_name(filename):
    """Strip the hash from a workspace or detached-page chunk, or return None.

    Hashes can contain '-' and '_', so the known suffix is matched from the
    left instead of splitting on the last hyphen.
    """
    match = ROUTE_WORKSPACE.match(filename) or ROUTE_DETACHED.match(filename)
    if match is None:
        return None
    return match.group("name")


def closure(seeds, graph):
    """Return the static closure of seeds, each chunk once, cycles included."""
    seen = set()
    order = []
    pending = list(seeds)
    while pending:
        name = pending.pop()
        if name in seen:
            continue
        if name not in graph:
            raise InputError(f"static import {name} is missing")
        seen.add(name)
        order.append(name)
        pending.extend(graph[name])
    return order


def raw_kb(num_bytes):
    """Raw kB in the unit the table prints (bytes / 1000, one decimal)."""
    return round(num_bytes / 1000, 1)


def gzip_bytes(data):
    return len(gzip.compress(data, mtime=0))


def build_report(dist):
    """Read a built dist directory and return sizes, closures, and chunk bytes."""
    if not dist.is_dir():
        raise InputError(f"dist directory {dist} is missing")
    index_path = dist / "index.html"
    if not index_path.is_file():
        raise InputError(f"index.html is missing in {dist}")
    try:
        html = index_path.read_text(encoding="utf-8")
    except (OSError, UnicodeDecodeError) as err:
        raise InputError(f"index.html in {dist} is unreadable: {err}") from err
    parser = _IndexHTML()
    parser.feed(html)
    if not parser.entry:
        raise InputError(f"entry script is missing in {dist}")

    assets = dist / "assets"
    chunks = {}
    if assets.is_dir():
        try:
            for path in sorted(assets.glob("*.js")):
                chunks[path.name] = path.read_bytes()
        except OSError as err:
            raise InputError(f"assets in {dist} are unreadable: {err}") from err
    entry = asset_name(parser.entry)
    if entry not in chunks:
        raise InputError(f"entry script {entry} is missing")
    preloads = []
    for url in parser.preloads:
        name = asset_name(url)
        if name not in chunks:
            raise InputError(f"modulepreload {name} is missing")
        preloads.append(name)

    graph = {name: static_specifiers(data.decode("utf-8", "replace")) for name, data in chunks.items()}
    for name, targets in graph.items():
        for target in targets:
            if target not in chunks:
                raise InputError(f"{name} statically imports missing chunk {target}")

    initial = closure([entry, *preloads], graph)
    routes = {}
    for name in chunks:
        label = route_name(name)
        if label is None:
            continue
        if label in routes:
            raise InputError(f"route {label} is built as more than one chunk")
        routes[label] = closure([name], graph)

    def pack(names):
        files = [chunks[name] for name in names]
        return {
            "chunks": names,
            "bytes": sum(len(data) for data in files),
            "gzip_bytes": sum(gzip_bytes(data) for data in files),
        }

    initial_pack = pack(initial)
    route_packs = {}
    initial_set = set(initial)
    for label, names in routes.items():
        extra = [name for name in names if name not in initial_set]
        route_packs[label] = {**pack(extra), "closure": names}
    return {
        "initial": initial_pack,
        "routes": route_packs,
    }


def format_rows(report):
    rows = [("initial", report["initial"]["bytes"], report["initial"]["gzip_bytes"])]
    for label in sorted(report["routes"]):
        route = report["routes"][label]
        rows.append((label, route["bytes"], route["gzip_bytes"]))
    return rows


def format_table(report):
    lines = [f"{'route':<24} {'raw_kB':>8} {'gzip_kB':>8}"]
    for label, size, gz in format_rows(report):
        lines.append(f"{label:<24} {raw_kb(size):8.1f} {raw_kb(gz):8.1f}")
    return "\n".join(lines) + "\n"


def format_markdown(report):
    lines = ["| Route | Raw kB | Gzip kB |", "| --- | ---: | ---: |"]
    for label, size, gz in format_rows(report):
        lines.append(f"| {label} | {raw_kb(size):.1f} | {raw_kb(gz):.1f} |")
    return "\n".join(lines) + "\n"


def _object_without_duplicates(pairs):
    """json object_pairs_hook. A repeated key can silently loosen a budget."""
    parsed = {}
    for key, value in pairs:
        if key in parsed:
            raise ValueError(f"duplicate key {key}")
        parsed[key] = value
    return parsed


def load_budgets(path):
    """Return {route: {max_kb, forbid}} or raise InputError.

    `routes` is a non-empty object. Each value needs a positive finite
    numeric `max_kb`. `forbid` is an optional list of non-empty prefixes and
    is not allowed on `initial`. A duplicate key, any other key, a wrong
    type, or invalid JSON fails.
    """
    try:
        with open(path, encoding="utf-8") as handle:
            document = json.load(handle, object_pairs_hook=_object_without_duplicates)
    except (OSError, ValueError) as err:
        raise InputError(f"budgets file {path}: {err}") from err
    if not isinstance(document, dict) or set(document) != {"routes"}:
        raise InputError(f"budgets file {path}: must hold exactly routes")
    routes = document["routes"]
    if not isinstance(routes, dict) or not routes:
        raise InputError(f"budgets file {path}: routes must be a non-empty object")
    parsed = {}
    for name, entry in routes.items():
        if not isinstance(name, str) or not name:
            raise InputError(f"budgets file {path}: route names must be non-empty strings")
        if not isinstance(entry, dict):
            raise InputError(f"budgets file {path}: {name} must be an object")
        unknown = set(entry) - {"max_kb", "forbid"}
        if unknown:
            key = sorted(unknown)[0]
            raise InputError(f"budgets file {path}: unknown key {name}.{key}")
        if "max_kb" not in entry:
            raise InputError(f"budgets file {path}: {name} is missing max_kb")
        max_kb = entry["max_kb"]
        if isinstance(max_kb, bool) or not isinstance(max_kb, (int, float)):
            raise InputError(f"budgets file {path}: max_kb for {name} is not a positive number")
        try:
            finite = math.isfinite(max_kb)
        except OverflowError:
            finite = False
        if not finite or max_kb <= 0:
            raise InputError(f"budgets file {path}: max_kb for {name} is not a positive number")
        if name == "initial" and "forbid" in entry:
            raise InputError(f"budgets file {path}: forbid is not allowed on initial")
        forbid = entry.get("forbid", [])
        if (
            not isinstance(forbid, list)
            or not all(isinstance(item, str) and item for item in forbid)
        ):
            raise InputError(
                f"budgets file {path}: forbid for {name} must be a list of non-empty prefixes"
            )
        parsed[name] = {"max_kb": max_kb, "forbid": forbid}
    return parsed


def violations(report, budgets):
    """Return one message per budget or forbidden-chunk violation.

    A budget that names a route the build does not contain is an InputError.
    """
    found = []
    known = set(report["routes"])
    for name, budget in budgets.items():
        if name == "initial":
            size = raw_kb(report["initial"]["bytes"])
            chunks = report["initial"]["chunks"]
        elif name not in known:
            raise InputError(f"budget names {name}, which the build does not contain")
        else:
            size = raw_kb(report["routes"][name]["bytes"])
            chunks = report["routes"][name]["closure"]
        if size > budget["max_kb"]:
            found.append(f"{name} is {size:.1f} kB, over the {budget['max_kb']:g} kB budget")
        for chunk in chunks:
            for prefix in budget["forbid"]:
                if chunk.startswith(prefix):
                    found.append(
                        f"{name} static closure contains {chunk}, forbidden by prefix {prefix}"
                    )
    return found


def write_summary(report, failures=()):
    """Append the size table, then any budget violations, to the step summary."""
    path = os.environ.get("GITHUB_STEP_SUMMARY")
    if not path:
        return
    try:
        with open(path, "a", encoding="utf-8") as handle:
            handle.write("\n")
            handle.write(format_markdown(report))
            if failures:
                handle.write("\n")
                for line in failures:
                    handle.write(f"FAIL {line}\n")
    except OSError as err:
        raise InputError(f"step summary {path}: {err}") from err


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    parser.add_argument("dist", help="built dist directory")
    parser.add_argument("--check", metavar="BUDGETS", help="budgets file; exit 1 when a route exceeds it")
    args = parser.parse_args(argv)
    try:
        report = build_report(Path(args.dist))
    except InputError as err:
        print(f"web-bundle-report: {err}", file=sys.stderr)
        return 2
    # Print before the summary write. A summary failure must not hide sizes.
    sys.stdout.write(format_table(report))

    found = []
    budgets_error = None
    if args.check:
        try:
            found = violations(report, load_budgets(Path(args.check)))
        except InputError as err:
            budgets_error = err

    summary_error = None
    try:
        write_summary(report, found)
    except InputError as err:
        summary_error = err

    if budgets_error is not None:
        print(f"web-bundle-report: {budgets_error}", file=sys.stderr)
        if summary_error is not None:
            print(f"web-bundle-report: {summary_error}", file=sys.stderr)
        return 2
    for line in found:
        print(f"web-bundle-report: FAIL {line}", file=sys.stderr)
    if summary_error is not None:
        print(f"web-bundle-report: {summary_error}", file=sys.stderr)
    if found:
        return 1
    if summary_error is not None:
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main())
