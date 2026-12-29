# session-sidebar-top mockups

4 throwaway HTML mockups for the top of the sessions column: the tabs, count/search/new/collapse cluster, status pills, origin pill, grouping dropdown and lane row.

**Visual gallery: `open /Users/caimlas/git/meept/sketches/session-sidebar-top/index.html`**

Every page is self-contained, interactive, rendered at the shipped column width (288px, `kSessionColumnWidth`) in the meept palette, and shows 10 realistic session rows below the header. Each page has a `demo state` switch (`rest` / `filter active`) so both states can be seen without hunting for the right click sequence.

## What the real top of the column is

Read from `ui/flutter_ui/lib/features/home/widgets/session_column.dart` at HEAD. The controls live in the sessions column, not the 340px context drawer; the column is fixed at 288px (`kSessionColumnWidth = 288`, row height 46, selection rule 3px).

`build()` order: `TransientStatusLine` -> `_header` (always) -> `_filterRow` (sessions view only) -> optional `LoadBar` (needs review + loading) -> `_feed`.

| # | row | control | state / write | key or action |
|---|---|---|---|---|
| 1 | tabs | `sessions` tab | `sessionColumnViewLaneProvider`, pref `gui.session_column_lane` | `session-lane-sessions` |
| 2 | tabs | `collections` tab | same provider | `session-lane-collections` |
| 3 | actions | count badge, total `sessionState.sessions.length` | read only, radius 8, `textMuted` 11px | none |
| 4 | actions | search icon (36x36, 18px glyph) | `goToolSearchScoped(SearchScope.sessions)` -> `/tools/search` | `session-search` |
| 5 | actions | `+` (22px glyph) | opens new-session modal browser | `session-new` |
| 6 | actions | `<<` collapse | `guiColumnOpenProvider = false` | `session-column-collapse` |
| 7 | filter | status pills `all` `active` `needs review` | `sessionFilterProvider` (autoDispose); `needs review` also fetches `memoryReviewPendingProvider` and lights `LoadBar` | `session-filter-all`, `session-filter-active`, `session-filter-needs-review` |
| 8 | filter | origin pill `origin: <mode>`, menu `origin: all\|human\|voice\|employee\|agent\|other` | `SessionNotifier.setOriginFilter` -> daemon refetch | `session-origin-filter` |
| 9 | filter | `grouping` label + dropdown `identity feed` / `three lanes` / `project only` | `sessionColumnModeProvider`, pref `gui.session_column_grouping`; dropdown is `Expanded` | `session-grouping` |
| 10 | filter (lanes only) | `projects` / `employees` / `agents` underline tabs | `sessionColumnLaneProvider`, default `projects` | `session-lane-projects`, `-employees`, `-agents` |

Strings stay lowercase; `needs review` and `three lanes` carry their space verbatim.

## Drift against the six-row description

1. **The lane row is conditional.** `projects | employees | agents` renders only when `mode == SessionColumnMode.lanes`. The default grouping is `identity feed`, so the common top stack is 5 rows, not 6; 6 rows is the `three lanes` case.
2. **The whole filter block disappears in collections view.** `_filterRow` is guarded by `viewLane == sessions`; in `collections` only the two header rows show, then the collections lane and the feed. Status, origin, grouping and lanes are not reachable there.
3. **The count badge is the total, not the filtered count.** It reads `sessionState.sessions.length` and never changes when a filter is applied.
4. **The origin pill is lit at rest.** Border is `primary` and text `primary` when `originFilter == 'all'`, and falls back to `border` / `textMuted` once a real origin is chosen. That is the inverse of the pill convention (primary = active) and makes the default look selected.
5. **The origin pill is a Wrap sibling, not its own row.** The pills and the origin dropdown are children of one `Wrap(spacing: 6, runSpacing: 6)`. Estimated at 11px type, three pills plus the origin pill come to roughly 270px against ~267px of content width, so at 288 it lands on its own line the way the owner's screenshot shows; the code comment only guarantees the pills wrap rather than overflow at the 240px minimum width.
6. **Grouping label and value are split.** `grouping` is a separate `Text`; the dropdown only shows the value (`identity feed`), unlike origin which repeats its label inside the pill (`origin: all`). The dropdown fills the remaining row via `Expanded`.
7. **Voice sessions never appear in this column.** The visible list filters `!isVoiceSession(s)`, so the `voice` origin option returns nothing here.
8. **Not a control, but part of the stack:** `LoadBar` sits between the filter block and the feed when `needs review` is selected and the list is loading.

## Variations

| | 01 progressive disclosure | 02 state as chips | 03 segmented toolbar | 04 hierarchical reduction |
|---|---|---|---|---|
| Principle | one header line + one-line state summary, all filters in one popover | one row at rest; set filters appear as removable chips | keep controls visible, compress to a status segment + two dense dropdowns | fold count into the tab, status as text tabs, origin/grouping in overflow |
| Rows in header at rest | 2 | 1 | 3 (tab row, segment, dense pair) | 2 |
| Rows with a filter set | 2 (summary wraps to 2 lines) | 2 (chips wrap to 2 lines for 3 chips) | 4 (tab row, segment, dense pair, lanes) | 3 (tab row, status, lanes) |
| List top at rest (measured) | 61px | 41px | 97px | 60px |
| List top, filter active (measured) | 75px | 88px | 125px | 84px |
| Status change | 1 click (popover) | 2 clicks (menu, then value) | 1 click (segment) | 1 click (text tab) |
| Origin / grouping visible at rest | no, in popover | only when set | yes, both values | no, behind `...` |
| Count placement | summary line | tab label | tab label | tab label |
| Lanes row | inside popover + summary text | inside grouping chip | underline row in three lanes | inline tabs in three lanes |
| Main cost | extra click per filter change; state read from a sentence | add-filter is 2 steps; 3+ chips wrap | dense 22px targets; header still busiest | origin and grouping least discoverable |

## Recommendation (ranked)

1. **04 hierarchical reduction** - removes a level rather than hiding controls: count leaves the header rows, status stays one click as plain words, origin/grouping sit in one overflow with an active dot. 60px list top at rest.
2. **02 state as chips** - the only variant with a genuinely one-row rest header (41px) and the clearest active state (literal removable tokens). Weak when nothing is filtered, because the funnel carries no text.
3. **01 progressive disclosure** - smallest visible chrome and a truthful summary sentence, but every filter change costs a click and the summary wraps to two lines once status, origin and grouping are set.
4. **03 segmented toolbar** - keeps everything visible, and the segmented status is a good fit for the 3-way mode, but it is the least reduced (97px list top at rest, 22px targets, two glyph-only dropdowns).

Best combination if the owner wants one more round: **04's header + 02's chips row** - `sessions 50 | collections` tab line, status text tabs, a chip row that exists only when origin/grouping/lanes are set, and the `...` overflow to add them. That keeps the rest header at one-to-two rows and makes every non-default filter removable in one click.

## Files

- `index.html` - gallery in the app palette (decision strip, 4 cards + 1 revised-spec card, comparison table)
- `01-progressive-disclosure.html`
- `01-progressive-disclosure-2-three-lanes.html` - picked variation, revised with the conditional three-lane tab row (implementation layout spec)
- `02-state-chips.html`
- `03-segmented-toolbar.html`
- `04-hierarchical-reduction.html`
- `verify.mjs` - headless check (`node sketches/session-sidebar-top/verify.mjs`)
- `shots/<name>-rest.png`, `shots/<name>-active.png` - 1440x900 captures

Open commands:

```
open /Users/caimlas/git/meept/sketches/session-sidebar-top/index.html
open /Users/caimlas/git/meept/sketches/session-sidebar-top/01-progressive-disclosure.html
open /Users/caimlas/git/meept/sketches/session-sidebar-top/01-progressive-disclosure-2-three-lanes.html
open /Users/caimlas/git/meept/sketches/session-sidebar-top/02-state-chips.html
open /Users/caimlas/git/meept/sketches/session-sidebar-top/03-segmented-toolbar.html
open /Users/caimlas/git/meept/sketches/session-sidebar-top/04-hierarchical-reduction.html
```

## Verification

- `node --check` on each inline script: all 4 pass.
- Playwright (installed Chrome, headless, 1440x900): zero pageerror and console errors on all 4; no horizontal page overflow; interactions driven and asserted after re-render:
  - 01: popover opens with 3+ sections, status/origin/grouping picks persist, lane section appears in three lanes, summary text updates and phrases never wrap internally, 10 rows at rest / 3 rows filtered, collections view drops the filter trigger, collapse/reopen works.
  - 02: no chip row at rest and a single-row header (< 45px), add-filter menu adds a chip, removing the chip resets the filter, 3 chips -> 3 rows, removing the status chip leaves 2 chips / 6 rows, collections hides chips.
  - 03: segment sets status, origin and grouping menus open and pick, lanes row appears in three lanes, lane switch works, collections hides the toolbar.
  - 04: count lives in the tab label, status text tabs set state, overflow sets origin and grouping, lanes row appears, overflow dot shows when a hidden filter is set, collections hides the filter rows.
- `vision_analyze` on all 8 screenshots: no overlap, no clipping, no control outside the 288px column. Two issues found and fixed during the pass: the 01 summary wrapped mid-phrase (now wraps between phrases, asserted in `verify.mjs`) and the 03 active shot was taken in an empty lane (now shot in `projects`, 3 rows visible).

Stubs in the mockups are labelled in a toast: search (routes to `/tools/search`), new session (modal browser) and collection rows are not built here because they leave this surface.

## picked: 01, revised spec file

The owner picked 01 progressive disclosure and asked for one change: when grouping is three lanes, a full-width `projects | employees | agents` tab row renders directly under the state summary. `01-progressive-disclosure.html` stays untouched as the comparison record; the implementation layout spec is `01-progressive-disclosure-2-three-lanes.html` (gallery section B, nav `01r`).

### what the revised file adds

- **Lane tab row**: 3 equal flex tabs (`projects`, `employees`, `agents`), full column width (286px inside the 288px column), 29px tall, 11px type, 1px border under the row, active tab primary 600 with a 2px primary underline over that border; keys `session-lane-projects`, `session-lane-employees`, `session-lane-agents`.
- **Conditional and live**: the row is in the DOM only while `grouping == three lanes` and the view is sessions. Changing grouping in the open popover adds or removes it without closing the popover.
- **Mirrored state**: while grouping is three lanes the popover keeps its `lane` section; a popover lane pick moves the tab underline, a tab click moves the popover highlight, and the state summary still names the lane (`three lanes › projects`). The popover is anchored to the summary bottom edge, so it does not move when the lane row appears.
- **Empty lane**: a lane with no rows reads `no sessions in the <lane> lane match these filters`.
- **Unchanged from 01**: header line (tabs plus filter funnel, search, `+`, `<<`), state summary as the filter trigger with an orange dot when non-default, popover sections and footer, demo state switch (`rest` / `filter active`), stub toasts for search and new session, lowercase strings, hyphens not em-dashes.
- **Collections**: 01 already showed the collections tab state (filters hidden, `sessions | collections` tabs kept) and the revised file keeps it; it additionally hides the lane row there, since grouping applies to the sessions list only. No gap to report on that point. The mock still renders the session rows below the collections block, same as 01.

### measured list top (`.list` top minus `.col` top, 288px column)

| state | list top | notes |
|---|---|---|
| rest (identity feed) | 61px | header line 36 + one-line summary 24 + 1 border |
| three lanes (grouping three lanes, lane projects, 6 rows) | 103.84px | 61 + 14 summary wrap + 28.84 lane row |
| filter active (needs review, origin human, three lanes, projects, 3 rows) | 103.84px | same stack |
| collections | header 63.17px, list 135.67px | static summary 26.17, then the collections block (2 rows), then the session rows |

Three lanes always wraps the summary at 288 because the sentence carries `three lanes › projects`, so the lane tabs cost 29px of row plus 14px of wrap. A 90px variant would need the `› lane` suffix dropped from the summary while the tab row is visible; the spec keeps it because the summary is required to name the current lane.

### verification

- `node --check` on the inline script: pass (167 lines).
- Playwright (installed Chrome, headless, 1440x900), new `01r` block in `verify.mjs`: popover opens with 3 sections; `grouping: three lanes` adds the 29px row and the lane section live while the popover stays open, and `grouping: identity feed` removes both; 3 tabs with equal 95.33px slots, labels centred within 1px of their slot centre, active tab rgb(255,102,0) weight 600 with a 2px rgb(255,102,0) underline, row 286px = full inner column width; tab click moves `.lane.on`, the summary and the list (projects 6, employees 2, agents 2 rows); popover lane pick mirrors into the tab row; demo filter active = 3 rows, employees + needs review = 0 rows with the lane-named empty message; demo rest restores 10 rows and 61px; stub toasts for search and new session unchanged; collections keeps both view tabs and drops the filter button and the lane row; collapse/reopen; zero pageerror and console errors; `scrollWidth - innerWidth = 0`.
- `vision_analyze` on the four new shots (rest, three-lanes, filtered, collections): no overlap, no clipping, nothing outside the 288px column. The filtered shot first read as off-centre lane labels at 1440px scale; a 3x element capture plus DOM centre measurement (label centres 992.66 / 1087.99 / 1183.33 against slot centres 992.66 / 1088.00 / 1183.34) confirmed they are centred, and `verify.mjs` now asserts it.
- Gallery: 5 cards (4 variations + revised spec), 5 `<img>` with `naturalWidth > 0`, no console errors.

### files added or touched

- new `sketches/session-sidebar-top/01-progressive-disclosure-2-three-lanes.html`
- new `shots/01-progressive-disclosure-2-rest.png`, `-three-lanes.png`, `-filtered.png`, `-collections.png`
- `index.html`: nav `01r`, decision-strip picked line, section B card + spec note, head-to-head relettered to C, footer
- `verify.mjs`: `FILES` entry, `01r` block, gallery card count 4 -> 5
- `README.md`: this section and the file list; `01-progressive-disclosure.html` and the other three variants unchanged
