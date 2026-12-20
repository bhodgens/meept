#!/usr/bin/env python3
"""Interaction tests: append an assertion script to a copy of each page, render
it in headless Chrome, and read the PASS/FAIL results back out of <title>.

Catches what static checks cannot: handlers that throw, state that does not
re-render, and selectors that match nothing.
"""
import pathlib
import subprocess
import sys
import tempfile

HERE = pathlib.Path(__file__).resolve().parent
CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"

TESTS = {
    "01-current.html": """
      const sb = document.getElementById('send');
      setTab('sessions');
      ok('tab switch renders sessions pane',
        document.getElementById('pane-sessions').classList.contains('active'));
      setTab('chat');
      const ta = document.getElementById('input');
      ta.value = 'hello test';
      sb.click();
      ok('composer appends user message',
        document.getElementById('msgs').innerText.includes('hello test'));
      toggleNotes(true);
      ok('annotation panel opens', document.getElementById('notepad').classList.contains('on'));
      toggleNotes(false);
      ok('annotation panel closes', !document.getElementById('notepad').classList.contains('on'));
      document.dispatchEvent(new KeyboardEvent('keydown', {key:'x', metaKey:true}));
      ok('cmd+x opens palette',
        document.getElementById('paletteoverlay').classList.contains('open'));
      ok('status bar carries pending counts',
        document.getElementById('statusrun').innerText.includes('pending changes'));
      ok('session list rendered 6 rows',
        document.querySelectorAll('#sessionlist .srow').length === 6);
    """,
    "02-variant-a-rail-split.html": """
      setSection('plans');
      ok('rail switches context column',
        document.getElementById('ctxtitle').textContent === 'plans');
      setSection('chat');
      const ta = document.getElementById('input');
      ta.value = 'variant a test';
      document.getElementById('send').click();
      ok('composer appends turn',
        document.getElementById('streaminner').innerText.includes('variant a test'));
      state.drawer = 'changes'; renderDrawer();
      const before = state.changes.length;
      document.querySelector('#drawerbody .yes').click();
      ok('approve drops a pending change', state.changes.length === before - 1);
      toggleDrawer(false);
      ok('drawer collapses', document.getElementById('app').classList.contains('nodrawer'));
      toggleDrawer(true);
      ok('drawer reopens', !document.getElementById('app').classList.contains('nodrawer'));
      openPal();
      ok('palette opens', document.getElementById('paloverlay').classList.contains('open'));
      ok('footer shows change count',
        document.getElementById('footright').innerText.includes('changes'));
      setSection('queue');
      ok('queue section lists 4 rows',
        document.querySelectorAll('#ctxbody .rowitem').length === 4);
    """,
    "03-variant-b-reading-column.html": """
      const ta = document.getElementById('input');
      ta.value = 'variant b test';
      document.getElementById('send').click();
      ok('composer appends to column',
        document.getElementById('col').innerText.includes('variant b test'));
      openPanel('changes');
      ok('slide-over opens', document.getElementById('panel').classList.contains('open'));
      ok('changes panel renders',
        document.getElementById('pbody').innerText.includes('tokens_data.dart'));
      closePanel();
      ok('slide-over closes', !document.getElementById('panel').classList.contains('open'));
      setFs(18);
      ok('text size control applies',
        document.documentElement.style.getPropertyValue('--fs').trim() === '18px');
      setFs(16);
      openPal();
      ok('palette opens', document.getElementById('palwrap').classList.contains('open'));
      closePal();
      pickSession('s2');
      ok('session switch updates header',
        document.getElementById('switchertxt').textContent.includes('bughunt'));
      state.view = 'tasks'; renderCol();
      ok('section list view renders',
        document.getElementById('col').innerText.includes('release-note'));
      ok('attention chip counts changes',
        document.getElementById('attcount').textContent.includes('change'));
    """,
    "04-variant-c-command-center.html": """
      setView('board');
      ok('board view renders a table',
        document.querySelectorAll('#surface table.board tbody tr').length === 5);
      setDensity('compact');
      ok('density toggle applies', document.body.classList.contains('compact'));
      setDensity('comfortable');
      ok('density toggle reverts', !document.body.classList.contains('compact'));
      const rows = document.querySelectorAll('#qlist .qitem').length;
      ok('queue rendered rows', rows === 9);
      state.sel = 'i1'; renderInspector();
      ok('inspector renders selected item',
        document.getElementById('ibody').innerText.includes('tokens_data.dart'));
      const before = ITEMS.length;
      state.selIds.add('i1'); state.selIds.add('i2');
      bulkAction('approved');
      ok('bulk approve removes two items', ITEMS.length === before - 2);
      ok('bulk bar hides when empty', !document.getElementById('bulkbar').classList.contains('on'));
      openCmd();
      ok('command overlay opens', document.getElementById('overlay').classList.contains('open'));
      closeCmd();
      const ta = document.getElementById('input');
      ta.value = 'variant c test';
      document.getElementById('send').click();
      ok('composer appends turn',
        document.getElementById('surface').innerText.includes('variant c test'));
    """,
}


def run(path, script):
    src = HERE / path
    html = src.read_text()
    injected = ("<script>window.__results=[];"
                "function ok(n,c){window.__results.push((c?'PASS ':'FAIL ')+n);}"
                "try{" + script + "}catch(e){window.__results.push('THREW '+e.message);}"
                "document.title='RESULT::'+window.__results.join(' | ');</script>")
    html = html.replace("</body>", injected + "</body>")
    with tempfile.NamedTemporaryFile("w", suffix=".html", dir=".", delete=False) as fh:
        fh.write(html)
        tmp = pathlib.Path(fh.name)
    try:
        out = subprocess.run([CHROME, "--headless=new", "--disable-gpu", "--no-sandbox",
                              "--user-data-dir=" + tempfile.mkdtemp(),
                              "--virtual-time-budget=5000", "--dump-dom",
                              "file://" + str(tmp.resolve())],
                             capture_output=True, text=True).stdout
    finally:
        tmp.unlink(missing_ok=True)
    marker = "<title>RESULT::"
    idx = out.find(marker)
    if idx < 0:
        print(f"  {path}: NO RESULT (page did not run)")
        return False
    start = idx + len(marker)
    res = out[start:out.find("</title>", start)]
    good = True
    for part in res.split(" | "):
        print(f"  {path}: {part}")
        if part.startswith(("FAIL", "THREW")):
            good = False
    return good


def main():
    allgood = True
    for path, script in TESTS.items():
        if not (HERE / path).exists():
            print(f"  missing {path}")
            allgood = False
            continue
        allgood &= run(path, script)
    print("ALL PASS" if allgood else "FAILURES PRESENT")
    return 0 if allgood else 1


if __name__ == "__main__":
    sys.exit(main())
