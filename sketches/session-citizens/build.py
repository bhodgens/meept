#!/usr/bin/env python3
"""Generate the 12 session-citizens mockups (4 surfaces x 3 variants)."""
import os, textwrap

OUT = os.path.dirname(os.path.abspath(__file__))

CSS = """
*{box-sizing:border-box;margin:0;padding:0}
:root{
  --bg:#000;--surface:#1A1A1A;--alt:#2A2A2A;--border:#333;--text:#E0E0E0;
  --muted:#8A93A3;--primary:#FF6600;--pdim:#CC5500;--pglow:#FFAA33;
  --ok:#00FFAA;--warn:#FFCC00;--err:#FF3366;--info:#FFAA33;
}
html,body{height:100%}
body{background:#050403;color:var(--text);
  font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","Source Code Pro",Menlo,monospace;
  font-size:12px;line-height:1.35;-webkit-font-smoothing:antialiased}
.strip{height:30px;display:flex;align-items:center;gap:12px;padding:0 12px;
  background:#120d08;border-bottom:1px solid var(--border);font-size:11px;color:var(--muted)}
.strip b{color:var(--primary);font-weight:600}
.strip .stance{color:var(--text)}
.app{display:grid;grid-template-columns:68px 288px 1fr;height:calc(100vh - 30px)}
.app.nocol{grid-template-columns:68px 1fr}
/* rail */
.rail{border-right:1px solid var(--border);display:flex;flex-direction:column;
  align-items:center;background:linear-gradient(180deg,#0b0806,#070504)}
.rail .brand{height:48px;display:flex;align-items:center;justify-content:center;
  color:var(--primary);font-size:13px;font-weight:600;letter-spacing:.5px;
  border-bottom:1px solid var(--border);width:100%}
.rail .item{width:60px;height:52px;display:flex;flex-direction:column;align-items:center;
  justify-content:center;gap:2px;color:var(--muted);font-size:9.5px;cursor:pointer;position:relative}
.rail .item:hover{color:var(--text)}
.rail .item.on{color:var(--primary);background:rgba(255,102,0,.12);border-radius:4px}
.rail .item.on:before{content:"";position:absolute;left:0;top:0;bottom:0;width:3px;
  background:var(--primary);border-radius:0 2px 2px 0}
.rail .ico{font-size:15px;line-height:1}
.rail .grow{flex:1}
/* column */
.col{border-right:1px solid var(--border);display:flex;flex-direction:column;overflow:hidden}
.col-head{display:flex;align-items:center;gap:8px;padding:12px 12px 8px}
.col-head h2{color:var(--primary);font-size:16px;font-weight:600;letter-spacing:.3px}
.col-head .count{background:var(--alt);color:var(--muted);border-radius:8px;padding:1px 6px;font-size:10px}
.col-head .grow{flex:1}
.iconbtn{width:24px;height:24px;display:flex;align-items:center;justify-content:center;
  border:1px solid var(--border);border-radius:4px;color:var(--primary);cursor:pointer;font-size:13px}
.iconbtn:hover{border-color:var(--primary)}
.pills{display:flex;gap:6px;padding:0 12px 8px;flex-wrap:wrap;align-items:center}
.pill{font-size:10px;color:var(--muted);border:1px solid var(--border);border-radius:10px;
  padding:2px 8px;cursor:pointer;background:transparent}
.pill.on{color:var(--primary);border-color:var(--primary);background:rgba(255,102,0,.12)}
.sel-native{font-size:10px;color:var(--muted);background:var(--surface);border:1px solid var(--border);
  border-radius:4px;padding:2px 4px;font-family:inherit}
.lanes{display:flex;border-bottom:1px solid var(--border);margin:0 0 6px}
.lane{flex:1;text-align:center;padding:7px 0;font-size:10.5px;color:var(--muted);cursor:pointer;
  border-bottom:2px solid transparent}
.lane:hover{color:var(--text)}
.lane.on{color:var(--primary);border-bottom-color:var(--primary)}
.list{flex:1;overflow:auto;padding-bottom:12px}
.ghead{display:flex;align-items:center;gap:6px;padding:8px 12px 4px;font-size:10.5px;
  color:var(--muted);text-transform:none;cursor:pointer}
.ghead .tw{color:var(--muted);font-size:9px;width:10px}
.ghead .gname{color:var(--text);font-weight:600}
.ghead .gcount{color:var(--muted);font-size:10px}
.ghead .badge{margin-left:auto}
.row{display:flex;align-items:center;gap:8px;height:46px;padding:0 8px 0 9px;
  border-left:3px solid transparent;cursor:pointer}
.row:hover{background:var(--alt)}
.row.sel{background:var(--alt);border-left-color:var(--primary)}
.dot{width:6px;height:6px;border-radius:50%;background:var(--muted);flex:none}
.dot.run{background:var(--ok)}
.dot.err{background:var(--err)}
.r-body{flex:1;min-width:0;display:flex;flex-direction:column;gap:2px}
.r-top{display:flex;align-items:center;gap:5px;min-width:0}
.r-title{font-size:11.5px;color:var(--text);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.r-meta{font-size:10px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.badge{font-family:inherit;font-size:9px;border-radius:4px;padding:1px 5px;white-space:nowrap;
  border:1px solid transparent;flex:none}
.b-voice{color:var(--ok);background:rgba(0,255,170,.12)}
.b-emp{color:var(--pglow);background:rgba(255,170,51,.14)}
.b-agent{color:var(--primary);background:rgba(255,102,0,.14)}
.b-bot{color:var(--warn);background:rgba(255,204,0,.12)}
.b-live{color:#000;background:var(--ok);font-weight:600}
.b-sched{color:var(--muted);background:rgba(255,255,255,.06)}
.b-proj{color:var(--muted);background:rgba(255,255,255,.06)}
.b-ro{color:var(--muted);border-color:var(--border)}
.lock{color:var(--muted);font-size:10px;flex:none}
.subhead{padding:8px 12px 3px;font-size:10px;color:var(--muted);display:flex;gap:6px;align-items:center}
.subhead .line{flex:1;height:1px;background:var(--border)}
/* main */
.main{display:flex;flex-direction:column;min-width:0;overflow:hidden}
.topbar{height:48px;display:flex;align-items:center;gap:8px;padding:0 10px;
  border-bottom:1px solid var(--border)}
.crumb{flex:1;color:var(--muted);font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.sbox{height:28px;border:1px solid var(--border);border-radius:4px;display:flex;align-items:center;
  gap:6px;padding:0 8px;color:var(--muted);font-size:11px;max-width:280px;overflow:hidden}
.kbd{border:1px solid var(--border);border-radius:3px;padding:0 4px;font-size:9px;color:var(--muted)}
.conn{height:24px;border:1px solid var(--border);border-radius:4px;display:flex;align-items:center;
  gap:6px;padding:0 8px;font-size:10px}
.conn i{width:8px;height:8px;border-radius:50%;background:var(--ok);display:inline-block}
.pane{flex:1;overflow:auto;padding:16px;display:flex;flex-direction:column;gap:10px}
.head h1{font-size:16px;color:var(--primary);font-weight:600}
.head p{font-size:11px;color:var(--muted);margin-top:2px}
.msg{border:1px solid var(--border);background:var(--surface);border-radius:6px;padding:9px 11px;max-width:82%}
.msg.user{border-color:#4a3826;background:#17110b;align-self:flex-end}
.msg .who{font-size:9.5px;color:var(--muted);margin-bottom:3px}
.msg .txt{font-size:12px;white-space:pre-wrap}
.ro-banner{border:1px dashed var(--border);border-radius:6px;padding:9px 11px;
  display:flex;align-items:center;gap:10px;color:var(--muted);font-size:11px;background:#0f0d0b}
.ro-banner .grow{flex:1}
.btn{border:1px solid var(--primary);color:var(--primary);background:transparent;border-radius:4px;
  padding:5px 10px;font-size:11px;font-family:inherit;cursor:pointer}
.btn:hover{background:rgba(255,102,0,.12)}
.btn.solid{background:var(--primary);color:#000;font-weight:600}
.btn.ghost{border-color:var(--border);color:var(--muted)}
.btn.danger{border-color:var(--err);color:var(--err)}
.composer{border-top:1px solid var(--border);padding:10px 16px;display:flex;gap:8px;align-items:center}
.composer input{flex:1;background:var(--surface);border:1px solid var(--border);border-radius:4px;
  color:var(--muted);padding:8px 10px;font-family:inherit;font-size:11px}
.composer input:disabled{opacity:.6}
.card{border:1px solid var(--border);background:var(--surface);border-radius:8px;padding:12px}
.kv{display:grid;grid-template-columns:110px 1fr;row-gap:4px;column-gap:8px;font-size:11px}
.kv .k{color:var(--muted)}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(290px,1fr));gap:8px}
.ecard{border:1px solid var(--border);background:var(--surface);border-radius:8px;padding:10px;
  display:flex;gap:10px;cursor:pointer;align-items:center}
.ecard:hover{border-color:var(--pdim)}
.ecard.sel{border-color:var(--primary);background:rgba(255,102,0,.08)}
.ecard .eico{width:38px;height:38px;border-radius:8px;display:flex;align-items:center;
  justify-content:center;font-size:20px;background:#111;border:1px solid var(--border)}
.ecard .ebody{flex:1;min-width:0}
.ecard .ename{font-size:12px;color:var(--ok);font-family:"Source Code Pro",Menlo,monospace}
.ecard.sel .ename{color:var(--primary)}
.ecard .eline{font-size:9.5px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.chip{font-size:9px;border-radius:4px;padding:1px 5px;background:rgba(255,255,255,.06);color:var(--muted)}
.chip.paused{color:var(--warn);background:rgba(255,204,0,.12)}
.chip.running{color:var(--ok);background:rgba(0,255,170,.12)}
.hr{height:1px;background:var(--border);margin:4px 0}
.tabs{display:flex;gap:2px;border-bottom:1px solid var(--border);margin-bottom:10px}
.tab{padding:7px 12px;font-size:11px;color:var(--muted);cursor:pointer;border-bottom:2px solid transparent}
.tab:hover{color:var(--text)}
.tab.on{color:var(--primary);border-bottom-color:var(--primary)}
/* modal */
.modal-back{position:fixed;inset:0;background:rgba(0,0,0,.65);display:none;align-items:center;
  justify-content:center;z-index:20}
.modal-back.open{display:flex}
.modal{width:620px;max-height:88vh;overflow:auto;background:var(--surface);border:1px solid var(--primary);
  border-radius:8px;padding:16px}
.modal h3{font-size:14px;color:var(--primary);margin-bottom:10px}
.steps{display:flex;gap:6px;margin-bottom:12px;flex-wrap:wrap}
.step{font-size:10px;color:var(--muted);border:1px solid var(--border);border-radius:10px;padding:2px 8px}
.step.on{color:var(--primary);border-color:var(--primary)}
.field{margin-bottom:9px}
.field label{display:block;font-size:10px;color:var(--muted);margin-bottom:3px}
.field input,.field select,.field textarea{width:100%;background:#111;border:1px solid var(--border);
  border-radius:4px;color:var(--text);padding:6px 8px;font-family:inherit;font-size:11px}
.field textarea{resize:vertical;min-height:54px}
.field .hint{font-size:9.5px;color:var(--muted);margin-top:2px}
.row2{display:grid;grid-template-columns:1fr 1fr;gap:8px}
.modal-foot{display:flex;justify-content:flex-end;gap:8px;margin-top:12px}
.toast{position:fixed;bottom:16px;right:16px;background:var(--surface);border:1px solid var(--primary);
  border-radius:6px;padding:8px 12px;font-size:11px;display:none;z-index:30}
.toast.show{display:block}
.hidden{display:none !important}
.empty{color:var(--muted);font-size:11px;padding:8px 0}
a{color:var(--primary);text-decoration:none}
"""

JS = """
function sel(el){
  var row=el.closest('[data-selgroup]');
  if(row){ row.querySelectorAll('.sel').forEach(function(n){n.classList.remove('sel')}); }
  el.classList.add('sel');
  var t=el.getAttribute('data-title');
  var c=document.getElementById('crumb');
  if(c && t){ c.textContent = (document.body.getAttribute('data-section')||'chat') + ' / ' + t; }
  var ro=document.getElementById('ro-banner');
  if(ro){ ro.classList.toggle('hidden', el.getAttribute('data-locked')!=='1'); }
  var inp=document.getElementById('composer-input');
  if(inp){ inp.disabled = el.getAttribute('data-locked')==='1'; inp.placeholder = inp.disabled ? 'read-only · press interject to type' : 'message the session…'; }
}
function roToggle(){
  var ro=document.getElementById('ro-banner');
  var inp=document.getElementById('composer-input');
  if(!ro||!inp) return;
  var on = inp.disabled;
  inp.disabled = !on;
  if(on){ inp.placeholder='interjecting into this session…'; toast('interject mode on · your message goes to the conversation'); }
  else { inp.placeholder='read-only · press interject to type'; }
}
function openModal(id){ var m=document.getElementById(id); if(m) m.classList.add('open'); }
function closeModal(id){ var m=document.getElementById(id); if(m) m.classList.remove('open'); }
function tabClick(el,target){
  var bar=el.parentElement; bar.querySelectorAll('.tab').forEach(function(t){t.classList.remove('on')});
  el.classList.add('on');
  var scope=el.closest('[data-tabscope]')||document;
  scope.querySelectorAll('[data-tabpane]').forEach(function(p){ p.classList.toggle('hidden', p.getAttribute('data-tabpane')!==target); });
}
function laneClick(el,target){
  var bar=el.parentElement; bar.querySelectorAll('.lane').forEach(function(t){t.classList.remove('on')});
  el.classList.add('on');
  var scope=el.closest('[data-lanescope]')||document;
  scope.querySelectorAll('[data-lanepane]').forEach(function(p){ p.classList.toggle('hidden', p.getAttribute('data-lanepane')!==target); });
}
function pillClick(el){ var p=el.parentElement; p.querySelectorAll('.pill').forEach(function(x){x.classList.remove('on')}); el.classList.add('on'); }
function toast(msg){
  var t=document.getElementById('toast'); if(!t) return;
  t.textContent=msg; t.classList.add('show');
  clearTimeout(window._tt); window._tt=setTimeout(function(){t.classList.remove('show')},2200);
}
"""

RAIL = """
<div class="rail">
  <div class="brand">meept</div>
  <div class="item{chat_on}"><span class="ico">&#128172;</span>chat</div>
  <div class="item"><span class="ico">&#9776;</span>plans</div>
  <div class="item"><span class="ico">&#10003;</span>tasks</div>
  <div class="item{agents_on}"><span class="ico">&#129302;</span>agents</div>
  <div class="item"><span class="ico">&#128065;</span>overwatch</div>
  <div class="item"><span class="ico">&#9776;</span>queue</div>
  <div class="item{auto_on}"><span class="ico">&#9719;</span>automations</div>
  <div class="grow"></div>
  <div class="item"><span class="ico">&#128295;</span>tools</div>
  <div class="item"><span class="ico">&#9881;</span>settings</div>
</div>
"""

def rail(chat=False, agents=False, auto=False):
    return RAIL.format(chat_on=" on" if chat else "", agents_on=" on" if agents else "",
                       auto_on=" on" if auto else "")

def topbar(crumb):
    return f"""
<div class="topbar">
  <div class="crumb" id="crumb">{crumb}</div>
  <div class="sbox">&#128269; search sessions, plans, tasks… <span class="kbd">cmd k</span></div>
  <div class="kbd">find</div>
  <div class="kbd">&#9636;</div>
  <div class="conn"><i></i>connected</div>
</div>"""

def composer(locked=True, banner_extra=""):
    hid = "" if locked else " hidden"
    dis = " disabled" if locked else ""
    ph = "read-only · press interject to type" if locked else "message the session…"
    return f"""
<div class="ro-banner{hid}" id="ro-banner">
  <span>read-only session · transcript live · no human steering</span>
  <span class="grow"></span>{banner_extra}
  <button class="btn" onclick="roToggle()">interject</button>
</div>
<div class="composer">
  <input id="composer-input"{dis} placeholder="{ph}">
  <button class="btn solid">send</button>
</div>"""

def strip(letter, title, stance):
    return f'<div class="strip"><b>{letter}</b> <span class="stance">{title} — {stance}</span><span style="margin-left:auto">mockup · <a href="README.md">readme</a></span></div>'

def page(letter, title, stance, body, section="chat", extra=""):
    return f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<title>{letter} · {title}</title>
<style>{CSS}</style>
</head>
<body data-section="{section}">
{strip(letter, title, stance)}
{body}
<div class="toast" id="toast"></div>
<script>{JS}</script>
{extra}
</body></html>
"""

# ---------------------------------------------------------------------------
# Reusable data snippets (realistic content)
# ---------------------------------------------------------------------------

def row(kind, title, meta, locked, extra_badges="", dot=""):
    glyph = {"voice": '<span class="badge b-voice">voice</span>',
             "emp": '<span class="badge b-emp">employee</span>',
             "agent": '<span class="badge b-agent">agent</span>',
             "bot": '<span class="badge b-bot">bot</span>',
             "proj": ""}[kind]
    lock = '<span class="lock">&#128274;</span>' if locked else ""
    return f"""<div class="row" data-selgroup data-title="{title}" data-locked="{'1' if locked else '0'}" onclick="sel(this)">
  <span class="dot {dot}"></span>
  <div class="r-body">
    <div class="r-top"><span class="r-title">{title}</span>{glyph}{extra_badges}{lock}</div>
    <div class="r-meta">{meta}</div>
  </div>
</div>"""

# ---------------------------------------------------------------------------
# A — session column
# ---------------------------------------------------------------------------

def col_a1():
    return f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="refresh">&#8635;</div><div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
    <select class="sel-native" title="origin filter" style="margin-left:auto">
      <option>origin: all</option><option>origin: human</option><option>origin: voice</option>
      <option>origin: employee</option><option>origin: agent</option><option>origin: other</option>
    </select>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">4</span><span class="badge b-sched">1 scheduled</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    {row("emp","eve · standing chat","employee session · 2 msgs · 25m",True,extra_badges='<span class="badge b-emp">eve</span>')}
    {row("agent","delegate · explore · repo map","agent child · 3 msgs · 40m",True,extra_badges='<span class="badge b-agent">scout</span>')}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">strategist-usa</span><span class="gcount">1</span></div>
    {row("proj","weekly market memo","23 msgs · 1d",False)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">unassigned · no project</span><span class="gcount">3</span><span class="badge b-voice">voice</span></div>
    {row("voice","inbound call · +1 605 555 0100 · eve","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
    {row("voice","outbound call · +1 605 555 0123 · eve","6 turns · 12m · ended 09:14",True)}
    {row("voice","local mic · eve","2 turns · 1m · ended 08:50",True)}
  </div>
</div>"""

def pane_chat(title, locked=True, msgs=None):
    msgs = msgs or [
        ("user","caller","hi eve, what is on my plate today?"),
        ("assistant","eve","two things: the nightly triage ran at 02:00 and flagged 3 findings. the meept build is red on the lint gate."),
        ("user","caller","ok, pause the triage mail until i review."),
        ("assistant","eve","paused. i will hold the digest until you say resume."),
    ]
    m = "".join(f'<div class="msg {w}"><div class="who">{who}</div><div class="txt">{t}</div></div>'
                for w,who,t in msgs)
    btn = '<button class="btn ghost" onclick="toast(\'transcript copied\')">copy transcript</button>' if locked else ""
    banner_extra = '<button class="btn danger" onclick="toast(\'hangup sent\')">hang up</button>' if locked and "call" in title else ""
    return f"""
<div class="main">
  {topbar("chat / " + title)}
  <div class="pane">{m}</div>
  {composer(locked=locked, banner_extra=btn + banner_extra)}
</div>"""

def build_a1():
    return page("A1","tagged rows","one project list; non-human rows carry origin glyph, owner name and a lock",
                f'<div class="app">{rail(chat=True)}{col_a1()}{pane_chat("inbound call · +1 605 555 0100 · eve", True)}</div>')

def build_a2():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div data-lanescope>
  <div class="lanes">
    <div class="lane on" onclick="laneClick(this,'projects')">projects</div>
    <div class="lane" onclick="laneClick(this,'employees')">employees</div>
    <div class="lane" onclick="laneClick(this,'agents')">agents</div>
  </div>
  <div class="list" data-lanepane="projects" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">strategist-usa</span><span class="gcount">1</span></div>
    {row("proj","weekly market memo","23 msgs · 1d",False)}
  </div>
  <div class="list hidden" data-lanepane="employees" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">eve</span><span class="badge b-emp">employee</span><span class="gcount">3</span><span class="badge b-live">LIVE</span></div>
    {row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
    {row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
    {row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">rex</span><span class="badge b-emp">employee</span><span class="gcount">1</span></div>
    {row("emp","standing chat","emp-sess-rex · 5 msgs · 2h",True)}
  </div>
  <div class="list hidden" data-lanepane="agents" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">scout</span><span class="badge b-agent">agent</span><span class="gcount">1</span></div>
    {row("agent","delegate · explore · repo map","3 msgs · 40m",True)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">mailbot</span><span class="badge b-bot">bot</span><span class="gcount">0</span></div>
    <div class="empty">no sessions yet</div>
  </div>
  </div>
</div>"""
    return page("A2","three lanes","column lanes: projects | employees | agents as first-class peers",
                f'<div class="app">{rail(chat=True)}{col}{pane_chat("inbound call · +1 605 555 0100 · eve", True)}</div>')

def build_a3():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
  </div>
  <div class="list" data-selgroup>
    <div class="subhead">project <span class="line"></span></div>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">3</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    {row("agent","delegate · explore · repo map","agent child · 3 msgs · 40m",True,extra_badges='<span class="badge b-agent">scout</span>')}
    <div class="subhead">employee <span class="line"></span></div>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">eve</span><span class="badge b-emp">employee</span><span class="gcount">3</span></div>
    {row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
    {row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
    {row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True)}
  </div>
</div>"""
    return page("A3","identity feed","one recency feed; groups keyed by owner (project or employee); locks mark read-only",
                f'<div class="app">{rail(chat=True)}{col}{pane_chat("inbound call · +1 605 555 0100 · eve", True)}</div>')

# ---------------------------------------------------------------------------
# B — voice
# ---------------------------------------------------------------------------

CALL_DIALOG = """
<div class="modal-back" id="call-modal">
  <div class="modal" style="width:560px">
    <h3>call · inbound · +1 605 555 0100</h3>
    <div class="kv">
      <span class="k">employee</span><span>eve <span class="badge b-emp">employee</span></span>
      <span class="k">session</span><span>session-8f2a1c <span class="badge b-ro">read-only</span></span>
      <span class="k">state</span><span><span class="badge b-live">LIVE</span> since 09:21 · 4m 12s</span>
      <span class="k">leg</span><span>local + phone (qwen3 tts · deepgram stt)</span>
      <span class="k">turns</span><span>4 caller · 4 eve</span>
      <span class="k">summary</span><span>caller asked about today's plate; paused triage digest.</span>
    </div>
    <div class="hr"></div>
    <div style="display:flex;flex-direction:column;gap:6px">
      <div class="msg user"><div class="who">caller · 09:22</div><div class="txt">hi eve, what is on my plate today?</div></div>
      <div class="msg"><div class="who">eve · 09:22</div><div class="txt">two things: the nightly triage flagged 3 findings, and the meept lint gate is red.</div></div>
    </div>
    <div class="hr"></div>
    <div class="ro-banner" style="border-style:solid">
      <span>listen only · no typed steering during a live call</span>
      <span class="grow"></span>
      <button class="btn danger" onclick="toast('hangup sent')">hang up</button>
    </div>
    <div class="modal-foot"><button class="btn ghost" onclick="closeModal('call-modal')">close</button></div>
  </div>
</div>"""

def build_b1():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">eve calls</span><span class="badge b-emp">employee</span><span class="gcount">3</span></div>
    {row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
    {row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True)}
    {row("voice","local mic · eve","2 turns · 1m · ended 08:50",True)}
  </div>
</div>"""
    body = f'<div class="app">{rail(chat=True)}{col}{pane_chat("inbound call · +1 605 555 0100 · eve", True)}</div>{CALL_DIALOG}'
    extra = """<script>
document.querySelectorAll('.row').forEach(function(r){ if(r.getAttribute('data-title').indexOf('inbound call')>=0){ r.addEventListener('click',function(){openModal('call-modal')}); }});
openModal('call-modal');
</script>"""
    return page("B1","employee-grouped voice bucket","voice sessions grouped under the calling employee; auto description; call card + read-only dialog",
                body, extra=extra)

def build_b2():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">no project</span><span class="gcount">3</span></div>
    {row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-emp">eve</span><span class="badge b-live">LIVE</span>',dot="run")}
    {row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True,extra_badges='<span class="badge b-emp">eve</span>')}
    {row("voice","local mic","2 turns · 1m · ended 08:50",True,extra_badges='<span class="badge b-emp">eve</span>')}
  </div>
</div>"""
    body = f'<div class="app">{rail(chat=True)}{col}{pane_chat("inbound call · +1 605 555 0100 · eve", True)}</div>{CALL_DIALOG}'
    extra = """<script>
document.querySelectorAll('.row').forEach(function(r){ if(r.getAttribute('data-title').indexOf('inbound call')>=0){ r.addEventListener('click',function(){openModal('call-modal')}); }});
</script>"""
    return page("B2","flat list + employee badge","voice rows stay in the shared list; owner badge and auto description identify them; no separate bucket",
                body, extra=extra)

def build_b3():
    pane = f"""
<div class="main" data-tabscope>
  {topbar("agents / eve / calls")}
  <div class="pane">
    <div class="head"><h1>eve</h1><p>employee · secretary · voice legs: local, phone</p></div>
    <div class="tabs">
      <div class="tab" onclick="tabClick(this,'overview')">overview</div>
      <div class="tab on" onclick="tabClick(this,'calls')">calls</div>
      <div class="tab" onclick="tabClick(this,'sessions')">sessions</div>
      <div class="tab" onclick="tabClick(this,'goals')">goals</div>
    </div>
    <div data-tabpane="overview" class="hidden"><div class="empty">overview pane</div></div>
    <div data-tabpane="calls">
      <div class="card" style="max-width:640px">
        <div style="display:flex;align-items:center;gap:8px">
          <span class="badge b-live">LIVE</span>
          <b>inbound call · +1 605 555 0100</b>
          <span class="grow" style="flex:1"></span>
          <span class="r-meta">4 turns · 4m 12s</span>
        </div>
        <div class="r-meta" style="margin-top:6px">"caller asked about today's plate; paused triage digest."</div>
        <div style="margin-top:8px;display:flex;gap:6px">
          <button class="btn" onclick="openModal('call-modal')">open call</button>
          <button class="btn ghost" onclick="toast('transcript copied')">copy transcript</button>
        </div>
      </div>
      <div class="hr"></div>
      <div class="card" style="max-width:640px">
        <div style="display:flex;align-items:center;gap:8px">
          <b>outbound call · +1 605 555 0123</b>
          <span style="flex:1"></span>
          <span class="r-meta">6 turns · 12m · ended 09:14</span>
        </div>
        <div class="r-meta" style="margin-top:6px">"confirmed dentist appointment for tuesday."</div>
      </div>
      <div class="hr"></div>
      <div class="card" style="max-width:640px">
        <div style="display:flex;align-items:center;gap:8px">
          <b>local mic · eve</b>
          <span style="flex:1"></span>
          <span class="r-meta">2 turns · 1m · ended 08:50</span>
        </div>
      </div>
    </div>
    <div data-tabpane="sessions" class="hidden"><div class="empty">standing chat (emp-sess-eve)</div></div>
    <div data-tabpane="goals" class="hidden"><div class="empty">no goals</div></div>
  </div>
</div>{CALL_DIALOG}"""
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">3</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
    <select class="sel-native" title="origin filter" style="margin-left:auto">
      <option>origin: human</option><option>origin: all</option><option>origin: voice</option>
    </select>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">strategist-usa</span><span class="gcount">1</span></div>
    {row("proj","weekly market memo","23 msgs · 1d",False)}
    <div class="empty" style="padding:10px 12px">voice calls live under the calling employee (agents → eve → calls)</div>
  </div>
</div>"""
    return page("B3","calls tab on the employee page","voice isolated out of the session column by default; calls belong to the employee; drill-down inside the employee page",
                f'<div class="app">{rail(agents=True)}{col}{pane}</div>', section="agents")

# ---------------------------------------------------------------------------
# C — automations
# ---------------------------------------------------------------------------

def build_c1():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
    <span class="pill" onclick="pillClick(this)">needs review</span>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">3</span><span class="badge b-sched">scheduled 2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
    <div class="subhead">scheduled <span class="line"></span></div>
    <div class="row" onclick="toast('open automation: nightly triage')" style="height:42px">
      <span class="dot run"></span>
      <div class="r-body">
        <div class="r-top"><span class="r-title">nightly triage</span><span class="badge b-sched">daily 02:00</span><span class="badge b-emp">eve</span></div>
        <div class="r-meta">next 02:00 tomorrow · last ok · 14 runs</div>
      </div>
    </div>
    <div class="row" onclick="toast('open automation: weekly memo')" style="height:42px">
      <span class="dot"></span>
      <div class="r-body">
        <div class="r-top"><span class="r-title">weekly memo</span><span class="badge b-sched">mon 08:00</span><span class="badge b-emp">rex</span></div>
        <div class="r-meta">next mon 08:00 · paused</div>
      </div>
    </div>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">strategist-usa</span><span class="gcount">1</span></div>
    {row("proj","weekly market memo","23 msgs · 1d",False)}
  </div>
</div>"""
    return page("C1","scheduled sub-group per project","project group gains a 'scheduled' sub-group with next-run, cadence and owner; automations tab stays config",
                f'<div class="app">{rail(chat=True)}{col}{pane_chat("fix session column grouping", False)}</div>')

def build_c2():
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">8</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div data-lanescope>
  <div class="lanes">
    <div class="lane on" onclick="laneClick(this,'projects')">projects</div>
    <div class="lane" onclick="laneClick(this,'automations')">automations</div>
  </div>
  <div class="list" data-lanepane="projects" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
  </div>
  <div class="list hidden" data-lanepane="automations">
    <div class="subhead">active <span class="line"></span></div>
    <div class="row" onclick="toast('open automation: nightly triage')">
      <span class="dot run"></span>
      <div class="r-body">
        <div class="r-top"><span class="r-title">nightly triage</span><span class="badge b-sched">meept</span><span class="badge b-emp">eve</span></div>
        <div class="r-meta">daily 02:00 · next in 16h · last ok</div>
      </div>
    </div>
    <div class="subhead">paused <span class="line"></span></div>
    <div class="row" onclick="toast('open automation: weekly memo')">
      <span class="dot"></span>
      <div class="r-body">
        <div class="r-top"><span class="r-title">weekly memo</span><span class="badge b-sched">meept</span><span class="badge b-emp">rex</span></div>
        <div class="r-meta">mon 08:00 · paused</div>
      </div>
    </div>
    <div class="subhead">unassigned <span class="line"></span></div>
    <div class="row" onclick="toast('open automation: inbox sweep')">
      <span class="dot"></span>
      <div class="r-body">
        <div class="r-top"><span class="r-title">inbox sweep</span><span class="badge b-sched">no project</span></div>
        <div class="r-meta">hourly · last err at 07:00</div>
      </div>
    </div>
  </div>
  </div>
</div>"""
    return page("C2","separate rail lane","automations as a peer lane in the column, each row tagged with its project; status buckets active/paused",
                f'<div class="app">{rail(chat=True)}{col}{pane_chat("fix session column grouping", False)}</div>')

def build_c3():
    pane = f"""
<div class="main" data-tabscope>
  {topbar("plans / meept")}
  <div class="pane">
    <div class="head"><h1>meept</h1><p>/Users/caimlas/git/meept · 3 active sessions · 2 automations</p></div>
    <div class="tabs">
      <div class="tab" onclick="tabClick(this,'overview')">overview</div>
      <div class="tab" onclick="tabClick(this,'sessions')">sessions</div>
      <div class="tab on" onclick="tabClick(this,'automations')">automations</div>
      <div class="tab" onclick="tabClick(this,'members')">members</div>
    </div>
    <div data-tabpane="overview" class="hidden"><div class="empty">overview</div></div>
    <div data-tabpane="sessions" class="hidden"><div class="empty">sessions in this project</div></div>
    <div data-tabpane="automations">
      <div class="card" style="max-width:680px">
        <div style="display:flex;align-items:center;gap:8px">
          <b>nightly triage</b><span class="badge b-sched">daily 02:00</span><span class="badge b-emp">eve</span>
          <span style="flex:1"></span>
          <button class="btn ghost" onclick="toast('paused nightly triage')">pause</button>
          <button class="btn" onclick="toast('open automation detail')">open</button>
        </div>
        <div class="r-meta" style="margin-top:6px">runs in meept root · next 02:00 tomorrow · last ok (14 runs)</div>
      </div>
      <div class="hr"></div>
      <div class="card" style="max-width:680px">
        <div style="display:flex;align-items:center;gap:8px">
          <b>weekly memo</b><span class="badge b-sched">mon 08:00</span><span class="badge b-emp">rex</span>
          <span style="flex:1"></span>
          <button class="btn ghost" onclick="toast('resumed weekly memo')">resume</button>
          <button class="btn" onclick="toast('open automation detail')">open</button>
        </div>
        <div class="r-meta" style="margin-top:6px">runs in meept root · paused</div>
      </div>
    </div>
    <div data-tabpane="members" class="hidden"><div class="empty">eve, rex, scout</div></div>
  </div>
</div>"""
    col = f"""
<div class="col">
  <div class="col-head"><h2>sessions</h2><span class="count">3</span><span class="grow"></span>
    <div class="iconbtn" title="new session">+</div></div>
  <div class="pills">
    <span class="pill on" onclick="pillClick(this)">all</span>
    <span class="pill" onclick="pillClick(this)">active</span>
  </div>
  <div class="list" data-selgroup>
    <div class="ghead"><span class="tw">&#9660;</span><span class="gname">meept</span><span class="gcount">2</span></div>
    {row("proj","fix session column grouping","8 msgs · 3m",False,dot="run")}
    {row("proj","consolidation wave A review","40 msgs · 1h",False)}
  </div>
</div>"""
    return page("C3","project detail tab","session column untouched; automations live in the project detail surface with pause/resume and open",
                f'<div class="app">{rail(chat=True)}{col}{pane}</div>')

# ---------------------------------------------------------------------------
# D — agents tab + new employee modal
# ---------------------------------------------------------------------------

NEW_MODAL = """
<div class="modal-back" id="new-modal">
  <div class="modal">
    <h3>new employee</h3>
    <div class="steps">
      <span class="step on">1 type</span><span class="step">2 identity</span><span class="step">3 model</span>
      <span class="step">4 tools + constitution</span><span class="step">5 voice</span><span class="step">6 goal + trigger</span>
    </div>
    <div class="field">
      <label>kind</label>
      <div style="border:1px solid var(--border);border-radius:4px;padding:6px 8px;font-size:11px;color:var(--text)">employee · constitution-backed (constitution + goal loop + audit)</div>
      <div class="hint">only employees are hired here. role agents come from config/agents/*/AGENT.md; legacy plain bots are migrated with "meept agents migrate"</div>
    </div>
    <div class="row2">
      <div class="field"><label>id</label><input value="eve" placeholder="lowercase, stable"></div>
      <div class="field"><label>name</label><input value="eve" placeholder="display name"></div>
    </div>
    <div class="field"><label>role</label><input value="secretary · day brief, calls, triage follow-up"></div>
    <div class="field"><label>prompt (constitution)</label><textarea placeholder="what this employee is for, tone, boundaries…"></textarea></div>
    <div class="row2">
      <div class="field"><label>model</label><select><option>default (inherit)</option><option>claude-sonnet</option><option>local</option></select></div>
      <div class="field"><label>tier</label><select><option>default</option><option>fast</option></select></div>
    </div>
    <div class="field"><label>tools allowed</label><input value="memory_search, project_info, shell_execute">
      <div class="hint">allow-list; empty inherits the full default toolset; tools forbidden is a separate deny list</div></div>
    <div class="row2">
      <div class="field"><label>voice legs</label><select><option>local + phone</option><option>local</option><option>none</option></select></div>
      <div class="field"><label>tts voice</label><input value="qwen3 · eve"></div>
    </div>
    <div class="row2">
      <div class="field"><label>goal</label><input value="keep the owner's day on track"></div>
      <div class="field"><label>trigger</label><select><option>manual</option><option>schedule: daily 07:00</option><option>inbound call</option></select></div>
    </div>
    <div class="modal-foot">
      <button class="btn ghost" onclick="closeModal('new-modal')">cancel</button>
      <button class="btn solid" onclick="closeModal('new-modal');toast('posted: POST /api/v1/agents')">create employee</button>
    </div>
  </div>
</div>"""

def agents_grid():
    return f"""
<div class="grid">
  <div class="ecard sel" onclick="toast('selected eve')">
    <div class="eico">&#128483;</div>
    <div class="ebody"><div class="ename">eve</div>
      <div class="eline">employee · active 1 · $0.42 · voice: qwen3·local + phone</div>
      <div class="eline">drift: 0.12 · findings: 0 · last run: 09:14</div></div>
    <span class="r-meta">runs: 1</span>
  </div>
  <div class="ecard" onclick="toast('selected rex')">
    <div class="eico">&#128736;</div>
    <div class="ebody"><div class="ename">rex</div>
      <div class="eline">employee · active 0 · $0.10 · voice: none</div>
      <div class="eline">drift: 0.04 · findings: 1 · last run: 08:20</div></div>
    <span class="r-meta">runs: 0</span>
  </div>
  <div class="ecard" onclick="toast('selected scout')">
    <div class="eico">&#128269;</div>
    <div class="ebody"><div class="ename">scout</div>
      <div class="eline">agent · active 1 · $0.03</div>
      <div class="eline">drift: 0.00 · findings: 0 · last run: 09:21</div></div>
    <span class="r-meta">runs: 1</span>
  </div>
  <div class="ecard" onclick="toast('selected mailbot')">
    <div class="eico">&#9993;</div>
    <div class="ebody"><div class="ename">mailbot</div>
      <div class="eline">bot · active 0 · $0.00 · scheduled 1</div>
      <div class="eline">drift: 0.00 · findings: 0 · last run: never</div></div>
    <span class="r-meta">runs: 0</span>
  </div>
</div>"""

def build_d1():
    pane = f"""
<div class="main">
  {topbar("agents")}
  <div class="pane">
    <div class="head" style="display:flex;align-items:center;gap:10px">
      <div><h1>agents</h1><p>employees 2 · agents 1 · bots 1</p></div>
      <span style="flex:1"></span>
      <button class="btn ghost">paused only</button>
      <button class="btn solid" onclick="openModal('new-modal')">+ new employee</button>
    </div>
    {agents_grid()}
    <div class="hr"></div>
    <div style="display:flex;gap:12px">
      <div style="flex:1"><div class="subhead">goals · eve</div>
        <div class="card">keep the owner's day on track <span class="badge b-emp">healthy</span>
          <div class="r-meta">gate: make test</div></div></div>
      <div style="flex:1"><div class="subhead">executions</div>
        <div class="card">inbound call · 4m <span class="badge b-live">running</span></div></div>
      <div style="flex:1"><div class="subhead">facts</div>
        <div class="card">prefers short answers</div></div>
    </div>
  </div>
</div>{NEW_MODAL}"""
    extra = "<script>openModal('new-modal');</script>"
    return page("D1","grid + wizard modal","current card grid kept; headcount strip and a '+ new employee' wizard modal with type, identity, tools, voice, trigger",
                f'<div class="app">{rail(agents=True)}<div></div>{pane}</div>'.replace('<div></div>','').replace('class="app"','class="app nocol"'), section="agents", extra=extra)

def build_d2():
    pane = f"""
<div class="main">
  {topbar("agents")}
  <div class="pane">
    <div class="head" style="display:flex;align-items:center;gap:10px">
      <div><h1>agents</h1><p>work-first: what each employee is doing now, what it costs, what runs next</p></div>
      <span style="flex:1"></span>
      <button class="btn solid" onclick="openModal('new-modal')">+ new employee</button>
    </div>
    <div class="card" style="padding:0">
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:8px 12px;color:var(--muted);font-size:10px;border-bottom:1px solid var(--border)">
        <span>name</span><span>now</span><span>today</span><span>last run</span><span>next</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open eve')">
        <span><b style="color:var(--ok)">eve</b> <span class="badge b-emp">employee</span> <span class="chip running">running</span></span>
        <span>inbound call · +1 605 555 0100 · 4m</span>
        <span>$0.42</span><span>09:14</span><span>daily 02:00 · triage</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open rex')">
        <span><b style="color:var(--ok)">rex</b> <span class="badge b-emp">employee</span> <span class="chip">idle</span></span>
        <span>no active work</span>
        <span>$0.10</span><span>08:20</span><span>mon 08:00 · weekly memo</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open scout')">
        <span><b style="color:var(--primary)">scout</b> <span class="badge b-agent">agent</span> <span class="chip running">delegated</span></span>
        <span>delegate · explore · repo map (from meept)</span>
        <span>$0.03</span><span>09:21</span><span>no schedule</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;cursor:pointer" onclick="toast('open mailbot')">
        <span><b style="color:var(--warn)">mailbot</b> <span class="badge b-bot">bot</span> <span class="chip paused">paused</span></span>
        <span>no active work</span>
        <span>$0.00</span><span>never</span><span>hourly · inbox sweep</span>
      </div>
    </div>
    <div class="hr"></div>
    <div style="display:flex;gap:12px">
      <div style="flex:1"><div class="subhead">selected: eve</div>
        <div class="card">
          <div class="tabs"><div class="tab on">goals</div><div class="tab">executions</div><div class="tab">calls</div><div class="tab">sessions</div><div class="tab">constitution</div></div>
          <div class="kv"><span class="k">goal</span><span>keep the owner's day on track · healthy</span>
            <span class="k">voice legs</span><span>qwen3·local + phone</span>
            <span class="k">tools</span><span>memory_search, project_info, shell_execute, voice_call</span></div>
        </div></div>
    </div>
  </div>
</div>{NEW_MODAL}"""
    return page("D2","work-first employee list","table of employees: current work, today cost, last run, next schedule; detail pane with tabs; same create modal",
                f'<div class="app">{rail(agents=True)}<div class="pane" style="border-left:1px solid var(--border)"></div>'.replace('</div></div>','') + 'missing', section="agents") if False else None

def build_d2_fixed():
    pane = f"""
<div class="main">
  {topbar("agents")}
  <div class="pane">
    <div class="head" style="display:flex;align-items:center;gap:10px">
      <div><h1>agents</h1><p>work-first: what each employee is doing now, what it costs, what runs next</p></div>
      <span style="flex:1"></span>
      <button class="btn solid" onclick="openModal('new-modal')">+ new employee</button>
    </div>
    <div class="card" style="padding:0">
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:8px 12px;color:var(--muted);font-size:10px;border-bottom:1px solid var(--border)">
        <span>name</span><span>now</span><span>today</span><span>last run</span><span>next</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open eve')">
        <span><b style="color:var(--ok)">eve</b> <span class="badge b-emp">employee</span> <span class="chip running">running</span></span>
        <span>inbound call · +1 605 555 0100 · 4m</span>
        <span>$0.42</span><span>09:14</span><span>daily 02:00 · triage</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open rex')">
        <span><b style="color:var(--ok)">rex</b> <span class="badge b-emp">employee</span> <span class="chip">idle</span></span>
        <span>no active work</span>
        <span>$0.10</span><span>08:20</span><span>mon 08:00 · weekly memo</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;border-bottom:1px solid var(--border);cursor:pointer" onclick="toast('open scout')">
        <span><b style="color:var(--primary)">scout</b> <span class="badge b-agent">agent</span> <span class="chip running">delegated</span></span>
        <span>delegate · explore · repo map (from meept)</span>
        <span>$0.03</span><span>09:21</span><span>no schedule</span>
      </div>
      <div style="display:grid;grid-template-columns:180px 1fr 90px 80px 140px;gap:8px;padding:10px 12px;align-items:center;cursor:pointer" onclick="toast('open mailbot')">
        <span><b style="color:var(--warn)">mailbot</b> <span class="badge b-bot">bot</span> <span class="chip paused">paused</span></span>
        <span>no active work</span>
        <span>$0.00</span><span>never</span><span>hourly · inbox sweep</span>
      </div>
    </div>
    <div class="hr"></div>
    <div class="subhead">selected: eve</div>
    <div class="card">
      <div class="tabs"><div class="tab on">goals</div><div class="tab">executions</div><div class="tab">calls</div><div class="tab">sessions</div><div class="tab">constitution</div></div>
      <div class="kv"><span class="k">goal</span><span>keep the owner's day on track · healthy</span>
        <span class="k">voice legs</span><span>qwen3·local + phone</span>
        <span class="k">tools</span><span>memory_search, project_info, shell_execute, voice_call</span></div>
    </div>
  </div>
</div>{NEW_MODAL}"""
    return page("D2","work-first employee list","table of employees: current work, today cost, last run, next schedule; detail pane with tabs; same create modal",
                f'<div class="app nocol">{rail(agents=True)}{pane}</div>', section="agents")

def build_d3():
    body = f"""
<div class="app nocol">
  {rail(agents=True)}
  <div class="main">
    {topbar("agents / eve")}
    <div style="display:grid;grid-template-columns:240px 1fr;flex:1;min-height:0">
      <div style="border-right:1px solid var(--border);overflow:auto">
        <div style="display:flex;align-items:center;gap:8px;padding:12px 12px 8px">
          <h2 style="color:var(--primary);font-size:16px">agents</h2><span style="flex:1"></span>
          <button class="btn solid" onclick="openModal('new-modal')" style="padding:3px 7px">+ new</button>
        </div>
        <div class="list">
          <div class="row sel" data-title="eve" onclick="sel(this)"><span class="dot run"></span><div class="r-body"><div class="r-top"><span class="r-title">eve</span><span class="badge b-emp">employee</span></div><div class="r-meta">running call · $0.42 today</div></div></div>
          <div class="row" data-title="rex" onclick="sel(this)"><span class="dot"></span><div class="r-body"><div class="r-top"><span class="r-title">rex</span><span class="badge b-emp">employee</span></div><div class="r-meta">idle · $0.10 today</div></div></div>
          <div class="row" data-title="scout" onclick="sel(this)"><span class="dot run"></span><div class="r-body"><div class="r-top"><span class="r-title">scout</span><span class="badge b-agent">agent</span></div><div class="r-meta">delegated · $0.03 today</div></div></div>
          <div class="row" data-title="mailbot" onclick="sel(this)"><span class="dot"></span><div class="r-body"><div class="r-top"><span class="r-title">mailbot</span><span class="badge b-bot">bot</span></div><div class="r-meta">paused · $0.00 today</div></div></div>
        </div>
      </div>
      <div class="pane">
        <div class="head" style="display:flex;align-items:center;gap:10px">
          <div><h1>eve</h1><p>employee · secretary · voice: qwen3·local + phone</p></div>
          <span style="flex:1"></span>
          <button class="btn ghost" onclick="toast('paused eve')">pause</button>
          <button class="btn" onclick="toast('edit eve')">edit</button>
        </div>
        <div style="display:grid;grid-template-columns:repeat(3,1fr);gap:8px">
          <div class="card"><div class="subhead">now</div><div><span class="badge b-live">LIVE</span> inbound call · 4m</div><div class="r-meta">+1 605 555 0100</div></div>
          <div class="card"><div class="subhead">today</div><div>$0.42 · 3 runs</div><div class="r-meta">2 goals healthy</div></div>
          <div class="card"><div class="subhead">next</div><div>02:00 · nightly triage</div><div class="r-meta">daily schedule</div></div>
        </div>
        <div class="subhead">recent sessions &amp; calls</div>
        {row("voice","inbound call · +1 605 555 0100","4 turns · 4m · live now",True,extra_badges='<span class="badge b-live">LIVE</span>',dot="run")}
        {row("emp","standing chat","emp-sess-eve · 2 msgs · 25m",True)}
        {row("voice","outbound call · +1 605 555 0123","6 turns · 12m · ended 09:14",True)}
        <div class="subhead">constitution</div>
        <div class="card"><div class="kv"><span class="k">tools allowed</span><span>memory_search, project_info, shell_execute</span><span class="k">forbidden</span><span>voice_call</span><span class="k">amend</span><span>frozen · approval required</span></div></div>
      </div>
    </div>
  </div>
</div>{NEW_MODAL}"""
    return page("D3","roster + employee dashboard","roster on the left; employee page on the right with now / today / next, recent sessions and calls, constitution",
                body, section="agents")

# ---------------------------------------------------------------------------
# Write files
# ---------------------------------------------------------------------------

FILES = {
    "a1-tagged-rows": build_a1,
    "a2-three-lanes": build_a2,
    "a3-identity-feed": build_a3,
    "b1-employee-grouped-calls": build_b1,
    "b2-flat-list-badge": build_b2,
    "b3-calls-tab-employee": build_b3,
    "c1-project-subgroup": build_c1,
    "c2-automations-lane": build_c2,
    "c3-project-detail-tab": build_c3,
    "d1-grid-wizard-modal": build_d1,
    "d2-work-first-list": build_d2_fixed,
    "d3-roster-dashboard": build_d3,
}

for name, fn in FILES.items():
    d = os.path.join(OUT, name)
    os.makedirs(d, exist_ok=True)
    html = fn()
    if html is None:
        raise SystemExit(f"{name} returned None")
    with open(os.path.join(d, "index.html"), "w") as f:
        f.write(html)
    print("wrote", name, len(html))
