#!/usr/bin/env python3
"""Build the gallery index.html for the session-citizens mockups."""
import os

OUT = os.path.dirname(os.path.abspath(__file__))

GROUPS = [  ("A", "session column", "how the three citizens appear in the column",
   ["a1-tagged-rows", "a2-three-lanes", "a3-identity-feed"],
   [["change from today", "small", "medium", "medium"],
    ["identity", "badge + owner name per row", "lane per owner type", "owner groups in one feed"],
    ["voice placement", "unassigned · no project", "employee lane", "employee group"]]),
  ("B", "voice", "voice sessions, employee ownership, drill-down and isolation",
   ["b1-employee-grouped-calls", "b2-flat-list-badge", "b3-calls-tab-employee"],
   [["voice location", "eve calls group in column", "flat list + employee badge", "employee page > calls tab"],
    ["call detail", "modal call card", "modal call card", "call list + modal"],
    ["isolation", "medium", "low", "high"]]),
  ("C", "automations", "where automations show up next to project sessions",
   ["c1-project-subgroup", "c2-automations-lane", "c3-project-detail-tab"],
   [["where", "under the project group", "peer lane in column", "plans > project > automations"],
    ["visible from sessions", "yes", "only on lane switch", "no"],
    ["config", "automations tab", "detail page", "project tab"]]),
  ("D", "agents tab + new employee", "employee roster surface and the create wizard",
   ["d1-grid-wizard-modal", "d2-work-first-list", "d3-roster-dashboard"],
   [["main view", "card grid", "table of work", "master-detail"],
    ["create", "wizard modal", "wizard modal", "wizard modal"],
    ["drill-down", "goals / exec / facts", "tabbed detail", "employee page"]]),
]

META = {
"a1-tagged-rows": ("A1", "tagged rows", "One project-grouped list stays; non-human rows carry an origin glyph, owner name and a lock."),
"a2-three-lanes": ("A2", "three lanes", "Column header splits into peer lanes: projects | employees | agents."),
"a3-identity-feed": ("A3", "identity feed", "One recency feed grouped by owner (project or employee); locks mark read-only."),
"b1-employee-grouped-calls": ("B1", "employee-grouped voice bucket (3a)", "Voice groups under the calling employee; auto description; call card with read-only dialog."),
"b2-flat-list-badge": ("B2", "flat list + employee badge (3b)", "Voice rows stay in the shared list; the owner badge and auto description identify them."),
"b3-calls-tab-employee": ("B3", "calls tab on employee page", "Voice leaves the session column; calls live under the employee page with a calls tab."),
"c1-project-subgroup": ("C1", "scheduled sub-group per project", "Each project group gains a scheduled sub-group with cadence, next run and owner."),
"c2-automations-lane": ("C2", "separate automations lane", "A peer lane in the column lists automations grouped by status, tagged with project."),
"c3-project-detail-tab": ("C3", "project detail tab", "Session column untouched; automations live in the project detail surface."),
"d1-grid-wizard-modal": ("D1", "grid + wizard modal", "Keep the current card grid; add a headcount strip and a '+ new employee' wizard modal."),
"d2-work-first-list": ("D2", "work-first employee list", "Table of employees: now, today cost, last run, next schedule; detail pane with tabs."),
"d3-roster-dashboard": ("D3", "roster + employee dashboard", "Left roster list; right employee page with now / today / next, recent sessions and calls."),
}

FINALS = [
  ("final-a-sessions.html", "A", "sessions column",
   "identity feed default; three lanes and project-only are config options; right drawer on the sessions section only"),
  ("final-b-voice-calls.html", "B", "voice: calls tab",
   "calls live under the employee page (calls tab); session column is the same A view; voice excluded from sessions"),
  ("final-c-automations.html", "C", "automations sub-group",
   "project group carries an 'automations' sub-group; automations tab stays the config surface"),
  ("final-d-agents-tabs.html", "D", "agents: activity | list",
   "two top tabs: activity (current grid pane) and list (roster + dashboard, default); additive; no drawer on agents"),
]

CSS = """
*{box-sizing:border-box;margin:0;padding:0}
:root{--bg:#000;--surface:#1A1A1A;--alt:#2A2A2A;--border:#333;--text:#E0E0E0;
  --muted:#8A93A3;--p:#FF6600;--pd:#CC5500;--pglow:#FFAA33;--ok:#00FFAA;--warn:#FFCC00;--err:#FF3366;
  --mono:ui-monospace,"SF Code Pro","SF Mono",Menlo,monospace;
  --sans:-apple-system,BlinkMacSystemFont,"Segoe UI",sans-serif}
body{background:#000;color:var(--text);font:12px/1.45 var(--sans);-webkit-font-smoothing:antialiased}
a{color:var(--p);text-decoration:none}
a:hover{text-decoration:underline}
header{position:sticky;top:0;z-index:5;background:rgba(0,0,0,.92);backdrop-filter:blur(6px);
  border-bottom:1px solid var(--border);padding:10px 18px;display:flex;align-items:center;gap:14px}
header .brand{color:var(--p);font-weight:600;font-size:14px;letter-spacing:.5px}
header h1{font-size:13px;font-weight:600;color:var(--text)}
header .meta{color:var(--muted);font-size:11px}
header nav{margin-left:auto;display:flex;gap:6px}
header nav a{border:1px solid var(--border);border-radius:4px;padding:3px 8px;font:11px var(--mono);color:var(--muted)}
header nav a:hover{border-color:var(--p);color:var(--p);text-decoration:none}
.decision{margin:14px 18px 0;border:1px solid var(--border);background:var(--surface);border-radius:6px;
  padding:10px 12px;display:flex;gap:16px;flex-wrap:wrap;align-items:center;font-size:11px}
.decision b{color:var(--p)}
.chip{font:10px var(--mono);border-radius:4px;padding:1px 6px;background:rgba(255,255,255,.06);color:var(--muted)}
.chip.on{color:var(--p);background:rgba(255,102,0,.14)}
.dim{color:var(--muted)}
main{padding:8px 18px 40px}
section{margin-top:22px}
.shead{display:flex;align-items:baseline;gap:10px;margin-bottom:8px}
.shead .letter{color:var(--p);font:600 14px var(--mono)}
.shead h2{font-size:14px;font-weight:600}
.shead p{color:var(--muted);font-size:11px}
.cards{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px}
@media (max-width:1100px){.cards{grid-template-columns:1fr}}
.card{border:1px solid var(--border);background:var(--surface);border-radius:8px;overflow:hidden;display:flex;flex-direction:column}
.card .shot{position:relative;display:block;border-bottom:1px solid var(--border);background:#050403}
.card .shot img{display:block;width:100%;height:auto}
.card .shot .open{position:absolute;right:8px;bottom:8px;background:var(--p);color:#000;font-weight:600;
  font-size:10px;padding:3px 7px;border-radius:4px;opacity:.95}
.card .shot:hover .open{background:var(--pglow)}
.card .body{padding:10px 12px 12px;display:flex;flex-direction:column;gap:5px}
.card .vname{display:flex;gap:8px;align-items:baseline}
.card .vname .l{color:var(--p);font:600 12px var(--mono)}
.card .vname .n{font-weight:600;font-size:12px}
.card .stance{color:var(--text);font-size:11px}
.card .row{display:flex;gap:6px;font-size:10.5px;color:var(--muted)}
.card .row b{color:var(--muted);font-weight:600;min-width:52px}
.card .links{display:flex;gap:8px;margin-top:4px;font:10px var(--mono)}
table{border-collapse:collapse;width:100%;margin-top:10px;font-size:11px}
th,td{border:1px solid var(--border);padding:4px 8px;text-align:left}
th{background:var(--alt);color:var(--muted);font-weight:600}
td:first-child{color:var(--muted)}
footer{margin-top:28px;color:var(--muted);font-size:10.5px}
"""

def card(name):
    letter, short, stance = META[name]
    return f"""
    <div class="card">
      <a class="shot" href="{name}/index.html">
        <img src="shots/{name}.png" alt="{letter} {short}">
        <span class="open">open live →</span>
      </a>
      <div class="body">
        <div class="vname"><span class="l">{letter}</span><span class="n">{short}</span></div>
        <div class="stance">{stance}</div>
        <div class="links"><a href="{name}/index.html">live mockup</a><a href="{name}/README.md">readme</a></div>
      </div>
    </div>"""

def group_html(g):
    letter, title, blurb, names, table = g
    cards = "".join(card(n) for n in names)
    head = "".join(f"<th>{META[n][0]}</th>" for n in names)
    rows = "".join("<tr>" + "".join(f"<td>{c}</td>" for c in r) + "</tr>" for r in table)
    return f"""
  <section id="{letter.lower()}">
    <div class="shead"><span class="letter">{letter}</span><h2>{title}</h2><p>{blurb}</p></div>
    <div class="cards">{cards}</div>
    <table><tr><th></th>{head}</tr>{rows}</table>
  </section>"""

def final_section():
    cards = ""
    for href, letter, title, desc in FINALS:
        name = href.replace(".html", "")
        cards += f"""
    <div class="card">
      <a class="shot" href="{href}">
        <img src="shots/{name}.png" alt="final {letter} {title}">
        <span class="open">open live →</span>
      </a>
      <div class="body">
        <div class="vname"><span class="l">FINAL {letter}</span><span class="n">{title}</span></div>
        <div class="stance">{desc}</div>
        <div class="links"><a href="{href}">live mockup</a></div>
      </div>
    </div>"""
    return f"""
  <section id="final">
    <div class="shead"><span class="letter">&#9733;</span><h2>chosen combination</h2><p>the decisions folded into four pages — the build target</p></div>
    <div class="cards" style="grid-template-columns:repeat(2,minmax(0,1fr))">{cards}</div>
  </section>"""

html = f"""<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>meept — session-citizens mockups</title>
<style>{CSS}</style></head>
<body>
<header>
  <span class="brand">meept</span>
  <h1>session-citizens mockups</h1>
  <span class="meta">12 variants · 4 surfaces · click a screenshot to open the live mockup</span>
  <nav><a href="#final">chosen</a><a href="#a">A sessions</a><a href="#b">B voice</a><a href="#c">C automations</a><a href="#d">D agents</a></nav>
</header>

<div class="decision">
  <span><b>decisions</b></span>
  <span class="chip on">A: identity feed default · lanes / project-only via config</span>
  <span class="chip on">B3: calls tab on employee page</span>
  <span class="chip on">C1: automations sub-group</span>
  <span class="chip on">D3: additive list tab (activity | list)</span>
  <span class="chip on">drawer: sessions section only</span>
  <span class="chip on">steer: observe · control · interject</span>
  <span class="chip">whisper: gh issue 487</span>
</div>

<main>
{final_section()}
{''.join(group_html(g) for g in GROUPS)}
<footer>
  Every variant is a self-contained HTML file (no build step). Generated by build.py; this index by gen_index.py.
  Screenshots are 1440x900 from headless Chrome. Full tables: README.md.
</footer>
</main>
</body></html>
"""

with open(os.path.join(OUT, "index.html"), "w") as f:
    f.write(html)
print("wrote index.html", len(html))
