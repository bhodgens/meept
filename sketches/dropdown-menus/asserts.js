
var V = document.body.dataset.variant;
var view = V === 'inline';
var doc = document.documentElement;
function cssVar(n){ return getComputedStyle(doc).getPropertyValue(n).trim().toLowerCase(); }
function rows(){ return document.querySelectorAll('#session-list .row'); }
function menuItems(){ return Array.from(document.querySelectorAll('#menu .mi')); }
function itemByText(t){ return menuItems().filter(function(b){ return b.textContent.trim() === t; })[0]; }

ok('boot: rows rendered (projects lane)', rows().length === 5);
ok('boot: count badge 5', document.getElementById('session-count').textContent === '5');
ok('boot: default palette meept', cssVar('--p') === PALETTES.meept.primary.toLowerCase());
ok('boot: no horizontal overflow', doc.scrollWidth - window.innerWidth <= 1);

if (!view) {
  openMenu('scope', document.getElementById('scope-btn'));
  ok('scope menu opens with 5 rows', menuItems().length === 5);
  ok('scope menu marks selected row', document.querySelectorAll('#menu .mi.sel').length === 1);
  itemByText('meept').click();
  ok('scope pick closes menu', !document.querySelector('#menu'));
  ok('scope pick updates trigger', document.querySelector('#scope-btn .val').textContent === 'meept');
  ok('scope pick filters rows to 4', rows().length === 4);

  openMenu('origin', document.getElementById('origin-btn'));
  document.dispatchEvent(new KeyboardEvent('keydown', {key:'Escape', bubbles:true}));
  ok('escape closes menu', !document.querySelector('#menu'));

  openMenu('origin', document.getElementById('origin-btn'));
  document.dispatchEvent(new KeyboardEvent('keydown', {key:'ArrowDown', bubbles:true}));
  document.dispatchEvent(new KeyboardEvent('keydown', {key:'Enter', bubbles:true}));
  ok('keyboard ArrowDown+Enter picks human', document.querySelector('#origin-btn .val').textContent === 'human');
  ok('scope meept + origin human -> 2 rows', rows().length === 2);
  clearFilters();
  ok('clearFilters restores 5 rows', rows().length === 5);

  openMenu('row:s2', document.getElementById('kebab-s2'));
  ok('row menu opens with 5 items', menuItems().length === 5);
  ok('row menu fork disabled for leaf session? (s2 leaf=true so enabled)', menuItems().length === 5);
  var del = menuItems().filter(function(b){ return b.textContent.indexOf('delete') >= 0; })[0];
  if (V === 'command') {
    del.click();
    ok('command: first delete click arms, menu stays', !!document.querySelector('#menu') && /confirm: delete/.test(document.querySelector('#menu').textContent));
    var del2 = menuItems().filter(function(b){ return b.textContent.indexOf('delete') >= 0; })[0];
    del2.click();
    ok('command: second delete click commits and closes', !document.querySelector('#menu'));
  } else {
    del.click();
    ok('delete pick closes row menu', !document.querySelector('#menu'));
  }
  ok('delete toast shown', document.getElementById('toast').classList.contains('show'));

  openMenu('row:s4', document.getElementById('kebab-s4'));
  var fork = menuItems().filter(function(b){ return /fork session/.test(b.textContent); })[0];
  ok('fork session disabled when no leaf message', fork.disabled === true);
  closeMenu();

  if (V === 'terminal') {
    openMenu('scope', document.getElementById('scope-btn'));
    var mm = document.querySelector('#menu');
    var cs = getComputedStyle(mm);
    ok('terminal: 2px radius', cs.borderRadius === '2px');
    ok('terminal: no shadow', cs.boxShadow === 'none');
    ok('terminal: 1px border', cs.borderTopWidth === '1px');
    ok('terminal: row is 34px', Math.round(mm.querySelector('.mi').getBoundingClientRect().height) === 34);
    ok('terminal: footer hint present', /enter pick/.test(mm.textContent));
    ok('terminal: selected dot present', /●/.test(mm.textContent));
    closeMenu();
    railToolsClick(document.getElementById('rail-tools'));
    ok('terminal: tools menu has category headers', document.querySelectorAll('#menu .mg').length === 5);
    ok('terminal: tools menu scrolls within max height', document.querySelector('#menu').getBoundingClientRect().height <= 420);
    closeMenu();
  }
  if (V === 'current') {
    openMenu('scope', document.getElementById('scope-btn'));
    var cs2 = getComputedStyle(document.querySelector('#menu'));
    ok('current: 4px radius', cs2.borderRadius === '4px');
    ok('current: shadow present', cs2.boxShadow !== 'none');
    ok('current: scope row 34px', Math.round(document.querySelector('#menu .mi').getBoundingClientRect().height) === 34);
    closeMenu();
    openMenu('row:s2', document.getElementById('kebab-s2'));
    ok('current: row-menu row 32px', Math.round(document.querySelector('#menu .mi').getBoundingClientRect().height) === 32);
    closeMenu();
    openMenu('origin', document.getElementById('origin-btn'));
    ok('current: origin row 44px', Math.round(document.querySelector('#menu .mi').getBoundingClientRect().height) === 44);
    closeMenu();
  }
  if (V === 'command') {
    railToolsClick(document.getElementById('rail-tools'));
    ok('command: tools menu opens', !!document.querySelector('#menu'));
    ok('command: filter input present for 10 tools', !!document.getElementById('menu-filter'));
    ok('command: tools grouped by category', document.querySelectorAll('#menu .mg').length === 5);
    var inp = document.getElementById('menu-filter');
    inp.value = 'voice';
    inp.dispatchEvent(new Event('input', {bubbles:true}));
    ok('command: filter narrows to 1 row', menuItems().length === 1);
    ok('command: tool description shown', /local calls/.test(document.querySelector('#menu').textContent));
    var countEl = document.getElementById('menu-count');
    if (countEl) { ok('command: counter updates', /1 of 10/.test(countEl.textContent)); }
    else { ok('chosen: no footer bar in menu', !document.querySelector('#menu .mfoot')); }
    inp.dispatchEvent(new KeyboardEvent('keydown', {key:'Enter', bubbles:true}));
    ok('command: enter picks filtered tool and closes', !document.querySelector('#menu'));
    openMenu('scope', document.getElementById('scope-btn'));
    ok('command: no filter for 5-option scope', !document.getElementById('menu-filter'));
    closeMenu();
    openMenu('origin', document.getElementById('origin-btn'));
    ok('command: filter for 6-option origin', !!document.getElementById('menu-filter'));
    closeMenu();
  }

  openMenu('palette', document.getElementById('palette-btn'));
  ok('palette menu has 12 rows', menuItems().length === 12);
  itemByText('nord').click();
  ok('palette pick sets --p to nord', cssVar('--p') === PALETTES.nord.primary.toLowerCase());
  ok('palette trigger shows nord', document.querySelector('#palette-btn .val').textContent === 'nord');
  applyPalette('meept'); renderAll();
} else {
  ok('inline: no popup trigger pills', document.querySelectorAll('#scope-host .pill').length === 0);
  ok('inline: scope chip row 5', document.querySelectorAll('#scope-host button').length === 5);
  document.querySelector('#scope-host button[data-id="meept"]').click();
  ok('inline: scope meept on', document.querySelector('#scope-host button.on').dataset.id === 'meept');
  ok('inline: rows filtered to 4', rows().length === 4);
  ok('inline: no menu element exists', !document.querySelector('#menu'));
  document.querySelector('#grouping-host .seg button[data-id="projectOnly"]').click();
  ok('inline: projectOnly shows group headers', document.querySelectorAll('#session-list .ghead').length === 1);
  document.querySelector('#grouping-host .seg button[data-id="lanes"]').click();
  clearFilters();
  ok('inline: clearFilters restores 5 rows', rows().length === 5);

  var k2 = document.querySelector('#session-list .row[data-id="s2"] .kebab');
  k2.click();
  ok('inline: row action strip appears', !!document.querySelector('.row-actions'));
  ok('inline: destructive button present in strip', !!document.querySelector('.row-actions .danger'));
  document.querySelector('.row-actions .danger').click();
  ok('inline: delete closes strip', !document.querySelector('.row-actions'));
  ok('inline: delete toast shown', document.getElementById('toast').classList.contains('show'));

  setPane('settings');
  ok('inline: settings pane visible', !document.getElementById('pane-settings').classList.contains('hidden'));
  ok('inline: 12 swatches', document.querySelectorAll('#palette-host .sw').length === 12);
  document.querySelector('#palette-host .sw[data-id="nord"]').click();
  ok('inline: swatch pick sets --p to nord', cssVar('--p') === PALETTES.nord.primary.toLowerCase());
  ok('inline: 4 background radios', document.querySelectorAll('#bg-host .radio').length === 4);
  document.querySelector('#bg-host .radio[data-id="grid.png"]').click();
  ok('inline: radio pick marks on', document.querySelector('#bg-host .radio.on').dataset.id === 'grid.png');
  applyPalette('meept'); renderAll();

  railToolsClick(document.getElementById('rail-tools'));
  ok('inline: tools pane visible', !document.getElementById('pane-tools').classList.contains('hidden'));
  ok('inline: 10 tool cards', document.querySelectorAll('#tools-grid .tcard').length === 10);
  setPane('sessions');
  ok('inline: sessions pane restored', !document.getElementById('pane-sessions').classList.contains('hidden'));
}
