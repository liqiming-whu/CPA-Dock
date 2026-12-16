// End-to-end test against real upstream stable releases with an older isolated build.
import { createRequire } from 'node:module';
import { spawn } from 'node:child_process';
import { setTimeout as wait } from 'node:timers/promises';
import { existsSync, readFileSync, mkdtempSync } from 'node:fs';
import { join, resolve } from 'node:path';
import assert from 'node:assert/strict';
const { chromium } = createRequire(import.meta.url)('playwright');
const dir = mkdtempSync(resolve('build/e2e-')),
  session = join(dir, 'session.url');
const child = spawn(resolve(process.argv[2] || 'build/dock-old.exe'), ['--data', dir, '--no-open'], {
  windowsHide: true,
  stdio: 'ignore',
});
let browser, entry;
try {
  for (let n = 0; n < 100 && !existsSync(session); n++) await wait(100);
  entry = new URL(readFileSync(session, 'utf8'));
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
  });
  const context = await browser.newContext({ viewport: { width: 1090, height: 860 } });
  const page = await context.newPage(),
    errors = [];
  page.on('pageerror', (e) => errors.push(e.name));
  page.setDefaultTimeout(18000);
  await page.goto(entry.href);
  const ready = () =>
    page.waitForFunction(
      () =>
        document.querySelector('#state').textContent === '运行中' &&
        !document.body.classList.contains('busy'),
    );
  await ready();
  const click = (action) => page.locator('[data-action="' + action + '"]').click();
  assert(!page.url().includes('#'));
  assert.equal(await page.locator('#core-ver').innerText(), 'v8.1.27');
  await click('check');
  await page.waitForFunction(
    () => ['core', 'panel'].every((k) => !document.querySelector('[data-action="' + k + '"]').disabled),
    null,
    { timeout: 70000 },
  );
  await page.screenshot({ path: 'build/updates-ready.png', fullPage: true });
  for (const [kind, old, goal] of [
    ['core', 'v8.1.27', 'v8.1.28'],
    ['panel', 'v1.29.7', 'v1.29.8'],
  ]) {
    const previous = await page.locator('#' + kind + '-ver').innerText();
    assert(previous.startsWith(old) && previous.includes('→'));
    await click(kind);
    await page.locator('#cancel').click();
    assert.equal(previous, await page.locator('#' + kind + '-ver').innerText());
    await click(kind);
    await page.locator('#confirm').click();
    await page.waitForFunction(() => document.body.classList.contains('busy'));
    await page.waitForFunction(() => !document.body.classList.contains('busy'), null, { timeout: 270000 });
    if (await page.locator('body.error').count()) throw Error('update failed');
    await ready();
    const after = await page.locator('#' + kind + '-ver').innerText();
    assert(!after.startsWith(old) && after.startsWith(previous.split('→ ')[1]));
    console.log('UI updated', kind, old, after);
    await click('rollback');
    await page.locator('#confirm').click();
    await page.waitForFunction(
      ({ old, kind }) =>
        document.querySelector('#' + kind + '-ver').textContent.startsWith(old) &&
        !document.body.classList.contains('busy'),
      { old, kind },
      { timeout: 60000 },
    );
    await ready();
    console.log('UI reverted', kind, old);
  }
  const panelURL = new URL(await page.locator('#siwc').getAttribute('href'));
  const opened = page.waitForEvent('popup');
  await page.locator('#siwc').click();
  const app = await opened;
  await app.waitForLoadState('domcontentloaded');
  assert.equal(new URL(app.url()).origin, panelURL.origin);
  await app.close();
  await click('quit');
  await page.locator('#confirm').click();
  for (let n = 0; n < 80 && child.exitCode === null; n++) await wait(150);
  assert.equal(child.exitCode, 0);
  assert.equal(errors.length, 0);
  console.log('UI launch, update, cancel, rollback, panel link, quit PASS');
} finally {
  if (browser) await browser.close();
  if (child.exitCode === null) {
    if (entry)
      await fetch(entry.origin + '/action', {
        method: 'POST',
        headers: {
          'Content-Type': 'application/json',
          Origin: entry.origin,
          'X-Dock-Session': entry.hash.slice(1),
        },
        body: '{"action":"quit"}',
      }).catch(() => {});
    await wait(1500);
    if (child.exitCode === null) child.kill();
  }
}
