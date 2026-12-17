// Renders the raster brand assets (icons and the social sharing image) from
// the SVG mark. Run with `npm run assets` after changing the logo; the
// generated PNG files in static/ are committed.
import { readFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { createRequire } from 'node:module';

// Playwright is resolved from the local or global installation.
const { chromium } = createRequire(import.meta.url)('playwright');

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const mark = readFileSync(resolve(root, 'static/favicon.svg'), 'utf8');
const font = (p) => pathToFileURL(resolve(root, 'node_modules', p)).href;

const browser = await chromium.launch();

async function icon(size, file, { pad = 0, bg = 'transparent' } = {}) {
	const page = await browser.newPage({ viewport: { width: size, height: size } });
	await page.setContent(
		`<style>html,body{margin:0;background:${bg}}div{width:${size}px;height:${size}px;box-sizing:border-box;padding:${pad}px}svg{display:block;width:100%;height:100%}</style><div>${mark}</div>`
	);
	await page.screenshot({ path: resolve(root, 'static', file), omitBackground: bg === 'transparent' });
	await page.close();
}

await icon(32, 'favicon-32.png');
await icon(180, 'apple-touch-icon.png', { pad: 14, bg: '#100f0d' });
await icon(192, 'icon-192.png', { pad: 20, bg: '#100f0d' });
await icon(512, 'icon-512.png', { pad: 56, bg: '#100f0d' });

const og = await browser.newPage({ viewport: { width: 1200, height: 630 } });
await og.setContent(`<!doctype html><style>
@font-face{font-family:N;src:url(${font('@fontsource-variable/newsreader/files/newsreader-latin-wght-normal.woff2')});font-weight:200 800}
@font-face{font-family:N;font-style:italic;src:url(${font('@fontsource-variable/newsreader/files/newsreader-latin-wght-italic.woff2')});font-weight:200 800}
@font-face{font-family:M;src:url(${font('@fontsource/ibm-plex-mono/files/ibm-plex-mono-latin-500-normal.woff2')})}
html,body{margin:0}
body{width:1200px;height:630px;background:#100f0d;color:#ece5d6;font-family:N,serif;display:flex;position:relative;overflow:hidden;
 background-image:radial-gradient(ellipse 70% 60% at 22% 0%,rgba(226,171,75,.16),transparent 70%)}
.l{padding:76px 0 0 84px;width:640px}
.brand{display:flex;align-items:center;gap:22px}
.brand svg{width:84px;height:84px}
.name{font-size:64px;font-weight:600;letter-spacing:-.02em}
.name i{color:#938b7a;font-weight:400}.name b{color:#e2ab4b;font-weight:600}
h1{font-size:62px;line-height:1.12;font-weight:600;margin:64px 0 0;letter-spacing:-.015em}
h1 span{color:#e2ab4b;font-style:italic}
.e{font-family:M,monospace;font-size:20px;letter-spacing:.2em;text-transform:uppercase;color:#938b7a;margin-top:46px}
.card{position:absolute;right:76px;top:92px;width:400px;height:446px;border:1px solid #454035;border-radius:22px;background:#181714;padding:34px;box-sizing:border-box;transform:rotate(2.2deg);box-shadow:0 40px 80px -30px #000}
.card .e{margin:0 0 22px;font-size:15px;color:#e2ab4b}
.f{border:1px solid #2e2b25;border-radius:12px;padding:16px 16px 18px;margin-bottom:14px;background:#100f0d}
.f.ok{border-color:#3f6347;background:linear-gradient(90deg,rgba(127,201,141,.14),transparent 60%),#100f0d}
.b{height:15px;border-radius:3px;background:#34312a;margin-top:9px}.b:first-child{margin-top:0}
.t{font-size:22px;line-height:1.35}.u{font-family:M;font-size:12px;letter-spacing:.14em;color:#7fc98d;margin-top:8px;text-transform:uppercase}
</style>
<div class="l"><div class="brand">${mark}<div class="name">What<i>The</i><b>Clue</b></div></div>
<h1>One mystery.<br>Every day.<br><span>Every guess counts.</span></h1>
<div class="e">The daily lateral-thinking mystery</div></div>
<div class="card"><div class="e">The hidden story</div>
<div class="f ok"><div class="t">The photograph showed more than he expected.</div><div class="u">Uncovered · guess 2</div></div>
<div class="f"><div class="b"></div><div class="b" style="width:94%"></div><div class="b" style="width:58%"></div></div>
<div class="f"><div class="b"></div><div class="b" style="width:94%"></div><div class="b" style="width:58%"></div></div>
</div>`);
await og.evaluate(() => document.fonts.ready);
await og.screenshot({ path: resolve(root, 'static/og-image.png') });
await browser.close();
console.log('assets written to static/');
