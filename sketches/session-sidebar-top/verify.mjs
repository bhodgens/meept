// headless verification for sketches/session-sidebar-top
// run: node sketches/session-sidebar-top/verify.mjs
import pw from '/Users/caimlas/node_modules/playwright/index.js';
import fs from 'node:fs';
import path from 'node:path';
import { execFileSync } from 'node:child_process';

const { chromium } = pw;
const dir = path.dirname(new URL(import.meta.url).pathname);
const shots = path.join(dir, 'shots');
fs.mkdirSync(shots, { recursive: true });

const FILES = [
  '01-progressive-disclosure.html',
  '02-state-chips.html',
  '03-segmented-toolbar.html',
  '04-hierarchical-reduction.html',
  '01-progressive-disclosure-2-three-lanes.html'
];

// 1. node --check each inline script
const failures = [];
for (const f of FILES) {
  const html = fs.readFileSync(path.join(dir, f), 'utf8');
  const m = [...html.matchAll(/<script>([\s\S]*?)<\/script>/g)];
  if (!m.length) { failures.push(`${f}: no inline script`); continue; }
  const tmp = path.join('/tmp', 'chk-' + f + '.js');
  fs.writeFileSync(tmp, m[0][1]);
  try { execFileSync(process.execPath, ['--check', tmp], { stdio: 'pipe' }); }
  catch (e) { failures.push(`${f}: node --check failed: ${e.stderr}`); }
  console.log(`node --check ${f}: ok (${m[0][1].split('\n').length} lines)`);
}

const browser = await chromium.launch({ channel: 'chrome', headless: true });
const results = [];

function assert(cond, msg) {
  if (!cond) throw new Error('ASSERT: ' + msg);
}

async function open(file) {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  const errs = [];
  page.on('pageerror', e => errs.push('pageerror: ' + String(e)));
  page.on('console', m => { if (m.type() === 'error') errs.push('console: ' + m.text()); });
  await page.goto('file://' + path.join(dir, file));
  await page.waitForTimeout(150);
  return { page, errs };
}

async function click(page, act) {
  await page.click(`[data-act="${act}"]`);
  await page.waitForTimeout(60);
}

async function rows(page) {
  return page.evaluate(() => document.querySelectorAll('.row').length);
}

async function state(page) {
  return page.evaluate(() => document.getElementById('stateLine').textContent);
}

async function shot(page, name) {
  await page.screenshot({ path: path.join(shots, name) });
}

// ---- 01 progressive disclosure
{
  const { page, errs } = await open(FILES[0]);
  assert(await rows(page) === 10, '01 rest: 10 rows');
  assert(await page.locator('.pop').count() === 0, '01 rest: no popover');
  assert(await page.locator('.summary .caret').count() === 1, '01 rest: summary line present');
  const sumRest = await page.locator('.summary').textContent();
  assert(/50 sessions/.test(sumRest) && /identity feed/.test(sumRest), '01 rest summary text: ' + sumRest);
  await shot(page, '01-progressive-disclosure-rest.png');

  await click(page, 'open');
  assert(await page.locator('.pop').count() === 1, '01 popover opens');
  assert(await page.locator('.pop .sec').count() >= 3, '01 popover has sections');
  await click(page, 'status:needs review');
  assert((await state(page)).includes('status=needs review'), '01 status set: ' + await state(page));
  await click(page, 'origin:human');
  await click(page, 'grouping:three lanes');
  assert(await page.locator('.pop .sec h4').filter({ hasText: 'lane' }).count() === 1, '01 lane section appears');
  await click(page, 'close');
  assert(await page.locator('.pop').count() === 0, '01 popover closes');
  const sumSet = await page.locator('.summary').textContent();
  assert(/needs review/.test(sumSet) && /origin human/.test(sumSet) && /three lanes › projects/.test(sumSet), '01 summary reflects filters: ' + sumSet);
  const wrapped = await page.evaluate(() => [...document.querySelectorAll('.summary .v')].filter(e => e.getClientRects().length !== 1).map(e => e.textContent));
  assert(wrapped.length === 0, '01 summary phrases do not wrap internally: ' + wrapped.join(', '));
  assert(await rows(page) === 3, '01 active rows = 3, got ' + await rows(page));
  await shot(page, '01-progressive-disclosure-active.png');

  await click(page, 'demo:rest');
  assert(await rows(page) === 10, '01 demo rest restores 10 rows');
  // collections view hides the filter block
  await click(page, 'view:collections');
  assert(await page.locator('.pop').count() === 0 && await page.locator('.summary.static').count() === 1, '01 collections view drops the filter trigger');
  await click(page, 'view:sessions');
  // collapse toggles
  await click(page, 'collapse');
  assert(await page.locator('.collapse-reopen').count() === 1, '01 collapse renders reopen strip');
  await click(page, 'collapse');
  assert(await rows(page) === 10, '01 reopen restores list');
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, '01 page overflow ' + overflow);
  assert(errs.length === 0, '01 console errors: ' + errs.join(' | '));
  results.push('01 ok: popover open/close, 3 filters applied -> 3 rows, demo states, collections hides filters, collapse, no console errors');
  await page.close();
}

// ---- 02 state as chips
{
  const { page, errs } = await open(FILES[1]);
  assert(await rows(page) === 10, '02 rest: 10 rows');
  assert(await page.locator('#chips').count() === 0, '02 rest: chip row absent');
  const hdRest = await page.evaluate(() => document.querySelector('.hd').getBoundingClientRect().height);
  assert(hdRest < 45, '02 rest header is one row, height ' + hdRest);
  await shot(page, '02-state-chips-rest.png');

  await click(page, 'open');
  assert(await page.locator('.menu').count() === 1, '02 add-filter menu opens');
  await click(page, 'set:origin:human');
  assert(await page.locator('.chip').count() === 1, '02 chip added');
  assert((await state(page)).includes('origin=human') && (await state(page)).includes('chips=1'), '02 state after chip: ' + await state(page));
  await click(page, 'rm:origin');
  assert(await page.locator('.chip').count() === 0, '02 chip removed');
  assert((await state(page)).includes('origin=all'), '02 origin reset: ' + await state(page));

  await click(page, 'open');
  await click(page, 'set:status:needs review');
  await click(page, 'set:origin:human');
  await click(page, 'set:grouping:three lanes');
  await click(page, 'close');
  assert(await page.locator('.chip').count() === 3, '02 three chips, got ' + await page.locator('.chip').count());
  assert(await rows(page) === 3, '02 active rows = 3, got ' + await rows(page));
  assert(await page.locator('.lane').count() === 0, '02 lanes stay behind the grouping chip');
  await shot(page, '02-state-chips-active.png');

  await click(page, 'demo:rest');
  assert(await page.locator('.chip').count() === 0 && await rows(page) === 10, '02 demo rest clears chips');
  await click(page, 'demo:active');
  assert(await page.locator('.chip').count() === 3 && await rows(page) === 3, '02 demo active: 3 chips, 3 rows');
  await click(page, 'rm:status');
  assert(await page.locator('.chip').count() === 2 && await rows(page) === 6, '02 removing status chip leaves 2 chips and 6 rows, got ' + await page.locator('.chip').count() + '/' + await rows(page));
  await click(page, 'view:collections');
  assert(await page.locator('#chips').count() === 0 && await page.locator('.coll-item').count() === 2, '02 collections view hides chips');
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, '02 page overflow ' + overflow);
  assert(errs.length === 0, '02 console errors: ' + errs.join(' | '));
  results.push('02 ok: no chips at rest, menu adds a chip, chip removes filter, 3 chips -> 3 rows, collections hides chips, no console errors');
  await page.close();
}

// ---- 03 segmented toolbar
{
  const { page, errs } = await open(FILES[2]);
  assert(await rows(page) === 10, '03 rest: 10 rows');
  assert(await page.locator('.seg button').count() === 3, '03 three segments');
  assert(await page.locator('.dense').count() === 2, '03 two dense dropdowns');
  assert(await page.locator('.lanes').count() === 0, '03 no lanes row at rest');
  await shot(page, '03-segmented-toolbar-rest.png');

  await click(page, 'status:needs review');
  assert((await state(page)).includes('status=needs review'), '03 status segment sets state');
  assert(await page.locator('.seg button.on').textContent() === 'needs review', '03 segment highlighted');
  await click(page, 'menu:origin');
  assert(await page.locator('.menu.o').count() === 1, '03 origin menu opens');
  await click(page, 'origin:human');
  assert(await page.locator('.menu').count() === 0, '03 origin menu closes after pick');
  const densText = await page.locator('.dense').nth(0).textContent();
  assert(densText.includes('human'), '03 origin value shows human: ' + densText);
  await click(page, 'menu:grouping');
  assert(await page.locator('.menu.g').count() === 1, '03 grouping menu opens');
  await click(page, 'grouping:three lanes');
  assert(await page.locator('.lanes').count() === 1 && await page.locator('.lane').count() === 3, '03 lanes row appears');
  assert((await state(page)).includes('lane=projects'), '03 lane default projects');
  assert(await rows(page) === 3, '03 active rows = 3, got ' + await rows(page));
  await shot(page, '03-segmented-toolbar-active.png');
  await click(page, 'lane:employees');
  assert((await state(page)).includes('lane=employees'), '03 lane switches: ' + await state(page));
  await click(page, 'lane:projects');

  await click(page, 'demo:rest');
  assert(await page.locator('.lanes').count() === 0 && await rows(page) === 10, '03 demo rest clears lanes and filters');
  await click(page, 'view:collections');
  assert(await page.locator('.seg').count() === 0 && await page.locator('.dense').count() === 0, '03 collections hides toolbar');
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, '03 page overflow ' + overflow);
  assert(errs.length === 0, '03 console errors: ' + errs.join(' | '));
  results.push('03 ok: segment sets status, origin and grouping menus open/pick, lanes row appears in three lanes, lane switch, collections hides toolbar, no console errors');
  await page.close();
}

// ---- 04 hierarchical reduction
{
  const { page, errs } = await open(FILES[3]);
  assert(await rows(page) === 10, '04 rest: 10 rows');
  const onTab = await page.locator('.tab.on').textContent();
  assert(/sessions\s*50/.test(onTab), '04 count folded into tab label: ' + onTab);
  assert(await page.locator('.txtab').count() === 3, '04 three inline status tabs');
  assert(await page.locator('.lanes').count() === 0, '04 no lanes row at rest');
  assert(await page.locator('.ovf').count() === 1, '04 overflow button present');
  await shot(page, '04-hierarchical-reduction-rest.png');

  await click(page, 'status:needs review');
  assert((await state(page)).includes('status=needs review'), '04 status tab sets state');
  await click(page, 'open');
  assert(await page.locator('.menu').count() === 1, '04 overflow menu opens');
  await click(page, 'origin:human');
  await click(page, 'grouping:three lanes');
  await click(page, 'close');
  assert(await page.locator('.lanes').count() === 1 && await page.locator('.lane').count() === 3, '04 lanes row renders in three lanes');
  assert(await rows(page) === 3, '04 active rows = 3, got ' + await rows(page));
  assert(await page.locator('.ovf.dotted').count() === 1, '04 overflow shows active dot');
  await shot(page, '04-hierarchical-reduction-active.png');
  await click(page, 'lane:employees');
  assert((await state(page)).includes('lane=employees'), '04 lane switches');
  await click(page, 'lane:projects');

  await click(page, 'demo:rest');
  assert(await page.locator('.lanes').count() === 0 && await rows(page) === 10, '04 demo rest restores rest');
  await click(page, 'view:collections');
  assert(await page.locator('.txtab').count() === 0 && await page.locator('.lanes').count() === 0, '04 collections hides filter rows');
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, '04 page overflow ' + overflow);
  assert(errs.length === 0, '04 console errors: ' + errs.join(' | '));
  results.push('04 ok: count in tab label, status text tabs set state, overflow menu sets origin/grouping, lanes row appears, collections hides filters, no console errors');
  await page.close();
}

// ---- 01 revised: three-lane tab row (picked variation, implementation layout spec)
{
  const { page, errs } = await open('01-progressive-disclosure-2-three-lanes.html');
  const listTop = () => page.evaluate(() => {
    const col = document.querySelector('.col').getBoundingClientRect();
    const list = document.querySelector('.list').getBoundingClientRect();
    return +(list.top - col.top).toFixed(2);
  });
  const laneOn = () => page.locator('.lane.on').textContent();
  const summaryText = () => page.locator('.summary').textContent();
  const measured = {};

  assert(await rows(page) === 10, '01r rest: 10 rows');
  assert(await page.locator('.lanes').count() === 0, '01r rest: no lane tab row');
  assert(await page.locator('.pop').count() === 0, '01r rest: no popover');
  for (const key of ['session-lane-sessions', 'session-lane-collections', 'session-filters', 'session-search', 'session-new', 'session-column-collapse']) {
    assert(await page.locator(`[data-key="${key}"]`).count() === 1, '01r rest: key ' + key);
  }
  const sumRest = await summaryText();
  assert(/50 sessions/.test(sumRest) && /identity feed/.test(sumRest), '01r rest summary text: ' + sumRest);
  measured.rest = await listTop();
  assert(Math.abs(measured.rest - 61) <= 1, '01r rest list top ~61, got ' + measured.rest);
  await shot(page, '01-progressive-disclosure-2-rest.png');

  // grouping change inside the open popover shows the tab row live, without closing it
  await click(page, 'open');
  assert(await page.locator('.pop').count() === 1, '01r popover opens');
  assert(await page.locator('.pop .sec').count() === 3, '01r popover has 3 sections before three lanes');
  assert(await page.locator('.pop .sec h4').filter({ hasText: 'lane' }).count() === 0, '01r no lane section before three lanes');
  await click(page, 'grouping:three lanes');
  assert(await page.locator('.pop').count() === 1, '01r popover stays open across grouping change');
  assert(await page.locator('.lanes').count() === 1, '01r lane tab row appears live while popover open');
  assert(await page.locator('.lane').count() === 3, '01r three lane tabs');
  assert((await laneOn()) === 'projects', '01r active lane defaults to projects: ' + await laneOn());
  assert(await page.locator('.pop .sec h4').filter({ hasText: 'lane' }).count() === 1, '01r popover lane section appears');
  assert((await state(page)).includes('lane tabs=shown'), '01r state shows lane tabs: ' + await state(page));
  const lanesW = await page.evaluate(() => {
    const l = document.querySelector('.lanes').getBoundingClientRect();
    const c = document.querySelector('.col').getBoundingClientRect();
    return +(c.width - 2 - l.width).toFixed(2);
  });
  assert(lanesW === 0, '01r lane row is full column width, inset ' + lanesW);
  await click(page, 'close');
  assert(await page.locator('.pop').count() === 0, '01r popover closes');
  assert(await page.locator('.lanes').count() === 1, '01r lane tab row persists after close');
  assert(await rows(page) === 6, '01r three lanes projects rows = 6, got ' + await rows(page));
  const sumLanes = await summaryText();
  assert(/three lanes › projects/.test(sumLanes), '01r summary names the lane: ' + sumLanes);
  const wrapped = await page.evaluate(() => [...document.querySelectorAll('.summary .v')].filter(e => e.getClientRects().length !== 1).map(e => e.textContent));
  assert(wrapped.length === 0, '01r summary phrases do not wrap internally: ' + wrapped.join(', '));
  const laneStyle = await page.evaluate(() => {
    const el = document.querySelector('.lane.on');
    const cs = getComputedStyle(el);
    const after = getComputedStyle(el, '::after');
    return { color: cs.color, weight: cs.fontWeight, underline: after.height, underlineColor: after.backgroundColor };
  });
  assert(laneStyle.color === 'rgb(255, 102, 0)' && laneStyle.weight === '600', '01r active lane uses palette primary: ' + JSON.stringify(laneStyle));
  assert(laneStyle.underline === '2px' && laneStyle.underlineColor === 'rgb(255, 102, 0)', '01r active lane 2px primary underline: ' + JSON.stringify(laneStyle));
  const laneFit = await page.evaluate(() => [...document.querySelectorAll('.lane')].map(el => {
    const b = el.getBoundingClientRect();
    const r = document.createRange();
    r.selectNodeContents(el);
    const t = r.getBoundingClientRect();
    return { w: +b.width.toFixed(2), off: +((b.left + b.width / 2) - (t.left + t.width / 2)).toFixed(2) };
  }));
  assert(laneFit.every(l => Math.abs(l.w - laneFit[0].w) <= 0.1), '01r three equal lane slots: ' + JSON.stringify(laneFit));
  assert(laneFit.every(l => Math.abs(l.off) <= 1), '01r lane labels centered in their slots: ' + JSON.stringify(laneFit));
  measured.threeLanes = await listTop();
  await shot(page, '01-progressive-disclosure-2-three-lanes.png');

  // lane tab click updates active state, summary and list
  await click(page, 'tab-lane:employees');
  assert((await laneOn()) === 'employees', '01r tab click moves active lane: ' + await laneOn());
  assert((await state(page)).includes('lane=employees'), '01r state lane=employees: ' + await state(page));
  assert(/three lanes › employees/.test(await summaryText()), '01r summary follows the tab: ' + await summaryText());
  assert(await rows(page) === 2, '01r employees rows = 2, got ' + await rows(page));
  await click(page, 'tab-lane:agents');
  assert((await laneOn()) === 'agents' && await rows(page) === 2, '01r agents tab: 2 rows');
  await click(page, 'tab-lane:projects');
  assert((await laneOn()) === 'projects' && await rows(page) === 6, '01r back to projects: 6 rows');

  // grouping change back to identity feed hides the tab row live
  await click(page, 'open');
  assert((await page.locator('.pop .opt.on').allTextContents()).includes('projects'), '01r popover lane selection mirrors the tab row');
  await click(page, 'grouping:identity feed');
  assert(await page.locator('.lanes').count() === 0, '01r lane tab row hides live when grouping leaves three lanes');
  assert(await page.locator('.lane').count() === 0, '01r no lane tabs left');
  assert(!/three lanes/.test(await summaryText()), '01r summary drops the lane: ' + await summaryText());
  assert(await rows(page) === 10, '01r identity feed rows = 10, got ' + await rows(page));

  // popover lane pick mirrors into the tab row
  await click(page, 'grouping:three lanes');
  await click(page, 'lane:employees');
  assert((await laneOn()) === 'employees', '01r popover lane pick mirrors into the tab row: ' + await laneOn());
  assert((await state(page)).includes('lane=employees'), '01r popover lane pick state: ' + await state(page));
  assert(await rows(page) === 2, '01r popover lane pick rows = 2, got ' + await rows(page));
  await click(page, 'lane:projects');
  await click(page, 'close');

  // demo filter active: needs review, origin human, three lanes, projects
  await click(page, 'demo:active');
  assert(await page.locator('.lanes').count() === 1 && (await laneOn()) === 'projects', '01r demo active shows tab row on projects');
  assert(await rows(page) === 3, '01r demo active rows = 3, got ' + await rows(page));
  const sumSet = await summaryText();
  assert(/needs review/.test(sumSet) && /origin human/.test(sumSet) && /three lanes › projects/.test(sumSet), '01r active summary: ' + sumSet);
  const wrappedSet = await page.evaluate(() => [...document.querySelectorAll('.summary .v')].filter(e => e.getClientRects().length !== 1).map(e => e.textContent));
  assert(wrappedSet.length === 0, '01r active summary phrases do not wrap internally: ' + wrappedSet.join(', '));
  measured.filtered = await listTop();
  await shot(page, '01-progressive-disclosure-2-filtered.png');
  await click(page, 'tab-lane:employees');
  assert(await rows(page) === 0, '01r employees + needs review rows = 0, got ' + await rows(page));
  const emptyText = await page.locator('.empty').textContent();
  assert(/employees lane/.test(emptyText), '01r empty state names the lane: ' + emptyText);
  await click(page, 'tab-lane:projects');

  // demo rest restores everything
  await click(page, 'demo:rest');
  assert(await page.locator('.lanes').count() === 0 && await rows(page) === 10, '01r demo rest clears tab row and filters');
  assert(Math.abs(await listTop() - 61) <= 1, '01r demo rest list top ~61, got ' + await listTop());

  // stub labels preserved
  await click(page, 'search');
  assert((await page.locator('.toast').textContent()) === 'stub: search sessions routes to /tools/search', '01r search stub label');
  await click(page, 'new');
  assert((await page.locator('.toast').textContent()) === 'stub: new session browser modal', '01r new session stub label');
  await click(page, 'sel:s1');

  // collections: tabs kept, filters and lane row hidden
  await click(page, 'view:collections');
  assert(await page.locator('.pop').count() === 0 && await page.locator('.summary.static').count() === 1, '01r collections drops the filter trigger');
  assert(await page.locator('.lanes').count() === 0, '01r collections hides the lane tab row');
  assert(await page.locator('[data-key="session-lane-sessions"]').count() === 1 && await page.locator('[data-key="session-lane-collections"]').count() === 1, '01r collections keeps both view tabs');
  assert(await page.locator('[data-key="session-filters"]').count() === 0, '01r collections has no filter button');
  assert(await page.locator('.coll-item').count() === 2, '01r collections rows present');
  measured.collections = await page.evaluate(() => {
    const col = document.querySelector('.col').getBoundingClientRect();
    return +(document.querySelector('.colls').getBoundingClientRect().top - col.top).toFixed(2);
  });
  await shot(page, '01-progressive-disclosure-2-collections.png');
  await click(page, 'view:sessions');
  assert(await page.locator('.lanes').count() === 0 && await rows(page) === 10, '01r back to sessions restores rest');

  // collapse toggles
  await click(page, 'collapse');
  assert(await page.locator('.collapse-reopen').count() === 1, '01r collapse renders reopen strip');
  await click(page, 'collapse');
  assert(await rows(page) === 10, '01r reopen restores list');

  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, '01r page overflow ' + overflow);
  assert(errs.length === 0, '01r console errors: ' + errs.join(' | '));
  results.push(`01r ok: lane tab row shows/hides live with grouping, 3 tabs, primary underline, tab click updates state/summary/list, popover mirrors, collections keeps tabs and hides filters+lanes, stubs kept, no console errors`);
  results.push(`01r measured list top: rest ${measured.rest}px, three lanes ${measured.threeLanes}px, filter active ${measured.filtered}px, collections header ${measured.collections}px`);
  await page.close();
}

// ---- gallery
{
  const { page, errs } = await open('index.html');
  const cards = await page.locator('.card').count();
  assert(cards === 5, 'gallery card count = 5 (4 variations + 1 revised spec), got ' + cards);
  const imgs = await page.evaluate(() => [...document.querySelectorAll('.card img')].map(i => ({ src: i.getAttribute('src'), w: i.naturalWidth })));
  imgs.forEach(i => assert(i.w > 0, 'gallery image failed to load: ' + i.src));
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth);
  assert(overflow === 0, 'gallery page overflow ' + overflow);
  assert(errs.length === 0, 'gallery console errors: ' + errs.join(' | '));
  await page.screenshot({ path: path.join(shots, 'gallery.png'), fullPage: true });
  results.push('gallery ok: 5 cards (4 variations + revised spec), ' + imgs.length + ' screenshots loaded, no console errors');
  await page.close();
}

await browser.close();
if (failures.length) { console.error(failures.join('\n')); process.exit(1); }
console.log(results.join('\n'));
console.log('all 5 mockups verified (4 variations + 01 revised spec)');