#!/usr/bin/env python3
"""Build the 4 chosen ('final') mockups from the decisions:
A: identity feed default, lanes / project-only optional via config
B3: calls tab on employee page, session column same as A
C1: automations sub-group (label 'automations'), in project group
D3: agents section with two top tabs: activity (current pane) | list (D3, default)
Drawer: right context drawer shown on the chat (sessions) section only.
"""
import os, sys, importlib.util

OUT = os.path.dirname(os.path.abspath(__file__))
spec = importlib.util.spec_from_file_location("mockbuild", os.path.join(OUT, "build.py"))
B = importlib.util.module_from_spec(spec)
spec.loader.exec_module(B)

EXTRA_CSS = """
.app.withdrawer{grid-template-columns:68px 288px 1fr 340px}
.drawer{border-left:1px solid var(--border);display:flex;flex-direction:column;min-height:0;overflow:hidden}
.drawer .dhead{display:flex;align-items:center;gap:2px;border-bottom:1px solid var(--border);padding:0 6px}
.drawer .dtab{padding:9px 8px;font-size:10.5px;color:var(--muted);cursor:pointer;border-bottom:2px solid transparent}
.drawer .dtab.on{color:var(--primary);border-bottom-color:var(--primary)}
.drawer .dtab:hover{color:var(--text)}
.drawer .dbody{flex:1;overflow:auto;padding:12px}
.topnotch{display:flex;align-items:center;gap:8px;padding:8px 12px;border-bottom:1px solid var(--border);font-size:11px;color:var(--muted)}
.topnotch .badge{font-size:9px}
.note{font-size:10.5px;color:var(--muted);padding:8px 12px;border-top:1px solid var(--border)}
.wizrow{display:flex;gap:6px;flex-wrap:wrap;margin-top:6px}
"""

def drawer(active="session"):
    tabs = ["session", "plans", "trace", "tasks", "changes"]
    th = "".join(f'<div class="dtab{" on" if t==active else ""}" onclick="dtClick(this)">{t}</div>' for t in tabs)
    return f"""
<div class="drawer">
  <div class="dhead">{th}<span style="flex:1"></span><span class="iconbtn" title="close">&#215;</span></div>
  <div class="dbody">
    <div style="font-size:12.5px;font-weight:600;color:var(--text);margin-bottom:8px">inbound call · +1 605 555 0100 · eve</div>
    <div class="kv">
      <span class="k">id</span><span>session-8f2a1c</span>
      <span class="k">created</span><span>2026-12-28</span>
      <span class="k">last activity</span><span>2026-12-28</span>
      <span class="k">origin</span><span>voice</span>
      <span class="k">employee</span><span>eve</span>
      <span class="k">model</span><span>-</span>
      <span class="k">messages</span><span>8</span>
      <span class="k">project</span><span>-</span>
    </div>
    <div class="hr"></div>
    <div style="font-size:10.5px;color:var(--muted)">drawer shows only on the sessions (chat) section · session specific · hidden on plans, tasks, agents, overwatch, queue, automations</div>
  </div>
</div>"""

DJS = """
function dtClick(el){ var p=el.parentElement; p.querySelectorAll('.dtab').forEach(function(t){t.classList.remove('on')}); el.classList.add('on'); }
function modeChange(el){
  var v = el.value;
  document.querySelectorAll('[data-mode]').forEach(function(p){ p.classList.toggle('hidden', p.getAttribute('data-mode')!==v); });
}
function topTab(el,target){
  var bar=el.parentElement; bar.querySelectorAll('.tab').forEach(function(t){t.classList.remove('on')});
  el.classList.add('on');
  document.querySelectorAll('[data-toppane]').forEach(function(p){ p.classList.toggle('hidden', p.getAttribute('data-toppane')!==target); });
}
"""

def fpage(letter, title, stance, body, section="chat"):
    return f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<title>FINAL · {letter} · {title}</title>
<style>{B.CSS}{EXTRA_CSS}</style></head>
<body data-section="{section}">
<div class="strip"><b>FINAL {letter}</b> <span class="stance">{title} — {stance}</span><span style="margin-left:auto">chosen combination</span></div>
{body}
<div class="toast" id="toast"></div>
<script>{B.JS}{DJS}</script>
</body></html>"""

# --- shared A-column pieces -------------------------------------------------

def mode_switcher():
    return """
    <div style="padding:0 12px 8px;display:flex;align-items:center;gap:6px">
      <span style="font-size:10px;color:var(--muted)">grouping</span>
      <select class="sel-native" onchange="modeChange(this)" style="flex:1">
        <option value="feed">identity feed (default)</option>
        <option value="lanes">three lanes</option>
        <option value="project">project only</option>
      </select>
    </div>"""

def list_feed(voice=True, automations=False):
    vrows = ""
    if voice:
        vrows = (B.row("voice","inbound call · +1 605 555 0100 · eve","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")
                 + B.row("voice","outbound call · +1 605 555 0123 · eve","6 turns · 12m · ended 09:14",True)
                 + B.row("voice","local mic · eve","2 turns · 1m · ended 08:50",True))
    else:
        vrows = '<div class="note">voice calls live under the calling employee: agents → eve → calls</div>'
    auto = ""
    if automations:
        auto = """
      <div class="subhead">automations <span class="line"></span></div>
      <div class="row" style="height:42px" onclick="toast('open automation: nightly triage')">
        <span class="dot run"></span>
        <div class="r-body"><div class="r-top"><span class="r-title">nightly triage</span><span class="badge b-sched">daily 02:00</span><span class="badge b-emp">eve</span></div>
        <div class="r-meta">next 02:00 tomorrow · last ok · 14 runs</div></div>
      </div>
      <div class="row" style="height:42px" onclick="toast('open automation: weekly memo')">
        <span class="dot"></span>
        <div class="r-body"><div class="r-top"><span class="r-title">weekly memo</span><span class="badge b-sched">mon 08:00</span><span class="badge b-emp">rex</span></div>
        <div class="r-meta">next mon 08:00 · paused</div></div>
      </div>"""
    return f"""
    <div class="list" data-mode="feed" data-selgroup>
      <div class="subhead">project <span class="line"></span></div>
      <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">3</span></div>
      {B.row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
      {B.row("proj","consolidation wave A review","40 msgs · 1h",False)}
      {B.row("agent","delegate · explore · repo map","agent child · 3 msgs · 40m",True,extra_badges='<span class="badge b-agent">scout</span>')}
      {auto}
      <div class="subhead">employee <span class="line"></span></div>
      <div class="ghead"><span class="tw">&#9660;</span><span class="gname">eve</span><span class="badge b-emp">employee</span><span class="gcount">1</span></div>
      {B.row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
      {vrows}
    </div>"""

def list_lanes(voice=True):
    vrows = ""
    if voice:
        vrows = (B.row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")
                 + B.row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True))
    return f"""
    <div class="list hidden" data-mode="lanes" data-selgroup>
      <div class="lanes">
        <div class="lane on" onclick="laneClick(this,'projects')">projects</div>
        <div class="lane" onclick="laneClick(this,'employees')">employees</div>
        <div class="lane" onclick="laneClick(this,'agents')">agents</div>
      </div>
      <div data-lanepane="projects">
        <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
        {B.row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
        {B.row("proj","consolidation wave A review","40 msgs · 1h",False)}
      </div>
      <div class="hidden" data-lanepane="employees">
        <div class="ghead"><span class="tw">&#9660;</span><span class="gname">eve</span><span class="badge b-emp">employee</span><span class="gcount">3</span></div>
        {vrows}
        {B.row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
      </div>
      <div class="hidden" data-lanepane="agents">
        <div class="ghead"><span class="tw">&#9660;</span><span class="gname">scout</span><span class="badge b-agent">agent</span><span class="gcount">1</span></div>
        {B.row("agent","delegate · explore · repo map","3 msgs · 40m",True)}
      </div>
    </div>"""

def list_project(voice=True):
    vrows = ""
    if voice:
        vrows = (B.row("voice","inbound call · +1 605 555 0100 · eve","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")
                 + B.row("voice","outbound call · +1 605 555 0123 · eve","6 turns · 12m · ended 09:14",True))
    return f"""
    <div class="list hidden" data-mode="project" data-selgroup>
      <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">3</span></div>
      {B.row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
      {B.row("proj","consolidation wave A review","40 msgs · 1h",False)}
      {B.row("agent","delegate · explore · repo map","agent child · 3 msgs · 40m",True,extra_badges='<span class="badge b-agent">scout</span>')}
      <div class="ghead"><span class="tw">&#9660;</span><span class="gname">unassigned · no project</span><span class="gcount">2</span></div>
      {vrows}
    </div>"""

def sessions_column(voice=True, automations=False, events=True):
    return f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">{'9' if voice else '5'}</span><span class="grow"></span>
    <div class="iconbtn" title="refresh">&#8635;</div><div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
  </div>
  {mode_switcher()}
  <div style="flex:1;overflow:auto;display:flex;flex-direction:column">
  {list_feed(voice=voice, automations=automations)}
  {list_lanes(voice=voice)}
  {list_project(voice=voice)}
  </div>
</div>"""

def chat_main(title, locked=True, project_row=None):
    return B.pane_chat(title, locked=locked)

# --- FINAL 01: sessions column ------------------------------------------------

def build_f1():
    body = f"""<div class="app withdrawer">{B.rail(chat=True)}{sessions_column(voice=True, automations=True)}
{B.pane_chat("inbound call · +1 605 555 0100 · eve", True)}{drawer("session")}</div>"""
    return fpage("A", "sessions column", "identity feed is the default; three lanes and project-only are config options; right drawer on sessions only", body)

# --- FINAL 02: B3 calls tab, column same as A ---------------------------------

def build_f2():
    pane = f"""
<div class="main" data-tabscope>
  {B.topbar("agents / eve / calls")}
  <div class="pane">
    <div class="head" style="display:flex;align-items:center;gap:10px">
      <div><h1>eve</h1><p>employee · secretary · voice legs: local, phone</p></div>
      <span style="flex:1"></span>
      <button class="btn ghost" onclick="toast('paused eve')">pause</button>
      <button class="btn" onclick="toast('edit eve')">edit</button>
    </div>
    <div class="tabs">
      <div class="tab" onclick="tabClick(this,'overview')">overview</div>
      <div class="tab on" onclick="tabClick(this,'calls')">calls</div>
      <div class="tab" onclick="tabClick(this,'sessions')">sessions</div>
      <div class="tab" onclick="tabClick(this,'goals')">goals</div>
    </div>
    <div data-tabpane="overview" class="hidden"><div class="empty">overview pane</div></div>
    <div data-tabpane="calls">
      <div class="card" style="max-width:680px">
        <div style="display:flex;align-items:center;gap:8px">
          <span class="badge b-live">LIVE</span><b>inbound call · +1 605 555 0100</b>
          <span style="flex:1"></span><span class="r-meta">4 turns · 4m 12s</span>
        </div>
        <div class="r-meta" style="margin-top:6px">"caller asked about today's plate; paused triage digest."</div>
        <div style="margin-top:8px;display:flex;gap:6px">
          <button class="btn" onclick="openModal('call-modal')">open call</button>
          <button class="btn ghost" onclick="toast('transcript copied')">copy transcript</button>
        </div>
      </div>
      <div class="hr"></div>
      <div class="card" style="max-width:680px">
        <div style="display:flex;align-items:center;gap:8px"><b>outbound call · +1 605 555 0123</b><span style="flex:1"></span><span class="r-meta">6 turns · 12m · ended 09:14</span></div>
        <div class="r-meta" style="margin-top:6px">"confirmed dentist appointment for tuesday."</div>
      </div>
      <div class="hr"></div>
      <div class="card" style="max-width:680px">
        <div style="display:flex;align-items:center;gap:8px"><b>local mic · eve</b><span style="flex:1"></span><span class="r-meta">2 turns · 1m · ended 08:50</span></div>
      </div>
    </div>
    <div data-tabpane="sessions" class="hidden"><div class="empty">standing chat (emp-sess-eve)</div></div>
    <div data-tabpane="goals" class="hidden"><div class="empty">no goals</div></div>
  </div>
</div>{B.CALL_DIALOG}"""
    body = f"""<div class="app">{B.rail(agents=True)}{sessions_column(voice=False)}{pane}</div>"""
    return fpage("B", "voice calls tab on employee page", "calls live under the employee; session column is the same A view; voice excluded from sessions; no drawer on agents", body, section="agents")

# --- FINAL 03: C1 automations sub-group ---------------------------------------

def build_f3():
    body = f"""<div class="app withdrawer">{B.rail(chat=True)}{sessions_column(voice=True, automations=True)}
{B.pane_chat("fix session column grouping", False)}{drawer("session")}</div>"""
    return fpage("C", "automations sub-group", "project group carries an 'automations' sub-group; automations tab stays the config surface; drawer on sessions only", body)

# --- FINAL 04: D3 additively as a 'list' tab ----------------------------------

def build_f4():
    list_pane = f"""
    <div data-toppane="list">
      <div class="head" style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
        <div><p style="color:var(--muted);font-size:11px">roster + employee dashboard</p></div>
        <span style="flex:1"></span>
        <button class="btn solid" onclick="openModal('new-modal')">+ new employee</button>
      </div>
      <div style="display:grid;grid-template-columns:250px 1fr;gap:12px;align-items:start">
        <div class="card" style="padding:0">
          <div class="list" style="max-height:none">
            <div class="row sel" data-title="eve" onclick="sel(this)"><span class="dot run"></span><div class="r-body"><div class="r-top"><span class="r-title">eve</span><span class="badge b-emp">employee</span></div><div class="r-meta">running call · $0.42 today</div></div></div>
            <div class="row" data-title="rex" onclick="sel(this)"><span class="dot"></span><div class="r-body"><div class="r-top"><span class="r-title">rex</span><span class="badge b-emp">employee</span></div><div class="r-meta">idle · $0.10 today</div></div></div>
            <div class="row" data-title="scout" onclick="sel(this)"><span class="dot run"></span><div class="r-body"><div class="r-top"><span class="r-title">scout</span><span class="badge b-agent">agent</span></div><div class="r-meta">delegated · $0.03 today</div></div></div>
            <div class="row" data-title="mailbot" onclick="sel(this)"><span class="dot"></span><div class="r-body"><div class="r-top"><span class="r-title">mailbot</span><span class="badge b-bot">bot</span></div><div class="r-meta">paused · $0.00 today</div></div></div>
          </div>
        </div>
        <div>
          <div class="head" style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
            <div><h1>eve</h1><p>employee · secretary · voice: qwen3·local + phone</p></div>
            <span style="flex:1"></span>
            <button class="btn ghost" onclick="toast('paused eve')">pause</button>
            <button class="btn" onclick="toast('edit eve')">edit</button>
          </div>
          <div style="display:grid;grid-template-columns:repeat(3,1fr);gap:8px;margin-bottom:8px">
            <div class="card"><div class="subhead">now</div><div><span class="badge b-live">LIVE</span> inbound call · 4m</div><div class="r-meta">+1 605 555 0100</div></div>
            <div class="card"><div class="subhead">today</div><div>$0.42 · 3 runs</div><div class="r-meta">2 goals healthy</div></div>
            <div class="card"><div class="subhead">next</div><div>02:00 · nightly triage</div><div class="r-meta">automation · daily</div></div>
          </div>
          <div class="subhead">recent sessions &amp; calls</div>
          {B.row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
          {B.row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
          {B.row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True)}
          <div class="subhead">constitution</div>
          <div class="card"><div class="kv"><span class="k">tools allowed</span><span>memory_search, project_info, shell_execute</span><span class="k">forbidden</span><span>voice_call</span><span class="k">amend</span><span>frozen · approval required</span></div></div>
        </div>
      </div>
    </div>"""

    activity_pane = f"""
    <div class="hidden" data-toppane="activity">
      <div class="head" style="display:flex;align-items:center;gap:10px;margin-bottom:8px">
        <div><p style="color:var(--muted);font-size:11px">current agents pane: card grid + goals / executions / facts</p></div>
        <span style="flex:1"></span>
        <button class="btn solid" onclick="openModal('new-modal')">+ new employee</button>
      </div>
      {B.agents_grid()}
      <div class="hr"></div>
      <div style="display:flex;gap:12px">
        <div style="flex:1"><div class="subhead">goals · eve</div><div class="card">keep the owner's day on track <span class="badge b-emp">healthy</span><div class="r-meta">gate: make test</div></div></div>
        <div style="flex:1"><div class="subhead">executions</div><div class="card">inbound call · 4m <span class="badge b-live">running</span></div></div>
        <div style="flex:1"><div class="subhead">facts</div><div class="card">prefers short answers</div></div>
      </div>
    </div>"""

    pane = f"""
<div class="main">
  {B.topbar("agents / list")}
  <div class="pane">
    <div class="head" style="display:flex;align-items:center;gap:10px">
      <h1>agents</h1>
      <span style="flex:1"></span>
      <span class="r-meta">employees 2 · agents 1 · bots 1</span>
    </div>
    <div class="tabs">
      <div class="tab" onclick="topTab(this,'activity')">activity</div>
      <div class="tab on" onclick="topTab(this,'list')">list</div>
    </div>
    {list_pane}
    {activity_pane}
  </div>
</div>{B.NEW_MODAL.replace('id="new-modal"','id="new-modal"')}"""
    body = f"""<div class="app nocol">{B.rail(agents=True)}{pane}</div>"""
    return fpage("D", "agents: activity | list tabs", "two top tabs: activity (current pane) and list (D3 roster + dashboard, default); additively, no drawer on agents", body, section="agents")

FILES = {
    "final-a-sessions.html": build_f1,
    "final-b-voice-calls.html": build_f2,
    "final-c-automations.html": build_f3,
    "final-d-agents-tabs.html": build_f4,
}
for name, fn in FILES.items():
    html = fn()
    with open(os.path.join(OUT, name), "w") as f:
        f.write(html)
    print("wrote", name, len(html))
