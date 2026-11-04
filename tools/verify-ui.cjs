// Browser regressions for the UI refinements. Start the desktop web dev server
// on port 1431; set SECURE_PLAYWRIGHT_MODULE if Playwright lives outside this repo.
const assert = require('node:assert/strict');
const path = require('node:path');
const { chromium } = require(process.env.SECURE_PLAYWRIGHT_MODULE || 'playwright');

function contrast(foreground, background) {
  const luminance = value => value.match(/[\d.]+/g).slice(0, 3).map(Number).map(v => v / 255)
    .map(v => v <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4)
    .reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
  const a = luminance(foreground), b = luminance(background);
  return (Math.max(a, b) + .05) / (Math.min(a, b) + .05);
}

(async () => {
  const browser = await chromium.launch({ channel: 'msedge', headless: true });
  try {
    const page = await browser.newPage({ viewport: { width: 1440, height: 960 }, colorScheme: 'dark' });
    const errors = [];
    page.on('pageerror', error => errors.push(error.message));
    await page.goto(process.env.SECURE_UI_URL || 'http://127.0.0.1:1431');
    const toast = page.getByRole('alert');
    await toast.waitFor();
    const toastBounds = await toast.boundingBox();
    assert.ok(Math.abs(toastBounds.x + toastBounds.width / 2 - 720) < 2, 'toast must be horizontally centered');
    assert.ok(toastBounds.y <= 20, 'toast must be at the top');
    await toast.hover();
    await page.waitForTimeout(4300);
    assert.equal(await toast.count(), 1, 'hover must pause dismissal beyond four seconds');
    await page.mouse.move(1000, 800);
    await toast.waitFor({ state: 'detached', timeout: 5000 });

    for (const theme of ['dark', 'light']) {
      await page.emulateMedia({ colorScheme: theme });
      const selected = page.getByRole('navigation', { name: 'Main navigation' }).getByRole('button', { name: 'Discuss', exact: true });
      await selected.hover();
      const colors = await selected.evaluate(el => ({ text: getComputedStyle(el).color, bg: getComputedStyle(el).backgroundColor }));
      assert.ok(contrast(colors.text, colors.bg) >= 4.5, `${theme}: selected rail hover contrast`);
      const secondary = page.getByRole('navigation', { name: 'Discuss navigation' }).getByRole('button', { name: 'Current discussion' });
      await secondary.hover();
      const secondaryColors = await secondary.evaluate(el => ({ text: getComputedStyle(el).color, bg: getComputedStyle(el).backgroundColor }));
      assert.ok(contrast(secondaryColors.text, secondaryColors.bg) >= 4.5, `${theme}: selected sidebar hover contrast`);
      console.log(`${theme}: rail/sidebar hover contrast >= 4.5:1`);
    }

    await page.emulateMedia({ colorScheme: 'dark' });
    await page.getByRole('navigation', { name: 'Main navigation' }).getByRole('button', { name: 'Agents', exact: true }).click();
    const action = page.getByRole('button', { name: 'New connection', exact: true });
    const actionBounds = await action.boundingBox();
    for (const theme of ['dark','light']) {
      await page.emulateMedia({ colorScheme:theme });
      await page.mouse.move(600,800);
      const before=await action.evaluate(el=>({color:getComputedStyle(el).color,background:getComputedStyle(el).backgroundColor,opacity:getComputedStyle(el).opacity}));
      await action.hover();
      const after=await action.evaluate(el=>({color:getComputedStyle(el).color,background:getComputedStyle(el).backgroundColor,opacity:getComputedStyle(el).opacity}));
      assert.deepEqual(after,before,`${theme}: primary hover must preserve colors and opacity`);
    }
    await page.emulateMedia({colorScheme:'dark'});
    const headingBounds = await page.locator('.page-heading').boundingBox();
    assert.ok(actionBounds.y >= headingBounds.y && actionBounds.y + actionBounds.height <= headingBounds.y + headingBounds.height, 'connection action belongs inside the heading');
    assert.ok(actionBounds.x > headingBounds.x + headingBounds.width / 2, 'desktop connection action aligns right');
    await page.getByRole('button', { name: 'Open help guide' }).click();
    await page.getByRole('complementary', { name: 'How to use Secure' }).waitFor();
    await page.screenshot({ path: path.join(__dirname, '../apps/desktop/validation/ui-refinements-desktop.png') });
    await page.keyboard.press('Escape');
    assert.equal(await page.getByRole('complementary', { name: 'How to use Secure' }).count(), 0);

    await page.setViewportSize({ width: 390, height: 844 });
    await page.getByRole('button', { name: 'Open help guide' }).click();
    const geometry = await page.evaluate(() => ({ width: innerWidth, scroll: document.documentElement.scrollWidth,
      guide: document.querySelector('.help-guide').getBoundingClientRect().toJSON(), toggle: document.querySelector('.guide-toggle').getBoundingClientRect().toJSON() }));
    assert.ok(geometry.scroll <= geometry.width, 'mobile must not overflow horizontally');
    assert.ok(geometry.toggle.x >= 0 && geometry.guide.right <= geometry.width, 'guide and arrow remain within mobile screen');
    await page.screenshot({ path: path.join(__dirname, '../apps/desktop/validation/ui-refinements-mobile.png') });
    assert.deepEqual(errors, [], 'browser must have no page script errors');
    console.log('Toast center/pause/resume, header action, guide/Escape and 390px layout passed.');
  } finally { await browser.close(); }
})().catch(error => { console.error(error); process.exitCode = 1; });
