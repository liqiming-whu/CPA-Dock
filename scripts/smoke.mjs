// Use a disposable profile. Don't touch an existing CPA instance or print secrets.
import {
  readFileSync as read,
  existsSync as exists,
  mkdtempSync as tmp,
  mkdirSync,
  writeFileSync,
} from 'node:fs';
import { resolve, join } from 'node:path';
import assert from 'node:assert/strict';
import { spawn, spawnSync } from 'node:child_process';
import { createServer } from 'node:net';
import { setTimeout as sleep } from 'node:timers/promises';
import { createRequire } from 'node:module';
const exe = resolve(process.argv[2] || 'build/dock-smoke.exe'),
  staging = resolve('build');
mkdirSync(staging, { recursive: true });
const root = tmp(join(staging, 'smoke-')),
  session = join(root, 'session.url');
const args = ['--data', root, '--no-open'];
const options = { windowsHide: true, stdio: 'ignore' };
let app = spawn(exe, args, options),
  url,
  headers,
  browser;
const listen = (s) =>
  new Promise((ok, no) => s.listen(0, '127.0.0.1', () => ok(s.address().port)).once('error', no));
async function waitFor(fn, ms = 45000) {
  const start = Date.now();
  while (Date.now() - start < ms) {
    const v = await fn();
    if (v) return v;
    await sleep(200);
  }
  throw Error('timeout ' + String(fn).slice(0, 78));
}
async function action(action, data = {}) {
  const r = await fetch(url.origin + '/action', {
    method: 'POST',
    headers: { ...headers, Origin: url.origin, 'Content-Type': 'application/json' },
    body: JSON.stringify({ action, ...data }),
  });
  if (!r.ok) throw Error('action ' + action + ' HTTP ' + r.status);
  return r.json();
}
const status = async () => {
  const r = await fetch(url.origin + '/status', { headers });
  assert.equal(r.status, 200);
  return r.json();
};
const settled = () =>
  waitFor(async () => {
    const v = await status();
    if (!v.busy) return v;
  }, 100000);
async function ready() {
  await waitFor(() => exists(session) || app.exitCode !== null);
  assert.equal(app.exitCode, null);
  url = new URL(read(session, 'utf8'));
  headers = { 'X-Dock-Session': url.hash.slice(1) };
  const s = await settled();
  if (s.error) throw Error('startup: ' + s.error);
  assert(s.running);
  assert(s.port !== 8317);
  console.log('Ready', s.platform, s.port, s.core, s.panel);
  return s;
}
const stopApp = async () => {
  await action('quit');
  await waitFor(() => app.exitCode !== null, 16000);
  assert(!exists(session));
};
try {
  const s = await ready();
  const base = 'http://127.0.0.1:' + s.port;
  assert.equal((await fetch(url.origin + '/status')).status, 403);
  assert.equal(
    (
      await fetch(url.origin + '/action', {
        method: 'POST',
        headers: { ...headers, Origin: 'https://example.invalid', 'Content-Type': 'application/json' },
        body: '{"action":"stop"}',
      })
    ).status,
    403,
  );
  assert.equal((await fetch(base + '/healthz')).status, 200);
  const html = await (await fetch(base + '/management.html')).text();
  assert(html.includes('/oauth/siwc/bind') && html.includes('siwc_bind_supported'));
  const admin = await action('admin-key'),
    key = await action('api-key');
  assert(admin.length === 64 && key.startsWith('sk-dock-') && admin !== key);
  assert(!(JSON.stringify(s).includes(key) || JSON.stringify(s).includes(admin)));
  assert.equal((await fetch(base + '/v1/models')).status, 401);
  const models = await fetch(base + '/v1/models', { headers: { Authorization: 'Bearer ' + key } });
  assert.equal(models.status, 200);
  const who = await fetch(base + '/v8/management/credentials', {
    headers: { Authorization: 'Bearer ' + admin },
  });
  assert.equal(who.status, 200);
  console.log('Auth, isolation, dashboard, SIWC and models passed');
  if (process.argv.includes('--ui')) {
    const { chromium } = createRequire(import.meta.url)('playwright');
    browser = await chromium.launch({
      headless: true,
      executablePath: process.env.CHROME_PATH || 'C:/Program Files/Google/Chrome/Application/chrome.exe',
    });
    const context = await browser.newContext({locale:'zh-CN'});
    const p = await context.newPage(),
      errors = [];
    p.on('pageerror', (e) => errors.push(e.message));
    p.setDefaultTimeout(8500);
    await p.goto(url.href);
    await p.waitForFunction(() => document.body.classList.contains('running'));
    // Authenticate only to this fixture. Do not submit any external OAuth request.
    const panel = await p.context().newPage();
    await panel.route('**/*', r => new URL(r.request().url()).origin === base ? r.continue() : r.abort());
    await panel.goto(await p.locator('#panel').getAttribute('href'));
    await panel.locator('input[name="cpa-management-key"]').fill(admin);
    await panel.locator('button[type=submit]').click();
    await panel.waitForFunction(() => !location.hash.includes('login'), null, {timeout:12000});
    await panel.goto(await p.locator('#siwc').getAttribute('href'));
    await panel.waitForFunction(() => document.body.innerText.includes('SIWC'));
    await panel.getByText('绑定 SIWC', {exact:true}).first().click();
    await panel.waitForFunction(() => document.body.innerText.includes('暂无可绑定'));
    await panel.close();
    console.log('Verified empty local Codex account list in the SIWC binding dialog');
    await p.evaluate(() => document.fonts.ready);
    for (const [width, height] of [
      [1366, 900],
      [390, 845],
      [320, 710],
    ]) {
      await p.setViewportSize({ width, height });
      assert(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
      await p.screenshot({ path: 'build/dock-' + width + '.png', fullPage: true });
    }
    assert.equal(new URL(await p.getAttribute('#siwc', 'href')).hash, '#/oauth');
    await p.locator('#help').click();
    await p.locator('#confirm').click();
    await p.locator('#toggle').click();
    await p.waitForFunction(() => document.getElementById('state').textContent === '已停止');
    await p.locator('#toggle').click();
    await p.waitForFunction(() => document.getElementById('state').textContent === '运行中');
    assert.equal(errors.length, 0);
    await browser.close();
    browser = null;
    console.log('Browser: stop/start, dialogs, responsive layouts passed');
  }
  if (process.argv.includes('--check') || process.argv.includes('--upgrade')) {
    await action('check');
    const v = await settled();
    console.log('GitHub: ', v.latestCore, v.latestPanel, v.error);
    if (process.argv.includes('--upgrade')) {
      const component = process.argv.includes('--panel') ? 'panel' : 'core';
      assert(v[component === 'core' ? 'canCore' : 'canPanel'], 'test needs an older packaged version');
      await action(component);
      const after = await settled();
      assert(!after.error && after.running && after[component] !== v[component], after.error);
      console.log('Upgraded', component, after[component]);
      await action('rollback');
      const rolled = await settled();
      assert(rolled.running && rolled[component] === v[component] && !rolled.error);
      console.log('Rollback verified', rolled[component]);
    }
  }
  const duplicate = spawnSync(exe, args, { ...options, timeout: 5000 });
  assert.notEqual(duplicate.status, 0);
  assert(!duplicate.error);
  await action('restart');
  assert((await settled()).running);
  await action('stop');
  assert(!(await settled()).running);
  const other = createServer(),
    alt = await listen(other);
  try {
    await action('port', { port: alt });
    const bad = await settled();
    assert(bad.error && bad.port === s.port && other.listening);
  } finally {
    await new Promise((res) => other.close(res));
  }
  await action('port', { port: alt });
  const ported = await settled();
  assert.equal(ported.port, alt);
  await action('start');
  const restart = await settled();
  assert(restart.running && restart.port === alt);
  assert((await action('admin-key')) === admin && (await action('api-key')) === key);
  await action('restore');
  assert((await settled()).running);
  await stopApp();
  app = spawn(exe, args, options);
  const again = await ready();
  assert(again.port === alt && (await action('admin-key')) === admin && (await action('api-key')) === key);
  await stopApp();
  console.log('PASS duplicate process, port conflict, restart, restore, persistence, quit');
} finally {
  if (browser) await browser.close();
  if (url && app.exitCode === null) {
    try {
      await stopApp();
    } catch {
      app.kill();
    }
  }
}
