// Render lossless keyframes, not a compressed recording of a terminal emulator.
import { readFileSync, mkdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'

const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || 'playwright')
const [, , dir, ...only] = process.argv
const source = (name) => JSON.parse(readFileSync(join(dir, name + '.json')))
const asset = (file) => pathToFileURL('web/src/assets/' + file).href
const browser = await chromium.launch()
const page = await browser.newPage({ viewport: { width: 1440, height: 760 } })
const html = join(dir, 'frame.html')
writeFileSync(
  html,
  `<!doctype html><meta charset="utf-8"><style>
@font-face{font-family:Outfit;src:url('${asset('fonts/outfit-latin-wght-normal.woff2')}')}
@font-face{font-family:Plex;src:url('${asset('fonts/ibm-plex-mono-latin-500-normal.woff2')}')}
*{box-sizing:border-box}
body{margin:0;background:#0a0b0e;color:#f4f4f6;font:500 30px Outfit}
header,footer{display:flex;align-items:center;height:94px;padding:0 54px;background:#111216}
header{border-bottom:1px solid #303036;gap:28px}
header img{width:180px;margin-left:-10px}
header span{padding-left:30px;border-left:1px solid #414148}
header small{font:20px Plex;letter-spacing:2px;color:#a5a6b1;margin-left:auto}
main{height:576px;padding:40px 54px;overflow:hidden}
pre{font:30px/1.38 Plex;margin:0;color:#c6c9d3;white-space:pre}
.cmd{color:#f7f7fa;margin-bottom:8px}
.cmd:not(:first-child){margin-top:24px}
.cmd:before{content:'❯';color:#ffb133;display:inline-block;width:40px;font:700 27px sans-serif}
.cmd.typing:after{content:'';background:#ffb133;display:inline-block;width:15px;height:31px;vertical-align:-4px}
.good{color:#62e1b3}.bad{color:#ff8585}.accent{color:#ffb748}.muted{color:#a2a6b4}.value{color:#bdaaff}
.row{padding-left:40px}.key{color:#8acfff}
footer{height:90px;border-top:1px solid #303036;gap:28px;font-size:31px}
footer b{font-weight:550;color:#ffb748}
footer span{font:23px Plex;color:#ffb748}
footer i{margin-left:auto;display:flex;gap:10px}
footer em{width:50px;height:6px;background:#35363d;border-radius:3px}
footer em.on{background:#ee9e26}
canvas{display:none}.ui canvas{display:block}.ui header,.ui main{display:none}
</style><header><img src="${asset('brand/logo.svg')}"><span></span><small>CLI EXCERPTS</small></header>
<main><pre></pre></main><canvas width="1440" height="840"></canvas>
<footer><span></span><div></div><i></i></footer>`,
)
await page.goto(pathToFileURL(html).href)
await page.evaluate(async () => {
  await Promise.all([document.fonts.load('30px Plex'), document.fonts.load('500 30px Outfit')])
  await document.fonts.ready
})

let frames, folder, steps, lines, beat, caption
const row = (text, color = '') => ({ text, color })
const rows = (text, color) => text.split('\n').map((line) => row(line.trimEnd(), color))
const first = (s, n = 1) => s.split('\n').slice(0, n).join('\n')
const reset = () => {
  lines = []
}
async function begin(name, title, count) {
  folder = join(dir, name)
  mkdirSync(folder, { recursive: true })
  frames = []
  steps = count
  reset()
  await page.locator('header span').evaluate((e, t) => (e.textContent = t), title)
}
async function frame(ms, camera = null) {
  await page.evaluate(
    ({ lines, beat, caption, steps, camera }) => {
      document.querySelector('footer span').textContent = String(beat).padStart(2, '0')
      document.querySelector('footer div').innerHTML = caption
      document.querySelector('footer i').innerHTML = Array.from(
        { length: steps },
        (_, i) => `<em class="${i < beat ? 'on' : ''}"></em>`,
      ).join('')
      if (document.querySelector('footer').scrollWidth > 1440) throw Error(caption)
      if (camera) {
        const { x, y, z, image, pointer } = camera
        const ctx = document.querySelector('canvas').getContext('2d')
        ctx.imageSmoothingQuality = 'high'
        if (x < 0 || y < 0 || x + 1440 / z > 1440 || y + 840 / z > 840) {
          throw Error(`Camera outside ${image}: ${x}, ${y} at ${z}x`)
        }
        ctx.drawImage(window[image], x * 3, y * 3, 4320 / z, 2520 / z, 0, 0, 1440, 840)
        if (pointer) {
          ctx.save()
          ctx.translate((pointer[0] - x) * z, (pointer[1] - y) * z)
          ctx.fillStyle = '#fbb4432e'
          ctx.strokeStyle = '#fbb443'
          ctx.lineWidth = 3
          ctx.beginPath()
          ctx.arc(0, 0, pointer[2], 0, 2 * Math.PI)
          ctx.fill()
          ctx.stroke()
          ctx.restore()
        }
        return
      }
      const pre = document.querySelector('pre')
      pre.replaceChildren()
      for (const { text, color } of lines) {
        const line = document.createElement('div')
        line.className = color.startsWith('cmd') ? color : 'row ' + color
        line.textContent = text || ' '
        pre.append(line)
        if (line.scrollWidth > line.clientWidth + 1) throw Error('Too wide: ' + text)
      }
      if (pre.offsetHeight > 507) throw Error('Too tall: ' + pre.offsetHeight + ' ' + pre.innerText)
    },
    { lines, beat, caption, steps, camera },
  )
  const file = `${frames.length}.png`
  await page.screenshot({ path: join(folder, file) })
  frames.push({ file, ms, beat, caption })
}
function finish() {
  writeFileSync(join(folder, 'marks.json'), JSON.stringify(frames))
  console.log(folder, frames.length, frames.reduce((sum, f) => sum + f.ms, 0) / 1000, 'seconds')
}
async function type(step, label, cmd, output, hold, fresh = false) {
  if (fresh) reset()
  beat = step
  caption = label
  const stride = cmd.length > 42 ? 3 : 2
  lines.push(row('', 'cmd typing'))
  // A full opening command also serves as the still preview in non-animating clients.
  const opening = frames.length === 0
  for (let n = opening ? cmd.length : stride; n < cmd.length; n += stride) {
    lines.at(-1).text = cmd.slice(0, n)
    await frame(80)
  }
  lines.at(-1).text = cmd
  await frame(opening ? 1350 : 370)
  lines.at(-1).color = 'cmd'
  lines.push(...output)
  await frame(hold)
}
async function quick() {
  const q = source('quick')
  await begin('quick-start', 'Quick Start', 4)
  await type(
    1,
    'Start in an <b>empty directory</b>.',
    'gridctl init',
    [
      row(first(q.init).split('INFO ')[1], 'good'),
      ...rows(q.init.split('\n').slice(2, 6).join('\n'), 'muted'),
    ],
    2100,
  )
  await type(
    2,
    'Start the gateway and its <b>local MCP server</b>.',
    q.apply[0],
    rows(first(q.apply[1], 2), 'good'),
    2400,
  )
  lines = lines.slice(-3)
  await type(
    3,
    'Check that the <b>everything</b> server is healthy.',
    'gridctl status',
    [row('MCP SERVERS', 'accent'), ...rows(q.status.split('MCP SERVERS\n')[1])],
    2500,
  )
  await type(
    4,
    'Call <b>echo</b> through the gateway.',
    `gridctl call everything__echo '{"message":"hello from gridctl"}'`,
    [row(q.echo, 'good')],
    3900,
  )
  finish()
}
async function policy() {
  const q = source('quick')
  await begin('tool-policy', 'Runtime policy', 4)
  await type(
    1,
    'The stack allows calls by default and blocks <b>get-sum</b>.',
    'tail -5 stack.yaml',
    rows(q.policy).map((r, i) => row(r.text, i > 2 ? 'accent' : 'key')),
    3000,
  )
  await type(
    2,
    'Search still lists <b>both tools</b>.',
    'gridctl tools search everything',
    [
      row(first(q.search), 'muted'),
      ...q.search
        .split('\n')
        .slice(1)
        .map((s) => row('  ' + s.trim().split(' ')[0], 'value')),
    ],
    2700,
  )
  lines = lines.slice(-4)
  await type(
    3,
    'The gateway lets <b>echo</b> through.',
    `gridctl call everything__echo '{"message":"hello"}'`,
    [row(q.allowed, 'good')],
    2150,
  )
  await type(
    4,
    'The same gateway refuses <b>get-sum</b> at call time.',
    `gridctl call everything__get-sum '{"a":2,"b":3}'`,
    [row(q.denied, 'bad')],
    4200,
  )
  finish()
}
async function pins() {
  const p = source('pins')
  const table = (s) => [
    row(first(s).split('LAST')[0].trimEnd(), 'muted'),
    row(s.split('\n')[1].split(/  \d{4}-/)[0], s.includes('drift') ? 'accent' : 'good'),
  ]
  await begin('schema-review', 'Schema pinning', 5)
  await type(
    1,
    'Gridctl pins <b>one tool</b> on first contact.',
    'gridctl pins list',
    table(p.initial),
    2200,
  )
  await type(
    2,
    'After a server update, Gridctl detects <b>schema drift</b>.',
    'gridctl pins list',
    table(p.held),
    2500,
  )
  await type(
    3,
    'In <b>block</b> mode, even the original tool is held.',
    'gridctl call inventory__list_sites',
    [row(p.blocked.split(';')[0], 'bad')],
    3000,
  )
  await type(
    4,
    'Review the new <b>list_devices</b> definition.',
    'gridctl pins diff inventory',
    rows(first(p.diff, 5)).map((r, i) => row(r.text, i === 1 ? 'good' : i ? 'muted' : 'accent')),
    3600,
    true,
  )
  await type(
    5,
    'Use the diff’s <b>live_server_hash</b> as <b>$reviewed</b>.',
    'gridctl pins approve inventory --expect "$reviewed"',
    [row(first(p.approve), 'good')],
    2800,
  )
  lines = lines.slice(-2)
  await type(
    5,
    'The gateway now returns the <b>device list</b>.',
    'gridctl call inventory__list_devices',
    [row(p.result, 'good')],
    3400,
  )
  finish()
}
async function pack() {
  const p = source('pack')
  await begin('change-review', 'Portable packs', 4)
  await type(
    1,
    'Review the <b>skill, agent, and rule</b> in one pack.',
    'cat ../change-review/gridctl-pack.yaml',
    rows(p.manifest).map((r, i) => row(r.text, i >= 3 && i <= 5 ? 'accent' : 'muted')),
    3150,
  )
  await type(
    2,
    'Import the reviewed <b>Git tag</b> on a teammate’s machine.',
    'gridctl pack add ../change-review --ref v1',
    [row(p.add.split('\n').at(-2).split(' (')[0], 'good'), row(p.add.split('\n').at(-1), 'muted')],
    2450,
  )
  const applied = p.apply.split('\n')
  await type(
    3,
    'Check client differences: OpenCode drops the <b>tools</b> field.',
    'gridctl pack apply change-review',
    [
      ...rows(applied.slice(0, 8).join('\n')),
      row('agent neteng-reviewer: lossy opencode render:', 'accent'),
      row('  ' + applied[9].split('render: ')[1], 'accent'),
      row(applied.at(-1), 'good'),
    ],
    4800,
    true,
  )
  await type(
    4,
    'Verify the tracked files are <b>in sync</b>.',
    'gridctl pack status change-review --plain',
    rows(p.status).map((r, i) => row(r.text, i ? 'good' : 'muted')),
    3700,
    true,
  )
  finish()
}

try {
  for (const [id, render] of Object.entries({ quick, policy, pins, pack, dashboard })) {
    if (!only.length || only.includes(id)) await render()
  }
} finally {
  await browser.close()
}

async function dashboard() {
  const { tools } = source('catalog')
  const github = tools.filter((t) => t.name.startsWith('github__')).length
  await begin('dashboard', 'Stack', 4)
  await page.setViewportSize({ width: 1440, height: 930 })
  await page.evaluate(async () => {
    document.body.className = 'ui'
    for (const key of ['stack', 'expanded', 'details']) {
      window[key] = new Image()
      window[key].src = key + '.png'
      await window[key].decode()
    }
  })
  let camera = { x: 0, y: 0, z: 1, image: 'stack' }
  async function move(step, label, next, ms, count = 14) {
    beat = step
    caption = label
    const start = camera
    for (let i = 1; i <= count; i++) {
      const f = (1 - Math.cos((i * Math.PI) / count)) / 2
      const lerp = (k) => start[k] + (next[k] - start[k]) * f
      camera = { x: lerp('x'), y: lerp('y'), z: lerp('z'), image: start.image }
      await frame(i === count ? ms : 60, camera)
    }
  }
  async function click(x, y, image, ms, crop) {
    for (const radius of [24, 19, 13, 24]) await frame(90, { ...camera, pointer: [x, y, radius] })
    camera = { ...crop, image }
    await frame(ms, camera)
  }
  beat = 1
  caption = 'One stack connects <b>four clients</b> to four MCP servers.'
  await frame(2100, camera)
  beat = 2
  caption = 'Follow the client connections to the <b>gateway</b>.'
  camera = { x: 87, y: 221, z: 1.72, image: 'stack' }
  await frame(2100, camera)
  await move(
    3,
    `Expand <b>GitHub</b> to explore its ${github} tools.`,
    { x: 673, y: 238, z: 1.88 },
    950,
    19,
  )
  await click(1251, 313, 'expanded', 2200, { x: 505, y: 188, z: 1.6 })
  await move(
    4,
    'Select <b>create_pull_request</b> to see its full gateway name.',
    { x: 787, y: 284, z: 2.52 },
    900,
    14,
  )
  await click(1200, 451, 'details', 2550, { x: 960, y: 333, z: 3 })
  finish()
}
