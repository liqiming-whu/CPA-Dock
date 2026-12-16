// Optional: refresh packaged app icons with Chromium after editing web/mark.svg.
import fs from 'node:fs';
import { createRequire } from 'node:module';
const { chromium } = createRequire(import.meta.url)('playwright');
const browser = await chromium.launch({
  headless: true,
  executablePath: process.env.CHROME_PATH || undefined,
});
const icon = fs.readFileSync('web/mark.svg', 'utf8'),
  images = new Map();
try {
  const p = await browser.newPage();
  await p.setContent('<style>*{padding:0;margin:0}svg{display:block;width:100%;height:100%}</style>' + icon);
  for (const n of [16, 32, 48, 64, 128, 256, 512, 1024]) {
    await p.setViewportSize({ width: n, height: n });
    images.set(n, await p.screenshot({ type: 'png', omitBackground: true }));
  }
} finally {
  await browser.close();
}
const win = [16, 32, 48, 64, 128, 256],
  ico = Buffer.alloc(6 + 16 * win.length);
ico.writeUInt16LE(1, 2);
ico.writeUInt16LE(win.length, 4);
let at = ico.length;
for (const [i, n] of win.entries()) {
  const off = 6 + i * 16;
  ico[off] = ico[off + 1] = n % 256;
  ico.writeUInt16LE(1, off + 4);
  ico.writeUInt16LE(32, off + 6);
  ico.writeUInt32LE(images.get(n).length, off + 8);
  ico.writeUInt32LE(at, off + 12);
  at += images.get(n).length;
}
fs.mkdirSync('packaging', { recursive: true });
fs.writeFileSync('packaging/app.ico', Buffer.concat([ico, ...win.map((n) => images.get(n))]));
function chunk(name, content) {
  const header = Buffer.alloc(8);
  header.write(name);
  header.writeUInt32BE(8 + content.length, 4);
  return Buffer.concat([header, content]);
}
const codes = { 16: 'icp4', 32: 'icp5', 64: 'icp6', 128: 'ic07', 256: 'ic08', 512: 'ic09', 1024: 'ic10' };
fs.writeFileSync(
  'packaging/app.icns',
  chunk('icns', Buffer.concat(Object.entries(codes).map(([n, name]) => chunk(name, images.get(Number(n)))))),
);
