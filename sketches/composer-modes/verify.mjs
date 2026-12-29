// Headless verification for the composer-modes mockup set.
// Run:  node /Users/caimlas/git/meept/sketches/composer-modes/verify.mjs
// Writes shots/*.png. Prints PASS / FAIL per assertion and exits non-zero on any failure.
import pw from '/Users/caimlas/node_modules/playwright/index.js';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const { chromium } = pw;
const HERE = path.dirname(fileURLToPath(import.meta.url));
const SHOTS = path.join(HERE, 'shots');
fs.mkdirSync(SHOTS, { recursive: true });

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok: !!ok, detail });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (detail ? '  [' + detail + ']' : ''));
}

const VARIANTS = [
  { file: '01-icon-rail.html', slug: 'icon-rail', cluster: '.rail', generic: true },
  { file: '02-micro-labels.html', slug: 'micro-labels', cluster: '.micro', generic: true },
  { file: '03-overflow-popover.html', slug: 'overflow-popover', cluster: '.menu-wrap', generic: false },
  { file: '04-inside-footer.html', slug: 'inside-footer', cluster: '.inbox-foot', generic: true },
];

// ---- 1. static: every inline script parses --------------------------------
for (const v of VARIANTS) {
  const src = fs.readFileSync(path.join(HERE, v.file), 'utf8');
  const blocks = [...src.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m => m[1]);
  const tmp = path.join(os.tmpdir(), 'composer-modes-' + v.slug + '.js');
  fs.writeFileSync(tmp, blocks.join('\n'));
  try {
    execFileSync('node', ['--check', tmp], { stdio: 'pipe' });
    check('node --check ' + v.file, true, blocks.length + ' script block(s)');
  } catch (e) {
    check('node --check ' + v.file, false, String(e.stderr || e).slice(0, 200));
  }
}

const browser = await chromium.launch({ channel: 'chrome', headless: true });
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });

async function open(v) {
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', e => errs.push('pageerror: ' + String(e)));
  page.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()); });
  await page.goto('file://' + path.join(HERE, v.file));
  await page.waitForTimeout(120);
  return { page, errs };
}

const tipState = (page) => page.evaluate(() => {
  const t = document.getElementById('tip');
  const cs = getComputedStyle(t);
  const r = t.getBoundingClientRect();
  return { on: t.classList.contains('on'), display: cs.display, text: t.textContent, w: r.width, h: r.height };
});

async function hoverTip(page, sel, label) {
  await page.hover(sel);
  await page.waitForTimeout(60);
  const s = await tipState(page);
  const overlap = await page.evaluate((s2) => {
    const t = document.getElementById('tip').getBoundingClientRect();
    const a = document.querySelector(s2).getBoundingClientRect();
    const ix = Math.max(0, Math.min(t.right, a.right) - Math.max(t.left, a.left));
    const iy = Math.max(0, Math.min(t.bottom, a.bottom) - Math.max(t.top, a.top));
    return ix * iy;
  }, sel);
  check(label + ' tooltip visible on hover', s.on && s.display === 'block' && s.w > 0 && s.text.length > 8,
    'display=' + s.display + ' w=' + Math.round(s.w) + ' text="' + s.text.slice(0, 46) + '..."');
  check(label + ' tooltip does not cover its anchor', overlap === 0, 'overlap=' + overlap);
  await page.mouse.move(2, 2);
  await page.waitForTimeout(40);
  const after = await tipState(page);
  check(label + ' tooltip hides on mouse-out', !after.on, 'display=' + after.display);
}

async function focusTipAndRing(page, sel, label) {
  await page.keyboard.press('Tab'); // keyboard modality so :focus-visible applies
  await page.evaluate((s) => { document.querySelector(s).focus(); }, sel);
  await page.waitForTimeout(50);
  const st = await page.evaluate((s) => {
    const el = document.querySelector(s);
    const cs = getComputedStyle(el);
    return {
      fv: el.matches(':focus-visible'),
      style: cs.outlineStyle, width: cs.outlineWidth, color: cs.outlineColor,
      tip: document.getElementById('tip').classList.contains('on'),
      tipText: document.getElementById('tip').textContent,
    };
  }, sel);
  check(label + ' focus ring visible on keyboard focus', st.fv && st.style === 'solid' && st.width === '2px',
    'focus-visible=' + st.fv + ' ' + st.style + ' ' + st.width + ' ' + st.color);
  check(label + ' tooltip visible on focus', st.tip && st.tipText.length > 8, 'text="' + st.tipText.slice(0, 40) + '..."');
}

const readout = (page) => page.locator('#ro').textContent();

for (const v of VARIANTS) {
  console.log('\n== ' + v.file);
  const { page, errs } = await open(v);

  // baseline shot (rest state)
  await page.screenshot({ path: path.join(SHOTS, v.slug + '.png'), fullPage: true });
  check(v.slug + ' rest screenshot written', fs.existsSync(path.join(SHOTS, v.slug + '.png')));

  // geometry assertions
  const geo = await page.evaluate(() => {
    const bands = document.querySelectorAll('.band');
    const b = bands[0];
    const send = b.querySelector('.send');
    const sr = send.getBoundingClientRect();
    const br = b.getBoundingClientRect();
    const bcs = getComputedStyle(b);
    return {
      bands: bands.length,
      bandW: Math.round(br.width),
      borderTop: bcs.borderTopWidth + ' ' + bcs.borderTopColor,
      bandBg: bcs.backgroundColor,
      sendW: Math.round(sr.width), sendH: Math.round(sr.height),
      sendBg: getComputedStyle(send).backgroundColor,
      overflow: document.documentElement.scrollWidth - window.innerWidth,
    };
  });
  check(v.slug + ' has two composer bands', geo.bands === 2, 'bands=' + geo.bands);
  check(v.slug + ' pane is 1100px wide', geo.bandW === 1100, 'w=' + geo.bandW);
  check(v.slug + ' 1px top border on the band', geo.borderTop.startsWith('1px'), geo.borderTop);
  check(v.slug + ' band background is #000', geo.bandBg === 'rgb(0, 0, 0)', geo.bandBg);
  check(v.slug + ' send button is 44x44', geo.sendW === 44 && geo.sendH === 44, geo.sendW + 'x' + geo.sendH);
  check(v.slug + ' send is #FF6600', geo.sendBg === 'rgb(255, 102, 0)', geo.sendBg);
  check(v.slug + ' no horizontal overflow', geo.overflow === 0, 'overflow=' + geo.overflow);

  // cluster footprint + entry heights
  const sizes = await page.evaluate((csel) => {
    const band = document.querySelectorAll('.band')[0];
    const c = band.querySelector(csel).getBoundingClientRect();
    const entries = [...document.querySelectorAll('.band .entry, .band .inbox')].map(e => Math.round(e.getBoundingClientRect().height));
    const taRows = [...document.querySelectorAll('.band textarea')].map(t => t.value.split('\n').length);
    return { cw: Math.round(c.width), ch: Math.round(c.height), entries, taRows };
  }, v.cluster);
  check(v.slug + ' empty entry box height', sizes.entries[0] >= 74 && sizes.entries[0] <= 112, 'h=' + sizes.entries[0]);
  check(v.slug + ' expanded entry box height > 280', sizes.entries[1] > 280, 'h=' + sizes.entries[1]);
  check(v.slug + ' expanded draft is 15 lines', sizes.taRows[1] === 15, 'lines=' + sizes.taRows[1]);
  console.log('  cluster: ' + sizes.cw + 'px wide, ' + sizes.ch + 'px tall beside the empty entry; entries ' + sizes.entries.join(' / '));

  // initial state
  let ro = await readout(page);
  check(v.slug + ' readout starts at rest', ro === 'steer off \u00b7 verbosity normal \u00b7 tts off', ro);

  if (v.generic) {
    // --- steer toggle in band 0, shared with band 1 ---
    const steer0 = '.band[data-inst="empty"] [data-ctl="steer"]';
    const steer1 = '.band[data-inst="tall"] [data-ctl="steer"]';
    await page.click(steer0);
    let on = await page.evaluate(([a, b]) => [document.querySelector(a).classList.contains('on'), document.querySelector(b).classList.contains('on')], [steer0, steer1]);
    ro = await readout(page);
    check(v.slug + ' steer click marks on in both bands', on[0] && on[1], 'band0=' + on[0] + ' band1=' + on[1] + ' readout="' + ro + '"');
    check(v.slug + ' readout shows steer on', ro.includes('steer on'), ro);
    await page.click(steer0);
    on = await page.evaluate((a) => document.querySelector(a).classList.contains('on'), steer0);
    check(v.slug + ' steer second click returns to rest', !on, 'on=' + on);

    // --- verbose cycle quiet -> normal -> verbose -> quiet ---
    const verb0 = '.band[data-inst="empty"] [data-ctl="verbose"]';
    const entryLeftBefore = await page.evaluate(() => Math.round(document.querySelector('.band[data-inst="empty"] .entry, .band[data-inst="empty"] .inbox').getBoundingClientRect().left));
    const seq = [];
    for (let i = 0; i < 3; i++) {
      await page.click(verb0);
      seq.push(await page.evaluate((a) => {
        const el = document.querySelector(a);
        return { on: el.classList.contains('on'), level: el.dataset.level, text: document.querySelector('.band[data-inst="empty"] [data-vtext]') ? document.querySelector('.band[data-inst="empty"] [data-vtext]').textContent : '' };
      }, verb0));
      seq[seq.length - 1].ro = await readout(page);
    }
    const entryLeftAfter = await page.evaluate(() => Math.round(document.querySelector('.band[data-inst="empty"] .entry, .band[data-inst="empty"] .inbox').getBoundingClientRect().left));
    check(v.slug + ' cycling verbosity never shifts the entry', entryLeftBefore === entryLeftAfter, 'entry left ' + entryLeftBefore + ' -> ' + entryLeftAfter);
    check(v.slug + ' verbose cycles normal -> verbose -> quiet -> normal',
      seq[0].level === 'verbose' && seq[0].on && seq[0].ro.includes('verbosity verbose') &&
      seq[1].level === 'quiet' && !seq[1].on && seq[1].ro.includes('verbosity quiet') &&
      seq[2].level === 'normal' && !seq[2].on && seq[2].ro.includes('verbosity normal'),
      seq.map(s => s.level + (s.on ? '+' : '-')).join(' -> '));
    if (seq[0].text) {
      check(v.slug + ' verbose label follows the level', seq[0].text === 'verbose:verbose' && seq[1].text === 'verbose:quiet' && seq[2].text === 'verbose:normal',
        seq.map(s => s.text).join(' / '));
    }

    // --- tts toggle ---
    const tts0 = '.band[data-inst="empty"] [data-ctl="tts"]';
    await page.click(tts0);
    on = await page.evaluate((a) => document.querySelector(a).classList.contains('on'), tts0);
    ro = await readout(page);
    check(v.slug + ' tts click marks on', on && ro.includes('tts on'), ro);
    await page.click(tts0);
    on = await page.evaluate((a) => document.querySelector(a).classList.contains('on'), tts0);
    check(v.slug + ' tts second click returns to rest', !on, 'on=' + on);

    // --- tooltips on all three controls (hover) ---
    await hoverTip(page, steer0, v.slug + ' steer');
    await hoverTip(page, verb0, v.slug + ' verbose');
    await hoverTip(page, tts0, v.slug + ' tts');

    // --- focus ring + focus tooltip ---
    await focusTipAndRing(page, steer0, v.slug + ' steer');
    await focusTipAndRing(page, verb0, v.slug + ' verbose');
    await focusTipAndRing(page, tts0, v.slug + ' tts');
    await page.mouse.move(2, 2);

    // --- harness preset: all on -> active shot ---
    await page.click('[data-preset="active"]');
    await page.waitForTimeout(60);
    ro = await readout(page);
    check(v.slug + ' harness preset sets all three on', ro === 'steer on \u00b7 verbosity verbose \u00b7 tts on', ro);
    const onCount = await page.evaluate(() => document.querySelectorAll('.band [data-ctl].on').length);
    check(v.slug + ' active state styled on every control in both bands', onCount === 6, 'on=' + onCount);
    await page.mouse.move(2, 2);
    await page.waitForTimeout(40);
    await page.screenshot({ path: path.join(SHOTS, v.slug + '-active.png'), fullPage: true });
    check(v.slug + ' active screenshot written', fs.existsSync(path.join(SHOTS, v.slug + '-active.png')));
    await page.click('[data-preset="rest"]');
    ro = await readout(page);
    check(v.slug + ' harness preset returns to rest', ro === 'steer off \u00b7 verbosity normal \u00b7 tts off', ro);
  } else {
    // ---- 03 overflow popover ----
    const trig0 = '.band[data-inst="empty"] [data-menu-trigger]';
    const trig1 = '.band[data-inst="tall"] [data-menu-trigger]';
    const menu0 = '#menu-empty';
    const hidden0 = await page.evaluate((s) => document.querySelector(s).hidden, menu0);
    check(v.slug + ' menu starts hidden', hidden0 === true, 'hidden=' + hidden0);

    await hoverTip(page, trig0, v.slug + ' trigger');

    // open from the tall band
    await page.click(trig1);
    await page.waitForTimeout(80);
    let m = await page.evaluate(() => {
      const menu = document.getElementById('menu-tall');
      const r = menu.getBoundingClientRect();
      const trig = document.querySelector('.band[data-inst="tall"] [data-menu-trigger]');
      return {
        hidden: menu.hidden, expanded: trig.getAttribute('aria-expanded'),
        left: Math.round(r.left), top: Math.round(r.top), right: Math.round(r.right), bottom: Math.round(r.bottom),
        inView: r.left >= 0 && r.top >= 0 && r.right <= window.innerWidth && r.bottom <= window.innerHeight,
        w: Math.round(r.width), h: Math.round(r.height),
        trigLeft: Math.round(trig.getBoundingClientRect().left),
      };
    });
    check(v.slug + ' trigger opens the popover', m.hidden === false && m.expanded === 'true', 'hidden=' + m.hidden + ' aria-expanded=' + m.expanded);
    check(v.slug + ' popover is fully inside the viewport', m.inView, 'rect ' + m.left + ',' + m.top + ' - ' + m.right + ',' + m.bottom + ' (' + m.w + 'x' + m.h + ')');
    check(v.slug + ' popover is left-aligned to its trigger', Math.abs(m.left - m.trigLeft) <= 1, 'menu.left=' + m.left + ' trig.left=' + m.trigLeft);

    // switch + segment inside the menu
    const swSteer = '#menu-tall [data-ctl="steer"]';
    await page.click(swSteer);
    let st = await page.evaluate((s) => {
      const el = document.querySelector(s);
      return { on: el.classList.contains('on'), checked: el.getAttribute('aria-checked') };
    }, swSteer);
    ro = await readout(page);
    check(v.slug + ' popover steer switch flips state', st.on && st.checked === 'true' && ro.includes('steer on'), 'aria-checked=' + st.checked + ' readout="' + ro + '"');
    const segVerbose = '#menu-tall [data-lvl="verbose"]';
    await page.click(segVerbose);
    st = await page.evaluate((s) => {
      const el = document.querySelector(s);
      return { on: el.classList.contains('on'), pressed: el.getAttribute('aria-pressed') };
    }, segVerbose);
    ro = await readout(page);
    check(v.slug + ' verbosity segment selects verbose', st.on && st.pressed === 'true' && ro.includes('verbosity verbose'), ro);
    await page.click('#menu-tall [data-lvl="quiet"]');
    ro = await readout(page);
    check(v.slug + ' verbosity segment selects quiet', ro.includes('verbosity quiet'), ro);
    const swTts = '#menu-tall [data-ctl="tts"]';
    await page.click(swTts);
    ro = await readout(page);
    check(v.slug + ' popover tts switch flips state', ro.includes('tts on'), ro);
    const armed = await page.evaluate((s) => document.querySelector(s).classList.contains('armed'), trig1);
    check(v.slug + ' trigger shows armed tint when any mode is on', armed, 'armed=' + armed);

    // tooltip on a switch inside the open menu
    await hoverTip(page, swSteer, v.slug + ' menu switch');
    await hoverTip(page, segVerbose, v.slug + ' menu segment');

    // menu stays open through in-menu clicks
    const stillOpen = await page.evaluate(() => !document.getElementById('menu-tall').hidden);
    check(v.slug + ' menu stays open through in-menu clicks', stillOpen, 'open=' + stillOpen);

    // active screenshot with the popover open
    await page.mouse.move(2, 2);
    await page.waitForTimeout(60);
    await page.screenshot({ path: path.join(SHOTS, v.slug + '-active.png'), fullPage: true });
    check(v.slug + ' active screenshot written (popover open)', fs.existsSync(path.join(SHOTS, v.slug + '-active.png')));

    // escape closes and returns focus
    await page.keyboard.press('Escape');
    await page.waitForTimeout(60);
    m = await page.evaluate((s) => {
      const trig = document.querySelector(s);
      return { hidden: document.getElementById('menu-tall').hidden, expanded: trig.getAttribute('aria-expanded'), focused: document.activeElement === trig };
    }, trig1);
    check(v.slug + ' escape closes the popover and refocuses the trigger', m.hidden === true && m.expanded === 'false' && m.focused, JSON.stringify(m));

    // open the tall-band menu, assert only one open, and screenshot rest + open
    await page.click('[data-preset="rest"]');
    await page.click(trig1);
    await page.waitForTimeout(60);
    const one = await page.evaluate(() => [...document.querySelectorAll('.menu')].filter(x => !x.hidden).length);
    check(v.slug + ' only one menu open at a time', one === 1, 'open=' + one);
    await page.mouse.move(2, 2);
    await page.waitForTimeout(40);
    await page.screenshot({ path: path.join(SHOTS, v.slug + '-open.png'), fullPage: true });
    check(v.slug + ' rest + popover-open screenshot written', fs.existsSync(path.join(SHOTS, v.slug + '-open.png')));

    // outside click closes
    await page.mouse.click(700, 14);
    await page.waitForTimeout(60);
    const closed = await page.evaluate(() => [...document.querySelectorAll('.menu')].every(x => x.hidden));
    check(v.slug + ' outside click closes the popover', closed, 'all closed=' + closed);

    // focus ring + tooltip on the trigger
    await focusTipAndRing(page, trig0, v.slug + ' trigger');
    await page.mouse.move(2, 2);

    // preset rest for determinism
    await page.click('[data-preset="rest"]');
    ro = await readout(page);
    check(v.slug + ' harness preset returns to rest', ro === 'steer off \u00b7 verbosity normal \u00b7 tts off', ro);
  }

  check(v.slug + ' zero page/console errors', errs.length === 0, errs.join(' | ').slice(0, 300));
  await page.close();
}

// ---- gallery --------------------------------------------------------------
console.log('\n== index.html');
{
  const page = await ctx.newPage();
  const errs = [];
  page.on('pageerror', e => errs.push('pageerror: ' + String(e)));
  page.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()); });
  await page.goto('file://' + path.join(HERE, 'index.html'));
  await page.waitForTimeout(200);
  const g = await page.evaluate(() => {
    const cards = [...document.querySelectorAll('.card')];
    const imgs = [...document.querySelectorAll('img')];
    return {
      cards: cards.length,
      hrefs: cards.map(c => c.getAttribute('href')),
      imgs: imgs.length,
      imgsOk: imgs.every(i => i.complete && i.naturalWidth > 0),
      rows: document.querySelectorAll('tbody tr').length,
      ranks: [...document.querySelectorAll('tbody tr')].map(tr => tr.lastElementChild.textContent.trim()),
      rankedOrder: [...document.querySelectorAll('.rank li b')].map(b => b.textContent.trim()),
      overflow: document.documentElement.scrollWidth - window.innerWidth,
    };
  });
  check('gallery has 4 cards', g.cards === 4, 'cards=' + g.cards);
  check('gallery cards link the four pages', g.hrefs.join(',') === VARIANTS.map(v => v.file).join(','), g.hrefs.join(', '));
  check('gallery images all load', g.imgs === 4 && g.imgsOk, 'imgs=' + g.imgs + ' ok=' + g.imgsOk);
  check('gallery comparison table has 4 rows', g.rows === 4, 'rows=' + g.rows);
  check('gallery rank column matches the ranked list', g.ranks.join(',') === '2,1,4,3' && g.rankedOrder.join(',') === '02 micro labels,01 icon rail,04 inside footer,03 overflow popover',
    'ranks=' + g.ranks.join(',') + ' ranked=' + g.rankedOrder.join(' > '));
  check('gallery no horizontal overflow', g.overflow === 0, 'overflow=' + g.overflow);
  check('gallery zero page/console errors', errs.length === 0, errs.join(' | ').slice(0, 300));
  await page.screenshot({ path: path.join(SHOTS, 'index.png'), fullPage: true });
  check('gallery screenshot written', fs.existsSync(path.join(SHOTS, 'index.png')));
  await page.close();
}

await browser.close();
const failed = results.filter(r => !r.ok);
console.log('\n' + (results.length - failed.length) + '/' + results.length + ' checks passed');
if (failed.length) {
  console.log('FAILED:');
  for (const f of failed) console.log(' - ' + f.name + (f.detail ? ' [' + f.detail + ']' : ''));
  process.exit(1);
}
