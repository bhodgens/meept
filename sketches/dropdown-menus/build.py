#!/usr/bin/env python3
"""Generate the meept GUI dropdown-menu mockup set.

One generator, four pages, one shared shell and data model:
  01-current        — reconstruction of what ships today (Material popup defaults)
  02-terminal-menu  — one terminal-style menu component for every picker
  03-command-menu   — filterable, keyboard-first popup (mini command palette)
  04-inline-controls— small choice sets become inline controls; no popups

Run:  python3 sketches/dropdown-menus/build.py
Then: bash sketches/dropdown-menus/shoot.sh
"""
import json
import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parent
REPO = ROOT.parents[1]
TOKENS = REPO / "ui/flutter_ui/lib/theme/tokens_data.dart"


def load_palettes():
    src = TOKENS.read_text()
    blocks = re.findall(r"'([a-z-]+)':\s*\{(.*?)\n  \}", src, re.S)
    out = {}
    for name, body in blocks:
        kv = dict(re.findall(r"'(\w+)':\s*'(#[0-9A-Fa-f]{6})'", body))
        if len(kv) == 19:
            out[name] = kv
    return out


PALETTES = load_palettes()
assert len(PALETTES) == 12, f"expected 12 palettes, got {len(PALETTES)}"

VARIANTS = [
    {
        "dir": "05-chosen-command-menu",
        "key": "command",
        "tag": "CHOSEN",
        "name": "chosen — command menu (no footer)",
        "stance": "V2 picked 2026-12-31: command menu on every picker, minus the bottom footer bar (no 'x of y' counter, no key hint row)",
        "short": "chosen",
        "note": "settings picks use the same filterable popup. The app surfaces keep their own confirm dialog for destructive actions, so the menu paints them red without a second click.",
        "question": "the picked design: V2 command menu with the footer bar removed",
        "show_footer": False,
    },
    {
        "dir": "01-current",
        "key": "current",
        "tag": "V0",
        "name": "current (reconstruction)",
        "stance": "what ships today: Material popup defaults — 4px radius, drop shadow, no border, colour-only selection, row heights drift 32/34/44/48, no filter, no footer",
        "short": "baseline",
        "note": "settings picks are Flutter DropdownButton widgets with an underline (settings_hub.dart:1080). A different visual family from the PopupMenuButton pills above.",
        "question": "the baseline: what the real Flutter app renders today",
    },
    {
        "dir": "02-terminal-menu",
        "key": "terminal",
        "tag": "V1",
        "name": "terminal menu",
        "stance": "one menu component for every picker: square 1px border, no shadow, monospace 11px, 34px rows, hover left rule, selected dot, destructive below a rule, keyboard footer",
        "short": "consistent terminal panel",
        "note": "settings picks use the same bordered pill and the same menu as the column filters (one control family, three call sites).",
        "question": "does one consistent terminal-style menu family fix the look without changing how menus open?",
    },
    {
        "dir": "03-command-menu",
        "key": "command",
        "tag": "V2",
        "name": "filterable command menu",
        "stance": "mini command palette popup: type to filter when a list has >5 options, ↑↓ / enter / esc, check mark on the picked option, tool descriptions, destructive pick needs a second click",
        "short": "filter + keyboard",
        "note": "settings picks use the same filterable popup. The palette menu (12 variants) and the tools menu (10 entries with descriptions) get a filter field.",
        "question": "do type-to-filter, keyboard navigation and a confirm step fix long lists and accidental deletes?",
    },
    {
        "dir": "04-inline-controls",
        "key": "inline",
        "tag": "V3",
        "name": "inline controls, no overlays",
        "stance": "choices with ≤6 options become chip rows or segmented controls; row actions expand in place; palette becomes a swatch grid; tools open a directory pane; zero popups",
        "short": "no popups",
        "note": "small choice sets (palette 12 → swatch grid, background 4 → radio list) live inside the settings rows. Nothing overlays the page.",
        "question": "can the popups go away entirely for small choice sets?",
    },
]

CSS = r"""
*{box-sizing:border-box;margin:0;padding:0}
:root{--bg:#000000;--surface:#0E0E10;--alt:#16161A;--border:#2C2C31;--text:#E0E0E0;--muted:#8A8F98;
  --p:#FF6600;--pdim:#CC5500;--pglow:#FFAA33;--pbright:#FF8800;--accent:#FF9933;
  --ok:#00FFAA;--warn:#FFCC00;--err:#FF3366;--info:#FFAA33;
  --mono:ui-monospace,"SF Mono",Menlo,monospace;
  --sans:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}
html,body{height:100%}
body{background:var(--bg);color:var(--text);font:12px/1.45 var(--sans);overflow:hidden;-webkit-font-smoothing:antialiased}
button{font:inherit;color:inherit;background:none;border:0;padding:0;cursor:pointer}
button:focus-visible{outline:2px solid var(--p);outline-offset:1px}
.strip{height:30px;display:flex;align-items:center;gap:10px;padding:0 12px;background:var(--alt);border-bottom:1px solid var(--border);font-size:11px;color:var(--muted);white-space:nowrap;overflow:hidden}
.strip b{color:var(--p);font:600 11px var(--mono)}
.strip .st{color:var(--text);overflow:hidden;text-overflow:ellipsis}
.strip .rt{margin-left:auto;font:10px var(--mono);color:var(--muted);flex:none}
.app{display:grid;grid-template-columns:68px 288px 1fr;height:calc(100vh - 30px)}
.rail{border-right:1px solid var(--border);display:flex;flex-direction:column;align-items:center;padding-bottom:6px;min-width:0}
.rail .brand{height:48px;width:100%;display:flex;align-items:center;justify-content:center;color:var(--p);font:600 13px var(--sans);letter-spacing:.5px;border-bottom:1px solid var(--border);margin-bottom:4px}
.rail .r-item{width:60px;height:52px;display:flex;flex-direction:column;align-items:center;justify-content:center;gap:2px;color:var(--muted);font-size:9.5px;border-radius:4px;position:relative;flex:none}
.rail .r-item:hover{color:var(--text)}
.rail .r-item.on{color:var(--p);background:rgba(255,102,0,.12)}
.rail .r-item.on:before{content:"";position:absolute;left:0;top:0;bottom:0;width:3px;background:var(--p);border-radius:0 2px 2px 0}
.rail .ico{font-size:14px;line-height:1}
.rail .grow{flex:1}
.col{border-right:1px solid var(--border);display:flex;flex-direction:column;overflow:hidden;min-width:0}
.col-head{display:flex;align-items:center;gap:8px;padding:10px 10px 6px}
.col-head h2{color:var(--p);font-size:15px;font-weight:600;letter-spacing:.3px}
.col-head .count{background:var(--alt);color:var(--muted);border-radius:8px;padding:1px 6px;font-size:10px}
.col-head .grow{flex:1}
.filters{display:flex;flex-wrap:wrap;gap:6px;padding:0 10px 8px;align-items:center;border-bottom:1px solid var(--border)}
.pill{display:inline-flex;align-items:center;gap:6px;height:28px;padding:0 8px;border:1px solid var(--border);border-radius:6px;background:var(--bg);white-space:nowrap}
.pill:hover{border-color:var(--p)}
.pill .lbl{font-size:10px;letter-spacing:.4px;color:var(--muted)}
.pill .val{font-size:11px;color:var(--text)}
.cv{font-size:10px;color:var(--muted)}
.list{flex:1;overflow:auto;min-height:0}
.lanes{display:flex;border-bottom:1px solid var(--border)}
.lane{flex:1;text-align:center;padding:7px 0;font-size:10.5px;color:var(--muted);border-bottom:2px solid transparent}
.lane:hover{color:var(--text)}
.lane.on{color:var(--p);border-bottom-color:var(--p)}
.ghead{display:flex;align-items:center;gap:6px;padding:8px 10px 3px;font-size:10.5px;color:var(--muted)}
.ghead .gname{color:var(--text);font-weight:600}
.ghead .gcount{font-size:10px;color:var(--muted)}
.row{display:flex;align-items:center;gap:8px;min-height:46px;padding:5px 6px 5px 9px;border-left:3px solid transparent;cursor:pointer}
.row:hover{background:var(--alt)}
.row.sel{background:var(--alt);border-left-color:var(--p)}
.dot{width:6px;height:6px;border-radius:50%;background:var(--muted);flex:none}
.dot.run{background:var(--ok);box-shadow:0 0 5px rgba(0,255,170,.6)}
.dot.err{background:var(--err)}
.r-body{flex:1;min-width:0;display:flex;flex-direction:column;gap:2px}
.r-top{display:flex;align-items:center;gap:5px;min-width:0}
.r-title{font-size:11.5px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.r-meta{font-size:10px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.chip{font-size:9px;border-radius:4px;padding:1px 5px;background:rgba(255,255,255,.06);color:var(--muted);white-space:nowrap}
.chip.arch{color:var(--muted);border:1px solid var(--border)}
.kebab{width:28px;height:28px;display:flex;align-items:center;justify-content:center;border-radius:4px;color:var(--muted);flex:none;font-size:13px}
.kebab:hover{background:rgba(255,255,255,.06);color:var(--text)}
.empty{color:var(--muted);font-size:11px;padding:10px}
.listfoot{padding:8px 10px}
.main{display:flex;flex-direction:column;min-width:0;overflow:hidden}
.topbar{height:48px;display:flex;align-items:center;gap:8px;padding:0 12px;border-bottom:1px solid var(--border);flex:none}
.crumb{flex:1;color:var(--muted);font-size:11px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.sbox{height:28px;border:1px solid var(--border);border-radius:4px;display:flex;align-items:center;gap:6px;padding:0 8px;color:var(--muted);font-size:11px;flex:none}
.kbd{border:1px solid var(--border);border-radius:3px;padding:0 4px;font-size:9px;color:var(--muted)}
.conn{display:inline-flex;align-items:center;gap:6px;height:28px;padding:0 8px;border:1px solid transparent;border-radius:6px;font:10px var(--mono);color:var(--ok)}
.conn:hover{border-color:var(--border)}
.conn .dot{background:var(--ok);box-shadow:0 0 5px rgba(0,255,170,.6)}
.conn .cv{color:var(--muted)}
.conn-inline{display:inline-flex;align-items:center;gap:8px;font:10px var(--mono);color:var(--ok);height:28px}
.conn-inline .dot{background:var(--ok);box-shadow:0 0 5px rgba(0,255,170,.6)}
.lk{color:var(--p);font:10.5px var(--mono);text-decoration:underline;text-underline-offset:2px;cursor:pointer}
.pane{flex:1;overflow:auto;padding:14px 16px;display:flex;flex-direction:column;gap:10px;min-height:0}
.pane.hidden{display:none}
.chathead{display:flex;align-items:center;gap:8px}
.chathead h1{font-size:14px;color:var(--p);font-weight:600}
.chathead .meta{font-size:10px;color:var(--muted);font-family:var(--mono)}
.msg{border:1px solid var(--border);background:var(--surface);border-radius:6px;padding:8px 10px;max-width:82%}
.msg.user{border-color:#4a3826;background:#17110b;align-self:flex-end}
.msg .who{font-size:9.5px;color:var(--muted);margin-bottom:3px}
.msg .txt{font-size:12px;white-space:pre-wrap}
.composer{margin-top:auto;border:1px solid var(--border);border-radius:6px;padding:8px 10px;display:flex;gap:8px;align-items:center;color:var(--muted);font-size:11px;background:var(--surface)}
.composer .grow{flex:1}
.shead h1{font-size:15px;color:var(--p);font-weight:600}
.shead p{font-size:11px;color:var(--muted);margin-top:2px}
.srow{display:flex;gap:14px;align-items:flex-start;padding:10px 12px;border:1px solid var(--border);background:var(--surface);border-radius:6px}
.srow .sinfo{width:200px;flex:none}
.srow .slabel{font-size:12px;font-weight:600}
.srow .shelp{font-size:10.5px;color:var(--muted);margin-top:2px;line-height:1.4}
.srow .strail{flex:1;min-width:0;display:flex;justify-content:flex-end;align-items:flex-start}
.pnote{font-size:10.5px;color:var(--muted);border-left:2px solid var(--border);padding-left:8px}
.dd-current{display:inline-flex;align-items:center;gap:8px;height:30px;padding:0 4px;border-bottom:1px solid var(--border);white-space:nowrap}
.dd-current:hover{border-bottom-color:var(--p)}
.dd-current .val{font-size:11px}
.seg{display:flex;flex-wrap:wrap;gap:1px;background:var(--border);border:1px solid var(--border);border-radius:6px;overflow:hidden;width:100%}
.seg button{flex:1 1 auto;padding:0 7px;height:26px;font-size:10.5px;color:var(--muted);background:var(--bg);white-space:nowrap;text-align:center}
.seg button:hover{color:var(--text);background:var(--alt)}
.seg button.on{color:var(--p);background:rgba(255,102,0,.12)}
.chips{display:flex;flex-wrap:wrap;gap:4px;width:100%}
.chips button{height:26px;padding:0 8px;border:1px solid var(--border);border-radius:10px;font-size:10.5px;color:var(--muted);background:var(--bg);white-space:nowrap}
.chips button:hover{border-color:var(--p);color:var(--text)}
.chips button.on{color:var(--p);border-color:var(--p);background:rgba(255,102,0,.12)}
.row-actions{display:flex;flex-wrap:wrap;gap:4px;padding:6px 8px 8px 12px;border-left:3px solid var(--p);background:rgba(255,102,0,.07)}
.row-actions button{height:26px;padding:0 8px;border:1px solid var(--border);border-radius:4px;font-size:10.5px;color:var(--text);background:var(--bg)}
.row-actions button:hover{border-color:var(--p);color:var(--p)}
.row-actions button.danger{color:var(--err);border-color:rgba(255,51,102,.45);margin-left:auto}
.row-actions button.danger:hover{border-color:var(--err);color:var(--err)}
.swatches{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:6px;width:100%}
.sw{display:flex;align-items:center;gap:6px;border:1px solid var(--border);border-radius:4px;padding:0 6px;height:30px;text-align:left;min-width:0}
.sw:hover{border-color:var(--p)}
.sw.on{border-color:var(--p);background:rgba(255,102,0,.10)}
.swdots{display:flex;gap:2px;flex:none}
.swdots i{width:7px;height:7px;border-radius:2px;display:block}
.swname{font:10px var(--mono);flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.swchk{color:var(--p);font-size:10px}
.radios{display:flex;flex-direction:column;gap:2px;width:100%}
.radio{display:flex;align-items:center;gap:8px;height:28px;padding:0 6px;border-radius:4px;font-size:11px;text-align:left}
.radio:hover{background:var(--alt)}
.radio .rbtn{width:12px;height:12px;border:1px solid var(--muted);border-radius:50%;flex:none;position:relative}
.radio.on .rbtn{border-color:var(--p)}
.radio.on .rbtn:after{content:"";position:absolute;inset:2px;border-radius:50%;background:var(--p)}
.tgrid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}
.tcard{border:1px solid var(--border);background:var(--surface);border-radius:6px;padding:8px 10px;text-align:left;min-width:0}
.tcard:hover{border-color:var(--p)}
.tcard .tname{font:600 11px var(--mono);color:var(--text)}
.tcard .tcat{font:9.5px var(--mono);color:var(--p);margin-left:6px}
.tcard .tdesc{font-size:10.5px;color:var(--muted);margin-top:2px}

/* ---- popup menu base (terminal + command share the structure) ---- */
.menu{position:fixed;z-index:50;display:flex;flex-direction:column;overflow-y:auto;text-align:left}
.menu .mi{display:flex;align-items:center;gap:8px;width:100%;text-align:left;white-space:nowrap}
.menu .mi.dis{color:var(--muted);cursor:default}
.menu .mi.dis:hover{background:none;box-shadow:none}
.menu .msep{height:1px;background:var(--border);margin:4px 0;flex:none}
.menu .mg{font:9.5px var(--mono);color:var(--muted);letter-spacing:.5px;padding:8px 12px 3px;flex:none}
.mempty{padding:8px 12px;color:var(--muted);font-size:11px}

/* current: Material popup defaults */
body[data-variant="current"] .menu{background:var(--alt);border-radius:4px;box-shadow:0 4px 14px rgba(0,0,0,.6);padding:8px 0;min-width:112px;max-width:280px}
body[data-variant="current"] .menu .mi{height:48px;padding:0 16px;font-size:11px;color:var(--text)}
body[data-variant="current"] .menu .mi:hover{background:rgba(255,255,255,.05)}
body[data-variant="current"] .menu .mi.sel{color:var(--accent)}

/* terminal */
body[data-variant="terminal"] .menu{background:var(--alt);border:1px solid var(--border);border-radius:2px;box-shadow:none;padding:4px 0;min-width:216px;max-width:340px}
body[data-variant="terminal"] .menu .mi{height:34px;padding:0 12px;font:11px var(--mono);color:var(--text)}
body[data-variant="terminal"] .menu .mi:hover,body[data-variant="terminal"] .menu .mi.active{background:rgba(255,102,0,.10);box-shadow:inset 2px 0 0 var(--p);color:var(--text)}
body[data-variant="terminal"] .menu .mi.sel{color:var(--accent)}
body[data-variant="terminal"] .menu .mi.danger{color:var(--err)}
body[data-variant="terminal"] .menu .mi .chk{width:12px;flex:none;font-size:9px;color:var(--accent)}
body[data-variant="terminal"] .menu .mstatus{padding:6px 12px;font:10px var(--mono);color:var(--muted);border-bottom:1px solid var(--border);margin-bottom:4px}
body[data-variant="terminal"] .menu .mfoot{border-top:1px solid var(--border);margin-top:4px;padding:5px 12px;font:9.5px var(--mono);color:var(--muted)}

/* command */
body[data-variant="command"] .menu{background:var(--alt);border:1px solid var(--border);border-radius:6px;box-shadow:0 10px 28px rgba(0,0,0,.55);min-width:280px;max-width:380px;max-height:380px}
body[data-variant="command"] .mfilter{border-bottom:1px solid var(--border);padding:6px 10px;flex:none}
body[data-variant="command"] .mfilter input{width:100%;background:transparent;border:0;outline:none;color:var(--text);font:11px var(--mono)}
body[data-variant="command"] .mfilter input::placeholder{color:var(--muted)}
body[data-variant="command"] .mbody{overflow-y:auto;padding:4px 0;flex:1;min-height:0}
body[data-variant="command"] .menu .mi{min-height:30px;padding:3px 10px;font-size:11px;color:var(--text);white-space:normal}
body[data-variant="command"] .menu .mi .mlabel{display:flex;flex-direction:column;min-width:0;flex:1}
body[data-variant="command"] .menu .mi .mdesc{font-size:10px;color:var(--muted);white-space:normal}
body[data-variant="command"] .menu .mi:hover,body[data-variant="command"] .menu .mi.active{background:rgba(255,102,0,.12);box-shadow:inset 2px 0 0 var(--p)}
body[data-variant="command"] .menu .mi.sel .mlabel{color:var(--accent)}
body[data-variant="command"] .menu .mi.danger{color:var(--err)}
body[data-variant="command"] .menu .mi.danger.armed{background:rgba(255,51,102,.16);box-shadow:inset 2px 0 0 var(--err);font-weight:600}
body[data-variant="command"] .menu .mi .chk{width:12px;flex:none;color:var(--accent);font-size:10px}
body[data-variant="command"] .menu .marm{font:9.5px var(--mono);border:1px solid var(--err);border-radius:3px;padding:0 4px;margin-left:6px;flex:none}
body[data-variant="command"] .menu .mfoot{display:flex;justify-content:space-between;gap:10px;border-top:1px solid var(--border);padding:4px 10px;font:9.5px var(--mono);color:var(--muted);flex:none}
body[data-variant="command"] .menu .mstatus{padding:5px 10px;font:10px var(--mono);color:var(--muted);border-bottom:1px solid var(--border);flex:none}

.toast{position:fixed;left:50%;bottom:18px;transform:translateX(-50%);background:var(--surface);border:1px solid var(--p);border-radius:5px;padding:7px 12px;font-size:11px;display:none;z-index:80}
.toast.show{display:block}
"""

JS = r"""
'use strict';
const VARIANT = '__VARIANT__';
const NO_FOOTER = __NOFOOTER__;
const PALETTES = __PALETTES__;
const PALETTE_NAMES = Object.keys(PALETTES);
const SESSIONS = [
  {id:'s1', title:'rail shell theme parity', project:'meept', origin:'human', state:'run', meta:'active · 4m ago', leaf:true},
  {id:'s2', title:'fix session column grouping', project:'meept', origin:'human', state:'idle', meta:'idle · 1h ago', leaf:true},
  {id:'s3', title:'audit dropdown menu styling', project:'meept', origin:'agent', state:'idle', meta:'agent · 2h ago', leaf:true},
  {id:'s4', title:'voice loop latency check', project:'meept', origin:'voice', state:'run', meta:'voice · 12m ago', leaf:false},
  {id:'s5', title:'plan tree wave 3 dispatch', project:'hermes-agent', origin:'employee', state:'idle', meta:'employee · 5h ago', leaf:true},
  {id:'s6', title:'site nav rebuild', project:'site', origin:'human', state:'idle', meta:'idle · 1d ago', leaf:false},
  {id:'s7', title:'rebellion sidecar tools', project:'rebellion', origin:'agent', state:'err', meta:'error · 3h ago', leaf:true},
  {id:'s8', title:'nightly ingest sweep', project:'meept', origin:'other', state:'idle', meta:'system · 2d ago', leaf:false}
];
const TOOLS = [
  {id:'memory', label:'memory', desc:'search and review episodic and task memories', cat:'lookup'},
  {id:'search', label:'search', desc:'global search across sessions, messages, tasks, memories and plans', cat:'lookup'},
  {id:'prompts', label:'prompts', desc:'prompt library and detail', cat:'lookup'},
  {id:'reflection', label:'reflection', desc:'proposal queue with apply and skip', cat:'authoring'},
  {id:'skills', label:'skills', desc:'skill list and dynamic form', cat:'authoring'},
  {id:'kanban', label:'kanban', desc:'work-item board', cat:'dev'},
  {id:'calendar', label:'calendar', desc:'agenda and create event', cat:'connect'},
  {id:'users', label:'users', desc:'multi-user awareness and status', cat:'connect'},
  {id:'metrics', label:'metrics', desc:'token usage, models, agents and grades', cat:'observe'},
  {id:'voice', label:'voice', desc:'local calls, mic capture and live sessions', cat:'observe'}
];
const LANES = [{id:'projects',label:'projects'},{id:'employees',label:'employees'},{id:'agents',label:'agents'}];
const BG_OPTIONS = ['built in picture','grid.png','sunset.png','choose image file…'];

const state = {
  scope:'all', origin:'all', grouping:'lanes', lane:'projects',
  palette:'meept', background:'built in picture',
  sel:'s1', pane:'sessions', expandedRow:null
};

const q = (s, r) => (r || document).querySelector(s);
const qa = (s, r) => Array.from((r || document).querySelectorAll(s));
function esc(s){ return String(s).replace(/[&<>"]/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;'}[c])); }
let toastTimer = null;
function toast(msg){
  const t = q('#toast'); if (!t) return;
  t.textContent = msg; t.classList.add('show');
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.classList.remove('show'), 1900);
}

const TOKEN_VARS = {primary:'--p', primaryDark:'--pdim', primaryGlow:'--pglow', primaryBright:'--pbright',
  accent:'--accent', success:'--ok', warning:'--warn', error:'--err', info:'--info',
  background:'--bg', surface:'--surface', surfaceAlt:'--alt', border:'--border',
  textPrimary:'--text', textMuted:'--muted'};
function applyPalette(name){
  const t = PALETTES[name] || PALETTES['meept'];
  const root = document.documentElement.style;
  for (const k of Object.keys(TOKEN_VARS)) root.setProperty(TOKEN_VARS[k], t[k] || '#888888');
  state.palette = PALETTES[name] ? name : 'meept';
}

function optsScope(){ return [
  {id:'all',label:'all projects'},{id:'meept',label:'meept'},{id:'hermes-agent',label:'hermes-agent'},
  {id:'site',label:'site'},{id:'rebellion',label:'rebellion'}]; }
function optsGrouping(){ return [
  {id:'identityFeed',label:'identity feed'},{id:'lanes',label:'three lanes'},{id:'projectOnly',label:'project only'}]; }
function optsOrigin(){ return ['all','human','voice','employee','agent','other'].map(x => ({id:x,label:'origin: '+x})); }
function optsBackground(){ return BG_OPTIONS.map(x => ({id:x,label:x})); }
function labelOf(opts, id){ const o = opts.find(x => x.id === id); return o ? o.label : id; }
function groupingLabel(g){ return {identityFeed:'identity feed', lanes:'three lanes', projectOnly:'project only'}[g] || g; }

/* ------------------------------ menu specs ------------------------------ */
function menuSpec(kind){
  if (kind === 'scope') return {kind, h:34, options:optsScope(), value:state.scope,
    pick:id => { state.scope = id; renderAll(); toast('scope → ' + labelOf(optsScope(), id)); }};
  if (kind === 'grouping') return {kind, h:44, options:optsGrouping(), value:state.grouping,
    pick:id => { state.grouping = id; renderAll(); toast('grouping → ' + groupingLabel(id)); }};
  if (kind === 'origin') return {kind, h:44, options:optsOrigin(), value:state.origin,
    pick:id => { state.origin = id; renderAll(); toast('origin → ' + id); }};
  if (kind === 'conn') return {kind, h:48, status:'ws://127.0.0.1:7777 · v1.4.2',
    options:[{id:'details',label:'details'},{id:'disconnect',label:'disconnect'}],
    pick:id => { toast(id === 'details' ? 'connection details dialog' : 'disconnected (mock)'); }};
  if (kind.indexOf('row:') === 0) {
    const sid = kind.slice(4);
    const s = SESSIONS.find(x => x.id === sid) || SESSIONS[0];
    return {kind, h:32, options:[
      {id:'rename',label:'rename'},
      {id:'archive',label:s.archived ? 'unarchive' : 'archive'},
      {id:'copy-id',label:'copy id'},
      {id:'fork-session',label:'fork session', disabled:!s.leaf},
      {id:'delete',label:'delete permanently', danger:true}],
      pick:id => handleRowAction(s, id)};
  }
  if (kind === 'palette') return {kind, h:48, options:PALETTE_NAMES.map(n => ({id:n,label:n})), value:state.palette,
    pick:id => { applyPalette(id); renderAll(); toast('palette → ' + id); }};
  if (kind === 'background') return {kind, h:48, options:optsBackground(), value:state.background,
    pick:id => { state.background = id; renderAll(); toast('background → ' + id); }};
  if (kind === 'tools') return {kind, h:48, options:TOOLS.map(t => ({id:t.id,label:t.label,desc:t.desc,group:t.cat})),
    pick:id => { toast('open tool → ' + id); }};
  return null;
}

function handleRowAction(s, id){
  if (id === 'delete') { toast('delete permanently → confirm dialog (the surface owns confirmation)'); return; }
  if (id === 'rename') { toast('rename dialog for ' + s.id); return; }
  if (id === 'archive') {
    s.archived = !s.archived; renderAll();
    toast((s.archived ? 'archived ' : 'unarchived ') + s.id); return;
  }
  if (id === 'copy-id') { toast('copied ' + s.id); return; }
  if (id === 'fork-session') { toast('forked ' + s.id); return; }
}

/* --------------------------- popup menu engine --------------------------- */
let menuState = null;
let onDocDown = null;
let onDocKey = null;

function closeMenu(){
  if (menuState && menuState.el) menuState.el.remove();
  menuState = null;
  if (onDocDown) { document.removeEventListener('mousedown', onDocDown, true); onDocDown = null; }
  if (onDocKey) { document.removeEventListener('keydown', onDocKey, true); onDocKey = null; }
}

function openMenu(kind, anchor){
  closeMenu();
  const spec = menuSpec(kind);
  if (!spec || !anchor) return;
  const el = document.createElement('div');
  el.className = 'menu v-' + VARIANT;
  el.id = 'menu';
  el.setAttribute('role', 'menu');
  el.setAttribute('aria-label', kind);
  document.body.appendChild(el);
  menuState = {spec, anchor, el, active:0, filterText:'', armed:null, filterable:false, selIdx:[], filterInput:null};
  el.addEventListener('click', e => {
    const b = e.target.closest('.mi');
    if (!b || b.disabled) return;
    const i = Number(b.dataset.i);
    if (!Number.isNaN(i)) choose(i);
  });
  // shell
  const optCount = spec.options.length;
  const filterable = VARIANT === 'command' && optCount > 5;
  menuState.filterable = filterable;
  let shell = '';
  if (filterable) shell += '<div class="mfilter"><input id="menu-filter" type="text" placeholder="filter ' + optCount + ' options…" autocomplete="off" spellcheck="false"></div>';
  shell += '<div class="mbody" id="menu-body"></div>';
  if (VARIANT === 'terminal') shell += '<div class="mfoot"><span>↑↓ move · enter pick · esc close</span></div>';
  if (VARIANT === 'command' && !NO_FOOTER) shell += '<div class="mfoot"><span id="menu-count"></span><span>↑↓ · enter · esc</span></div>';
  el.innerHTML = shell;
  renderMenuBody();
  const selOptIdx = spec.options.findIndex(o => spec.value != null && o.id === spec.value);
  if (selOptIdx >= 0) {
    const p = menuState.selIdx.indexOf(selOptIdx);
    if (p >= 0) { menuState.active = p; renderMenuBody(); }
  }
  if (filterable) attachFilterInput();
  positionMenu();
  onDocDown = e => {
    if (!menuState) return;
    if (menuState.el.contains(e.target)) return;
    if (menuState.anchor && menuState.anchor.contains(e.target)) return;
    closeMenu();
  };
  document.addEventListener('mousedown', onDocDown, true);
  onDocKey = e => {
    if (!menuState) return;
    if (menuState.filterInput && e.target === menuState.filterInput) return;
    if (['Escape','ArrowDown','ArrowUp','Enter'].indexOf(e.key) < 0) return;
    e.preventDefault();
    if (e.key === 'Escape') closeMenu();
    else if (e.key === 'ArrowDown') moveActive(1);
    else if (e.key === 'ArrowUp') moveActive(-1);
    else if (e.key === 'Enter') pickActive();
  };
  document.addEventListener('keydown', onDocKey, true);
  return el;
}

function attachFilterInput(){
  const inp = menuState.el.querySelector('#menu-filter');
  if (!inp) return;
  menuState.filterInput = inp;
  inp.value = menuState.filterText;
  inp.addEventListener('input', () => {
    if (!menuState) return;
    menuState.filterText = inp.value;
    menuState.active = 0;
    renderMenuBody();
    positionMenu();
  });
  inp.addEventListener('keydown', e => {
    if (!menuState) return;
    if (e.key === 'Escape') { e.preventDefault(); closeMenu(); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); moveActive(1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); moveActive(-1); }
    else if (e.key === 'Enter') { e.preventDefault(); pickActive(); }
  });
  inp.focus();
  try { inp.setSelectionRange(inp.value.length, inp.value.length); } catch (err) {}
}

function filteredOptions(){
  const all = menuState.spec.options.map((o, i) => ({o, i}));
  if (menuState.filterable && menuState.filterText) {
    const q = menuState.filterText.toLowerCase();
    return all.filter(x => (x.o.label + ' ' + (x.o.desc || '')).toLowerCase().indexOf(q) >= 0);
  }
  return all;
}

function renderMenuBody(){
  const st = menuState; if (!st) return;
  const spec = st.spec;
  const body = st.el.querySelector('#menu-body');
  if (!body) return;
  const list = filteredOptions();
  const sel = list.filter(x => !x.o.disabled);
  st.selIdx = sel.map(x => x.i);
  let h = '';
  if (spec.status) {
    if (VARIANT === 'current') h += '<button class="mi dis" disabled>' + esc(spec.status) + '</button><div class="msep"></div>';
    else h += '<div class="mstatus">' + esc(spec.status) + '</div>';
  }
  const groups = [];
  for (const it of list) {
    const g = it.o.group || '';
    let last = groups[groups.length - 1];
    if (!last || last.g !== g) { last = {g, items:[]}; groups.push(last); }
    last.items.push(it);
  }
  const multiGroup = groups.length > 1;
  const showHeader = (VARIANT === 'terminal' || VARIANT === 'command') && multiGroup;
  for (const grp of groups) {
    if (showHeader && grp.g) h += '<div class="mg">' + esc(grp.g) + '</div>';
    let sepDone = false;
    for (const it of grp.items) {
      const o = it.o, i = it.i;
      const isSel = spec.value != null && spec.value === o.id;
      const isActive = st.selIdx[st.active] === i;
      const cls = ['mi'];
      if (isSel) cls.push('sel');
      if (isActive && (VARIANT === 'terminal' || VARIANT === 'command')) cls.push('active');
      if (o.danger) cls.push('danger');
      if (o.disabled) cls.push('dis');
      if (VARIANT === 'command' && o.danger && st.armed === o.id) cls.push('armed');
      if (VARIANT === 'terminal' && o.danger && !sepDone) { h += '<div class="msep"></div>'; sepDone = true; }
      let label = o.label;
      if (VARIANT === 'command' && o.danger && st.armed === o.id) label = 'confirm: ' + o.label;
      let inner = '';
      if (VARIANT === 'current') {
        inner = esc(label);
      } else {
        inner = '<span class="chk">' + (isSel ? (VARIANT === 'command' ? '✓' : '●') : '') + '</span>' +
          '<span class="mlabel">' + esc(label) +
          (o.desc && VARIANT === 'command' ? '<span class="mdesc">' + esc(o.desc) + '</span>' : '') + '</span>';
        if (VARIANT === 'command' && o.danger && st.armed === o.id) inner += '<span class="marm">again</span>';
      }
      h += '<button class="' + cls.join(' ') + '" role="menuitem" data-i="' + i + '"' +
        (o.disabled ? ' disabled' : '') +
        (VARIANT === 'current' ? ' style="height:' + (spec.h || 48) + 'px"' : '') +
        (o.danger && VARIANT === 'terminal' ? ' data-danger="1"' : '') + '>' + inner + '</button>';
    }
  }
  if (list.length === 0) h += '<div class="mempty">no match</div>';
  body.innerHTML = h;
  const countEl = st.el.querySelector('#menu-count');
  if (countEl) countEl.textContent = list.length + ' of ' + spec.options.length;
}

function moveActive(dir){
  const st = menuState; if (!st || !st.selIdx.length) return;
  st.active = (st.active + dir + st.selIdx.length) % st.selIdx.length;
  renderMenuBody();
}

function pickActive(){
  const st = menuState; if (!st || !st.selIdx.length) return;
  const i = st.selIdx[st.active];
  if (i == null) return;
  choose(i);
}

function choose(i){
  const st = menuState; if (!st) return;
  const o = st.spec.options[i];
  if (!o || o.disabled) return;
  if (VARIANT === 'command' && o.danger && st.armed !== o.id) {
    st.armed = o.id;
    renderMenuBody();
    return;
  }
  const spec = st.spec;
  closeMenu();
  if (spec.pick) spec.pick(o.id);
}

function positionMenu(){
  const st = menuState; if (!st) return;
  const el = st.el, a = st.anchor;
  const r = a.getBoundingClientRect();
  const mr = 8;
  el.style.visibility = 'hidden';
  el.style.left = '0px';
  el.style.top = '0px';
  el.style.maxHeight = Math.min(420, window.innerHeight - 2 * mr) + 'px';
  const w = el.offsetWidth, h = el.offsetHeight;
  let left = Math.round(r.left);
  if (left + w > window.innerWidth - mr) left = Math.max(mr, window.innerWidth - w - mr);
  let top = Math.round(r.bottom + 4);
  if (top + h > window.innerHeight - mr && r.top - h - 4 >= mr) top = Math.round(r.top - h - 4);
  if (top + h > window.innerHeight - mr) top = Math.max(mr, window.innerHeight - h - mr);
  el.style.left = left + 'px';
  el.style.top = top + 'px';
  el.style.visibility = 'visible';
}

/* ------------------------------ inline pieces ------------------------------ */
function segHtml(kind, opts, value){
  const wrap = opts.length <= 3 ? 'seg' : 'chips';
  let h = '<div class="' + wrap + '" data-kind="' + kind + '">';
  for (const o of opts) {
    h += '<button data-id="' + o.id + '" class="' + (o.id === value ? 'on' : '') +
      '" onclick="segPick(\'' + kind + '\',\'' + o.id + '\')">' + esc(o.label) + '</button>';
  }
  return h + '</div>';
}
function segPick(kind, id){
  if (kind === 'scope') state.scope = id;
  else if (kind === 'grouping') state.grouping = id;
  else if (kind === 'origin') state.origin = id;
  renderAll();
}
function swatchGridHtml(){
  let h = '<div class="swatches">';
  for (const n of PALETTE_NAMES) {
    const t = PALETTES[n];
    h += '<button class="sw' + (n === state.palette ? ' on' : '') + '" data-id="' + n + '" onclick="setPaletteOpt(\'' + n + '\')">' +
      '<span class="swdots"><i style="background:' + t.background + ';border:1px solid ' + t.border + '"></i>' +
      '<i style="background:' + t.primary + '"></i><i style="background:' + t.success + '"></i></span>' +
      '<span class="swname">' + esc(n) + '</span><span class="swchk">' + (n === state.palette ? '✓' : '') + '</span></button>';
  }
  return h + '</div>';
}
function setPaletteOpt(n){ applyPalette(n); renderAll(); toast('palette → ' + n); }
function radioListHtml(){
  let h = '<div class="radios">';
  for (const o of BG_OPTIONS) {
    h += '<button class="radio' + (o === state.background ? ' on' : '') + '" data-id="' + o + '" onclick="setBackgroundOpt(\'' + o + '\')">' +
      '<span class="rbtn"></span><span>' + esc(o) + '</span></button>';
  }
  return h + '</div>';
}
function setBackgroundOpt(o){ state.background = o; renderAll(); toast('background → ' + o); }
function toggleRowActions(id){ state.expandedRow = state.expandedRow === id ? null : id; renderSessions(); }
function rowInlineAction(id, action){
  const s = SESSIONS.find(x => x.id === id); if (!s) return;
  state.expandedRow = null;
  handleRowAction(s, action);
  renderAll();
}

/* ------------------------------ shared render ------------------------------ */
function renderControls(){
  const scopeLabel = labelOf(optsScope(), state.scope);
  if (VARIANT === 'inline') {
    const scopeHost = q('#scope-host'), groupHost = q('#grouping-host'), originHost = q('#origin-host');
    if (scopeHost) scopeHost.innerHTML = segHtml('scope', optsScope(), state.scope);
    // inline segments drop the 'origin:' prefix the popup rows carry: the group is its own control
    if (groupHost) groupHost.innerHTML = segHtml('grouping', optsGrouping(), state.grouping);
    if (originHost) originHost.innerHTML = segHtml('origin', ['all','human','voice','employee','agent','other'].map(x => ({id:x, label:x})), state.origin);
    const conn = q('#conn-host');
    if (conn) conn.innerHTML = '<div class="conn-inline"><span class="dot"></span><span>connected</span>' +
      '<button class="lk" onclick="toast(\'connection details dialog\')">details</button>' +
      '<button class="lk" onclick="toast(\'disconnect (mock)\')">disconnect</button></div>';
    const pal = q('#palette-host');
    if (pal) pal.innerHTML = swatchGridHtml();
    const bg = q('#bg-host');
    if (bg) bg.innerHTML = radioListHtml();
    return;
  }
  const pill = (id, kind, lbl, val) => '<button class="pill" id="' + id + '" onclick="openMenu(\'' + kind + '\', this)">' +
    (lbl ? '<span class="lbl">' + lbl + '</span>' : '') +
    '<span class="val">' + esc(val) + '</span><span class="cv">▾</span></button>';
  const scopeHost = q('#scope-host'), groupHost = q('#grouping-host'), originHost = q('#origin-host');
  if (scopeHost) scopeHost.innerHTML = pill('scope-btn', 'scope', 'project', scopeLabel);
  if (groupHost) groupHost.innerHTML = pill('grouping-btn', 'grouping', 'grouping', groupingLabel(state.grouping));
  if (originHost) originHost.innerHTML = pill('origin-btn', 'origin', 'origin', state.origin);
  const conn = q('#conn-host');
  if (conn) conn.innerHTML = '<button class="conn" id="conn-btn" onclick="openMenu(\'conn\', this)">' +
    '<span class="dot"></span><span>connected</span><span class="cv">▾</span></button>';
  const selClass = VARIANT === 'current' ? 'dd-current' : 'pill';
  const pal = q('#palette-host');
  if (pal) pal.innerHTML = VARIANT === 'current'
    ? '<button class="' + selClass + '" id="palette-btn" onclick="openMenu(\'palette\', this)"><span class="val">' + esc(state.palette) + '</span><span class="cv">▾</span></button>'
    : pill('palette-btn', 'palette', 'palette', state.palette);
  const bg = q('#bg-host');
  if (bg) bg.innerHTML = VARIANT === 'current'
    ? '<button class="' + selClass + '" id="bg-btn" onclick="openMenu(\'background\', this)"><span class="val">' + esc(state.background) + '</span><span class="cv">▾</span></button>'
    : pill('bg-btn', 'background', 'background', state.background);
}

function visibleSessions(){
  return SESSIONS.filter(s => (state.scope === 'all' || s.project === state.scope) &&
    (state.origin === 'all' || s.origin === state.origin));
}
function laneFor(s){
  if (s.origin === 'employee') return 'employees';
  if (s.origin === 'agent') return 'agents';
  return 'projects';
}
function rowHtml(s){
  const selCls = s.id === state.sel ? ' sel' : '';
  let h = '<div class="row' + selCls + '" data-id="' + s.id + '" onclick="selectSession(\'' + s.id + '\')">' +
    '<span class="dot ' + s.state + '"></span>' +
    '<div class="r-body"><div class="r-top"><span class="r-title">' + esc(s.title) + '</span>' +
    (s.archived ? '<span class="chip arch">archived</span>' : '') + '</div>' +
    '<div class="r-meta">' + esc(s.meta) + ' · ' + esc(s.project) + '</div></div>';
  if (VARIANT === 'inline') {
    h += '<button class="kebab" onclick="event.stopPropagation();toggleRowActions(\'' + s.id + '\')" title="more actions">⋯</button>';
  } else {
    h += '<button class="kebab" id="kebab-' + s.id + '" onclick="event.stopPropagation();openMenu(\'row:' + s.id + '\', this)" title="more actions">⋯</button>';
  }
  h += '</div>';
  if (VARIANT === 'inline' && state.expandedRow === s.id) {
    h += '<div class="row-actions" onclick="event.stopPropagation()">' +
      '<button onclick="rowInlineAction(\'' + s.id + '\',\'rename\')">rename</button>' +
      '<button onclick="rowInlineAction(\'' + s.id + '\',\'archive\')">' + (s.archived ? 'unarchive' : 'archive') + '</button>' +
      '<button onclick="rowInlineAction(\'' + s.id + '\',\'copy-id\')">copy id</button>' +
      '<button onclick="rowInlineAction(\'' + s.id + '\',\'fork-session\')">fork session</button>' +
      '<button class="danger" onclick="rowInlineAction(\'' + s.id + '\',\'delete\')">delete permanently</button></div>';
  }
  return h;
}
function selectSession(id){ state.sel = id; renderAll(); }
function setLane(lane){ state.lane = lane; renderSessions(); }
function clearFilters(){ state.scope = 'all'; state.origin = 'all'; renderAll(); }

function renderSessions(){
  const list = q('#session-list'); if (!list) return;
  const sessions = visibleSessions();
  const out = [];
  let shown = 0;
  if (state.grouping === 'lanes') {
    out.push('<div class="lanes">' + LANES.map(l =>
      '<button class="lane' + (l.id === state.lane ? ' on' : '') + '" data-lane="' + l.id + '" onclick="setLane(\'' + l.id + '\')">' + l.label + '</button>').join('') + '</div>');
    const inLane = sessions.filter(s => laneFor(s) === state.lane);
    shown = inLane.length;
    if (!inLane.length) out.push('<div class="empty">no sessions in this lane</div>');
    for (const s of inLane) out.push(rowHtml(s));
  } else if (state.grouping === 'projectOnly') {
    shown = sessions.length;
    const byProj = {};
    for (const s of sessions) { if (!byProj[s.project]) byProj[s.project] = []; byProj[s.project].push(s); }
    for (const p of Object.keys(byProj)) {
      out.push('<div class="ghead"><span class="gname">' + esc(p) + '</span><span class="gcount">' + byProj[p].length + '</span></div>');
      for (const s of byProj[p]) out.push(rowHtml(s));
    }
    if (!sessions.length) out.push('<div class="empty">no sessions match these filters</div>');
    out.push('<div class="listfoot"><button class="lk" onclick="clearFilters()">show all</button></div>');
  } else {
    shown = sessions.length;
    if (!sessions.length) out.push('<div class="empty">no sessions match these filters</div>');
    for (const s of sessions) out.push(rowHtml(s));
    out.push('<div class="listfoot"><button class="lk" onclick="clearFilters()">show all</button></div>');
  }
  list.innerHTML = out.join('');
  const count = q('#session-count');
  if (count) count.textContent = String(shown);
}

function renderPanes(){
  const ps = q('#pane-sessions'), pset = q('#pane-settings'), pt = q('#pane-tools');
  if (ps) ps.classList.toggle('hidden', state.pane !== 'sessions');
  if (pset) pset.classList.toggle('hidden', state.pane !== 'settings');
  if (pt) pt.classList.toggle('hidden', state.pane !== 'tools');
  const grid = q('#tools-grid');
  if (grid) {
    if (VARIANT === 'inline') {
      grid.innerHTML = TOOLS.map(t =>
        '<button class="tcard" data-tool="' + t.id + '" onclick="openToolFromPane(\'' + t.id + '\')">' +
        '<div><span class="tname">' + esc(t.label) + '</span><span class="tcat">' + esc(t.cat) + '</span></div>' +
        '<div class="tdesc">' + esc(t.desc) + '</div></button>').join('');
    } else {
      grid.innerHTML = '<p class="pnote">in this variant the rail tools entry opens a menu instead of this pane. Use the rail tools button.</p>';
    }
  }
  const cur = SESSIONS.find(s => s.id === state.sel) || SESSIONS[0];
  const title = q('#chat-title'), crumb = q('#crumb');
  if (title) title.textContent = cur.title;
  if (crumb) crumb.textContent = 'sessions / ' + cur.title;
  qa('.rail .r-item').forEach(b => {
    const p = b.dataset.pane;
    b.classList.toggle('on', p === state.pane || (b.id === 'rail-tools' && state.pane === 'tools'));
  });
}

function openToolFromPane(id){ toast('open tool → ' + id); }
function setPane(p){ closeMenu(); state.pane = p; renderAll(); }
function railToolsClick(el){
  if (VARIANT === 'inline') { state.pane = 'tools'; renderAll(); return; }
  const anchor = el || q('#rail-tools');
  openMenu('tools', anchor);
}

function renderAll(){
  renderControls();
  renderSessions();
  renderPanes();
}

/* --------------------------------- boot --------------------------------- */
(function boot(){
  const raw = (location.hash && location.hash.length > 1) ? location.hash.slice(1) : location.search.slice(1);
  const qp = new URLSearchParams(raw);
  if (qp.get('palette')) applyPalette(qp.get('palette'));
  const paneQ = qp.get('pane');
  if (paneQ === 'settings' || paneQ === 'tools') state.pane = paneQ;
  const openKind = qp.get('open');
  if (openKind === 'row' && VARIANT === 'inline') state.expandedRow = qp.get('id') || 's2';
  renderAll();
  if (openKind && VARIANT !== 'inline') {
    if (openKind === 'scope') openMenu('scope', q('#scope-btn'));
    else if (openKind === 'grouping') openMenu('grouping', q('#grouping-btn'));
    else if (openKind === 'origin') openMenu('origin', q('#origin-btn'));
    else if (openKind === 'conn') openMenu('conn', q('#conn-btn'));
    else if (openKind === 'row') {
      const id = qp.get('id') || 's2';
      const a = q('#kebab-' + id);
      if (a) openMenu('row:' + id, a);
    } else if (openKind === 'palette') openMenu('palette', q('#palette-btn'));
    else if (openKind === 'tools') railToolsClick(q('#rail-tools'));
  } else if (openKind === 'tools' && VARIANT === 'inline') {
    state.pane = 'tools';
    renderAll();
  }
})();
"""

SHELL_HTML = r"""
<div class="strip"><b>__TAG__</b><span class="st">__STANCE__</span><span class="rt">__NAME__ · interactive mockup</span></div>
<div class="app">
  <nav class="rail" aria-label="sections">
    <div class="brand">meept</div>
    <button class="r-item on" data-pane="sessions" onclick="setPane('sessions')"><span class="ico">▤</span>sessions</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('plans is not modeled in this mockup')"><span class="ico">⌗</span>plans</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('tasks is not modeled in this mockup')"><span class="ico">✓</span>tasks</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('agents is not modeled in this mockup')"><span class="ico">◈</span>agents</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('overwatch is not modeled in this mockup')"><span class="ico">◉</span>overwatch</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('queue is not modeled in this mockup')"><span class="ico">≡</span>queue</button>
    <button class="r-item" title="not modeled in this mockup" onclick="toast('automations is not modeled in this mockup')"><span class="ico">↻</span>automations</button>
    <div class="grow"></div>
    <button class="r-item" id="rail-tools" onclick="railToolsClick(this)"><span class="ico">⚒</span>tools</button>
    <button class="r-item" data-pane="settings" onclick="setPane('settings')"><span class="ico">⚙</span>settings</button>
  </nav>
  <aside class="col">
    <div class="col-head"><h2>sessions</h2><span class="count" id="session-count">8</span><span class="grow"></span></div>
    <div class="filters">
      <div id="scope-host"></div>
      <div id="grouping-host"></div>
      <div id="origin-host"></div>
    </div>
    <div class="list" id="session-list"></div>
  </aside>
  <main class="main">
    <div class="topbar">
      <span class="crumb" id="crumb">sessions / rail shell theme parity</span>
      <span class="sbox">search <span class="kbd">⌘K</span></span>
      <div id="conn-host"></div>
    </div>
    <div class="pane" id="pane-sessions">
      <div class="chathead"><h1 id="chat-title">rail shell theme parity</h1><span class="meta">session · meept · human</span></div>
      <div class="msg agent"><div class="who">meept</div><div class="txt">The rail shell is mounted. Session list is live, four menus sit in this column and the top bar: project scope, grouping, origin and the connection chip.</div></div>
      <div class="msg user"><div class="who">you</div><div class="txt">the dropdowns feel bolted on. can we mock alternatives?</div></div>
      <div class="msg agent"><div class="who">meept</div><div class="txt">Yes. Every picker on this page is live — open the menus, filter, pick an option and the column reacts. The rail settings entry shows the settings selects.</div></div>
      <div class="composer"><span class="grow">message meept…</span><span class="kbd">enter</span></div>
    </div>
    <div class="pane hidden" id="pane-settings">
      <div class="shead"><h1>settings</h1><p>client section · palette and background · the pickers below are the same ones the real settings hub renders (settings_hub.dart:1080, settings_client_sections.dart:636)</p></div>
      <div class="srow">
        <div class="sinfo"><div class="slabel">palette</div><div class="shelp">the colour variant. meept is the house palette. the change applies immediately and is saved for this client</div></div>
        <div class="strail"><div id="palette-host" style="width:100%"></div></div>
      </div>
      <div class="srow">
        <div class="sinfo"><div class="slabel">background image</div><div class="shelp">the picture painted behind the app. the built in picture belongs to the meept palette only</div></div>
        <div class="strail"><div id="bg-host" style="width:100%"></div></div>
      </div>
      <p class="pnote">__NOTE__</p>
    </div>
    <div class="pane hidden" id="pane-tools">
      <div class="shead"><h1>tools</h1><p>directory of the ten tool surfaces (tools_dropdown.dart)</p></div>
      <div class="tgrid" id="tools-grid"></div>
    </div>
  </main>
</div>
<div class="toast" id="toast"></div>
"""


def page_html(v):
    head = (
        '<!doctype html>\n<html lang="en"><head><meta charset="utf-8">\n'
        '<meta name="viewport" content="width=device-width,initial-scale=1">\n'
        f'<title>meept gui — dropdown menus · {v["name"]}</title>\n'
        f'<style>{CSS}</style></head>\n<body data-variant="{v["key"]}">\n'
    )
    body = (SHELL_HTML
            .replace("__TAG__", v["tag"])
            .replace("__STANCE__", v["stance"])
            .replace("__NAME__", v["name"])
            .replace("__NOTE__", v["note"]))
    js = (JS.replace("__VARIANT__", v["key"])
            .replace("__NOFOOTER__", "true" if not v.get("show_footer", True) else "false")
            .replace("__PALETTES__", json.dumps(PALETTES)))
    return head + body + f"\n<script>{js}</script>\n</body></html>\n"


VARIANT_README = """# {name} ({tag})

**Question:** {question}

## Design stance
{stance}

## What changes

{changes}

## Trade-offs
- Strong at: {strong}
- Weak at: {weak}

## How to drive it
- Column filters (scope, grouping, origin) pick options and filter the session list.
- Row `⋯` opens the row actions; `delete permanently` sits in the last position.
- Rail `tools` opens the tools list; rail `settings` shows the palette and background pickers.
- `?open=scope|grouping|origin|conn|row|palette|tools` opens a control on load.
- `?pane=settings` opens the settings pane on load.
"""


def variant_readme(v):
    d = v["key"]
    if d == "current":
        changes = ("- Reconstruction of the shipped Material popups: `color: palette.surfaceAlt`, 4px radius, drop shadow,\n"
                   "  no border, 16px text inset, 8px top/bottom padding.\n"
                   "- Row heights follow the real call sites: scope 34, row menu 32, origin and grouping 44, connection 48.\n"
                   "- Selected option is orange text only. `delete permanently` is a plain row. No filter, no footer hint.\n"
                   "- Settings pickers are an underlined DropdownButton, a different visual family from the pills.")
        strong = "familiar Material behaviour, zero code changes"
        weak = "looks bolted onto the terminal palette; selected state is colour-only; row heights drift"
    elif d == "terminal-menu":
        changes = ("- One menu component: `surfaceAlt` fill, 1px `border` stroke, 2px radius, no shadow, 4px vertical padding.\n"
                   "- Every row 34px, monospace 11px, 8px gap, 12px inset. Hover and keyboard-active rows get a 2px left accent rule.\n"
                   "- Selected row carries a `●` dot in the accent colour.\n"
                   "- Destructive rows are red and sit below a 1px rule. Category headers (tools menu) are 9.5px monospace.\n"
                   "- Footer hint line: `↑↓ move · enter pick · esc close`. Trigger pills all 28px high, 1px border, 6px radius.")
        strong = "one predictable surface for every picker; selection and destructive actions are legible"
        weak = "long lists (10 tools) need scrolling; no search"
    elif d == "command-menu":
        changes = ("- Menus with more than 5 options (origin 6, tools 10, palette 12) get an auto-focused filter field.\n"
                   "- Rows show a check mark on the selected option, an active-row highlight for keyboard navigation, and tool descriptions.\n"
                   "- Footer shows `n of N` plus `↑↓ · enter · esc`.\n"
                   "- Destructive pick arms on the first click (`confirm: delete permanently · again`) and commits on the second.")
        strong = "fast for long lists (tools, 12 palettes); protects destructive actions"
        weak = "heavier popup chrome; a filter field is noise for 3-option menus (hidden there)"
    else:
        changes = ("- Scope, grouping and origin (5, 3, 6 options) become inline controls in the filter strip: segmented for 3 options, a wrapping chip row for 4-6.\n"
                   "- Row `⋯` expands a row-action strip under the row; the destructive action is pushed to the right edge.\n"
                   "- Palette picker becomes a 3-column swatch grid inside the settings row; background becomes a radio list.\n"
                   "- Rail `tools` opens a tools directory pane instead of a menu. Connection chip becomes inline details/disconnect links.")
        strong = "no overlays, current value always visible, nothing to discover behind a click"
        weak = "filter strip gets busy; the 6-option origin row wraps; row action strips push the list down"
    return VARIANT_README.format(
        name=v["name"], tag=v["tag"], question=v["question"], stance=v["stance"],
        changes=changes, strong=strong, weak=weak)


def build():
    for v in VARIANTS:
        d = ROOT / v["dir"]
        d.mkdir(exist_ok=True)
        (d / "index.html").write_text(page_html(v))
        (d / "README.md").write_text(variant_readme(v))
    build_gallery()


SHOT_STATES = [
    ("", "scope"), ("-row", "row"), ("-settings", "palette"), ("-tools", "tools"),
]


def build_gallery():
    cards = []
    for v in VARIANTS:
        nn = v["dir"]
        cards.append(f"""
  <section id="{nn}">
    <div class="shead"><span class="letter">{v['tag']}</span><h2>{v['name']}</h2><p>{v['stance']}</p></div>
    <div class="cards">
      <div class="card">
        <a class="shot" href="{nn}/index.html"><img src="shots/{nn}.png" alt="{v['name']}"><span class="open">open live →</span></a>
        <div class="body">
          <div class="vname"><span class="l">{v['tag']}</span><span class="n">{v['name']}</span></div>
          <div class="stance">{v['question']}</div>
          <div class="row"><b>settings</b><span><a href="{nn}/index.html#pane=settings">settings picker</a> · <a href="{nn}/index.html#pane=settings&amp;open=palette">palette open</a></span></div>
          <div class="row"><b>row menu</b><span><a href="{nn}/index.html#open=row">row actions open</a> · <a href="{nn}/index.html#open=tools">tools</a></span></div>
          <div class="links"><a href="{nn}/index.html">live mockup</a><a href="{nn}/README.md">readme</a></div>
        </div>
      </div>
      <div class="card">
        <a class="shot" href="{nn}/index.html#pane=settings&amp;open=palette"><img src="shots/{nn}-settings.png" alt="{v['name']} settings"><span class="open">settings →</span></a>
        <div class="body">
          <div class="vname"><span class="l">{v['tag']}b</span><span class="n">settings picker</span></div>
          <div class="stance">{v['note']}</div>
          <div class="links"><a href="{nn}/index.html#pane=settings&amp;open=palette">live mockup</a><a href="shots/{nn}-tools.png">tools shot</a><a href="shots/{nn}-row.png">row shot</a></div>
        </div>
      </div>
    </div>
  </section>""")

    table = """
<table>
  <tr><th>dimension</th><th>V0 current</th><th>V1 terminal menu</th><th>V2 command menu</th><th>V3 inline controls</th></tr>
  <tr><td>panel</td><td>4px radius, shadow, no border</td><td>2px radius, 1px border, no shadow</td><td>6px radius, 1px border, soft shadow</td><td>no overlay</td></tr>
  <tr><td>row height</td><td>32 / 34 / 44 / 48 per call site</td><td>34 everywhere</td><td>30 min (two-line rows grow)</td><td>26 (segments) / 28 (strips)</td></tr>
  <tr><td>selected state</td><td>orange text only</td><td>● dot + accent text</td><td>✓ check + accent text</td><td>filled segment / swatch border</td></tr>
  <tr><td>destructive</td><td>plain row</td><td>red, below a rule</td><td>red, second click confirms</td><td>right-aligned red button in the strip</td></tr>
  <tr><td>long lists (tools, palette)</td><td>scroll, no filter</td><td>scroll, category headers</td><td>type-to-filter + keyboard</td><td>directory pane / swatch grid</td></tr>
  <tr><td>keyboard</td><td>↑↓ enter esc (no hint)</td><td>↑↓ enter esc + footer hint</td><td>↑↓ enter esc + filter field</td><td>tab / click only</td></tr>
  <tr><td>settings picker</td><td>underline DropdownButton</td><td>same pill + same menu</td><td>same pill + filterable menu</td><td>swatch grid + radio list</td></tr>
</table>"""

    facts = """
<ul class="facts">
  <li>no <code>popupMenuTheme</code> or <code>dropdownMenuTheme</code> in <code>ui/flutter_ui/lib</code> — every menu falls back to Material defaults for shape, shadow, padding and ink.</li>
  <li><code>surface_kit.dart:522</code> scope selector: <code>color: surfaceAlt</code>, item height 34, selected option = accent text only.</li>
  <li><code>session_column.dart:1595</code> row menu (showMenu): item height 32, <code>delete permanently</code> is a plain item, no separator, no red.</li>
  <li><code>session_column.dart:2895</code> and <code>:2973</code> origin / grouping menus: item height 44 — different from 34 above.</li>
  <li><code>connection_status.dart:206</code> connection menu: default PopupMenuItem height (48).</li>
  <li><code>settings_hub.dart:1080</code>, <code>settings_client_sections.dart:636</code>, <code>:830</code>: DropdownButton with underline — a third control family.</li>
  <li><code>tools_dropdown.dart</code>: ten tool entries in one flat menu, no filter and no category grouping.</li>
</ul>"""

    html = f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>meept — dropdown menu mockups</title>
<style>
*{{box-sizing:border-box;margin:0;padding:0}}
:root{{--bg:#000;--surface:#0E0E10;--alt:#16161A;--border:#2C2C31;--text:#E0E0E0;--muted:#8A8F98;
  --p:#FF6600;--pd:#CC5500;--pglow:#FFAA33;--ok:#00FFAA;--warn:#FFCC00;--err:#FF3366;
  --mono:ui-monospace,"SF Code Pro","SF Mono",Menlo,monospace;
  --sans:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}}
body{{background:#000;color:var(--text);font:12px/1.45 var(--sans);-webkit-font-smoothing:antialiased}}
a{{color:var(--p);text-decoration:none}}
a:hover{{text-decoration:underline}}
header{{position:sticky;top:0;z-index:5;background:rgba(0,0,0,.92);backdrop-filter:blur(6px);
  border-bottom:1px solid var(--border);padding:10px 18px;display:flex;align-items:center;gap:14px}}
header .brand{{color:var(--p);font-weight:600;font-size:14px;letter-spacing:.5px}}
header h1{{font-size:13px;font-weight:600;color:var(--text)}}
header .meta{{color:var(--muted);font-size:11px}}
header nav{{margin-left:auto;display:flex;gap:6px}}
header nav a{{border:1px solid var(--border);border-radius:4px;padding:3px 8px;font:11px var(--mono);color:var(--muted)}}
header nav a:hover{{border-color:var(--p);color:var(--p);text-decoration:none}}
.decision{{margin:14px 18px 0;border:1px solid var(--border);background:var(--surface);border-radius:6px;
  padding:10px 12px;display:flex;gap:16px;flex-wrap:wrap;align-items:center;font-size:11px}}
.decision b{{color:var(--p)}}
.chip{{font:10px var(--mono);border-radius:4px;padding:1px 6px;background:rgba(255,255,255,.06);color:var(--muted)}}
.chip.on{{color:var(--p);background:rgba(255,102,0,.14)}}
main{{padding:8px 18px 40px}}
section{{margin-top:22px}}
.shead{{display:flex;align-items:baseline;gap:10px;margin-bottom:8px}}
.shead .letter{{color:var(--p);font:600 14px var(--mono)}}
.shead h2{{font-size:14px;font-weight:600;white-space:nowrap}}
.shead p{{color:var(--muted);font-size:11px}}
.cards{{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}}
@media (max-width:1100px){{.cards{{grid-template-columns:1fr}}}}
.card{{border:1px solid var(--border);background:var(--surface);border-radius:8px;overflow:hidden;display:flex;flex-direction:column}}
.card .shot{{position:relative;display:block;border-bottom:1px solid var(--border);background:#050403}}
.card .shot img{{display:block;width:100%;height:auto}}
.card .shot .open{{position:absolute;right:8px;bottom:8px;background:var(--p);color:#000;font-weight:600;
  font-size:10px;padding:3px 7px;border-radius:4px;opacity:.95}}
.card .shot:hover .open{{background:var(--pglow)}}
.card .body{{padding:10px 12px 12px;display:flex;flex-direction:column;gap:5px}}
.card .vname{{display:flex;gap:8px;align-items:baseline}}
.card .vname .l{{color:var(--p);font:600 12px var(--mono)}}
.card .vname .n{{font-weight:600;font-size:12px}}
.card .stance{{color:var(--text);font-size:11px}}
.card .row{{display:flex;gap:6px;font-size:10.5px;color:var(--muted)}}
.card .row b{{color:var(--muted);font-weight:600;min-width:52px}}
.card .links{{display:flex;gap:8px;margin-top:4px;font:10px var(--mono)}}
table{{border-collapse:collapse;width:100%;margin-top:10px;font-size:11px}}
th,td{{border:1px solid var(--border);padding:4px 8px;text-align:left;vertical-align:top}}
th{{background:var(--alt);color:var(--muted);font-weight:600}}
td:first-child{{color:var(--muted)}}
.facts{{margin-top:10px;padding-left:18px;font-size:11px;color:var(--muted);display:flex;flex-direction:column;gap:3px}}
.facts code{{font:10.5px var(--mono);color:var(--text)}}
footer{{margin-top:28px;color:var(--muted);font-size:10.5px}}
</style></head>
<body>
<header>
  <span class="brand">meept</span>
  <h1>dropdown menu mockups</h1>
  <span class="meta">4 variants · same shell, same data · click a screenshot to open the live mockup</span>
  <nav><a href="#chosen">chosen</a><a href="#01-current">V0 current</a><a href="#02-terminal-menu">V1 terminal</a><a href="#03-command-menu">V2 command</a><a href="#04-inline-controls">V3 inline</a><a href="#compare">compare</a><a href="#facts">facts</a></nav>
</header>

<div class="decision">
  <span><b>same in every variant</b></span>
  <span class="chip on">shell: rail 68 | column 288 | main</span>
  <span class="chip on">top bar 48</span>
  <span class="chip on">meept palette tokens</span>
  <span class="chip on">8 sessions · 4 projects · 10 tools · 12 palettes</span>
  <span class="chip">one dimension changes per variant: the picker mechanism</span>
  <span class="chip on">chosen: V2 command menu, footer bar removed</span>
</div>

<main>
{''.join(cards)}

  <section id="chosen">
    <div class="shead"><span class="letter">PICK</span><h2>chosen design — V2 command menu, no footer bar</h2><p>2026-12-31 owner ruling: every dropdown becomes the V2 command menu; the bottom bar with the "x of y" counter is removed</p></div>
    <div class="cards">
      <div class="card">
        <a class="shot" href="05-chosen-command-menu/index.html"><img src="shots/05-chosen-command-menu.png" alt="chosen command menu"><span class="open">open live →</span></a>
        <div class="body">
          <div class="vname"><span class="l">CHOSEN</span><span class="n">command menu, no footer</span></div>
          <div class="stance">same panel, rows, filter field and keyboard as V2 — the footer bar is gone</div>
          <div class="links"><a href="05-chosen-command-menu/index.html">live mockup</a><a href="05-chosen-command-menu/index.html#open=row">row menu</a><a href="05-chosen-command-menu/index.html#pane=settings&amp;open=palette">settings</a></div>
        </div>
      </div>
      <div class="card">
        <a class="shot" href="05-chosen-command-menu/index.html#open=tools"><img src="shots/05-chosen-command-menu-tools.png" alt="chosen tools menu"><span class="open">tools menu →</span></a>
        <div class="body">
          <div class="vname"><span class="l">CHOSEN</span><span class="n">tools menu, filter + groups, no footer</span></div>
          <div class="stance">filter field appears above 5 options; the list ends after the last row</div>
          <div class="links"><a href="05-chosen-command-menu/index.html#open=tools">live mockup</a><a href="05-chosen-command-menu/README.md">readme</a></div>
        </div>
      </div>
    </div>
  </section>

  <section id="compare">
    <div class="shead"><span class="letter">Δ</span><h2>comparison</h2><p>one dimension per variant · all values measured from the generated pages</p></div>
    {table}
  </section>

  <section id="facts">
    <div class="shead"><span class="letter">!</span><h2>what the real app does today</h2><p>sources in the Flutter tree</p></div>
    {facts}
  </section>

  <footer>generated by build.py · shots/ holds one screenshot per state · every page is a self-contained HTML file with no dependencies</footer>
</main>
</body></html>
"""
    (ROOT / "index.html").write_text(html)


if __name__ == "__main__":
    build()
    print("built 4 variant pages + gallery in", ROOT)
