// Headless verification for the revised icon-rail layout spec page.
// Run:  node /Users/caimlas/git/meept/sketches/composer-modes/verify-spec.mjs
// Writes shots/icon-rail-2-spec-{rest,active,tall}.png. Prints PASS / FAIL per check.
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
const FILE = '01-icon-rail-2-spec.html';

const results = [];
function check(name, ok, detail) {
  results.push({ name, ok: !!ok, detail });
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (detail ? '  [' + detail + ']' : ''));
}

// ---- 1. static: every inline script parses --------------------------------
{
  const src = fs.readFileSync(path.join(HERE, FILE), 'utf8');
  const blocks = [...src.matchAll(/<script>([\s\S]*?)<\/script>/g)].map(m => m[1]);
  const tmp = path.join(os.tmpdir(), 'composer-modes-icon-rail-2-spec.js');
  fs.writeFileSync(tmp, blocks.join('\n'));
  try {
    execFileSync('node', ['--check', tmp], { stdio: 'pipe' });
    check('node --check ' + FILE, true, blocks.length + ' script block(s)');
  } catch (e) {
    check('node --check ' + FILE, false, String(e.stderr || e).slice(0, 200));
  }
}

const browser = await chromium.launch({ channel: 'chrome', headless: true });
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
const errs = [];
page.on('pageerror', e => errs.push('pageerror: ' + String(e)));
page.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()); });
await page.goto('file://' + path.join(HERE, FILE));
await page.waitForTimeout(150);
await page.mouse.move(2, 2);

const readout = () => page.locator('#ro').textContent();
const tipState = () => page.evaluate(() => {
  const t = document.getElementById('tip');
  const cs = getComputedStyle(t);
  const r = t.getBoundingClientRect();
  return { on: t.classList.contains('on'), display: cs.display, text: t.textContent, w: r.width, h: r.height };
});
const overlapWith = (sel) => page.evaluate((s) => {
  const t = document.getElementById('tip').getBoundingClientRect();
  const a = document.querySelector(s).getBoundingClientRect();
  const ix = Math.max(0, Math.min(t.right, a.right) - Math.max(t.left, a.left));
  const iy = Math.max(0, Math.min(t.bottom, a.bottom) - Math.max(t.top, a.top));
  return ix * iy;
}, sel);

// ---- 2. geometry ---------------------------------------------------------
const geo = await page.evaluate(() => {
  const bands = [...document.querySelectorAll('.band')];
  const b = bands[0];
  const bandRects = bands.map(x => { const r = x.getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height), inst: x.dataset.inst, hidden: x.hidden }; });
  const bcs = getComputedStyle(b);
  const rail = b.querySelector('.rail').getBoundingClientRect();
  const ibs = [...b.querySelectorAll('.ib')].map(x => x.getBoundingClientRect());
  const svg = b.querySelector('.ib svg').getBoundingClientRect();
  const entry = b.querySelector('.entry');
  const er = entry.getBoundingClientRect();
  const ecs = getComputedStyle(entry);
  const ta = b.querySelector('.ta');
  const tcs = getComputedStyle(ta);
  const mic = b.querySelector('.mic').getBoundingClientRect();
  const send = b.querySelector('.send').getBoundingClientRect();
  const entries = bands.map(x => Math.round(x.querySelector('.entry').getBoundingClientRect().height));
  const entryWidths = bands.map(x => Math.round(x.querySelector('.entry').getBoundingClientRect().width));
  const lineCounts = bands.map(x => x.querySelector('.ta').value.split('\n').length);
  const carets = bands.map(x => { const c = x.querySelector('.caret'); if (!c) return null; const r = c.getBoundingClientRect(); const e = x.querySelector('.entry').getBoundingClientRect(); return { w: Math.round(r.width), h: Math.round(r.height), rightOfEntryTop: Math.round(e.top - r.bottom), leftDelta: Math.round(r.left - e.left) }; });
  const sbars = bands.map(x => { const s = x.querySelector('.sbar'); const cs = getComputedStyle(s); const r = s.getBoundingClientRect(); return { display: cs.display, w: Math.round(r.width) }; });
  return {
    count: bands.length,
    bandW: bandRects[0].w, bandH: bandRects.map(x => x.h),
    borderTop: bcs.borderTopWidth + ' ' + bcs.borderTopColor,
    bandBg: bcs.backgroundColor,
    railW: Math.round(rail.width), railH: Math.round(rail.height),
    ibW: Math.round(ibs[0].width), ibH: Math.round(ibs[0].height),
    ibGap1: Math.round(ibs[1].top - ibs[0].bottom),
    ibGap2: Math.round(ibs[2].top - ibs[1].bottom),
    iconW: Math.round(svg.width), iconH: Math.round(svg.height),
    gapRailEntry: Math.round(er.left - rail.right),
    entryW: Math.round(er.width), entryH: Math.round(er.height),
    entryBorder: ecs.borderTopWidth, entryBg: ecs.backgroundColor, entryShadow: ecs.boxShadow, entryRadius: ecs.borderTopLeftRadius,
    taFont: tcs.fontSize + '/' + tcs.lineHeight, taColor: tcs.color, taPad: tcs.paddingTop + ' ' + tcs.paddingRight,
    micW: Math.round(mic.width), micH: Math.round(mic.height),
    sendW: Math.round(send.width), sendH: Math.round(send.height), sendBg: getComputedStyle(b.querySelector('.send')).backgroundColor,
    gapEntryMic: Math.round(mic.left - er.right), gapMicSend: Math.round(send.left - mic.right),
    entries, entryWidths, lineCounts, carets, sbars,
    overflow: document.documentElement.scrollWidth - window.innerWidth,
  };
});
check('three bands present', geo.count === 3, 'bands=' + geo.count);
check('pane is 1100px wide', geo.bandW === 1100, 'w=' + geo.bandW);
check('1px top border on the band', geo.borderTop.startsWith('1px'), geo.borderTop);
check('band background is #000', geo.bandBg === 'rgb(0, 0, 0)', geo.bandBg);
check('no horizontal overflow', geo.overflow === 0, 'overflow=' + geo.overflow);
check('rail column is 30px wide', geo.railW === 30, 'w=' + geo.railW);
check('hit boxes are 30x30', geo.ibW === 30 && geo.ibH === 30, geo.ibW + 'x' + geo.ibH);
check('4px gaps between hit boxes', geo.ibGap1 === 4 && geo.ibGap2 === 4, geo.ibGap1 + ' / ' + geo.ibGap2);
check('rail column is 98px tall (3x30 + 2x4)', geo.railH === 98, 'h=' + geo.railH);
check('icons are 15x15', geo.iconW === 15 && geo.iconH === 15, geo.iconW + 'x' + geo.iconH);
check('8px gap between rail and entry', geo.gapRailEntry === 8, 'gap=' + geo.gapRailEntry);
check('entry is 926px wide with the mic', geo.entryW === 926, 'w=' + geo.entryW);
check('entry width same in all three bands', geo.entryWidths.every(w => w === 926), geo.entryWidths.join(','));
check('entry has no border at rest', geo.entryBorder === '0px', geo.entryBorder);
check('entry fill is #000', geo.entryBg === 'rgb(0, 0, 0)', geo.entryBg);
check('entry has no shadow at rest', geo.entryShadow === 'none', geo.entryShadow);
check('entry radius is 0', geo.entryRadius === '0px', geo.entryRadius);
check('entry type is 13px/16.33px', geo.taFont === '13px/16.33px', geo.taFont);
check('entry text is #00FFAA', geo.taColor === 'rgb(0, 255, 170)', geo.taColor);
check('entry padding is 10px 8px', geo.taPad === '10px 8px', geo.taPad);
check('3-line entry is 69px', geo.entries[0] === 69, 'h=' + geo.entries[0]);
check('expanded 16-line entry is 281px', geo.entries[1] === 281, 'h=' + geo.entries[1]);
check('capped entry is 151px (8 lines)', geo.entries[2] === 151, 'h=' + geo.entries[2]);
check('tall and capped drafts are 16 lines', geo.lineCounts[1] === 16 && geo.lineCounts[2] === 16, geo.lineCounts.join(' / '));
check('caret is 44x44 and sits directly above the entry left edge', geo.carets[1].w === 44 && geo.carets[1].h === 44 && geo.carets[1].rightOfEntryTop === 0 && geo.carets[1].leftDelta === 0,
  'tall caret ' + geo.carets[1].w + 'x' + geo.carets[1].h + ' gap=' + geo.carets[1].rightOfEntryTop + ' leftDelta=' + geo.carets[1].leftDelta);
check('capped band also has the 44x44 caret', geo.carets[2] && geo.carets[2].w === 44 && geo.carets[2].h === 44, JSON.stringify(geo.carets[2]));
check('3-line band has no caret', geo.carets[0] === null, 'caret=' + geo.carets[0]);
check('scrollbar thumb only in the capped band', geo.sbars[0].display === 'none' && geo.sbars[1].display === 'none' && geo.sbars[2].display === 'block' && geo.sbars[2].w === 4,
  geo.sbars.map(s => s.display + ':' + s.w).join(' '));
check('mic is 44x44 with an 8px gap to the entry', geo.micW === 44 && geo.micH === 44 && geo.gapEntryMic === 8, geo.micW + 'x' + geo.micH + ' gap=' + geo.gapEntryMic);
check('send is 44x44 with an 8px gap to the mic', geo.sendW === 44 && geo.sendH === 44 && geo.gapMicSend === 8, geo.sendW + 'x' + geo.sendH + ' gap=' + geo.gapMicSend);
check('send is #FF6600', geo.sendBg === 'rgb(255, 102, 0)', geo.sendBg);
console.log('  measured: band 1100 wide; heights ' + geo.bandH.join(' / ') + '; entries ' + geo.entries.join(' / ') + '; rail ' + geo.railW + 'x' + geo.railH + '; entry ' + geo.entryW);

// caret direction and caption text
const caretDir = await page.evaluate(() => [...document.querySelectorAll('.band')].map(b => {
  const c = b.querySelector('.caret');
  if (!c) return null;
  const up = getComputedStyle(c.querySelector('.up')).display;
  const dn = getComputedStyle(c.querySelector('.down')).display;
  return { up, down: dn, expanded: c.getAttribute('aria-expanded'), tip: c.dataset.tip, label: c.getAttribute('aria-label') };
}));
check('tall band caret points down (collapse)', caretDir[1].down === 'block' && caretDir[1].up === 'none' && caretDir[1].expanded === 'true', JSON.stringify(caretDir[1]));
check('capped band caret points up (expand)', caretDir[2].up === 'block' && caretDir[2].down === 'none' && caretDir[2].expanded === 'false', JSON.stringify(caretDir[2]));

// ---- 3. rest screenshot --------------------------------------------------
await page.screenshot({ path: path.join(SHOTS, 'icon-rail-2-spec-rest.png'), fullPage: true });
check('rest screenshot written', fs.existsSync(path.join(SHOTS, 'icon-rail-2-spec-rest.png')));

// ---- 4. entry focus border ------------------------------------------------
await page.keyboard.press('Tab');
await page.evaluate(() => document.querySelector('.band[data-inst="short"] .ta').focus());
await page.waitForTimeout(40);
const focusShadow = await page.evaluate(() => getComputedStyle(document.querySelector('.band[data-inst="short"] .entry')).boxShadow);
check('1px #FF6600 focus border shows on the focused entry', focusShadow.includes('rgb(255, 102, 0)') && focusShadow.includes('1px'), focusShadow);
await page.evaluate(() => document.querySelector('.band[data-inst="short"] .ta').blur());
await page.waitForTimeout(40);
const blurShadow = await page.evaluate(() => getComputedStyle(document.querySelector('.band[data-inst="short"] .entry')).boxShadow);
check('focus border disappears on blur', blurShadow === 'none', blurShadow);

// ---- 5. initial state ----------------------------------------------------
let ro = await readout();
check('readout starts at rest', ro === 'steer off \u00b7 verbosity normal \u00b7 tts off', ro);
const initLevel = await page.evaluate(() => {
  const el = document.querySelector('.band[data-inst="short"] [data-ctl="verbose"]');
  const bars = ['bar1', 'bar2', 'bar3'].map(c => getComputedStyle(el.querySelector('.' + c)).opacity);
  const others = [...document.querySelectorAll('[data-ctl]')].map(x => x.classList.contains('on'));
  return { level: el.dataset.level, bars, onCount: others.filter(Boolean).length };
});
check('verbosity defaults to normal with 2 bars lit', initLevel.level === 'normal' && initLevel.bars.join(',') === '1,1,0.22', JSON.stringify(initLevel));

// ---- 6. toggles ----------------------------------------------------------
const sel = (inst, ctl) => `.band[data-inst="${inst}"] [data-ctl="${ctl}"]`;
await page.click(sel('short', 'steer'));
let st = await page.evaluate(() => ({
  on: [...document.querySelectorAll('[data-ctl="steer"]')].map(x => x.classList.contains('on')),
  cue: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"]'), '::before').width,
  cueContent: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"]'), '::before').content,
  pressed: document.querySelector('.band[data-inst="short"] [data-ctl="steer"]').getAttribute('aria-pressed'),
  fill: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"]')).backgroundColor,
  ring: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"]')).boxShadow,
  glyphFill: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"] .gl-steer path')).fill,
}));
ro = await readout();
check('steer click marks on in all three bands', st.on.every(Boolean), st.on.join(','));
check('steer readout says on', ro.includes('steer on'), ro);
check('steer on state has tint + inset ring', st.fill === 'rgba(255, 102, 0, 0.14)' && st.ring.includes('inset') && st.ring.includes('rgba(255, 102, 0, 0.55)'), st.fill + ' | ' + st.ring);
check('steer on state has a shape cue (3px left bar) and a solid bolt', st.cue === '3px' && st.cueContent !== 'none' && st.glyphFill === 'rgb(255, 102, 0)', st.cue + ' fill=' + st.glyphFill);
check('steer aria-pressed true', st.pressed === 'true', st.pressed);
await page.click(sel('short', 'steer'));
st = await page.evaluate(() => ({
  on: [...document.querySelectorAll('[data-ctl="steer"]')].every(x => !x.classList.contains('on')),
  cue: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"]'), '::before').content,
  glyphFill: getComputedStyle(document.querySelector('.band[data-inst="short"] [data-ctl="steer"] .gl-steer path')).fill,
}));
check('steer second click returns to rest', st.on && st.cue === 'none' && st.glyphFill === 'none', JSON.stringify(st));

// verbosity cycle quiet <- normal -> verbose
const seq = [];
for (let i = 0; i < 3; i++) {
  await page.click(sel('tall', 'verbose'));
  seq.push(await page.evaluate(() => {
    const el = document.querySelector('.band[data-inst="tall"] [data-ctl="verbose"]');
    const bars = ['bar1', 'bar2', 'bar3'].map(c => getComputedStyle(el.querySelector('.' + c)).opacity);
    return { level: el.dataset.level, on: el.classList.contains('on'), bars, label: el.getAttribute('aria-label'), tip: el.dataset.tip, ro: document.getElementById('ro').textContent };
  }));
}
check('verbosity cycles normal -> verbose -> quiet -> normal',
  seq[0].level === 'verbose' && seq[1].level === 'quiet' && seq[2].level === 'normal', seq.map(s => s.level).join(' -> '));
check('verbose lights 3 bars, quiet 1, normal 2',
  seq[0].bars.join(',') === '1,1,1' && seq[1].bars.join(',') === '1,0.22,0.22' && seq[2].bars.join(',') === '1,1,0.22',
  seq.map(s => s.bars.join('/')).join(' | '));
check('verbose is styled on only at the verbose level', seq[0].on === true && seq[1].on === false && seq[2].on === false, seq.map(s => s.on).join(','));
check('verbosity tooltip states the current level at each step',
  seq[0].tip === 'reply verbosity: quiet / normal / verbose - click to cycle (ctrl+v) - current: verbose' &&
  seq[1].tip === 'reply verbosity: quiet / normal / verbose - click to cycle (ctrl+v) - current: quiet' &&
  seq[2].tip === 'reply verbosity: quiet / normal / verbose - click to cycle (ctrl+v) - current: normal',
  seq.map(s => s.tip.slice(-14)).join(' | '));

await page.click(sel('short', 'tts'));
st = await page.evaluate(() => {
  const el = document.querySelector('.band[data-inst="short"] [data-ctl="tts"]');
  const cs = getComputedStyle(el);
  return { on: [...document.querySelectorAll('[data-ctl="tts"]')].every(x => x.classList.contains('on')), color: cs.color, fill: cs.backgroundColor, ring: cs.boxShadow, cue: getComputedStyle(el, '::before').width, ro: document.getElementById('ro').textContent };
});
check('tts click marks on in all bands with the secondary accent', st.on && st.color === 'rgb(0, 255, 170)', st.color);
check('tts on state has tint, ring and the 3px left bar', st.fill === 'rgba(0, 255, 170, 0.14)' && st.ring.includes('inset') && st.cue === '3px', st.fill + ' ' + st.cue);
check('tts readout says on', st.ro.includes('tts on'), st.ro);
await page.click(sel('short', 'tts'));
check('tts second click returns to rest', await page.evaluate(() => [...document.querySelectorAll('[data-ctl="tts"]')].every(x => !x.classList.contains('on'))));

// ---- 7. tooltips ---------------------------------------------------------
const TIP = {
  steer: 'steer mode: inject the next message into the running turn (ctrl+s)',
  verbose: 'reply verbosity: quiet / normal / verbose - click to cycle (ctrl+v) - current: normal',
  tts: 'read aloud: speak assistant replies (ctrl+t)',
};
for (const ctl of ['steer', 'verbose', 'tts']) {
  const s = sel('short', ctl);
  await page.hover(s);
  await page.waitForTimeout(60);
  const t = await tipState();
  const ov = await overlapWith(s);
  check('hover tooltip on ' + ctl + ' has the exact string', t.on && t.display === 'block' && t.text === TIP[ctl], 'text="' + t.text + '"');
  check('hover tooltip on ' + ctl + ' does not cover the button', ov === 0, 'overlap=' + ov);
  const gap = await page.evaluate((ss) => {
    const tr = document.getElementById('tip').getBoundingClientRect();
    const ar = document.querySelector(ss).getBoundingClientRect();
    return { rightGap: Math.round(tr.left - ar.right), fits: tr.right <= window.innerWidth && tr.left >= 0 };
  }, s);
  check('hover tooltip on ' + ctl + ' sits next to the button', gap.rightGap === 8 && gap.fits, 'gap=' + gap.rightGap + ' fits=' + gap.fits);
  await page.mouse.move(2, 2);
  await page.waitForTimeout(40);
  check('hover tooltip on ' + ctl + ' hides on mouse-out', !(await tipState()).on);
}

for (const ctl of ['steer', 'verbose', 'tts']) {
  const s = sel('tall', ctl);
  await page.keyboard.press('Tab');
  await page.evaluate((ss) => document.querySelector(ss).focus(), s);
  await page.waitForTimeout(50);
  const st2 = await page.evaluate((ss) => {
    const el = document.querySelector(ss);
    const cs = getComputedStyle(el);
    return { fv: el.matches(':focus-visible'), style: cs.outlineStyle, width: cs.outlineWidth, color: cs.outlineColor, tip: document.getElementById('tip').classList.contains('on'), tipText: document.getElementById('tip').textContent };
  }, s);
  check('keyboard focus on ' + ctl + ' shows the 2px #FF6600 ring', st2.fv && st2.style === 'solid' && st2.width === '2px' && st2.color === 'rgb(255, 102, 0)', st2.style + ' ' + st2.width + ' ' + st2.color);
  check('keyboard focus on ' + ctl + ' shows the tooltip', st2.tip && st2.tipText === TIP[ctl], 'text="' + st2.tipText + '"');
}
await page.evaluate(() => document.activeElement.blur());
await page.mouse.move(2, 2);

// tooltips on the other controls
for (const [s, want] of [
  ['.band[data-inst="tall"] .caret', 'collapse message entry'],
  ['.band[data-inst="capped"] .caret', 'expand message entry'],
  ['.band[data-inst="short"] .mic', 'start dictation'],
  ['.band[data-inst="short"] .send', 'send'],
]) {
  await page.hover(s);
  await page.waitForTimeout(50);
  const t = await tipState();
  check('tooltip "' + want + '" shows on hover', t.on && t.text === want, 'text="' + t.text + '"');
  await page.mouse.move(2, 2);
  await page.waitForTimeout(30);
}

// ---- 8. caret toggles the tall band between expanded and capped ----------
await page.click('.band[data-inst="tall"] .caret');
await page.waitForTimeout(50);
let m = await page.evaluate(() => {
  const b = document.querySelector('.band[data-inst="tall"]');
  const c = b.querySelector('.caret');
  const s = b.querySelector('.sbar');
  return { mode: b.dataset.mode, h: Math.round(b.querySelector('.entry').getBoundingClientRect().height), rows: b.querySelector('.ta').getAttribute('rows'), sbar: getComputedStyle(s).display, up: getComputedStyle(c.querySelector('.up')).display, down: getComputedStyle(c.querySelector('.down')).display, expanded: c.getAttribute('aria-expanded'), tip: c.dataset.tip };
});
check('tall caret click caps the entry at 8 lines (151px) with scrollbar and caret-up',
  m.mode === 'capped' && m.h === 151 && m.rows === '8' && m.sbar === 'block' && m.up === 'block' && m.down === 'none' && m.expanded === 'false' && m.tip === 'expand message entry', JSON.stringify(m));
await page.click('.band[data-inst="tall"] .caret');
await page.waitForTimeout(50);
m = await page.evaluate(() => {
  const b = document.querySelector('.band[data-inst="tall"]');
  const c = b.querySelector('.caret');
  return { mode: b.dataset.mode, h: Math.round(b.querySelector('.entry').getBoundingClientRect().height), sbar: getComputedStyle(b.querySelector('.sbar')).display, down: getComputedStyle(c.querySelector('.down')).display, tip: c.dataset.tip };
});
check('tall caret second click expands back to 16 lines (281px)', m.mode === 'expanded' && m.h === 281 && m.sbar === 'none' && m.down === 'block' && m.tip === 'collapse message entry', JSON.stringify(m));

// ---- 9. harness: presets and the height toggle ---------------------------
await page.click('[data-preset="active"]');
await page.waitForTimeout(60);
ro = await readout();
check('harness preset sets all three on', ro === 'steer on \u00b7 verbosity verbose \u00b7 tts on', ro);
const onCount = await page.evaluate(() => document.querySelectorAll('.band [data-ctl].on').length);
check('active state styled on all 9 controls (3 bands x 3)', onCount === 9, 'on=' + onCount);
await page.mouse.move(2, 2);
await page.waitForTimeout(40);
await page.screenshot({ path: path.join(SHOTS, 'icon-rail-2-spec-active.png'), fullPage: true });
check('active screenshot written', fs.existsSync(path.join(SHOTS, 'icon-rail-2-spec-active.png')));

await page.click('[data-preset="rest"]');
ro = await readout();
check('harness preset returns to rest', ro === 'steer off \u00b7 verbosity normal \u00b7 tts off', ro);

await page.click('[data-height]');
await page.waitForTimeout(50);
let hv = await page.evaluate(() => ({
  h: document.body.dataset.hstate,
  visible: [...document.querySelectorAll('.band')].filter(b => !b.hidden).map(b => b.dataset.inst),
  label: document.getElementById('hbtn').textContent,
  heights: [...document.querySelectorAll('.band')].filter(b => !b.hidden).map(b => Math.round(b.querySelector('.entry').getBoundingClientRect().height)),
}));
check('height toggle -> 3 lines shows only the short band', hv.h === '3' && hv.visible.join(',') === 'short' && hv.label === 'entry height: 3 lines', JSON.stringify(hv));
await page.click('[data-height]');
await page.waitForTimeout(50);
hv = await page.evaluate(() => ({
  h: document.body.dataset.hstate,
  visible: [...document.querySelectorAll('.band')].filter(b => !b.hidden).map(b => b.dataset.inst),
  label: document.getElementById('hbtn').textContent,
  heights: [...document.querySelectorAll('.band')].filter(b => !b.hidden).map(b => Math.round(b.querySelector('.entry').getBoundingClientRect().height)),
}));
check('height toggle -> 16 lines shows the tall and capped bands', hv.h === '16' && hv.visible.join(',') === 'tall,capped' && hv.heights.join(',') === '281,151' && hv.label === 'entry height: 16 lines', JSON.stringify(hv));
await page.mouse.move(2, 2);
await page.waitForTimeout(40);
await page.screenshot({ path: path.join(SHOTS, 'icon-rail-2-spec-tall.png'), fullPage: true });
check('tall screenshot written', fs.existsSync(path.join(SHOTS, 'icon-rail-2-spec-tall.png')));
await page.click('[data-height]');
await page.waitForTimeout(50);
hv = await page.evaluate(() => ({
  h: document.body.dataset.hstate,
  visible: [...document.querySelectorAll('.band')].filter(b => !b.hidden).map(b => b.dataset.inst),
  label: document.getElementById('hbtn').textContent,
}));
check('height toggle -> both restores all three bands', hv.h === 'both' && hv.visible.join(',') === 'short,tall,capped' && hv.label === 'entry height: both', JSON.stringify(hv));

check('zero page/console errors', errs.length === 0, errs.join(' | ').slice(0, 300));

await browser.close();
const failed = results.filter(r => !r.ok);
console.log('\n' + (results.length - failed.length) + '/' + results.length + ' checks passed');
if (failed.length) {
  console.log('FAILED:');
  for (const f of failed) console.log(' - ' + f.name + (f.detail ? ' [' + f.detail + ']' : ''));
  process.exit(1);
}
