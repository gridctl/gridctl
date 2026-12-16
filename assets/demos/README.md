# gridctl demos

Open one recording at a time to review it at full resolution.

- [Quick Start](quick-start.gif): initialize a stack and call `echo`.
- [Runtime policy](tool-policy.gif): find both tools, then compare the allowed and blocked calls.
- [Dashboard](dashboard.gif): follow four linked clients to the gateway and inspect `github__create_pull_request`.
- [Dark hero](dashboard-dark.png): full-resolution Stack view with GitHub expanded.
- [Schema review](schema-review.gif): inspect drift, approve the reviewed hash, and call the new tool.
- [Change review](change-review.gif): import a tagged pack and verify its files across clients.

## Reproduce

Run at the repository root on Linux with Task, Go, Node.js 24, npm, Git, Python 3, uv, and gifsicle. Use a disposable environment with no running container engine. gridctl can discover containers outside the temporary home, and cleanup destroys stacks named `quick-start` and `network-lab`. The Quick Start downloads the pinned reference server through npm.

The dashboard needs a local gridctl catalog with GitHub, Monday, Playwright, and Zapier. Export only names and descriptions using curl and jq. The fixture replays the catalog without calling the services.

```bash
set -e
set -o pipefail
work=$(mktemp -d)
curl -fsS http://127.0.0.1:8180/api/tools/catalog |
  jq '{tools:[.tools[] | select(.name | test("^(github|monday|playwright|zapier)__")) | {name,description}]}' > "$work/catalog.json"
task build
go build -tags embed_web -o "$work/gridctl" ./cmd/gridctl
npm install --prefix "$work" playwright@1.63.0
"$work/node_modules/.bin/playwright" install chromium
export PLAYWRIGHT_MODULE="$work/node_modules/playwright/index.mjs"
python3 assets/demos/capture.py "$work"
node assets/demos/render.mjs "$work"
uv run --python 3.12 --with pillow==13.0.0 assets/demos/encode.py "$work"
GRIDCTL_HERO=1 python3 assets/demos/capture.py "$work" dashboard
cp "$work/hero.png" assets/demos/dashboard-dark.png
```

The second build uses gridctl's `dev` version label. Capture runs each exercise in a fresh home on a free loopback port. The dashboard and pin exercises use the local MCP fixture in `server.py`. The pack exercise creates a temporary Git repository using the files in [the walkthrough](../../docs/packs.md).

The terminal clips replay selected CLI lines with gridctl's fonts and colors. `$reviewed` represents the full hash supplied to `--expect`. The dashboard uses three live browser states at triple resolution. Check the camera and click positions if the graph layout changes.

Encoding replaces the GIFs here. Inspect the decoded contact sheets in `$work` before deleting that directory. Keep raw captures local since status output can contain host paths and unrelated container names.
