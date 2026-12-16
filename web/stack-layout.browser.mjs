import assert from 'node:assert/strict';
import { resolve } from 'node:path';
import { pathToFileURL } from 'node:url';
import { createServer } from 'vite';

// Run from the repository root with the externally installed Playwright module.
// The real app shell loads at /stack and every /api/ response is fixture-owned.
// It checks the Stack canvas server grid with 20 and 60 servers in compact and
// full card modes: no two server cards intersect, attention-state servers fill
// the first grid slots in bucket order, and in full mode each card's rendered
// height is within the layout's estimate. Gateway-to-server edge samples must
// miss every non-target card, and the check fails if it does not sample one
// such edge per server card. Four linked clients and four servers exercise
// dense metadata at 100% and 125%. Full-card text and chips must fit inside
// the padding and miss handles, peer items, other rows, and sampled paths.
// CHROMIUM_EXECUTABLE optionally names a browser binary when the Playwright
// browser cache does not match the installed Playwright version.
const { chromium } = await import(pathToFileURL(resolve(process.argv[2])).href);

const VIEWPORT = { width: 1440, height: 900 };
const SIZES = [20, 60];

const name = (i) => `s${String(i).padStart(2, '0')}`;
// Attention states sit mid-list so the sort, not the API order, puts them first.
const UNHEALTHY = new Set([3, 11]);
const BLOCKED = new Set([9]);
const NEEDS_AUTH = new Set([7]);
const DRIFT = new Set([5, 15]);
// Disabled and unhealthy, so it stays with the rest.
const DISABLED = new Set([13]);
// Bucket order, then API (name) order inside a bucket.
const EXPECTED_FIRST = [[...UNHEALTHY, ...BLOCKED].sort((a, b) => a - b), [...NEEDS_AUTH], [...DRIFT]]
  .flat()
  .map((i) => `mcp-${name(i)}`);

function server(i) {
  const base = {
    name: name(i), transport: 'http', endpoint: `http://127.0.0.1:9/${name(i)}`,
    initialized: true, healthy: true, toolCount: 2, tools: ['read', 'write'],
    ...(BLOCKED.has(i) ? { pinHeld: true } : {}),
  };
  if (UNHEALTHY.has(i)) return { ...base, healthy: false, healthError: 'connection refused' };
  if (NEEDS_AUTH.has(i)) return { ...base, external: true, healthy: false, authStatus: 'needs_auth' };
  if (DISABLED.has(i)) return { ...base, enabled: false, healthy: false };
  // Exercise whole hyphenated chips, dense counts, and a single-line CSV row.
  if (i === 2) return { ...base, transport: 'streamable-http', toolCount: 12, promptCount: 3, mcpResourceCount: 4 };
  if (i === 4) {
    return {
      ...base, toolCount: 128, promptCount: 12, mcpResourceCount: 34, capabilities: { prompts: true, resources: true },
      outputFormat: 'toon', toolWhitelist: ['read'],
    };
  }
  if (i === 6) return { ...base, outputFormat: 'csv', toolWhitelist: ['read'] };
  // Odd servers are stdio containers, so both endpoint and container rows render.
  if (i % 2 === 1) return { ...base, transport: 'stdio', endpoint: undefined, containerId: `c0ffee${String(i).padStart(6, '0')}` };
  return base;
}

function serverPin(status) {
  return {
    server_hash: 'h', pinned_at: '2026-11-01T00:00:00Z', last_verified_at: '2026-11-01T00:00:00Z', tool_count: 1, status,
    tools: { read: { hash: 'h', name: 'read', pinned_at: '2026-11-01T00:00:00Z' } },
  };
}

let count = SIZES[0];
// A case may supply its own servers, clients, and resources. Null keeps the
// counted fixture (one resource, one client, generated servers).
let caseServers = null;
let caseClients = null;
let caseResources = null;
let caseDrift = null;
const unknownEndpoints = new Set();

function fixtureServers() {
  return caseServers ?? Array.from({ length: count }, (_, i) => server(i));
}

function fixtureResources() {
  if (caseResources) return caseResources;
  if (caseServers) return [];
  return [{ name: 'cache', image: 'redis:7', network: 'fixture-net', status: 'running' }];
}

function fixtureClients() {
  if (caseClients) return caseClients;
  return [{ name: 'Fixture Client', slug: 'fixture', detected: true, linked: true, transport: 'http' }];
}

function fixtureBody(path) {
  const servers = fixtureServers();
  switch (path) {
    case '/api/status': return {
      gateway: { name: 'fixture', version: 'test' },
      'mcp-servers': servers,
      resources: fixtureResources(),
      sessions: 0,
      stack_name: 'fixture',
    };
    case '/api/pins': return Object.fromEntries(servers.map((s, i) => [s.name, serverPin(
      caseDrift ? (caseDrift.has(s.name) ? 'drift' : 'pinned') : (DRIFT.has(i) || BLOCKED.has(i) ? 'drift' : 'pinned'),
    )]));
    case '/api/clients': return fixtureClients();
    case '/api/tools': return { tools: [] };
    case '/api/tools/catalog': return { tools: [] };
    case '/api/skill-pins': return {};
    case '/api/context/pins': return {};
    case '/api/hook-pins': return {};
    case '/api/stack/spec': return { path: '/home/fixture/stack.yaml', content: 'name: fixture\n' };
    case '/api/stack/health': return { validation: { status: 'valid', errorCount: 0, warningCount: 0 }, drift: { status: 'in-sync' }, dependencies: { status: 'resolved' } };
    case '/api/registry/status': return { totalSkills: 0, activeSkills: 0 };
    case '/api/registry/skills': return [];
    case '/api/skills/sources': return [];
    case '/api/telemetry/inventory': return [];
    case '/api/limits': return { configured: false, entries: [] };
    case '/api/project/agents/status': return [];
    case '/api/project/wiring/status': return [];
    default:
      unknownEndpoints.add(path);
      return {};
  }
}

const vite = await createServer({
  root: resolve('web'),
  logLevel: 'error',
  server: { host: '127.0.0.1', port: 0, strictPort: true },
  plugins: [{ name: 'stack-layout-fixture', configureServer(server) {
    server.middlewares.use((req, res, next) => {
      const path = (req.originalUrl || req.url || '').split('?')[0];
      if (!path.startsWith('/api/')) return next();
      res.setHeader('Content-Type', 'application/json');
      res.end(JSON.stringify(fixtureBody(path)));
    });
  } }],
});

// Runs in the page: server card rectangles, the viewport zoom, and the
// layout's own height estimate for each card.
async function measure() {
  const { useStackStore } = await import('/src/stores/useStackStore.ts');
  const { getNodeDimensions } = await import('/src/lib/graph/utils.ts');
  const transform = document.querySelector('.react-flow__viewport').style.transform;
  const zoom = Number(/scale\(([^)]+)\)/.exec(transform)[1]);
  const byId = new Map(useStackStore.getState().nodes.map((n) => [n.id, n]));
  const rects = (prefix) => [...document.querySelectorAll('.react-flow__node')]
    .filter((el) => el.dataset.id?.startsWith(prefix))
    .map((el) => {
      const r = el.getBoundingClientRect();
      const node = byId.get(el.dataset.id);
      return {
        id: el.dataset.id, left: r.left, top: r.top, right: r.right, bottom: r.bottom, height: r.height,
        estimate: node ? getNodeDimensions(node, false).height : null,
      };
    });
  const edges = [...document.querySelectorAll('.react-flow__edge')].map((el) => ({
    id: el.getAttribute('data-id') || el.id || '',
  }));
  return { zoom, cards: rects('mcp-'), resources: rects('resource-'), edges };
}

// Read visible text independently of the renderer's line plan. Range fragments
// and transformed element boxes are both in viewport pixels.
async function metadata(servers) {
  const { metadataLines } = await import('/src/lib/graph/utils.ts');
  const boxes = [];
  for (const s of servers) {
    const card = document.querySelector(`.react-flow__node[data-id="mcp-${s.name}"]`);
    const body = card.querySelector('.p-3.space-y-2\\.5');
    const row = [...body.children].find((el) => el.querySelector('span')?.textContent === s.transport);
    const expected = [
      s.transport, s.outputFormat !== 'json' && s.outputFormat, s.toolWhitelist?.length && `${s.toolWhitelist.length}/${s.toolCount}`,
      `${s.toolCount} tools`, s.promptCount && `${s.promptCount} prompts`,
      s.mcpResourceCount && `${s.mcpResourceCount} MCP resources`,
      s.capabilities?.prompts && 'prompts', s.capabilities?.resources && 'resources',
    ].filter(Boolean);
    if (!row) throw Error(`${s.name}: missing metadata`);
    const walker = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
    const items = [];
    while (walker.nextNode()) {
      const el = walker.currentNode.parentElement;
      if (!walker.currentNode.textContent.trim() || items.includes(el)) continue;
      if (!el.checkVisibility({ opacityProperty: true, visibilityProperty: true }) || el.closest('[aria-hidden=true]')) {
        throw Error(`${s.name}: hidden ${el.textContent}`);
      }
      items.push(el);
    }
    const labels = items.map((el) => el.textContent);
    if (JSON.stringify(labels) !== JSON.stringify(expected)) throw Error(`${s.name}: expected ${expected}, got ${labels}`);
    const bounds = body.getBoundingClientRect();
    const zoom = bounds.width / body.offsetWidth;
    const pad = parseFloat(getComputedStyle(body).paddingLeft) * zoom;
    const handles = [...card.querySelectorAll('.react-flow__handle')];
    if (handles.length !== 2) throw Error(`${s.name}: missing handle`);
    const obstacles = [...handles, ...[...body.children].filter((el) => el !== row)].map((el) => el.getBoundingClientRect());
    const peers = [];
    const fragments = [];
    for (const el of items.toReversed()) {
      const label = `${s.name}: ${el.textContent}`;
      const range = document.createRange();
      range.selectNodeContents(el);
      const text = [...range.getClientRects()].filter((r) => r.width && r.height);
      if (!text.length) throw Error(`${label}: empty text`);
      const chip = el.parentElement.querySelector(':scope > svg') ? el.parentElement : el;
      const parts = [...text, chip.getBoundingClientRect()];
      for (const r of parts) {
        if (r.left < bounds.left + pad - 0.01 || r.right > bounds.right - pad + 0.01 ||
            r.top < bounds.top + pad - 0.01 || r.bottom > bounds.bottom - pad + 0.01) {
          throw Error(`${label}: outside padded body (${r.left}..${r.right}, expected ${bounds.left + pad}..${bounds.right - pad})`);
        }
        if ([...obstacles, ...peers].some((b) => r.left < b.right && b.left < r.right && r.top < b.bottom && b.top < r.bottom)) {
          throw Error(`${label}: overlaps a handle, row, or peer`);
        }
        boxes.push({ label, left: r.left, top: r.top, right: r.right, bottom: r.bottom });
      }
      if (text.some((r) => r.top >= text[0].bottom || r.bottom <= text[0].top)) throw Error(`${label}: split item`);
      fragments.unshift(text[0]);
      peers.push(...parts);
    }
    let previousBottom = -Infinity;
    for (const line of metadataLines(s)) {
      const rects = fragments.splice(0, line.items.length);
      const top = Math.max(...rects.map((r) => r.top));
      const bottom = Math.min(...rects.map((r) => r.bottom));
      if (rects.length !== line.items.length || top >= bottom || top <= previousBottom) {
        throw Error(`${s.name}: rendered lines differ from the height plan`);
      }
      previousBottom = bottom;
    }
    if (fragments.length) throw Error(`${s.name}: unplanned text`);
    if (['local-a', 's06'].includes(s.name) && Math.max(...peers.map((r) => r.top)) >= Math.min(...peers.map((r) => r.bottom))) {
      throw Error(`${s.name}: simple metadata wrapped`);
    }
    if (body.getBoundingClientRect().bottom > body.parentElement.getBoundingClientRect().bottom + 0.01) {
      throw Error(`${s.name}: body exceeds transition wrapper`);
    }
  }
  return boxes;
}

// Sample each gateway-to-server path. A sample inside a non-target server or
// resource card, inset by 2 px, is a crossing. sampled counts edges that were
// actually walked. Callers fail when it does not equal the server count, so a
// missing id, path, or screen transform cannot pass.
async function edgeHits(metadataBoxes) {
  const inset = 2;
  const cards = [...document.querySelectorAll('.react-flow__node')]
    .filter((el) => el.dataset.id?.startsWith('mcp-') || el.dataset.id?.startsWith('resource-'))
    .map((el) => {
      const r = el.getBoundingClientRect();
      return { id: el.dataset.id, left: r.left + inset, top: r.top + inset, right: r.right - inset, bottom: r.bottom - inset };
    });
  const hits = [];
  let sampled = 0;
  for (const edge of document.querySelectorAll('.react-flow__edge')) {
    const id = edge.getAttribute('data-id') || '';
    if (!id.startsWith('edge-gateway-mcp-')) continue;
    const target = `mcp-${id.slice('edge-gateway-mcp-'.length)}`;
    const path = edge.querySelector('path');
    const ctm = path && typeof path.getTotalLength === 'function' ? path.getScreenCTM() : null;
    if (!path || !ctm) continue;
    sampled++;
    const len = path.getTotalLength();
    const samples = Math.max(8, Math.ceil(len / 8));
    for (let i = 0; i <= samples; i++) {
      const p = path.getPointAtLength((len * i) / samples);
      const pt = new DOMPoint(p.x, p.y).matrixTransform(ctm);
      const item = metadataBoxes.find((r) => pt.x >= r.left && pt.x <= r.right && pt.y >= r.top && pt.y <= r.bottom);
      if (item) throw Error(`${id} crosses ${item.label}`);
      for (const card of cards) {
        if (card.id === target) continue;
        if (pt.x >= card.left && pt.x <= card.right && pt.y >= card.top && pt.y <= card.bottom) {
          hits.push({ edge: id, card: card.id });
          i = samples;
          break;
        }
      }
    }
  }
  return { hits, sampled };
}

function check(cond, message, data) {
  if (!cond) assert.fail(`${message}\n${JSON.stringify(data, null, 1)}`);
}

const intersects = (a, b) => a.left < b.right && b.left < a.right && a.top < b.bottom && b.top < a.bottom;

let browser;
const failures = [];
const summary = [];
try {
  await vite.listen();
  const origin = `http://127.0.0.1:${vite.httpServer.address().port}`;
  browser = await chromium.launch({ headless: true, executablePath: process.env.CHROMIUM_EXECUTABLE || undefined });

  async function stableNodes(page) {
    let previous = '';
    for (let tries = 0; tries < 60; tries++) {
      await page.waitForTimeout(150);
      const current = await page.evaluate(() => JSON.stringify([
        document.querySelector('.react-flow__viewport')?.style.transform,
        ...[...document.querySelectorAll('.react-flow__node')].map((n) => {
          const r = n.getBoundingClientRect();
          return [n.dataset.id, Math.round(r.left), Math.round(r.top), Math.round(r.right), Math.round(r.bottom)];
        }),
      ]));
      if (current === previous) return;
      previous = current;
    }
  }

  async function setMode(page, compact) {
    const want = compact ? 'Switch to full cards' : 'Switch to compact cards';
    const other = compact ? 'Switch to compact cards' : 'Switch to full cards';
    const button = page.getByRole('button', { name: other, exact: true });
    if (await button.count()) await button.click();
    await page.getByRole('button', { name: want, exact: true }).waitFor();
    await page.evaluate(() => document.fonts.ready.then(() => true));
    await stableNodes(page);
  }

  const wrapServers = [
    { ...server(4), name: 'ext-a', endpoint: 'http://127.0.0.1:9/a', external: true },
    { name: 'ext-b', transport: 'http', endpoint: 'http://127.0.0.1:9/b', external: true, initialized: true, healthy: true, toolCount: 148, promptCount: 0, mcpResourceCount: 26, capabilities: { prompts: true, resources: true } },
    { name: 'local-a', transport: 'stdio', initialized: true, healthy: true, toolCount: 2, tools: ['read', 'write'], capabilities: { resources: true } },
    { name: 'local-b', transport: 'stdio', containerId: 'c0ffee000002', initialized: true, healthy: true, toolCount: 2, tools: ['read', 'write'], promptCount: 3, mcpResourceCount: 4 },
  ];
  const wrapClients = [0, 1, 2, 3].map((i) => ({
    name: `Client ${i}`, slug: `client-${i}`, detected: true, linked: true, transport: 'http',
  }));

  for (const scale of [100, 125]) {
    caseServers = wrapServers;
    caseClients = wrapClients;
    caseResources = [];
    caseDrift = new Set(['ext-a', 'ext-b', 'local-a']);
    count = wrapServers.length;
    const label = `4 servers, no resource, scale ${scale}`;
    const page = await browser.newPage({ viewport: VIEWPORT });
    page.on('pageerror', (error) => failures.push(`${label}: ${error.message}`));
    await page.addInitScript((textScale) => {
      localStorage.setItem('gridctl-ui-storage', JSON.stringify({ state: { stackPrefs: { view: 'graph' } }, version: 1 }));
      localStorage.setItem('gridctl-pref-ui-text-scale', String(textScale));
    }, scale);
    await page.goto(`${origin}/stack`);
    await page.waitForFunction((n) => document.querySelectorAll('.react-flow__node[data-id^="mcp-"]').length === n, wrapServers.length);
    await page.waitForFunction(async (n) => {
      const { useStackStore } = await import('/src/stores/useStackStore.ts');
      return useStackStore.getState().nodes.filter((node) => node.data?.pinStatus === 'drift').length === n;
    }, 3);
    await stableNodes(page);
    for (const compact of [true, false]) {
      await setMode(page, compact);
      const where = `${label}, ${compact ? 'compact' : 'full'}`;
      const m = await page.evaluate(measure);
      check(m.cards.length === wrapServers.length, `${where}: card count`, m.cards.length);
      check(m.resources.length === 0, `${where}: unexpected resource`, m.resources);
      for (let i = 0; i < m.cards.length; i++) {
        for (let j = i + 1; j < m.cards.length; j++) {
          check(!intersects(m.cards[i], m.cards[j]), `${where}: ${m.cards[i].id} intersects ${m.cards[j].id}`, [m.cards[i], m.cards[j]]);
        }
      }
      if (!compact) {
        const warnings = await page.locator('.react-flow__node:has-text("Schema drift detected")').evaluateAll(
          (nodes) => nodes.map((n) => n.dataset.id).sort(),
        );
        assert.deepEqual(warnings, [...caseDrift].map((name) => `mcp-${name}`).sort(), where);
        assert.equal(await page.evaluate(() => parseFloat(getComputedStyle(document.documentElement).fontSize)), 16 * scale / 100, where);
        const xs = new Set(m.cards.map((c) => Math.round(c.left)));
        check(xs.size === 2, `${where}: server cards are not in two columns`, [...xs]);
        const dense = m.cards.find((c) => c.id === 'mcp-ext-a');
        check(Math.round(dense.left) === Math.min(...xs) && m.cards.some((c) =>
          c.left > dense.right && c.top < dense.bottom && dense.top < c.bottom), `${where}: missing dense neighbor`, m.cards);
        for (const card of m.cards) {
          const rendered = card.height / m.zoom;
          check(rendered <= card.estimate + 0.5, `${where}: ${card.id} renders above its estimate`, card);
          check(card.estimate - rendered <= 24, `${where}: ${card.id} estimate is more than 24 px above the render`, card);
        }
      }
      const boxes = compact ? [] : await page.evaluate(metadata, wrapServers);
      const edges = await page.evaluate(edgeHits, boxes);
      check(edges.sampled === wrapServers.length, `${where}: sampled ${edges.sampled} gateway-to-server edges, want ${wrapServers.length}`, edges);
      check(edges.hits.length === 0, `${where}: gateway-to-server edge crosses a card`, edges.hits);
      summary.push(`${where}: ${new Set(m.cards.map((c) => Math.round(c.left))).size} columns, fit zoom ${m.zoom.toFixed(3)}`);
    }
    await page.close();
  }
  caseServers = null;
  caseClients = null;
  caseResources = null;
  caseDrift = null;

  for (const size of SIZES) {
    count = size;
    const page = await browser.newPage({ viewport: VIEWPORT });
    page.on('pageerror', (error) => failures.push(`${size}: ${error.message}`));
    // More than 24 servers opens the table view when no view is saved, so the
    // graph is chosen up front for the canvas checks.
    await page.addInitScript(() => {
      localStorage.setItem('gridctl-ui-storage', JSON.stringify({ state: { stackPrefs: { view: 'graph' } }, version: 1 }));
    });
    await page.goto(`${origin}/stack`);
    await page.waitForFunction((n) => document.querySelectorAll('.react-flow__node[data-id^="mcp-"]').length === n, size);
    // Pins arrive on the inventory poll; wait for the drift rows to reach node data.
    await page.waitForFunction(async (n) => {
      const { useStackStore } = await import('/src/stores/useStackStore.ts');
      return useStackStore.getState().nodes.filter((node) => node.data?.pinStatus === 'drift').length === n;
    }, DRIFT.size);
    await stableNodes(page);

    for (const compact of [true, false]) {
      await setMode(page, compact);
      const where = `${size} servers, ${compact ? 'compact' : 'full'}`;
      const m = await page.evaluate(measure);
      check(m.cards.length === size, `${where}: ${m.cards.length} server cards rendered`, m.cards.length);

      for (let i = 0; i < m.cards.length; i++) {
        for (let j = i + 1; j < m.cards.length; j++) {
          check(!intersects(m.cards[i], m.cards[j]), `${where}: ${m.cards[i].id} intersects ${m.cards[j].id}`, [m.cards[i], m.cards[j]]);
        }
      }

      const round = (v) => Math.round(v * 10) / 10;
      const order = [...m.cards].sort((a, b) => round(a.left) - round(b.left) || a.top - b.top).map((c) => c.id);
      check(
        JSON.stringify(order.slice(0, EXPECTED_FIRST.length)) === JSON.stringify(EXPECTED_FIRST),
        `${where}: attention servers do not fill the first grid slots`,
        { expected: EXPECTED_FIRST, actual: order.slice(0, EXPECTED_FIRST.length + 2) },
      );
      const columns = new Set(m.cards.map((c) => round(c.left))).size;
      const boxes = compact ? [] : await page.evaluate(metadata, fixtureServers());
      const edges = await page.evaluate(edgeHits, boxes);
      check(edges.sampled === size, `${where}: sampled ${edges.sampled} gateway-to-server edges, want ${size}`, edges);
      check(edges.hits.length === 0, `${where}: gateway-to-server edge crosses a card`, edges.hits);

      let worst = 0;
      if (!compact) {
        check(m.resources.length === 1, `${where}: resource card missing`, m.resources);
        for (const card of [...m.cards, ...m.resources]) {
          const rendered = card.height / m.zoom;
          check(rendered <= card.estimate + 0.5, `${where}: ${card.id} renders ${rendered.toFixed(1)} px, above its ${card.estimate} px estimate`, card);
          check(card.estimate - rendered <= 24, `${where}: ${card.id} estimate ${card.estimate} px is more than 24 px above its ${rendered.toFixed(1)} px render`, card);
          worst = Math.max(worst, card.estimate - rendered);
        }
      }
      summary.push(`${where}: ${columns} columns, fit zoom ${m.zoom.toFixed(3)}${compact ? '' : `, estimate at most ${worst.toFixed(1)} px above render`}`);
    }

    // Reference: the same compact graph held to one server column, which is
    // the previous layout's compact geometry. Informational, not asserted.
    await setMode(page, true);
    const single = async (columns) => {
      const previous = await page.evaluate(async (max) => {
        const { LAYOUT } = await import('/src/lib/constants.ts');
        const { useStackStore } = await import('/src/stores/useStackStore.ts');
        const before = LAYOUT.SERVER_MAX_COLUMNS;
        LAYOUT.SERVER_MAX_COLUMNS = max;
        useStackStore.getState().resetLayout();
        return before;
      }, columns);
      await stableNodes(page);
      return { zoom: (await page.evaluate(measure)).zoom, previous };
    };
    const { zoom: reference, previous: maxColumns } = await single(1);
    const { zoom: restored } = await single(maxColumns);
    summary.push(`${size} servers, compact, one column: fit zoom ${reference.toFixed(3)} (grid is ${(restored / reference).toFixed(2)}x)`);
    await page.close();
  }

  assert.deepEqual(failures, []);
  console.log(`Stack layout browser acceptance passed at ${VIEWPORT.width}x${VIEWPORT.height}:\n  ${summary.join('\n  ')}${unknownEndpoints.size ? `\nUnlisted endpoints answered empty: ${[...unknownEndpoints].join(', ')}.` : ''}`);
} finally {
  await browser?.close();
  await vite.close();
}
