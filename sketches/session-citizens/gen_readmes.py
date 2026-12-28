#!/usr/bin/env python3
"""Write per-variant README.md files + the root comparison README."""
import os
OUT = os.path.dirname(os.path.abspath(__file__))

V = {
"a1-tagged-rows": ("A1 · tagged rows",
 "One project-grouped list stays; non-human rows carry an origin glyph, owner name and a lock.",
 ["Layout: current column grouping, augmented rows", "Identity: origin badge + owner name per row", "Read-only: lock glyph + banner + interject action", "Voice: grouped under 'unassigned · no project'"],
 ["Strong at: smallest change from today", "Weak at: voice still lives in a no-project bucket"],
 "Users who want the current column with better row identity."),
"a2-three-lanes": ("A2 · three lanes",
 "The column header splits into peer lanes: projects | employees | agents.",
 ["Layout: lane switcher at column top", "Identity: each lane groups by its owner", "Read-only: lock on non-human rows; same chat pane", "Voice: inside the employee lane"],
 ["Strong at: parallel-citizen model made explicit", "Weak at: one extra click to reach a session in another lane"],
 "Users who browse by owner (employee first) as often as by project."),
"a3-identity-feed": ("A3 · identity feed",
 "One recency feed grouped by owner (project or employee); locks mark read-only rows.",
 ["Layout: single feed with 'project' and 'employee' section dividers", "Identity: owner group header + chips", "Read-only: lock glyph per row", "Voice: under the calling employee's group"],
 ["Strong at: recency-first, nothing hidden in a second lane", "Weak at: mixed owner types in one scroll"],
 "Users who work from 'what happened recently' rather than hierarchy."),
"b1-employee-grouped-calls": ("B1 · employee-grouped voice bucket (3a)",
 "Voice sessions group under the calling employee; auto description; call card with read-only dialog.",
 ["Layout: 'eve calls' group in the column", "Identity: employee group header + auto title (caller, number, duration)", "Read-only: dialog with transcript + hang up", "Drill-down: modal call card, click opens it"],
 ["Strong at: voice found by employee; call metadata visible at a glance", "Weak at: adds a non-project bucket to the column"],
 "Users who think 'who called me' rather than 'which project'."),
"b2-flat-list-badge": ("B2 · flat list + employee badge (3b)",
 "Voice rows stay in the shared list; the owner badge and auto description identify them.",
 ["Layout: unchanged project-grouped list", "Identity: employee badge + auto title on each voice row", "Read-only: same call dialog as B1", "Drill-down: click inbound row opens the call card"],
 ["Strong at: no new bucket; least structural change", "Weak at: voice still lands in the 'no project' group"],
 "Users who want the smallest change and accept the no-project bucket."),
"b3-calls-tab-employee": ("B3 · calls tab on the employee page",
 "Voice leaves the session column; calls live under the employee page with a calls tab.",
 ["Layout: agents > employee > calls tab", "Identity: employee page owns the call list + summaries", "Read-only: call dialog with hang up / transcript", "Sessions column: origin filter defaults to human"],
 ["Strong at: strongest isolation; calls belong to the employee", "Weak at: voice not visible from the chat surface"],
 "Users who treat calls as employee activity, not sessions."),
"c1-project-subgroup": ("C1 · scheduled sub-group per project",
 "Each project group gains a 'scheduled' sub-group with cadence, next run and owner.",
 ["Layout: sub-group inside the project group", "Identity: cadence chip + owner badge per automation row", "Status: dot + next-run line; pause from the automations tab", "Config: automations tab stays the config surface"],
 ["Strong at: automations visible exactly where their project sessions are", "Weak at: column grows taller per project"],
 "Users who run project-scoped automations."),
"c2-automations-lane": ("C2 · separate automations lane",
 "A peer lane in the column lists automations grouped by status, tagged with project.",
 ["Layout: projects | automations lane switcher", "Identity: project chip + owner badge", "Status: active / paused / unassigned buckets", "Config: row click opens automation detail"],
 ["Strong at: all automations in one place with project tags", "Weak at: not visible while browsing project sessions"],
 "Users with many automations across projects."),
"c3-project-detail-tab": ("C3 · project detail tab",
 "Session column untouched; automations live in the project detail surface with pause/resume.",
 ["Layout: plans > project > automations tab", "Identity: schedule chip + owner badge + run root", "Status: last run / next run lines; pause/resume buttons", "Column: unchanged"],
 ["Strong at: zero column churn; config lives next to project data", "Weak at: automations invisible from the session list"],
 "Users who keep the session column purely sessions."),
"d1-grid-wizard-modal": ("D1 · grid + wizard modal",
 "Keep the current card grid; add a headcount strip and a '+ new employee' wizard modal.",
 ["Layout: grid + headcount line + create button", "Modal: type, identity, model, tools/constitution, voice, goal/trigger", "Identity: employee / bot / agent select", "Detail: goals, executions, facts under the grid"],
 ["Strong at: smallest change; modal carries full configurability", "Weak at: grid still reads as cards, not work"],
 "Users who want a create flow without reworking the tab."),
"d2-work-first-list": ("D2 · work-first employee list",
 "Table of employees: now, today cost, last run, next schedule; detail pane with tabs; same modal.",
 ["Layout: table + selected-detail card", "Identity: name + type chip + status chip", "Detail: tabs goals / executions / calls / sessions / constitution", "Create: same wizard modal"],
 ["Strong at: answers 'who is doing what right now'", "Weak at: loses the 8-bit activity histogram per tile"],
 "Users who manage agents as workers."),
"d3-roster-dashboard": ("D3 · roster + employee dashboard",
 "Left roster list; right employee page with now / today / next, recent sessions and calls, constitution.",
 ["Layout: master-detail split", "Identity: roster with type and state", "Detail: stat cards + session/call rows + constitution summary", "Create: '+ new' opens the same wizard modal"],
 ["Strong at: deepest single-employee drill-down (calls, sessions, constitution)", "Weak at: no side-by-side comparison of all agents"],
 "Users who operate one employee at a time."),
}

for name, (title, stance, choices, trade, best) in V.items():
    d = os.path.join(OUT, name)
    os.makedirs(d, exist_ok=True)
    with open(os.path.join(d, "README.md"), "w") as f:
        f.write(f"# {title}\n\n**Stance:** {stance}\n\n## Key choices\n")
        for c in choices:
            f.write(f"- {c}\n")
        f.write("\n## Trade-offs\n")
        for t in trade:
            f.write(f"- {t}\n")
        f.write(f"\n## Best for\n{best}\n\nOpen `index.html` in a browser.\n")

with open(os.path.join(OUT, "README.md"), "w") as f:
    f.write("""# session-citizens mockups

12 throwaway HTML mockups for three parallel citizens: sessions (chat/projects), employees/agents, and automations.
**Visual gallery: open `index.html` in a browser.** Each folder holds one self-contained `index.html`.
Generated by `build.py`; gallery by `gen_index.py`. Screenshots in `shots/`.

Steer model (decision b): observe, control (pause / resume / hang up), interject (explicit, never default).
Read-only by default for voice and agent origins; employee standing chat stays steerable.
Whisper (spoken text on the next voice turn) is out of scope and tracked in gh issue #487.

## A · session column (how the citizens appear)
| | A1 tagged rows | A2 three lanes | A3 identity feed |
|---|---|---|---|
| Change from today | small | medium | medium |
| Identity | badge + owner name per row | lane per owner type | owner groups in one feed |
| Voice placement | 'unassigned · no project' | employee lane | employee group |

## B · voice
| | B1 employee bucket (3a) | B2 flat + badge (3b) | B3 calls tab |
|---|---|---|---|
| Voice location | 'eve calls' group in column | flat list, employee badge | employee page > calls tab |
| Call detail | modal call card | modal call card | call list + modal |
| Isolation | medium | low | high |

## C · automations
| | C1 project sub-group | C2 automations lane | C3 project detail tab |
|---|---|---|---|
| Where | under the project group | peer lane in column | plans > project > automations |
| Visible from sessions | yes | only on lane switch | no |
| Config | automations tab | detail page | project tab |

## D · agents tab + new employee
| | D1 grid + wizard | D2 work-first list | D3 roster + dashboard |
|---|---|---|---|
| Main view | card grid | table of work | master-detail |
| Create | wizard modal | wizard modal | wizard modal |
| Drill-down | goals/exec/facts | tabbed detail | employee page |

Open any `index.html`. `shots/` holds 1440x900 screenshots.

Gallery page: `index.html`. Live mockups: `<variant>/index.html`. Screenshots: `shots/<variant>.png`.""")
    print("readmes written")
