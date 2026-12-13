"""Check published examples without executing commands from Markdown."""

import json
from pathlib import Path
import re
import shlex
import subprocess
import textwrap
import unittest

import yaml


ROOT = Path(__file__).resolve().parents[1]
FENCE = re.compile(
    r"^[ \t]*```(json|yaml|bash|sh)[ \t]*\n(.*?)^[ \t]*```[ \t]*$",
    re.MULTILINE | re.DOTALL,
)


class DocumentationExamples(unittest.TestCase):
    def test_example_syntax(self):
        paths = [ROOT / "README.md"]
        for directory in ("docs", "examples"):
            paths.extend((ROOT / directory).rglob("*.md"))
        for path in paths:
            text = path.read_text(encoding="utf-8")
            for match in FENCE.finditer(text):
                language, source = match.groups()
                line = text.count("\n", 0, match.start()) + 1
                with self.subTest(file=str(path.relative_to(ROOT)), line=line):
                    source = textwrap.dedent(source)
                    if language == "json":
                        json.loads(source)
                    elif language == "yaml":
                        list(yaml.safe_load_all(source))
                    else:
                        result = subprocess.run(
                            [language, "-n"], input=source, text=True, capture_output=True,
                            env={"PATH": "/usr/bin:/bin"},
                        )
                        self.assertEqual(result.returncode, 0, result.stderr)

    def test_stateless_tools_list(self):
        text = (ROOT / "docs/api-reference.md").read_text(encoding="utf-8")
        section = text.split("#### `POST /mcp`", 1)[1].split("\n#### ", 1)[0]
        command = next(body for lang, body in FENCE.findall(section) if lang == "bash")
        args = shlex.split(command.replace("\\\n", ""))
        headers = {}
        for i, arg in enumerate(args):
            if arg == "-H":
                name, value = args[i + 1].split(":", 1)
                headers[name.lower()] = value.strip()
        request = json.loads(args[args.index("-d") + 1])
        self.assertEqual(request["method"], "tools/list")
        self.assertEqual(headers["mcp-method"], request["method"])
        meta = request["params"]["_meta"]
        self.assertEqual(headers["mcp-protocol-version"], meta["io.modelcontextprotocol/protocolVersion"])
        self.assertIsInstance(meta["io.modelcontextprotocol/clientCapabilities"], dict)
