"""Local, read-only MCP fixture for the dashboard and schema review shots."""

import json
import sys
from pathlib import Path

catalog = {
    "lab": ["list_sites"],
    "updated": ["list_sites", "list_devices"],
}

tools = [
    {
        "name": name,
        "description": name.replace("_", " ").capitalize(),
        "inputSchema": {"type": "object", "properties": {}},
    }
    for name in catalog.get(sys.argv[1], [])
]
if not tools:
    tools = json.loads(Path(sys.argv[1]).read_text())
    for tool in tools:
        tool["inputSchema"] = {"type": "object", "properties": {}}
for line in sys.stdin:
    request = json.loads(line)
    if "id" not in request:
        continue
    method = request["method"]
    reply = {"jsonrpc": "2.0", "id": request["id"]}
    if method == "initialize":
        reply["result"] = {
            "protocolVersion": "2025-11-25",
            "capabilities": {"tools": {}},
            "serverInfo": {"name": "lab", "version": "1.0"},
        }
    elif method == "tools/list":
        reply["result"] = {"tools": tools}
    elif method == "tools/call":
        name = request["params"]["name"]
        reply["result"] = {
            "content": [
                {
                    "type": "text",
                    "text": {
                        "list_sites": "SFO, SEA",
                        "list_devices": "sfo-leaf-01, sea-leaf-02",
                    }.get(name, "[]"),
                }
            ]
        }
    else:
        reply["error"] = {"code": -32601, "message": "Method not found"}
    print(json.dumps(reply), flush=True)
