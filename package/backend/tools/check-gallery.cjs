// Run against the default 100k-file synthgallery fixture served by a Windows
// installation. Playwright and Chrome are only needed on the test machine.
const assert = require('node:assert/strict');
const { chromium } = require('playwright');

async function check(base) {
  const browser = await chromium.launch({ channel: 'chrome' });
  try {
    const page = await browser.newPage({ viewport: { width: 1500, height: 950 } });
    page.setDefaultTimeout(60000);
    const errors = [];
    const requests = [];
    page.on('pageerror', error => errors.push(error.message));
    page.on('request', request => requests.push(new URL(request.url()).pathname));
    page.on('response', response => {
      if (response.status() >= 400) errors.push(`${response.status()} ${response.url()}`);
    });

    const home = await page.request.get(new URL('/api/home', base).href);
    assert.equal(home.status(), 200, 'Expected an unlocked synthgallery instance');
    assert.equal((await home.json()).stats.fileCount, 100000);

    const group = '/api/groups/g_001';
    const started = performance.now();
    await page.goto(new URL('/#/group/g_001', base).href, { waitUntil: 'domcontentloaded' });
    await page.locator('main').getByText('Gallery g_001', { exact: true }).first().waitFor();
    await page.waitForFunction(() => Array.from(document.images).some(img =>
      img.src.includes('/media/') && img.complete && img.naturalWidth > 0));
    console.log('Group with decoded media (ms)', Math.round(performance.now() - started));
    const poll = await page.waitForResponse(response => {
      const url = new URL(response.url());
      return url.pathname === group + '/page' && url.searchParams.has('since');
    });
    const since = new URL(poll.url()).searchParams.get('since');
    assert.deepEqual(await poll.json(), { version: Number(since), unchanged: true });
    assert.ok(!requests.includes('/api/index/files'), 'Group load fetched the unopened index file list');

    for (const name of ['search', 'stats', 'index']) {
      const opened = performance.now();
      await page.getByRole('banner').locator(`[data-overlay="${name}"]`).click();
      const panel = page.getByRole('dialog').last();
      if (name === 'search') await panel.getByRole('textbox').first().fill('subject 19');
      await panel.getByText(/image_\d+/).first().waitFor();
      console.log(name + ' with file results (ms)', Math.round(performance.now() - opened));
      await page.keyboard.press('Escape');
      await panel.waitFor({ state: 'hidden' });
    }

    const entering = performance.now();
    await page.locator('main').getByRole('button', { name: /whiteboard|白板/i }).first().click();
    const board = page.locator('[data-board-phase="open"]');
    await board.waitFor();
    console.log('Board after entry animation (ms)', Math.round(performance.now() - entering));
    const field = board.locator('input[aria-keyshortcuts="Control+F"]');
    const lookup = page.waitForResponse(response => {
      const url = new URL(response.url());
      return url.pathname === group + '/find' && url.searchParams.get('q') === 'image_000001';
    });
    await field.fill('image_000001');
    assert.deepEqual((await (await lookup).json()).files.map(hit => hit.id), ['f_000001']);
    assert.deepEqual(errors, []);
  } finally {
    await browser.close();
  }
}

if (!process.argv[2]) throw new Error('Usage: node tools/check-gallery.cjs <Prism URL>');
check(process.argv[2]).catch(error => {
  console.error(error);
  process.exitCode = 1;
});
