// Capture actual UI states at 3x so camera moves never upscale the source.
const { chromium } = await import(process.env.PLAYWRIGHT_MODULE || 'playwright')
const [, , url, out] = process.argv
const browser = await chromium.launch()
try {
  const page = await browser.newPage({
    viewport: { width: 1440, height: 840 },
    colorScheme: 'dark',
    deviceScaleFactor: 3,
  })
  await page.goto(url + '/stack')
  const text = (name) => page.getByText(name, { exact: true }).filter({ visible: true }).first()
  const expand = page.getByRole('button', { name: 'Expand github tools' })
  const shot = async (name, target) => {
    await target.waitFor({ state: 'visible', timeout: 8000 })
    await page.evaluate(() => document.fonts.ready)
    await page.waitForTimeout(950) // let the graph settle after auto-fit
    console.log(name, await target.boundingBox())
    await page.screenshot({ path: `${out}/${name}.png`, animations: 'disabled' })
  }
  for (const client of ['Claude Code', 'Grok Build', 'Antigravity', 'OpenCode', 'Gateway Active']) {
    await text(client).waitFor({ state: 'visible', timeout: 8000 })
  }
  await shot('stack', expand)
  await expand.click()
  const tool = text('create_pull_request')
  await shot('expanded', tool)
  if (process.env.GRIDCTL_HERO) {
    // Center GitHub's tool column alongside the other cards using canvas controls.
    const github = await text('github').boundingBox()
    const monday = await text('monday').boundingBox()
    const gap = monday.y - github.y
    for (const [name, shift] of [
      ['github', -gap],
      ['monday', -gap],
      ['github', 2 * gap],
    ]) {
      const box = await text(name).boundingBox()
      await page.mouse.move(box.x + 4, box.y + 6)
      await page.mouse.down()
      await page.mouse.move(box.x + 4, box.y + 6 + shift, { steps: 12 })
      await page.mouse.up()
      await page.waitForTimeout(400)
    }
    await page.mouse.click(410, 260)
    await page.getByRole('button', { name: 'Fit view' }).click()
    await page.waitForTimeout(700)
    await page.mouse.move(720, 468)
    await page.mouse.wheel(0, -180)
    await page.waitForTimeout(450)
    await page.mouse.move(400, 405)
    await page.mouse.down()
    await page.mouse.move(400, 315, { steps: 12 })
    await page.mouse.up()
    await page.mouse.move(0, 0)
    await shot('hero', tool)
  } else {
    await tool.click()
    await shot('details', text('github__create_pull_request'))
  }
} finally {
  await browser.close()
}
