#!/usr/bin/env node
// Headless verification for sketches/theme-configurator/index.html
// Run: node sketches/theme-configurator/verify.mjs
// Uses the Playwright module at /Users/caimlas/node_modules/playwright with
// channel 'chrome' per the meept gui mockup conventions.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';
import pw from '/Users/caimlas/node_modules/playwright/index.js';

const { chromium } = pw;
const HERE = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(HERE, '..', '..');
const HTML = path.join(HERE, 'index.html');
const SHOTS = path.join(HERE, 'shots');
fs.mkdirSync(SHOTS, { recursive: true });

const results = [];
const failures = [];
function check(name, cond, detail) {
  const ok = !!cond;
  results.push({ name, ok, detail: detail === undefined ? '' : String(detail) });
  if (!ok) failures.push(name + (detail !== undefined ? ' :: ' + detail : ''));
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (detail !== undefined ? '  [' + detail + ']' : ''));
}

// ---- 1. static checks: node --check the inline script, offline, no em-dashes
const html = fs.readFileSync(HTML, 'utf8');
const scripts = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)].map((m) => m[1]);
check('single inline script block', scripts.length === 1, 'blocks=' + scripts.length);
const inlineFile = path.join(os.tmpdir(), 'theme-configurator-inline.js');
fs.writeFileSync(inlineFile, scripts[0], 'utf8');
try {
  execFileSync('node', ['--check', inlineFile], { stdio: 'pipe' });
  check('node --check inline script', true, inlineFile);
} catch (e) {
  check('node --check inline script', false, String(e.stderr || e));
}
const external = [...html.matchAll(/(?:src|href)\s*=\s*["'](https?:)?\/\/[^"']+/g)];
check('no external src/href (offline, no cdn)', external.length === 0, 'matches=' + external.length);
check('no em-dash in html', !html.includes('\u2014'), 'em-dash=' + (html.includes('\u2014') ? 'yes' : 'no'));

// strip // comments string-aware so exported json5 can be parsed like the loaders do
function stripLineComments(src) {
  let out = '';
  let inString = false;
  let escaped = false;
  for (let i = 0; i < src.length; i++) {
    const ch = src[i];
    if (inString) {
      out += ch;
      if (escaped) escaped = false;
      else if (ch === '\\') escaped = true;
      else if (ch === '"') inString = false;
      continue;
    }
    if (ch === '"') { inString = true; out += ch; continue; }
    if (ch === '/' && src[i + 1] === '/') {
      const nl = src.indexOf('\n', i);
      if (nl === -1) break;
      i = nl;
      continue;
    }
    out += ch;
  }
  return out;
}
function parseExport(text) {
  return JSON.parse(stripLineComments(text));
}

// ---- 2. browser run
const browser = await chromium.launch({ channel: 'chrome', headless: true });
const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
const errs = [];
const externalRequests = [];
page.on('pageerror', (e) => errs.push('pageerror: ' + String(e)));
page.on('console', (m) => { if (m.type() === 'error') errs.push('console: ' + m.text()); });
page.on('request', (r) => { if (!r.url().startsWith('file://') && !r.url().startsWith('blob:')) externalRequests.push(r.url()); });

const URL = 'file://' + HTML;
await page.goto(URL);
await page.waitForTimeout(200);

const meta = await page.evaluate(() => ({
  roles: window.__paletteCfg.ROLES,
  textRoles: window.__paletteCfg.TEXT_ROLES,
  builtin: window.__paletteCfg.BUILTIN,
}));
const ROLES = meta.roles;
const BUILTIN = meta.builtin;

const roleRow = (role) => '.role[data-role="' + role + '"]';
const hexOf = (role) => page.inputValue(roleRow(role) + ' .hex');
const allHexes = () => page.evaluate(() =>
  Object.fromEntries([...document.querySelectorAll('.role')].map((r) => [r.dataset.role, r.querySelector('.hex').value])));
const exportText = () => page.inputValue('#exportBox');
const setHex = async (role, hex) => {
  await page.fill(roleRow(role) + ' .hex', hex);
  await page.dispatchEvent(roleRow(role) + ' .hex', 'input');
};
const badgeState = (role) => page.evaluate((role) => {
  const row = document.querySelector('.role[data-role="' + role + '"]');
  return [...row.querySelectorAll('.badge')].map((b) => ({ bed: b.dataset.bed, cls: b.className, text: b.textContent }));
}, role);

// A. initial state
const opts = await page.evaluate(() => [...document.querySelectorAll('#baseSel option')].map((o) => o.value));
check('base dropdown lists all built-ins in file order', JSON.stringify(opts) === JSON.stringify(Object.keys(BUILTIN)), opts.length + ' options');
check('default base is meept', (await page.inputValue('#baseSel')) === 'meept');
check('default name is meept', (await page.inputValue('#nameInput')) === 'meept');
check('19 role rows rendered', (await page.locator('.role').count()) === 19);
check('8 text-carrying roles carry 3 badges each (24 badges)', (await page.locator('.badge').count()) === 24, 'badges=' + (await page.locator('.badge').count()));
const initHexes = await allHexes();
check('all 19 hex fields seeded from meept', ROLES.every((r) => initHexes[r] === BUILTIN.meept[r]));
let exp = parseExport(await exportText());
check('initial export has exactly one variant key (meept)', JSON.stringify(Object.keys(exp)) === JSON.stringify(['meept']), Object.keys(exp).join(','));
check('initial export role keys exact and ordered', JSON.stringify(Object.keys(exp.meept)) === JSON.stringify(ROLES));
check('initial export values equal meept tokens', ROLES.every((r) => exp.meept[r] === BUILTIN.meept[r]));
check('initial changed count is zero', (await page.textContent('#changedCount')) === '0 of 19 roles changed vs meept', await page.textContent('#changedCount'));
check('preview --primary starts #FF6600', (await page.evaluate(() => document.querySelector('#shell').style.getPropertyValue('--primary'))) === '#FF6600');
const overflow0 = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
check('no horizontal overflow (initial)', overflow0 === 0, 'delta=' + overflow0);

// B. edit a hex field -> swatch, preview, export, changed count all update
await setHex('primary', '#11AA22');
const swatchBg = await page.evaluate(() => getComputedStyle(document.querySelector('.role[data-role="primary"] .sw')).backgroundColor);
check('swatch repaints after hex edit', swatchBg === 'rgb(17, 170, 34)', swatchBg);
check('preview --primary updates after hex edit', (await page.evaluate(() => document.querySelector('#shell').style.getPropertyValue('--primary'))) === '#11AA22');
check('native colour picker syncs to edited hex', (await page.inputValue(roleRow('primary') + ' .pick')) === '#11aa22');
check('export JSON updates primary', parseExport(await exportText()).meept.primary === '#11AA22');
check('changed count reads 1 of 19', (await page.textContent('#changedCount')) === '1 of 19 roles changed vs meept', await page.textContent('#changedCount'));
check('edited row marked dirty', await page.evaluate(() => document.querySelector('.role[data-role="primary"]').classList.contains('dirty')));
const primaryBadges = await badgeState('primary');
check('primary badges recomputed (3)', primaryBadges.length === 3, primaryBadges.map((b) => b.bed + ':' + b.text + ':' + b.cls).join(' '));
check('primary badge classes match live ratio', await page.evaluate(() => {
  const cfg = window.__paletteCfg;
  const fg = cfg.state.tokens.primary;
  return [...document.querySelectorAll('.role[data-role="primary"] .badge')].every((b) => {
    const r = cfg.contrastRatio(fg, cfg.state.tokens[b.dataset.bed]);
    const v = r >= 4.5 ? 'pass' : r >= 3.0 ? 'part' : 'fail';
    return b.className === 'badge ' + v && b.textContent === ({ background: 'bg', surface: 'sf', surfaceAlt: 'alt' })[b.dataset.bed] + ' ' + r.toFixed(2);
  });
}));

// B2. native colour input drives hex field and tokens
await page.evaluate(() => {
  const p = document.querySelector('.role[data-role="primary"] .pick');
  p.value = '#0000ff';
  p.dispatchEvent(new Event('input', { bubbles: true }));
});
check('colour picker input updates hex field', (await hexOf('primary')) === '#0000FF', await hexOf('primary'));
check('colour picker input updates export', parseExport(await exportText()).meept.primary === '#0000FF');
await setHex('primary', '#ff6600'); // back to base, lowercase typed -> normalised
check('lowercase typed hex normalises to uppercase token', parseExport(await exportText()).meept.primary === '#FF6600');
check('changed count back to zero after revert', (await page.textContent('#changedCount')) === '0 of 19 roles changed vs meept');

// C. base variant switch repopulates all 19 fields
await page.selectOption('#baseSel', 'nord');
await page.waitForTimeout(50);
const nordHexes = await allHexes();
const mismatched = ROLES.filter((r) => nordHexes[r] !== BUILTIN.nord[r]);
check('switch base to nord repopulates all 19 fields', mismatched.length === 0, 'mismatched=' + mismatched.join(','));
check('switch base resets name field to nord', (await page.inputValue('#nameInput')) === 'nord');
check('switch base repaints preview --bg to #2E3440', (await page.evaluate(() => document.querySelector('#shell').style.getPropertyValue('--bg'))) === '#2E3440');
check('switch base repaints preview --muted to #B3BDC9', (await page.evaluate(() => document.querySelector('#shell').style.getPropertyValue('--muted'))) === '#B3BDC9');
exp = parseExport(await exportText());
check('switch base export key is nord with 19 roles', JSON.stringify(Object.keys(exp)) === JSON.stringify(['nord']) && ROLES.every((r) => exp.nord[r] === BUILTIN.nord[r]));
check('switch base changed count reads 0 vs nord', (await page.textContent('#changedCount')) === '0 of 19 roles changed vs nord', await page.textContent('#changedCount'));

// D. contrast badges: amber baseline exists on nord info, badge flips on low value
const infoBadges = await badgeState('info');
check('nord info carries amber (3.0-4.5) badges on surface and surfaceAlt',
  infoBadges.find((b) => b.bed === 'surface').cls === 'badge part' && infoBadges.find((b) => b.bed === 'surfaceAlt').cls === 'badge part' &&
  infoBadges.find((b) => b.bed === 'background').cls === 'badge pass',
  infoBadges.map((b) => b.bed + ':' + b.text + ':' + b.cls.replace('badge ', '')).join(' '));
const beforeFlip = await badgeState('primary');
check('nord primary badges start green', beforeFlip.every((b) => b.cls === 'badge pass'), beforeFlip.map((b) => b.text + ':' + b.cls).join(' '));
await setHex('primary', '#111111');
const lowFlip = await badgeState('primary');
check('low primary (#111111) flips all 3 badges to red', lowFlip.every((b) => b.cls === 'badge fail'), lowFlip.map((b) => b.text + ':' + b.cls.replace('badge ', '')).join(' '));
await setHex('primary', '#FFFFFF');
const highFlip = await badgeState('primary');
check('high primary (#FFFFFF) flips all 3 badges back to green', highFlip.every((b) => b.cls === 'badge pass'), highFlip.map((b) => b.text + ':' + b.cls.replace('badge ', '')).join(' '));
await setHex('primary', '#8BC5D5');

// D2. invalid hex does not corrupt state and reverts on blur
await page.fill(roleRow('primary') + ' .hex', '#12');
await page.dispatchEvent(roleRow('primary') + ' .hex', 'input');
check('invalid hex marks field bad', await page.evaluate(() => document.querySelector('.role[data-role="primary"] .hex').classList.contains('bad')));
check('invalid hex leaves token unchanged', parseExport(await exportText()).nord.primary === '#8BC5D5');
await page.locator(roleRow('primary') + ' .hex').blur();
check('invalid hex reverts on blur', (await hexOf('primary')) === '#8BC5D5', await hexOf('primary'));

// E. variant name validation and export gating
await page.fill('#nameInput', 'Bad_Name');
await page.dispatchEvent('#nameInput', 'input');
check('invalid name flags hint', await page.evaluate(() => document.querySelector('#nameHint').classList.contains('bad')));
check('invalid name disables download', await page.isDisabled('#dlBtn'));
check('invalid name keeps last valid name in export', Object.keys(parseExport(await exportText()))[0] === 'nord');
check('invalid name noted in export meta', (await page.textContent('#exportMeta')).includes('invalid variant name'), await page.textContent('#exportMeta'));
await page.fill('#nameInput', 'a'.repeat(33));
await page.dispatchEvent('#nameInput', 'input');
check('33-char name rejected by regex', await page.isDisabled('#dlBtn'));
await page.fill('#nameInput', 'nord-drift');
await page.dispatchEvent('#nameInput', 'input');
check('valid name enables download', !(await page.isDisabled('#dlBtn')));
check('valid name lands in export key', Object.keys(parseExport(await exportText()))[0] === 'nord-drift');
check('changed count notes rename', (await page.textContent('#changedCount')).includes('renamed to nord-drift'), await page.textContent('#changedCount'));

// F. reset button restores base
await page.click('#resetBtn');
const resetHexes = await allHexes();
check('reset restores all 19 fields to base', ROLES.every((r) => resetHexes[r] === BUILTIN.nord[r]), 'mismatched=' + ROLES.filter((r) => resetHexes[r] !== BUILTIN.nord[r]).join(','));
check('reset restores name to base', (await page.inputValue('#nameInput')) === 'nord');
check('reset clears changed count', (await page.textContent('#changedCount')) === '0 of 19 roles changed vs nord');
check('reset clears export name', Object.keys(parseExport(await exportText()))[0] === 'nord');

// G. full export shape + download
await setHex('terminalAmber', '#FFE0A0');
await page.fill('#nameInput', 'nord-drift');
await page.dispatchEvent('#nameInput', 'input');
const exportString = await exportText();
const parsed = parseExport(exportString);
check('export json5 parses after comment strip', parsed && typeof parsed === 'object');
check('export holds exactly one variant', JSON.stringify(Object.keys(parsed)) === JSON.stringify(['nord-drift']));
check('export has all 19 role keys in frozen order', JSON.stringify(Object.keys(parsed['nord-drift'])) === JSON.stringify(ROLES), Object.keys(parsed['nord-drift']).length + ' keys');
check('export role values are #RRGGBB uppercase', ROLES.every((r) => /^#[0-9A-F]{6}$/.test(parsed['nord-drift'][r])));
check('export has no trailing comma before closing brace', !/,\s*}\s*$/.test(stripLineComments(exportString).trim()));
check('export textarea is read-only', await page.evaluate(() => document.querySelector('#exportBox').readOnly === true));

const [download] = await Promise.all([
  page.waitForEvent('download'),
  page.click('#dlBtn'),
]);
const dlPath = path.join(os.tmpdir(), 'theme-configurator-download-check.json5');
await download.saveAs(dlPath);
const dlText = fs.readFileSync(dlPath, 'utf8');
const dlParsed = parseExport(dlText);
check('download filename is theme.json5', download.suggestedFilename() === 'theme.json5', download.suggestedFilename());
check('downloaded file mirrors export textarea', dlText === exportString);
check('downloaded file has 1 variant, 19 roles', Object.keys(dlParsed).length === 1 && Object.keys(dlParsed['nord-drift']).length === 19);
check('downloaded variant has the edited values', dlParsed['nord-drift'].terminalAmber === '#FFE0A0' && dlParsed['nord-drift'].primary === '#8BC5D5');

// H. layout overflow at 1440 and 1100
const overflowNarrow = await page.evaluate(async () => {
  const before = document.documentElement.scrollWidth - window.innerWidth;
  return before;
});
check('no horizontal overflow after edits (1440)', overflowNarrow === 0, 'delta=' + overflowNarrow);
await page.setViewportSize({ width: 1100, height: 900 });
await page.waitForTimeout(100);
const overflow1100 = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
check('no horizontal overflow at 1100', overflow1100 === 0, 'delta=' + overflow1100);
await page.setViewportSize({ width: 1440, height: 900 });
await page.waitForTimeout(100);

// I. screenshots: state 1 = fresh meept default, state 2 = nord edited with red badges
await page.reload();
await page.waitForTimeout(200);
await page.screenshot({ path: path.join(SHOTS, '01-default-meept.png'), fullPage: true });
check('shot 1 written', fs.existsSync(path.join(SHOTS, '01-default-meept.png')));

await page.selectOption('#baseSel', 'nord');
await page.waitForTimeout(60);
await setHex('primary', '#1A2233');
await setHex('terminalAmber', '#FFE0A0');
await page.fill('#nameInput', 'nord-drift');
await page.dispatchEvent('#nameInput', 'input');
const state2Badges = await badgeState('primary');
check('state 2 primary badges are red', state2Badges.every((b) => b.cls === 'badge fail'), state2Badges.map((b) => b.text + ':' + b.cls.replace('badge ', '')).join(' '));
check('state 2 changed count is 2 of 19', (await page.textContent('#changedCount')).startsWith('2 of 19 roles changed vs nord'), await page.textContent('#changedCount'));
const overflow2 = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
check('no horizontal overflow (state 2)', overflow2 === 0, 'delta=' + overflow2);
await page.screenshot({ path: path.join(SHOTS, '02-nord-edited.png'), fullPage: true });
check('shot 2 written', fs.existsSync(path.join(SHOTS, '02-nord-edited.png')));

// J. zero console errors / page errors / external requests
check('zero pageerror or console errors', errs.length === 0, errs.join(' | '));
check('zero external network requests', externalRequests.length === 0, externalRequests.join(' | '));

await browser.close();

console.log('\n' + results.filter((r) => r.ok).length + '/' + results.length + ' checks passed');
if (failures.length) {
  console.log('FAILURES:');
  failures.forEach((f) => console.log(' - ' + f));
  process.exit(1);
}
