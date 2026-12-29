#!/usr/bin/env python3
"""Build the composer-modes mockup set.

Four static, self-contained pages plus the gallery. Run from anywhere:

    python3 sketches/composer-modes/build.py

Writes 01-icon-rail.html, 02-micro-labels.html, 03-overflow-popover.html,
04-inside-footer.html and index.html next to this file.

Shared chrome lives here so the only difference between pages is the control
cluster. Facts mirrored from ui/flutter_ui/lib/features/chat/chat_input.dart:
composer band padding 16 / 8, 1px top border, 8px row gaps, 44x44 send, entry
minLines 3 / maxLines 8 (expanded 40), verbose cycle quiet -> normal -> verbose
(verbosity_provider.dart), tts accent secondary (#00FFAA).
"""
import html
import pathlib

HERE = pathlib.Path(__file__).resolve().parent

DRAFT = """the composer chips still read as three fat pills pressed against the left
edge, and they eat 130px of height next to a three-line box. can you look
at these four ways of showing the three composer modes and tell me which
one feels like part of the window instead of bolted on?

what i care about, in order:
1. the entry keeps every pixel of width it has today.
2. steer has to look armed, because it changes what send does.
3. verbosity has to show its current level without a hover.
4. tts is the least used of the three and can be the quietest.

keep the 44x44 send button and the 1px top border exactly as they are.
no new palette roles, and every control keeps a keyboard focus ring and
a plain-words tooltip. if a mode is on, colour alone should not be the
only signal - add a shape or a word."""

ICON_SEND = (
    '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" '
    'stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'
    '<path d="M12 19V5"/><path d="M5 12l7-7 7 7"/></svg>'
)
ICON_STEER = (
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" '
    'stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'
    '<polyline points="15 14 20 9 15 4"/><path d="M4 20v-7a4 4 0 0 1 4-4h12"/></svg>'
)
ICON_VERB = (
    '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">'
    '<rect class="bar bar1" x="4" y="13" width="3.4" height="7" rx="1"/>'
    '<rect class="bar bar2" x="10.3" y="8.5" width="3.4" height="11.5" rx="1"/>'
    '<rect class="bar bar3" x="16.6" y="4" width="3.4" height="16" rx="1"/></svg>'
)
ICON_TTS = (
    '<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" '
    'stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">'
    '<polygon points="11 5 6 9 2 9 2 15 6 15 11 19 11 5"/>'
    '<path d="M15.5 8.5a5 5 0 0 1 0 7"/><path d="M19 5a10 10 0 0 1 0 14"/></svg>'
)
ICON_DOTS = (
    '<svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">'
    '<circle cx="5" cy="12" r="1.9"/><circle cx="12" cy="12" r="1.9"/>'
    '<circle cx="19" cy="12" r="1.9"/></svg>'
)

# --------------------------------------------------------------------------- css
BASE_CSS = """*{box-sizing:border-box}
html,body{margin:0}
:root{
  --bg:#000;--surface:#1A1A1A;--alt:#2A2A2A;--border:#333;--text:#E0E0E0;
  --muted:#8A93A3;--primary:#FF6600;--pdim:#CC5500;--pglow:#FFAA33;
  --ok:#00FFAA;--warn:#FFCC00;--err:#FF3366;
}
:root{--mono:"Source Code Pro",Menlo,ui-monospace,monospace;--pane:1100px}
body{background:#050403;color:var(--text);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI","Source Code Pro",Menlo,monospace;font-size:12px;line-height:1.4;-webkit-font-smoothing:antialiased;min-width:1140px}
button{font:inherit;color:inherit;background:none;border:0;padding:0;cursor:pointer}
button:focus-visible{outline:2px solid var(--primary);outline-offset:2px}
a{color:var(--primary);text-decoration:none}
a:hover{text-decoration:underline}
.strip{height:30px;display:flex;align-items:center;gap:10px;padding:0 12px;background:#120d08;border-bottom:1px solid var(--border);font-size:11px;color:var(--muted);white-space:nowrap;overflow:hidden}
.strip b{color:var(--primary);font-weight:600}
.strip .stance{color:var(--text);overflow:hidden;text-overflow:ellipsis}
.strip .right{margin-left:auto;flex:0 0 auto}
.wrap{width:var(--pane);margin:0 auto;padding:16px 0 34px}
.head .eyebrow{font:10px/1.4 var(--mono);color:var(--muted);letter-spacing:.06em}
.head h1{margin:6px 0 0;font:600 21px/1.25 var(--mono);color:var(--text);letter-spacing:-.01em}
.head h1 .num{display:inline-block;min-width:38px;color:var(--primary)}
.head .one{margin:7px 0 0;font-size:12.5px;line-height:1.55;color:#c9ccd3;max-width:900px}
.harness{display:flex;align-items:center;gap:10px;margin:12px 0 0;padding:6px 10px;border:1px dashed #3a3a3a;border-radius:4px;background:#0a0908;font-size:11px;color:var(--muted)}
.harness .hl{color:#b98a5c;font-size:10px;letter-spacing:.05em;border:1px solid #4a3826;border-radius:3px;padding:1px 5px;white-space:nowrap}
.harness code{color:var(--text);font-size:11px;white-space:nowrap}
.harness .grow{flex:1}
.hb{height:24px;padding:0 9px;border:1px solid var(--border);border-radius:3px;background:var(--surface);color:var(--text);font:11px/22px var(--mono);white-space:nowrap}
.hb:hover{border-color:var(--primary);color:var(--primary)}
.cap{display:flex;align-items:baseline;gap:8px;margin:14px 0 6px;font-size:11px;color:var(--muted)}
.cap b{color:var(--text);font-weight:600;font-family:var(--mono);font-size:11px;white-space:nowrap}
.cap span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.band{width:var(--pane);background:var(--bg);border-top:1px solid var(--border);padding:8px 16px}
.band .row{display:flex;align-items:flex-end;gap:8px}
.entry{flex:1;min-width:0;display:flex;background:#000;border:1px solid var(--border);border-radius:4px}
.entry:focus-within{border-color:var(--primary)}
.ta{display:block;width:100%;flex:1;margin:0;border:0;outline:0;resize:none;background:transparent;color:var(--ok);font:12px/18px var(--mono);padding:9px 10px;caret-color:var(--ok);overflow:auto}
.ta::placeholder{color:var(--muted);opacity:1}
.send{flex:0 0 44px;width:44px;height:44px;display:grid;place-items:center;background:var(--primary);color:#000;border-radius:4px}
.send:hover{background:var(--pglow)}
.send svg{display:block}
.pc{display:grid;grid-template-columns:1fr 1fr;gap:28px;margin-top:24px}
.pc h2{margin:0 0 6px;font:10px/1.4 var(--mono);letter-spacing:.08em;color:var(--muted)}
.pc ul{margin:0;padding:0;list-style:none}
.pc li{position:relative;padding:0 0 5px 14px;font-size:12px;line-height:1.5;color:#c9ccd3}
.pc li::before{position:absolute;left:0;top:0;font-family:var(--mono);font-size:12px;line-height:18px}
.pros li::before{content:"+";color:var(--ok)}
.costs li::before{content:"-";color:var(--pdim)}
.foot{display:flex;align-items:center;gap:8px;margin-top:20px;padding-top:10px;border-top:1px solid #1c1c1c;font-size:11px;color:var(--muted)}
.foot a{white-space:nowrap}
#tip{position:fixed;left:0;top:0;z-index:999;display:none;max-width:290px;padding:6px 8px;background:var(--surface);border:1px solid #444;border-radius:4px;color:var(--text);font:11px/1.45 var(--mono);box-shadow:0 6px 18px rgba(0,0,0,.7);pointer-events:none}
#tip.on{display:block}
@@VCSS@@"""

V1_CSS = """.rail{flex:0 0 auto;display:flex;flex-direction:column;gap:2px}
.ib{width:26px;height:26px;display:grid;place-items:center;border-radius:4px;color:var(--muted);--acc:var(--primary);--accrgb:255,102,0}
.ib[data-ctl="tts"]{--acc:var(--ok);--accrgb:0,255,170}
.ib:hover{color:var(--text);background:rgba(224,224,224,.07)}
.ib.on{color:var(--acc);background:rgba(var(--accrgb),.14);box-shadow:inset 0 0 0 1px rgba(var(--accrgb),.55)}
.ib:focus-visible{outline-offset:1px}
.ib svg{width:15px;height:15px;display:block}
.ib .bar{opacity:.22}
.ib[data-level="quiet"] .bar1{opacity:1}
.ib[data-level="normal"] .bar1,.ib[data-level="normal"] .bar2{opacity:1}
.ib[data-level="verbose"] .bar1,.ib[data-level="verbose"] .bar2,.ib[data-level="verbose"] .bar3{opacity:1}"""

V2_CSS = """.micro{flex:0 0 96px;width:96px;display:flex;flex-direction:column;gap:2px;align-items:stretch}
.m{position:relative;display:block;width:100%;height:20px;padding:0 4px 0 8px;font:500 10px/20px var(--mono);letter-spacing:.01em;color:var(--muted);text-align:left;white-space:nowrap;--acc:var(--primary);--accrgb:255,102,0}
.m[data-ctl="tts"]{--acc:var(--ok);--accrgb:0,255,170}
.m::before{content:"";position:absolute;left:0;top:6px;bottom:6px;width:2px;border-radius:2px;background:transparent}
.m:hover{color:var(--text)}
.m.on{color:var(--acc);font-weight:600}
.m.on::before{background:var(--acc)}
.m:focus-visible{outline-offset:1px}"""

V3_CSS = """.menu-wrap{position:relative;flex:0 0 auto}
.mbtn{position:relative;width:26px;height:26px;display:grid;place-items:center;border-radius:4px;color:var(--muted)}
.mbtn:hover{color:var(--text);background:rgba(224,224,224,.07)}
.mbtn.armed{color:var(--primary);background:rgba(255,102,0,.14);box-shadow:inset 0 0 0 1px rgba(255,102,0,.55)}
.mbtn:focus-visible{outline-offset:1px}
.mbtn svg{width:15px;height:15px;display:block}
.menu{position:absolute;left:0;bottom:calc(100% + 6px);z-index:60;width:304px;padding:8px;background:var(--surface);border:1px solid var(--border);border-radius:6px;box-shadow:0 10px 28px rgba(0,0,0,.7)}
.menu[hidden]{display:none}
.menu-head{padding:2px 4px 6px;font:11px/16px var(--mono);letter-spacing:.04em;color:var(--muted)}
.mrow{display:flex;align-items:center;gap:10px;padding:6px 4px}
.mtxt{flex:1;min-width:0;display:flex;flex-direction:column;gap:1px}
.mlabel{font:12px/16px var(--mono);color:var(--text)}
.msub{font:10.5px/14px var(--mono);color:var(--muted)}
.sw{position:relative;flex:0 0 30px;width:30px;height:18px;border-radius:99px;border:1px solid #444;background:var(--alt);cursor:pointer;padding:0;--acc:var(--primary);--accrgb:255,102,0}
.sw[data-ctl="tts"]{--acc:var(--ok);--accrgb:0,255,170}
.sw::after{content:"";position:absolute;top:2px;left:2px;width:12px;height:12px;border-radius:50%;background:var(--muted);transition:left .12s ease}
.sw.on{background:var(--acc);border-color:var(--acc)}
.sw.on::after{left:14px;background:#000}
.sw:focus-visible{outline-offset:2px}
.seg{display:flex;gap:4px;padding:0 4px 8px}
.sg{flex:1;height:26px;border:1px solid var(--border);border-radius:4px;background:transparent;color:var(--muted);font:10.5px/1 var(--mono)}
.sg:hover{color:var(--text);border-color:#555}
.sg.on{color:var(--primary);border-color:var(--primary);background:rgba(255,102,0,.12);font-weight:600}"""

V4_CSS = """.inbox{flex:1;min-width:0;display:flex;flex-direction:column;background:#000;border:1px solid var(--border);border-radius:4px}
.inbox:focus-within{border-color:var(--primary)}
.inbox .ta{flex:0 0 auto;padding:9px 10px 2px}
.inbox-foot{display:flex;align-items:center;gap:2px;padding:2px 6px 6px}
.ft{position:relative;height:24px;padding:0 6px 0 14px;border-radius:3px;color:var(--muted);font:10.5px/24px var(--mono);white-space:nowrap;--acc:var(--primary);--accrgb:255,102,0}
.ft[data-ctl="tts"]{--acc:var(--ok);--accrgb:0,255,170}
.ft::before{content:"";position:absolute;left:5px;top:50%;width:5px;height:5px;margin-top:-2.5px;border-radius:50%;background:transparent}
.ft.on::before{background:var(--acc)}
.ft:hover{color:var(--text);background:rgba(224,224,224,.07)}
.ft.on{color:var(--acc);background:rgba(var(--accrgb),.14);box-shadow:inset 0 0 0 1px rgba(var(--accrgb),.45)}
.ft:focus-visible{outline-offset:1px}"""

# --------------------------------------------------------------------------- js
SHARED_JS = """(function(){
'use strict';
var LEVELS=['quiet','normal','verbose'];
var state={steer:false,verbose:'normal',tts:false};
var tipEl=document.getElementById('tip');
var tipOwner=null;
var openMenu=null, menuOpener=null;

function isOn(k){ if(k==='steer') return state.steer; if(k==='tts') return state.tts; return state.verbose==='verbose'; }

function tipFor(kind){
  if(kind==='steer') return state.steer
    ? 'steer: on. the next message is injected into the running turn instead of queued as a new turn. click to disarm.'
    : 'steer: off. click to arm: the next message is injected into the running turn instead of queued as a new turn.';
  if(kind==='verbose') return 'verbosity: '+state.verbose+'. click to cycle quiet, normal, verbose. quiet shows only completion events, verbose adds tool starts.';
  if(kind==='tts') return state.tts
    ? 'text-to-speech: on. assistant replies are read aloud. click to turn off.'
    : 'text-to-speech: off. click to read assistant replies aloud.';
  if(kind==='menu'){
    var parts=[];
    if(state.steer) parts.push('steer on');
    if(state.verbose==='verbose') parts.push('verbosity verbose');
    if(state.tts) parts.push('tts on');
    return 'composer modes: '+(parts.length?parts.join(', '):'all at rest')+'. open the menu for steer, verbosity and text-to-speech.';
  }
  return '';
}

function placeTip(){
  if(!tipOwner) return;
  tipEl.classList.add('on');
  tipEl.style.left='0px'; tipEl.style.top='0px';
  var r=tipOwner.getBoundingClientRect();
  var tr=tipEl.getBoundingClientRect();
  var vw=window.innerWidth, vh=window.innerHeight;
  var x=r.right+8, y=r.top+(r.height-tr.height)/2;
  if(x+tr.width>vw-8) x=r.left-tr.width-8;
  if(x<8) x=8;
  if(y<8) y=8;
  if(y+tr.height>vh-8) y=vh-8-tr.height;
  tipEl.style.left=Math.round(x)+'px';
  tipEl.style.top=Math.round(y)+'px';
}

function showTip(el){
  if(!el || !el.dataset.tip) return;
  tipOwner=el;
  tipEl.textContent=el.dataset.tip;
  tipEl.classList.add('on');
  placeTip();
}

function hideTip(){
  if(!tipOwner) return;
  tipOwner=null;
  tipEl.classList.remove('on');
  tipEl.textContent='';
}

function refreshTip(){
  if(!tipOwner) return;
  var t=tipOwner.dataset.tip||'';
  if(!t){ hideTip(); return; }
  tipEl.textContent=t;
  placeTip();
}

function render(){
  var els=document.querySelectorAll('[data-ctl]');
  for(var i=0;i<els.length;i++){
    var el=els[i], k=el.dataset.ctl, on=isOn(k);
    el.classList.toggle('on', on);
    if(k==='verbose'){
      el.dataset.level=state.verbose;
      el.setAttribute('aria-label','verbosity: '+state.verbose);
    }
    if(el.getAttribute('role')==='switch') el.setAttribute('aria-checked', String(on));
    else el.setAttribute('aria-pressed', String(on));
    el.dataset.tip=tipFor(k);
  }
  var vs=document.querySelectorAll('[data-vtext]');
  for(var j=0;j<vs.length;j++) vs[j].textContent='verbose:'+state.verbose;
  var lv=document.querySelectorAll('[data-lvl]');
  for(var m=0;m<lv.length;m++){
    var b=lv[m], l=b.dataset.lvl, sel=(l===state.verbose);
    b.classList.toggle('on', sel);
    b.setAttribute('aria-pressed', String(sel));
    b.dataset.tip = l==='quiet' ? 'verbosity quiet: only high-level completion events.'
      : l==='normal' ? 'verbosity normal: tool results and agent completions.'
      : 'verbosity verbose: everything, including tool starts.';
  }
  var mt=document.querySelectorAll('[data-menu-trigger]');
  for(var n=0;n<mt.length;n++){
    var t=mt[n];
    t.classList.toggle('armed', state.steer || state.tts || state.verbose==='verbose');
    t.dataset.tip=tipFor('menu');
  }
  var ro=document.getElementById('ro');
  if(ro) ro.textContent='steer '+(state.steer?'on':'off')+' \\u00b7 verbosity '+state.verbose+' \\u00b7 tts '+(state.tts?'on':'off');
  if(tipOwner) refreshTip();
}

function applyPreset(p){
  if(p==='rest'){ state.steer=false; state.verbose='normal'; state.tts=false; }
  else { state.steer=true; state.verbose='verbose'; state.tts=true; }
  render();
}

@@EXTRA_JS@@

document.addEventListener('click', function(e){
  var t=e.target;
  var preset=t.closest('[data-preset]');
  if(preset){ applyPreset(preset.dataset.preset); return; }
  var lv=t.closest('[data-lvl]');
  if(lv){ if(state.verbose!==lv.dataset.lvl){ state.verbose=lv.dataset.lvl; render(); } return; }
  var c=t.closest('[data-ctl]');
  if(c){
    var k=c.dataset.ctl;
    if(k==='steer') state.steer=!state.steer;
    else if(k==='tts') state.tts=!state.tts;
    else if(k==='verbose') state.verbose=LEVELS[(LEVELS.indexOf(state.verbose)+1)%3];
    render();
    return;
  }
  var trig=t.closest('[data-menu-trigger]');
  if(trig){ if(typeof toggleMenu==='function') toggleMenu(trig); return; }
  if(openMenu && typeof closeMenus==='function' && !t.closest('.menu')) closeMenus(false);
});

document.addEventListener('mouseover', function(e){
  var el=e.target.closest ? e.target.closest('[data-tip]') : null;
  if(el){ if(el!==tipOwner) showTip(el); } else hideTip();
});
document.addEventListener('mouseout', function(e){
  if(!tipOwner) return;
  if(e.relatedTarget && tipOwner.contains(e.relatedTarget)) return;
  var from=e.target.closest ? e.target.closest('[data-tip]') : null;
  if(from===tipOwner) hideTip();
});
document.addEventListener('focusin', function(e){
  var el=e.target.closest ? e.target.closest('[data-tip]') : null;
  if(el) showTip(el);
});
document.addEventListener('focusout', function(e){
  if(tipOwner && e.target===tipOwner) hideTip();
});
window.addEventListener('resize', function(){ if(tipOwner) placeTip(); });
window.addEventListener('scroll', function(){ if(tipOwner) placeTip(); }, true);

render();
})();"""

MENU_JS = """function toggleMenu(trig){
  var menu=document.getElementById(trig.getAttribute('data-menu-trigger'));
  if(!menu) return;
  if(openMenu===menu){ closeMenus(true); return; }
  if(openMenu) closeMenus(false);
  menu.hidden=false;
  trig.setAttribute('aria-expanded','true');
  openMenu=menu; menuOpener=trig;
}
function closeMenus(refocus){
  if(!openMenu) return;
  openMenu.hidden=true;
  var ts=document.querySelectorAll('[data-menu-trigger]');
  for(var i=0;i<ts.length;i++) ts[i].setAttribute('aria-expanded','false');
  var opener=menuOpener;
  openMenu=null; menuOpener=null;
  if(refocus && opener) opener.focus();
}
document.addEventListener('keydown', function(e){
  if(e.key==='Escape' && openMenu){ e.preventDefault(); closeMenus(true); }
});
document.addEventListener('pointerdown', function(e){
  if(!openMenu) return;
  var t=e.target;
  if(t.closest && (t.closest('.menu') || t.closest('[data-menu-trigger]'))) return;
  closeMenus(false);
});"""

# --------------------------------------------------------------------------- bands
def textarea(inst):
    if inst == "tall":
        return (
            '<textarea class="ta" rows="15" spellcheck="false" '
            'placeholder="enter send...">' + html.escape(DRAFT) + "</textarea>"
        )
    return (
        '<textarea class="ta" rows="3" spellcheck="false" '
        'placeholder="enter send..."></textarea>'
    )


def send_button():
    return '<button class="send" type="button" aria-label="send">' + ICON_SEND + "</button>"


def band_v1(inst):
    return f"""<div class="band" data-inst="{inst}">
  <div class="row">
    <div class="rail" role="group" aria-label="composer modes">
      <button class="ib" type="button" data-ctl="steer" aria-pressed="false" aria-label="steer">{ICON_STEER}</button>
      <button class="ib" type="button" data-ctl="verbose" data-level="normal" aria-pressed="false" aria-label="verbosity: normal">{ICON_VERB}</button>
      <button class="ib" type="button" data-ctl="tts" aria-pressed="false" aria-label="text-to-speech">{ICON_TTS}</button>
    </div>
    <div class="entry">{textarea(inst)}</div>
    {send_button()}
  </div>
</div>"""


def band_v2(inst):
    return f"""<div class="band" data-inst="{inst}">
  <div class="row">
    <div class="micro" role="group" aria-label="composer modes">
      <button class="m" type="button" data-ctl="steer" aria-pressed="false" aria-label="steer">steer</button>
      <button class="m" type="button" data-ctl="verbose" data-level="normal" aria-pressed="false" aria-label="verbosity: normal"><span data-vtext>verbose:normal</span></button>
      <button class="m" type="button" data-ctl="tts" aria-pressed="false" aria-label="text-to-speech">tts</button>
    </div>
    <div class="entry">{textarea(inst)}</div>
    {send_button()}
  </div>
</div>"""


def band_v3(inst):
    mid = "menu-" + inst
    return f"""<div class="band" data-inst="{inst}">
  <div class="row">
    <div class="menu-wrap">
      <button class="mbtn" type="button" data-menu-trigger="{mid}" aria-haspopup="true" aria-expanded="false" aria-label="composer modes">{ICON_DOTS}</button>
      <div class="menu" id="{mid}" role="group" aria-label="composer modes" hidden>
        <div class="menu-head">composer modes</div>
        <div class="mrow">
          <span class="mtxt"><span class="mlabel">steer</span><span class="msub">inject the next message into the running turn</span></span>
          <button class="sw" type="button" role="switch" aria-checked="false" aria-label="steer" data-ctl="steer"></button>
        </div>
        <div class="mrow">
          <span class="mtxt"><span class="mlabel">verbosity</span><span class="msub">how much of the agent work reaches the transcript</span></span>
        </div>
        <div class="seg" role="group" aria-label="verbosity level">
          <button class="sg" type="button" data-lvl="quiet" aria-pressed="false">quiet</button>
          <button class="sg" type="button" data-lvl="normal" aria-pressed="true">normal</button>
          <button class="sg" type="button" data-lvl="verbose" aria-pressed="false">verbose</button>
        </div>
        <div class="mrow">
          <span class="mtxt"><span class="mlabel">tts</span><span class="msub">read assistant replies aloud</span></span>
          <button class="sw" type="button" role="switch" aria-checked="false" aria-label="text-to-speech" data-ctl="tts"></button>
        </div>
      </div>
    </div>
    <div class="entry">{textarea(inst)}</div>
    {send_button()}
  </div>
</div>"""


def band_v4(inst):
    return f"""<div class="band" data-inst="{inst}">
  <div class="row">
    <div class="inbox">
      {textarea(inst)}
      <div class="inbox-foot" role="group" aria-label="composer modes">
        <button class="ft" type="button" data-ctl="steer" aria-pressed="false" aria-label="steer">steer</button>
        <button class="ft" type="button" data-ctl="verbose" data-level="normal" aria-pressed="false" aria-label="verbosity: normal"><span data-vtext>verbose:normal</span></button>
        <button class="ft" type="button" data-ctl="tts" aria-pressed="false" aria-label="text-to-speech">tts</button>
      </div>
    </div>
    {send_button()}
  </div>
</div>"""


VARIANTS = [
    dict(
        num="01",
        slug="icon-rail",
        file="01-icon-rail.html",
        name="icon rail",
        title="meept composer modes · 01 icon rail",
        stance="icon rail · three 15px icons stacked left of the entry, tooltips only",
        one="three small icon buttons stacked vertically at the left edge of the entry; state reads from colour and lit bars, the words live in the hover tooltip.",
        band=band_v1,
        css=V1_CSS,
        extra_js="",
        pros=[
            "26px wide: the narrowest of the four. the entry keeps the ~112px the pill column takes today.",
            "one bottom-aligned axis: three 26px buttons in an 82px column instead of three 44px tap boxes in a 140px column.",
            "verbosity level reads without a hover: one, two or three bars lit on the level icon, and the tooltip spells it out.",
            "tts stays green and steer / verbosity stay orange, matching the shipped on-colours.",
        ],
        costs=[
            "no words at rest: the glyphs alone do not say steer, so first use depends on the tooltip.",
            "26px targets are below the 44px chip target shipped today. a mouse-first trade; raise to 30px if touch matters.",
            "the level icon changes meaning with its lit bars, which is a small thing to learn.",
            "still an 82px column beside a 3-line box that is 74px tall.",
        ],
        table=dict(
            space="26px wide, 82px tall",
            rest="three glyphs, 1-3 bars lit, colours only",
            clicks="1 click",
            hovers="all three read only on hover or focus",
        ),
        next="02-micro-labels.html",
        nextlabel="next: 02 micro labels",
        rank=2,
    ),
    dict(
        num="02",
        slug="micro-labels",
        file="02-micro-labels.html",
        name="micro labels",
        title="meept composer modes · 02 micro labels",
        stance="micro labels · borderless 10px words, muted at rest, accent and left bar when on",
        one="three borderless text micro-labels stacked in a narrow column; muted at rest, accent plus a 2px left bar when on.",
        band=band_v2,
        css=V2_CSS,
        extra_js="",
        pros=[
            "words stay visible: steer, verbose:normal, tts. no hover needed to learn the cluster.",
            "no borders and no pills: muted 10px words read as a quiet legend, not as three buttons competing with the orange send.",
            "active state is unmistakable: accent word, weight 600, and a 2px left bar.",
            "64px tall instead of 140px, and the column is fixed at 96px so cycling verbosity never shifts the entry.",
        ],
        costs=[
            "96px wide: the longest label (verbose:normal) sets the column. a two-line label (verbose over its level) would cut it to about 60px.",
            "20px rows are below the 44px target; fine with a mouse, tight for touch.",
            "the 2px left bar is a new motif the composer does not use elsewhere.",
            "three stacked words still add a text column beside the draft.",
        ],
        table=dict(
            space="96px wide, 64px tall",
            rest="three muted words, no border",
            clicks="1 click",
            hovers="level and meaning readable at rest; tooltip adds detail",
        ),
        next="03-overflow-popover.html",
        nextlabel="next: 03 overflow popover",
        rank=1,
    ),
    dict(
        num="03",
        slug="overflow-popover",
        file="03-overflow-popover.html",
        name="overflow popover",
        title="meept composer modes · 03 overflow popover",
        stance="overflow popover · one 26px ··· button, two switches and a three-way verbosity segment inside",
        one="the three modes collapse into one 26px overflow button that opens a popover with two switches and a three-segment verbosity picker.",
        band=band_v3,
        css=V3_CSS,
        extra_js=MENU_JS,
        pros=[
            "the rest state is one 26px button: the entry gets the full row back and the band stays uncluttered.",
            "the most learnable form: plain labels and one-line hints instead of glyphs or hover text.",
            "verbosity becomes a three-way choice (quiet / normal / verbose) instead of a blind cycle.",
            "a fourth mode later would not grow the rest state.",
        ],
        costs=[
            "two clicks to arm steer or tts, and the state is invisible at rest except one tinted button.",
            "an armed steer is the one state that must not be missed; hiding it behind a button is a real risk before send.",
            "the popover overlays the transcript and needs outside-click, escape and focus handling the chip row never had.",
            "one more menu to learn, and two extra keyboard stops to reach the switches.",
        ],
        table=dict(
            space="26px wide, 26px tall (popover overlays)",
            rest="one muted ··· button, tinted when any mode is on",
            clicks="2 clicks",
            hovers="trigger tooltip summarizes state; menu rows explain themselves",
        ),
        next="04-inside-footer.html",
        nextlabel="next: 04 inside footer",
        rank=4,
    ),
    dict(
        num="04",
        slug="inside-footer",
        file="04-inside-footer.html",
        name="inside footer",
        title="meept composer modes · 04 inside footer",
        stance="inside footer · controls bottom-left inside the entry border, send unchanged at the far right",
        one="the controls move inside the entry box as a footer row, bottom-left inside the border, with the send button unchanged at the far right.",
        band=band_v4,
        css=V4_CSS,
        extra_js="",
        pros=[
            "zero width beside the entry: the controls sit inside the box, bottom-left, and the entry spans the whole row.",
            "a familiar chat-composer shape: modes bottom-left inside the border, send bottom-right at 44x44.",
            "the footer travels with the box, so the controls never float away from a tall draft.",
            "on state adds a 5px dot and an inset ring, so colour is not the only cue.",
        ],
        costs=[
            "drops the vertical stack the owner asked for: three words in a horizontal row.",
            "adds 25px to the empty composer: a 3-line box grows from 74px to 99px.",
            "needs a visible entry border, which the shipped field does not draw (black fill on a black band).",
            "controls sit inside the field: clicks and focus must not steal the caret from the draft.",
        ],
        table=dict(
            space="0px beside the entry, 32px footer inside it",
            rest="three muted words inside the box",
            clicks="1 click",
            hovers="meaning readable at rest; tooltip adds detail",
        ),
        next="01-icon-rail.html",
        nextlabel="back to: 01 icon rail",
        rank=3,
    ),
]

PAGE = """<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>@@TITLE@@</title>
<style>
@@CSS@@
</style>
</head>
<body>
<div class="strip"><b>v@@VNUM@@</b><span class="stance">@@STANCE@@</span><span class="right">meept · composer modes · 1100px pane</span></div>
<div class="wrap">
<header class="head">
  <div class="eyebrow">composer mode controls · variation @@NUM@@ of 04</div>
  <h1><span class="num">@@NUM@@</span>@@NAME@@</h1>
  <p class="one">@@ONE@@</p>
</header>
<div class="harness" role="group" aria-label="mockup harness">
  <span class="hl">mockup harness</span>
  <code id="ro">steer off · verbosity normal · tts off</code>
  <span class="grow"></span>
  <button type="button" class="hb" data-preset="rest">set rest</button>
  <button type="button" class="hb" data-preset="active">set all on</button>
</div>
<div class="cap"><b>a · empty entry</b><span>both bands share one live state, read out in the mockup harness above. click a control to toggle it; hover or tab to a control for the tooltip.</span></div>
@@BAND_EMPTY@@
<div class="cap"><b>b · expanded entry</b><span>15 lines of draft in the same live state. the controls stay anchored to the bottom of the row.</span></div>
@@BAND_TALL@@
<section class="pc">
  <div class="pros"><h2>pros</h2><ul>@@PROS@@</ul></div>
  <div class="costs"><h2>costs</h2><ul>@@COSTS@@</ul></div>
</section>
<footer class="foot"><a href="index.html">gallery</a><span>·</span><a href="@@NEXT@@">@@NEXTLABEL@@</a><span>·</span><span>composer-modes/@@FILE@@</span></footer>
</div>
<div id="tip" role="tooltip"></div>
<script>
@@JS@@
</script>
</body>
</html>
"""

# --------------------------------------------------------------------------- index
INDEX_CSS = """
.gal .lead{margin:8px 0 0;font-size:12.5px;line-height:1.6;color:#c9ccd3;max-width:960px}
.gal .facts{display:grid;grid-template-columns:repeat(4,1fr);gap:10px;margin:16px 0 0}
.gal .facts div{border:1px solid #1e1e1e;border-radius:4px;background:#0a0908;padding:8px 10px;font-size:11px;line-height:1.5;color:#c9ccd3}
.gal .facts b{display:block;font:10px/1.4 var(--mono);letter-spacing:.06em;color:var(--muted);font-weight:400}
.gal .cards{display:grid;grid-template-columns:1fr 1fr;gap:20px;margin-top:20px}
.gal .card{display:block;border:1px solid #222;border-radius:6px;background:#0a0908;overflow:hidden;color:var(--text);text-decoration:none}
.gal .card:hover{border-color:var(--pdim);text-decoration:none}
.gal .shot{border-bottom:1px solid #1c1c1c;background:#050403;line-height:0}
.gal .shot img{display:block;width:100%;height:auto}
.gal .cbody{padding:11px 13px 13px}
.gal .ctop{display:flex;align-items:baseline;gap:8px;font-family:var(--mono)}
.gal .cnum{color:var(--primary);font-weight:600;font-size:13px}
.gal .cname{font-weight:600;font-size:13px}
.gal .cprinc{margin:6px 0 0;font-size:12px;line-height:1.55;color:#c9ccd3}
.gal .cmeta{display:flex;flex-wrap:wrap;gap:6px;margin-top:9px}
.gal .cmeta span{border:1px solid #262626;border-radius:3px;padding:2px 6px;font:10px/1.5 var(--mono);color:var(--muted)}
.gal .copen{margin-top:9px;font:10.5px/1.4 var(--mono);color:var(--primary)}
.gal .sec{margin:28px 0 8px;font:10px/1.4 var(--mono);letter-spacing:.08em;color:var(--muted);font-weight:400}
.gal table{width:100%;border-collapse:collapse;font-size:11px;line-height:1.5}
.gal th{text-align:left;font:10px/1.4 var(--mono);letter-spacing:.05em;color:var(--muted);font-weight:400;padding:6px 8px;border-bottom:1px solid var(--border)}
.gal td{padding:7px 8px;border-bottom:1px solid #1a1a1a;color:#c9ccd3;vertical-align:top}
.gal td b{color:var(--text);font-weight:600}
.gal td a{color:var(--primary)}
.gal .rank{margin:0;padding:0;list-style:none;counter-reset:r}
.gal .rank li{position:relative;padding:0 0 9px 30px;font-size:12px;line-height:1.55;color:#c9ccd3;counter-increment:r}
.gal .rank li::before{content:counter(r);position:absolute;left:0;top:1px;width:18px;height:18px;border:1px solid var(--pdim);border-radius:50%;color:var(--primary);font:600 10px/16px var(--mono);text-align:center}
.gal .rank b{color:var(--text);font-weight:600}
.gal .note{margin:14px 0 0;padding:9px 11px;border:1px dashed #3a3a3a;border-radius:4px;font-size:11px;line-height:1.6;color:var(--muted);background:#0a0908}
.gal .note b{color:var(--text);font-weight:600}
.gal .foot{margin-top:22px}
"""


def index_html():
    cards = []
    rows = []
    for i, v in enumerate(VARIANTS, 1):
        cards.append(
            f"""<a class="card" href="{v['file']}">
  <div class="shot"><img src="shots/{v['slug']}-active.png" alt="variation {v['num']} {v['name']}, all three modes on"></div>
  <div class="cbody">
    <div class="ctop"><span class="cnum">{v['num']}</span><span class="cname">{v['name']}</span></div>
    <p class="cprinc">{v['one']}</p>
    <div class="cmeta"><span>{v['table']['space']}</span><span>armed: {v['table']['clicks']}</span></div>
    <div class="copen">open {v['file']} →</div>
  </div>
</a>"""
        )
        spec_link = (
            '<br><a href="01-icon-rail-2-spec.html">01-icon-rail-2-spec.html (picked, spec)</a>'
            if v['slug'] == 'icon-rail' else ''
        )
        rows.append(
            f"""<tr>
<td><b>{v['num']} {v['name']}</b><br><a href="{v['file']}">{v['file']}</a>{spec_link}</td>
<td>{v['table']['space']}</td>
<td>{v['table']['rest']}</td>
<td>{v['table']['clicks']}</td>
<td>{v['table']['hovers']}</td>
<td>{v['rank']}</td>
</tr>"""
        )
    return f"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>meept composer modes · four variations</title>
<style>
{BASE_CSS.replace('@@VCSS@@', INDEX_CSS)}
</style>
</head>
<body>
<div class="strip"><b>composer</b><span class="stance">mode controls · four ways to show steer / verbosity / tts in the chat composer</span><span class="right">meept · sketches/composer-modes</span></div>
<div class="wrap gal">
<header class="head">
  <div class="eyebrow">chat composer · design review set</div>
  <h1><span class="num">04</span>ways to show the composer modes</h1>
  <p class="lead">today steer, verbose:&lt;level&gt; and tts sit in a three-pill column left of the entry: 26px pills inside 44px tap boxes, about 140px tall beside a 3-line box, no tooltips. each variation below puts the same three controls in a 1100px composer band with one different display principle, live toggles, hover and focus tooltips, an empty entry and a 15-line expanded entry. the 44x44 send button and the 1px top border are unchanged in all four.</p>
</header>
<div class="note"><b>picked: 01 icon rail.</b> the revised implementation layout spec is <a href="01-icon-rail-2-spec.html">01-icon-rail-2-spec.html</a> - 30x30 hit boxes, the shipped borderless entry, 3-line (69px) and 16-line (281px) heights, hover and focus tooltips. the four cards below stay as the design-review record. shots: <a href="shots/icon-rail-2-spec-rest.png">rest</a>, <a href="shots/icon-rail-2-spec-active.png">active</a>, <a href="shots/icon-rail-2-spec-tall.png">tall</a>.</div>
<div class="facts">
  <div><b>pane</b>1100px wide, 16px side padding, 8px row gaps</div>
  <div><b>band</b>#000 background, 1px #333 top border, 8px vertical padding</div>
  <div><b>entry</b>3 lines empty (74px), 15 lines expanded</div>
  <div><b>send</b>44 x 44, #FF6600, radius 4, arrow up</div>
</div>
<div class="cards">
{chr(10).join(cards)}
</div>
<h2 class="sec">head to head</h2>
<table>
<thead><tr><th>variation</th><th>space beside the entry</th><th>state at rest</th><th>to arm steer</th><th>what needs a hover</th><th>rank</th></tr></thead>
<tbody>
{chr(10).join(rows)}
</tbody>
</table>
<h2 class="sec">ranked</h2>
<ol class="rank">
<li><b>02 micro labels</b> - the best balance. words stay visible so nothing has to be learned by hover, the muted 10px column reads quieter than the current pills, the active state is a word plus a bar, and it keeps the vertical stack the owner asked for. its one real cost is width: verbose:normal holds the column at 96px.</li>
<li><b>01 icon rail</b> - the smallest and quietest, and one click for everything, but the three glyphs only mean something after a hover. pick it when the entry width matters more than a first-use glance; raise the targets from 26px to 30px if adopted.</li>
<li><b>04 inside footer</b> - the strongest word-labelled pattern in the abstract and the most familiar chat shape, zero width beside the entry. third only because it drops the vertical stack and adds 25px to the empty box; if that stack is negotiable, it outranks 01.</li>
<li><b>03 overflow popover</b> - the cleanest rest state and the most learnable menu, but steer armed is exactly the state that must not hide behind a button, and it costs two clicks for the common toggles.</li>
</ol>
<div class="note"><b>what these mockups do and do not draw.</b> the shipped entry is a black fill on the black band with no border, so all four mockups draw a 1px #333 box around it to make its geometry readable; variation 04 depends on that border. the expanded-state caret button and the right-edge scrollbar are not drawn. the harness bar above each band is mockup chrome, not product UI. copy and tooltip text use the real behaviour: steer injects the next message into the running turn, verbosity cycles quiet / normal / verbose, tts toggles read-aloud of assistant replies.</div>
<footer class="foot"><span>composer-modes/index.html</span><span>·</span><span>shots/ has a rest and an active capture per variation</span><span>·</span><span>source: ui/flutter_ui/lib/features/chat/chat_input.dart</span></footer>
</div>
</body>
</html>
"""


def build():
    for v in VARIANTS:
        css = BASE_CSS.replace("@@VCSS@@", v["css"])
        js = SHARED_JS.replace("@@EXTRA_JS@@", v["extra_js"])
        page = (
            PAGE.replace("@@TITLE@@", v["title"])
            .replace("@@CSS@@", css)
            .replace("@@VNUM@@", v["num"].lstrip("0"))
            .replace("@@STANCE@@", v["stance"])
            .replace("@@NUM@@", v["num"])
            .replace("@@NAME@@", v["name"])
            .replace("@@ONE@@", v["one"])
            .replace("@@BAND_EMPTY@@", v["band"]("empty"))
            .replace("@@BAND_TALL@@", v["band"]("tall"))
            .replace("@@PROS@@", "".join(f"<li>{html.escape(p)}</li>" for p in v["pros"]))
            .replace("@@COSTS@@", "".join(f"<li>{html.escape(p)}</li>" for p in v["costs"]))
            .replace("@@NEXT@@", v["next"])
            .replace("@@NEXTLABEL@@", v["nextlabel"])
            .replace("@@FILE@@", v["file"])
            .replace("@@JS@@", js)
        )
        (HERE / v["file"]).write_text(page, encoding="utf-8")
        print("wrote", v["file"], len(page), "bytes")
    (HERE / "index.html").write_text(index_html(), encoding="utf-8")
    print("wrote index.html")


if __name__ == "__main__":
    build()
