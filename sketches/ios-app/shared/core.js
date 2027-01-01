/* shared core for the ios mockup variants — data + state + all click behaviour.

   Fidelity targets (current Flutter implementation, checked 2026-12-31):
   - session column header: sessions | collections lane tabs, search/+ /<< icons
     row, filter summary line opening a popover (session_column.dart:1880-2095)
   - collections lane: collection rows + member-filtered feed or hint
     (collections_lane.dart, session_column.dart:1485-1522)
   - session rows: 6px dot (running=secondary, error=error, ok=muted), title,
     collection chip, origin badge, meta 'N msgs · when' (session_column.dart:3155-3400)
   - composer: icon rail (steer bolt, verbosity bars, tts) 44x44 hits + black
     entry 'enter send...' + mic + 44x44 send (chat_input.dart:2530-2740, 2894-3100)
   - chat bubbles: user orange 60% right, assistant surfaceAlt 60% left, no avatars
     (chat_message_bubble.dart:289-341); plan lifecycle bubble (plan_notification_bubble.dart)
   - tools directory: 10 entries with categories (tools_dropdown.dart:129-230)
   Every variant includes the same panes/ids; only the navigation chrome differs. */
"use strict";

const M = (() => {
  const SESSIONS = [
    { id:"s1", name:"theme-variants tree — leaf 06 applytheme", project:"meept", msgs:42, when:"12m", state:"run", branch:"leaf/06-applytheme", review:false, origin:"", locked:false },
    { id:"s2", name:"bughunt wave a — omni providers", project:"meept", msgs:118, when:"1h", state:"ok", branch:"main", review:true, origin:"", locked:false },
    { id:"s3", name:"kanban board 05/05 parity", project:"meept", msgs:76, when:"3h", state:"ok", branch:"main", review:false, origin:"", locked:false },
    { id:"s4", name:"voice sidecar — opening turn", project:"meept", msgs:31, when:"yesterday", state:"err", branch:"main", review:true, origin:"voice", locked:true },
    { id:"s5", name:"gui layout explorations", project:"meept", msgs:12, when:"yesterday", state:"ok", branch:"gui-layout-explore", review:false, origin:"", locked:false },
    { id:"s6", name:"jobd gpu fleet — r9700 sdma", project:"gpu-jobd", msgs:64, when:"2d", state:"ok", branch:"main", review:false, origin:"agent", locked:false }
  ];
  /* memberIds may name sessions outside the fetched hot page; `shown` then
     discloses a partial count (collectionCountLabel, collections_lane.dart:140-155). */
  const COLLECTIONS = [
    { id:"c1", name:"ios port", derived:"hot until 2027-01-14", memberIds:["s1","s5"], automations:1 },
    { id:"c2", name:"theme-variants", derived:"hot until 2027-01-07", memberIds:["s2","s3"], automations:0 },
    { id:"c3", name:"voice", derived:"hot · never archived", memberIds:["s4","s_archived"], automations:0 }
  ];
  const PLANS = [
    { id:"p1", t:"theme-variants tree", s:"p1 · contracts · 3 of 8 leaves", state:"run", steps:[["done","read tokens.json5 + registry mirror"],["done","add meept variant to tokens file"],["run","leaf 06 applytheme — in progress"]] },
    { id:"p2", t:"review-hardening", s:"p2 · fixes · 7 of 12 leaves", state:"run", steps:[["done","leaf 01-04 merged"],["run","leaf 05 fixing findings"],["todo","leaves 06-12"]] },
    { id:"p3", t:"goal-completion", s:"p1 · parity · 21 of 21 leaves", state:"ok", steps:[["done","all leaves closed"],["done","gate suite green"]] },
    { id:"p4", t:"kanban-board", s:"p3 · 5 of 5 leaves", state:"ok", steps:[["done","board views wired"],["done","board_event ws relay"]] }
  ];
  const TASKS = [
    { id:"t1", t:"write release-note row for leaf 01", s:"phase 1 · leaf-06 · 4m", state:"run", d:"agent leaf-06 · started 12:04 · retries 0" },
    { id:"t2", t:"fix acp permission relay dialog", s:"phase 2 · leaf-02 · done", state:"ok", d:"closed by leaf-02 · commit 60f740ac2" },
    { id:"t3", t:"board_event classification", s:"phase 3 · leaf-05 · done", state:"ok", d:"typed wsclass marker · pinned by e2e" },
    { id:"t4", t:"latency budget probe", s:"phase 2 · leaf-03 · blocked", state:"err", d:"blocked on oculink host · retry pending" }
  ];
  const AGENTS = [
    { id:"a1", t:"leaf-06", s:"deepseek-v4.1 · 1 session · busy", state:"run", d:"running theme applytheme leaf · ctx 41%" },
    { id:"a2", t:"leaf-02", s:"claude-sonnet · 2 sessions · idle", state:"ok", d:"last turn 14m ago · review pending" },
    { id:"a3", t:"leaf-05", s:"gpt-5.2 · 1 session · idle", state:"ok", d:"last turn 1h ago" },
    { id:"a4", t:"leaf-03", s:"local qwen · 0 sessions · paused", state:"err", d:"paused — host unreachable" }
  ];
  const OVERWATCH = [
    { id:"o1", t:"voice sidecar — opening turn", s:"stalled 12m · needs attention", state:"err", session:"s4", d:"turn has no terminal event for 12m" },
    { id:"o2", t:"acp permission · leaf-02", s:"waiting on approval", state:"run", session:"s2", d:"permission request queued for acp exec" },
    { id:"o3", t:"review pending · leaf-06", s:"2 changes queued", state:"run", session:"s1", d:"2 file edits await accept or reject" },
    { id:"o4", t:"quota wait · chat turns", s:"resets in 3m", state:"ok", session:"s3", d:"provider quota window closed" }
  ];
  const QUEUE = [
    { id:"q1", t:"chat turns", s:"depth 3 · 2 in flight · oldest 12s", state:"run", d:"workers 2/2 · timeout 120s" },
    { id:"q2", t:"tool calls", s:"depth 1 · 1 in flight · oldest 4s", state:"run", d:"workers 1/4" },
    { id:"q3", t:"review", s:"depth 7 · 1 in flight · oldest 3m", state:"err", d:"depth above 5 for 3m" },
    { id:"q4", t:"ingest", s:"depth 0 · idle", state:"ok", d:"workers 0/2" }
  ];
  const AUTOMATIONS = [
    { id:"au1", t:"nightly bughunt", s:"02:00 · 7 runs · last ok", state:"ok", d:"last run 6h ago · 0 findings open" },
    { id:"au2", t:"site deploy", s:"on push to main · 14 runs", state:"ok", d:"last run on b7a353200" },
    { id:"au3", t:"skill sync", s:"daily 06:00 · last failed", state:"err", d:"failed: origin fetch timed out" }
  ];
  /* kToolEntries, tools_dropdown.dart:129-230 (10 entries; branches, changes and
     memory-review retired to their own surfaces 2026-12-30). */
  const TOOL_CATS = ["all","lookup","authoring","dev","connect","observe"];
  const TOOLS = [
    { id:"memory", label:"memory", cat:"lookup", desc:"search and review episodic and task memories", route:"/tools/memory", ios:"works over the remote api" },
    { id:"search", label:"search", cat:"lookup", desc:"global search across sessions, messages, tasks, memories and plans", route:"/tools/search", ios:"works over the remote api" },
    { id:"reflection", label:"reflection", cat:"authoring", desc:"proposal queue with apply and skip", route:"/tools/reflection", ios:"works over the remote api" },
    { id:"prompts", label:"prompts", cat:"lookup", desc:"prompt library and detail", route:"/tools/prompts", ios:"works over the remote api" },
    { id:"calendar", label:"calendar", cat:"connect", desc:"agenda and create event", route:"/tools/calendar", ios:"works over the remote api" },
    { id:"skills", label:"skills", cat:"authoring", desc:"skill list and dynamic form", route:"/tools/skills", ios:"works over the remote api" },
    { id:"metrics", label:"metrics", cat:"observe", desc:"token usage, models, agents and grades", route:"/tools/metrics", ios:"works over the remote api" },
    { id:"voice", label:"voice", cat:"observe", desc:"local calls, mic capture and live sessions", route:"/tools/voice", ios:"needs mic + speech permission strings" },
    { id:"users", label:"users", cat:"connect", desc:"multi-user awareness and status", route:"/tools/users", ios:"reads /api/v1/config/main — loopback only today" },
    { id:"kanban", label:"kanban", cat:"dev", desc:"work-item board", route:"/kanban", ios:"works over the remote api" }
  ];
  const SETTINGS = [
    { id:"theme", t:"theme", s:"meept · 19 roles", d:"meept variant · dark · orange primary" },
    { id:"endpoint", t:"endpoint", s:"daemon host + port", d:"compiled in at build today · ios needs runtime input + pairing" },
    { id:"pairing", t:"pairing", s:"api key + certificate", d:"key in keychain · cert pinned via pairing today only on loopback" },
    { id:"speech", t:"speech + tts", s:"speech_to_text · flutter_tts", d:"needs NSMicrophone + NSSpeechRecognition usage strings" },
    { id:"notify", t:"notifications", s:"turn done · quota wait", d:"needs notification permission on ios" },
    { id:"about", t:"about", s:"meept ui 1.0.0", d:"flutter 3.44 · dart 3.10 · ios target not generated yet" }
  ];
  const VERBOSITY = ["quiet","normal","verbose"];

  const state = {
    section:"sessions", session:"s1", lane:"sessions", activeCollection:null,
    filter:"all", origin:"all", searchOpen:false, searchQuery:"", filterOpen:false,
    collapsedGroups:{}, connected:true, ctxTab:"session", sheet:null,
    openRows:{}, tool:null, toolCat:"all",
    composer:{ steer:false, verbosity:1, tts:false, mic:false },
    composerMode:"docked", composerCollapsed:false,
    sidebarMode:"docked", trayOpen:false,
    status:"", changes:[
      { id:"c1", path:"lib/theme/tokens_data.dart", done:false },
      { id:"c2", path:"lib/widgets/topbar.dart", done:false }
    ]
  };

  const $ = (s, r=document) => r.querySelector(s);
  const $$ = (s, r=document) => Array.from(r.querySelectorAll(s));
  let manualOrient = null; // 'portrait' | 'landscape' | null (null = follow viewport)
  const prefersLandscape = () => matchMedia("(orientation:landscape) and (max-height:520px)").matches;
  const isLandscape = () => manualOrient ? manualOrient === "landscape" : prefersLandscape();
  function applyOrientation() {
    const land = isLandscape();
    document.documentElement.dataset.orient = land ? "landscape" : "portrait";
    return land;
  }
  function setOrientation(o) {
    manualOrient = (o === "portrait" || o === "landscape") ? o : null;
    const land = applyOrientation();
    if (land && state.section === "sessions") openChat(state.session);
    return land;
  }
  const esc = (s) => String(s).replace(/[&<>"]/g, (c) => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;"}[c]));

  function toast(msg) {
    let el = $("#toast");
    if (!el) { el = document.createElement("div"); el.id = "toast"; el.className = "toast"; el.setAttribute("role","status"); $("#phone").appendChild(el); }
    el.textContent = msg;
    el.classList.add("show");
    clearTimeout(el._t);
    el._t = setTimeout(() => el.classList.remove("show"), 1800);
  }
  function showStatus(msg) {
    state.status = msg;
    const el = $("#composer-status");
    if (el) el.textContent = msg;
    clearTimeout(showStatus._t);
    showStatus._t = setTimeout(() => { state.status = ""; const e = $("#composer-status"); if (e) e.textContent = ""; }, 2400);
  }

  /* ---------------- session column ---------------- */
  function collectionNamesFor(sessionId) {
    return COLLECTIONS.filter(c => c.memberIds.includes(sessionId)).map(c => c.name);
  }
  function collectionCountLabel(c) {
    const shown = c.memberIds.filter(id => SESSIONS.some(s => s.id === id)).length;
    const total = c.memberIds.length;
    const unit = total === 1 ? "session" : "sessions";
    const label = shown < total ? `showing ${shown} of ${total} ${unit}`
      : (total === 1 ? "1 session" : `${total} sessions`);
    if (!c.automations) return label;
    return label + (c.automations === 1 ? " · 1 automation" : ` · ${c.automations} automations`);
  }
  function filterSummary() {
    return `${state.filter} · origin ${state.origin} · identity feed`;
  }
  function visibleSessions() {
    let list = SESSIONS.slice();
    if (state.origin !== "all") list = list.filter(s => s.origin === state.origin);
    if (state.filter === "active") list = list.filter(s => s.state === "run");
    else if (state.filter === "needs review") list = list.filter(s => s.review);
    if (state.activeCollection) {
      const c = COLLECTIONS.find(x => x.id === state.activeCollection);
      if (c) { const m = new Set(c.memberIds); list = list.filter(s => m.has(s.id)); }
    }
    const q = state.searchQuery.trim().toLowerCase();
    if (q && state.lane === "sessions") list = list.filter(s => s.name.toLowerCase().includes(q));
    if (state.lane === "collections" && !state.activeCollection) return [];
    return list;
  }
  function sessionRowHtml(s) {
    const colNames = collectionNamesFor(s.id);
    const colChip = colNames.length ? `<span class="colchip">${esc(colNames.join(", "))}</span>` : "";
    const origin = s.origin ? `<span class="obadge ${esc(s.origin)}">${esc(s.origin)}</span>` : "";
    const lock = s.locked ? `<span class="lock" aria-label="read-only">▣</span>` : "";
    return `<button class="srow" data-session="${s.id}" aria-current="${s.id === state.session}">
        <span class="dotcol"><i class="${s.state}"></i></span>
        <span class="nm"><span class="t"><span class="tt">${esc(s.name)}</span>${colChip}${origin}${lock}</span>
        <span class="s">${s.msgs} msgs · ${esc(s.when)}</span></span>
      </button>`;
  }
  function renderSessionRows() {
    const el = $("#session-list"); if (!el) return;
    const list = visibleSessions();
    if (state.lane === "collections" && !state.activeCollection) {
      el.innerHTML = "";
      const hint = $("#collections-hint"); if (hint) hint.style.display = "";
      updateSessionCount(0);
      return;
    }
    const hint = $("#collections-hint"); if (hint) hint.style.display = "none";
    if (!list.length) { el.innerHTML = `<p class="empty">no sessions</p>`; updateSessionCount(0); return; }
    const groups = new Map();
    for (const s of list) { if (!groups.has(s.project)) groups.set(s.project, []); groups.get(s.project).push(s); }
    let html = "";
    for (const [proj, rows] of groups) {
      const collapsed = !!state.collapsedGroups[proj];
      html += `<div class="grouphead">
        <button class="gtoggle" data-group-toggle="${esc(proj)}" aria-label="${collapsed ? "expand" : "collapse"} project ${esc(proj)}" aria-expanded="${!collapsed}">${collapsed ? "+" : "–"}</button>
        <span class="glabel">${esc(proj)}</span>
        ${collapsed ? `<span class="gbadge">${rows.length}</span>` : ""}
      </div>`;
      if (!collapsed) html += rows.map(sessionRowHtml).join("");
    }
    el.innerHTML = html;
    updateSessionCount(list.length);
  }
  function updateSessionCount(n) {
    const c = $("#session-count"); if (c) c.textContent = n === 1 ? "1 session" : n + " sessions";
  }
  function renderCollections() {
    const el = $("#collection-list"); if (!el) return;
    const q = state.lane === "collections" ? state.searchQuery.trim().toLowerCase() : "";
    const list = q ? COLLECTIONS.filter(c => c.name.toLowerCase().includes(q)) : COLLECTIONS;
    if (!list.length) { el.innerHTML = `<p class="empty">no matching collections</p>`; return; }
    el.innerHTML = list.map(c => `<button class="colrow" data-collection="${c.id}" aria-current="${c.id === state.activeCollection}">
        <span class="cname">${esc(c.name)}</span>
        <span class="csub">${esc(c.derived)} · ${esc(collectionCountLabel(c))}</span>
      </button>`).join("");
  }
  function renderSessionChrome() {
    const tabs = $$("[data-lane]");
    tabs.forEach(t => t.setAttribute("aria-selected", String(t.getAttribute("data-lane") === state.lane)));
    const lane = $("#collections-lane");
    if (lane) lane.style.display = state.lane === "collections" ? "" : "none";
    const fs = $("#filter-summary"); if (fs) fs.textContent = filterSummary();
    const cnt = $("#session-count"); if (cnt) cnt.style.display = state.lane === "collections" ? "none" : "";
    const pop = $("#filter-popover"); if (pop) pop.hidden = !state.filterOpen;
    const srow = $("#search-row"); if (srow) srow.hidden = !state.searchOpen;
    const sinp = $("#session-search-input");
    if (sinp) {
      sinp.placeholder = state.lane === "collections" ? "search collections" : "search sessions";
      if (sinp.value !== state.searchQuery) sinp.value = state.searchQuery;
    }
    $$("[data-filter]").forEach(b => b.setAttribute("aria-pressed", String(b.getAttribute("data-filter") === state.filter)));
    $$("[data-origin]").forEach(b => b.setAttribute("aria-pressed", String(b.getAttribute("data-origin") === state.origin)));
    const newBtn = $("#session-new-btn");
    if (newBtn) newBtn.setAttribute("aria-label", state.lane === "collections" ? "new collection" : "new session");
    const searchBtn = $("#session-search-btn");
    if (searchBtn) searchBtn.setAttribute("aria-label", state.lane === "collections" ? "search collections" : "search sessions");
  }
  function buildSessionsPane() {
    const pane = $("#pane-sessions"); if (!pane) return;
    pane.innerHTML = `
      <div class="colhead" id="session-colhead">
        <div class="lanetabs" role="tablist" aria-label="session column lane">
          <button class="lanetab" role="tab" data-lane="sessions" aria-selected="true">sessions</button>
          <button class="lanetab" role="tab" data-lane="collections" aria-selected="false">collections</button>
        </div>
        <div class="colicons">
          <button class="iconbtn sm primary" id="session-search-btn" data-search-toggle aria-label="search sessions">⌕</button>
          <button class="iconbtn sm primary" id="session-new-btn" data-new-session aria-label="new session">+</button>
          <button class="iconbtn sm" data-collapse-column aria-label="collapse sessions sidebar">&lt;&lt;</button>
        </div>
        <div class="searchrow" id="search-row" hidden>
          <input id="session-search-input" type="search" aria-label="search sessions" placeholder="search sessions" autocomplete="off">
          <button class="iconbtn sm" data-search-toggle aria-label="close search">✕</button>
        </div>
        <div class="filterline">
          <button class="filtersummary" id="filter-summary" data-filter-open aria-label="filters"></button>
          <span class="ftotal" id="session-count">6 sessions</span>
        </div>
        <div class="popover" id="filter-popover" role="dialog" aria-label="filters" hidden>
          <div class="poprow"><span class="k">status</span>
            <button class="chip" data-filter="all" aria-pressed="true">all</button>
            <button class="chip" data-filter="active" aria-pressed="false">active</button>
            <button class="chip" data-filter="needs review" aria-pressed="false">needs review</button>
          </div>
          <div class="poprow"><span class="k">origin</span>
            <button class="chip" data-origin="all" aria-pressed="true">all</button>
            <button class="chip" data-origin="user" aria-pressed="false">user</button>
            <button class="chip" data-origin="agent" aria-pressed="false">agent</button>
            <button class="chip" data-origin="employee" aria-pressed="false">employee</button>
            <button class="chip" data-origin="voice" aria-pressed="false">voice</button>
          </div>
          <div class="poprow"><span class="k">grouping</span><span class="note">identity feed</span></div>
          <button class="btn ghost popclose" data-filter-close>done</button>
        </div>
      </div>
      <div class="scroll">
        <div id="collections-lane" style="display:none">
          <div class="lanehead">collections</div>
          <div id="collection-list"></div>
          <p class="empty hint" id="collections-hint">pick a collection to see its sessions</p>
        </div>
        <div id="session-list" aria-label="session list"></div>
      </div>`;
    renderSessionChrome();
    renderCollections();
    renderSessionRows();
  }

  /* ---------------- other section lists ---------------- */
  function row(it, opts={}) {
    const open = state.openRows[it.id] ? " open" : "";
    return `<button class="rowitem" data-row="${esc(it.id)}" data-group="${opts.group||""}" aria-current="false">
        <span class="dotcol"><i class="${it.state||"ok"}"></i></span>
        <span class="nm"><span class="t">${esc(it.t)}</span><span class="s">${esc(it.s)}</span></span>
        <span class="meta">${esc(it.when||"›")}</span>
      </button>${it.d ? `<div class="row-detail${open}" data-detail="${esc(it.id)}" style="display:${open?"block":"none"};padding:8px 14px 10px;border-bottom:1px solid #1c1c20;font:11px/1.5 var(--mono);color:var(--muted)">${esc(it.d)}</div>` : ""}`;
  }
  function renderSections() {
    const map = { plan:"#plan-list", task:"#task-list", agent:"#agent-list", overwatch:"#overwatch-list",
      queue:"#queue-list", automation:"#automation-list" };
    const data = { plan:PLANS, task:TASKS, agent:AGENTS, overwatch:OVERWATCH, queue:QUEUE, automation:AUTOMATIONS };
    for (const k in map) {
      const el = $(map[k]); if (!el) continue;
      el.innerHTML = data[k].map(it => row(it, {group:k})).join("");
    }
    const sl = $("#settings-list");
    if (sl) sl.innerHTML = SETTINGS.map(it => row(it, {group:"setting"})).join("");
    renderTools();
  }
  function renderTools() {
    const pane = $("#pane-tools"); if (!pane) return;
    if (!pane.querySelector("#tools-cats")) {
      pane.innerHTML = `<div class="panehead"><h1>tools</h1><span class="count" id="tools-count">10 entries</span></div>
        <div class="chips" id="tools-cats" role="group" aria-label="tool categories"></div>
        <div class="scroll"><div id="tools-list"></div>
        <p class="note" id="tool-detail" style="padding:4px 14px 18px">tap a tool to see what it maps to</p></div>`;
      const cats = $("#tools-cats");
      cats.innerHTML = TOOL_CATS.map(c => `<button class="chip" data-toolcat="${c}" aria-pressed="${c===state.toolCat}">${c}</button>`).join("");
    }
    const cats = $$("[data-toolcat]");
    cats.forEach(b => b.setAttribute("aria-pressed", String(b.getAttribute("data-toolcat") === state.toolCat)));
    const list = state.toolCat === "all" ? TOOLS : TOOLS.filter(t => t.cat === state.toolCat);
    $("#tools-count").textContent = list.length === 1 ? "1 entry" : list.length + " entries";
    $("#tools-list").innerHTML = list.map(t => `<button class="toolrow" data-tool="${t.id}" aria-pressed="${state.tool===t.id}">
        <span class="tr-main"><span class="tl">${esc(t.label)}</span><span class="tcat">${esc(t.cat)}</span></span>
        <span class="tdesc">${esc(t.desc)}</span></button>`).join("");
    const td = $("#tool-detail");
    const sel = state.tool ? TOOLS.find(t => t.id === state.tool) : null;
    td.textContent = sel ? `${sel.label} → opens ${sel.route} · ${sel.ios}` : "tap a tool to see what it maps to";
  }

  /* ---------------- composer ---------------- */
  const ICON_BOLT = `<svg viewBox="0 0 24 24" width="15" height="15" fill="currentColor" aria-hidden="true"><path d="M13 2 4 14h6l-1 8 9-12h-6l1-8z"/></svg>`;
  const ICON_VOL = `<svg viewBox="0 0 24 24" width="15" height="15" fill="currentColor" aria-hidden="true"><path d="M3 9v6h4l5 4V5L7 9H3zm13.5 3a4.5 4.5 0 0 0-2.5-4v8a4.5 4.5 0 0 0 2.5-4zM14 3.2v2.1a7 7 0 0 1 0 13.4v2.1a9 9 0 0 0 0-17.6z"/></svg>`;
  const ICON_MIC = `<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 14a3 3 0 0 0 3-3V5a3 3 0 0 0-6 0v6a3 3 0 0 0 3 3zm5-3a5 5 0 0 1-10 0H5a7 7 0 0 0 6 6.9V21h2v-3.1A7 7 0 0 0 19 11h-2z"/></svg>`;
  const ICON_UP = `<svg viewBox="0 0 24 24" width="20" height="20" fill="currentColor" aria-hidden="true"><path d="M12 4l-8 8h5v8h6v-8h5l-8-8z"/></svg>`;

  function composerHtml() {
    return `<div class="c-top"><div class="statusline" id="composer-status" role="status" aria-live="polite"></div>
        <button class="c-collapse" data-composer-collapse aria-label="hide composer" title="hide composer">▾</button></div>
      <div class="c-row">
        <div class="c-rail" role="group" aria-label="composer modes">
          <button class="cbtn" data-mode="steer" aria-pressed="false" aria-label="steer" title="steer mode: inject the next message into the running turn">
            <span class="viz">${ICON_BOLT}</span></button>
          <button class="cbtn" data-mode="verbose" aria-pressed="false" aria-label="verbose: normal" title="reply verbosity: normal - click to cycle">
            <span class="viz"><span class="vbar l2" aria-hidden="true"><i></i><i></i><i></i></span></span></button>
          <button class="cbtn tts" data-mode="tts" aria-pressed="false" aria-label="tts" title="read aloud: speak assistant replies">
            <span class="viz">${ICON_VOL}</span></button>
        </div>
        <div class="c-main">
          <div class="c-entrywrap">
            <textarea id="chat-input" rows="2" aria-label="message entry" placeholder="enter send..."></textarea>
          </div>
          <button class="mic" id="chat-mic" data-mic aria-pressed="false" aria-label="start dictation" title="start dictation">${ICON_MIC}</button>
          <button class="sendbtn" id="chat-send" data-send aria-label="send" title="send">${ICON_UP}</button>
        </div>
      </div>
      <button class="traybar" data-composer-expand aria-label="show composer" title="show composer">
        <span class="tray-ico" aria-hidden="true">✎</span><span class="tray-text">message meept…</span><span class="tray-chev" aria-hidden="true">▴</span></button>`;
  }
  function buildComposer() {
    $$("[data-composer]").forEach(el => { el.classList.add("composerwrap"); el.innerHTML = composerHtml(); });
    const body = $(".body");
    if (body && !$("#sidebar-strip")) {
      body.insertAdjacentHTML("beforeend",
        `<button id="sidebar-tray-handle" data-sidebar-tray-open aria-label="show sessions — swipe from left edge" title="show sessions (swipe from left edge)">›</button>` +
        `<div id="sidebar-scrim" data-sidebar-tray-close></div>` +
        `<button id="sidebar-strip" data-sidebar-open aria-label="show sessions" title="show sessions">` +
        `<span class="strip-chev" aria-hidden="true">››</span><span>sessions</span></button>`);
    }
    const cv = $("#chat-view");
    if (cv && !$(".peekpill")) {
      cv.insertAdjacentHTML("beforeend", `<button class="peekpill" data-composer-expand aria-label="open composer">✎ message</button>`);
    }
    renderComposer();
    renderSidebar();
  }
  function renderComposer() {
    const c = state.composer;
    const ph = $("#phone");
    if (ph) {
      ph.dataset.composer = state.composerMode;
      ph.dataset.composerCollapsed = String(state.composerCollapsed);
    }
    const steer = $('[data-mode="steer"]');
    if (steer) steer.setAttribute("aria-pressed", String(c.steer));
    const verb = $('[data-mode="verbose"]');
    if (verb) {
      const label = VERBOSITY[c.verbosity];
      verb.setAttribute("aria-label", "verbose: " + label);
      verb.setAttribute("aria-pressed", String(c.verbosity === 2));
      verb.title = `reply verbosity: ${label} - click to cycle`;
      const bars = verb.querySelector(".vbar");
      if (bars) bars.className = "vbar l" + (c.verbosity + 1);
    }
    const tts = $('[data-mode="tts"]');
    if (tts) tts.setAttribute("aria-pressed", String(c.tts));
    const mic = $("#chat-mic");
    if (mic) {
      mic.setAttribute("aria-pressed", String(c.mic));
      mic.setAttribute("aria-label", c.mic ? "stop dictation" : "start dictation");
      mic.title = c.mic ? "stop dictation" : "start dictation";
    }
  }
  function renderSidebar() {
    const ph = $("#phone"); if (!ph) return;
    ph.dataset.sidebar = state.sidebarMode;
    ph.dataset.tray = state.trayOpen ? "open" : "closed";
  }
  function setComposerMode(mode) {
    state.composerMode = mode;
    state.composerCollapsed = mode === "tray" || mode === "peek";
    renderComposer();
  }
  function setComposerCollapsed(v) { state.composerCollapsed = !!v; renderComposer(); }
  function setSidebarMode(mode) {
    state.sidebarMode = mode;
    state.trayOpen = false;
    renderSidebar();
  }
  function setTrayOpen(v) { state.trayOpen = !!v; renderSidebar(); }

  /* ---------------- chat ---------------- */
  function renderChat() {
    const s = SESSIONS.find(x => x.id === state.session) || SESSIONS[0];
    const title = $("#chat-title"); if (title) title.textContent = s.name.toLowerCase();
    const br = $("#chat-branch"); if (br) { br.textContent = s.branch.toLowerCase(); br.parentElement.style.display = ""; }
    const st = $("#chat-stream"); if (!st) return;
    const rich = s.id === "s1";
    let html = "";
    if (rich) {
      html += bubble("assistant", `<p>five layout widgets exist under <code>lib/layouts/</code>, but the router only reaches the desktop shell. i read <code>core/router.dart</code> and the rail shell.</p>`);
      html += bubble("user", `<p>port the shell to ios and tell me what blocks the build</p>`);
      html += `<div class="planntf" role="note">
          <div class="pn-head">plan ready for review</div>
          <div class="pn-line">plan: "ios shell adaptation"</div>
          <div class="pn-line">2 phases · 5 steps</div>
          <div class="pn-line">plans tab to review</div>
        </div>`;
      html += bubble("assistant", `<p>three things block an ios build before any layout work: no <code>ios/</code> runner, <code>window_manager</code> has no ios implementation, and the daemon cert pinner accepts loopback hosts only.</p>
        <p>the composer is an icon rail on the left of the entry: steer, verbosity, tts. it carries over to touch unchanged.</p>`);
      html += bubble("user", `<p>show me the pairing flow</p>`);
      html += bubble("assistant", `<p>tap the connection chip in the top bar. on desktop the key comes from <code>~/.meept/dev_key</code>; on ios there is no shared filesystem, so pairing needs a reachable endpoint.</p>`);
    } else {
      html += bubble("user", `<p>summarize where ${esc(s.name.toLowerCase())} stands</p>`);
      html += bubble("assistant", `<p>session <code>${esc(s.id)}</code> on <code>${esc(s.branch.toLowerCase())}</code> · ${s.msgs} messages · run state ${esc(s.state)}. this mockup shows the same conversation surface for every session row.</p>`);
    }
    st.innerHTML = `<div class="inner">${html}</div>`;
    const scrollDown = () => { st.scrollTop = st.scrollHeight; };
    scrollDown();
    requestAnimationFrame(() => { scrollDown(); requestAnimationFrame(scrollDown); });
  }
  function bubble(role, inner) {
    return `<div class="turn ${role}"><div class="bubble">${inner}</div></div>`;
  }
  function renderCtxSheet() {
    const body = $("#sheet-body"); if (!body) return null;
    const tabs = [["session","session"],["plans","plans"],["branches","branches"],["trace","trace"],["changes","changes"]];
    const seg = `<div class="seg" role="tablist" aria-label="context panel views">${tabs.map(([k,l]) =>
      `<button role="tab" data-ctx-tab="${k}" aria-selected="${state.ctxTab===k}">${l}</button>`).join("")}</div>`;
    const s = SESSIONS.find(x => x.id === state.session) || SESSIONS[0];
    let inner = "";
    if (state.ctxTab === "session") {
      inner = `<div class="card" style="margin:0"><h3>session</h3><div class="kv">
        <span class="k">project</span><span>${esc(s.project)}</span>
        <span class="k">branch</span><span>${esc(s.branch)}</span>
        <span class="k">messages</span><span>${s.msgs}</span>
        <span class="k">state</span><span>${esc(s.state)}</span></div></div>
        <div class="pillrow"><button class="btn ghost" data-act="rename" style="flex:1">rename</button>
        <button class="btn ghost" data-act="archive" style="flex:1">archive</button></div>`;
    } else if (state.ctxTab === "plans") {
      inner = PLANS.map(p => `<div class="card" style="margin:0"><h3>${esc(p.t)}</h3>
        <div class="note">${esc(p.s)}</div>
        <div class="steps" style="display:grid;gap:6px;margin-top:8px">${p.steps.map(([st,t]) =>
          `<div class="pstep ${st}"><span class="ic">${st==="done"?"✓":st==="run"?"·":"○"}</span><span>${esc(t)}</span></div>`).join("")}</div></div>`).join("");
    } else if (state.ctxTab === "branches") {
      inner = `<div class="seg" style="margin-bottom:2px">${["main","leaf/06-applytheme","gui-layout-explore"].map(b =>
        `<button data-branch="${esc(b)}" aria-selected="${b===s.branch}">${esc(b)}</button>`).join("")}</div>
        <p class="note">branch list is served per project — the active session's branch is marked.</p>`;
    } else if (state.ctxTab === "trace") {
      inner = `<details class="trace" open><summary><span class="caret">▸</span>last turn · 4 events</summary>
        <pre>turn.start     s1    12:04:02
tool.read      router.dart  12:04:02
tool.grep      MethodChannel 12:04:03
turn.terminal  s1    12:04:05 ok</pre></details>
        <details class="trace"><summary><span class="caret">▸</span>ws frames · 18</summary>
        <pre>agent_progress  2
chat_message    1
job_update      9
turn.terminal   1</pre></details>`;
    } else {
      const pending = state.changes.filter(c => !c.done).length;
      inner = `<p class="note" id="changes-pending">${pending} pending</p>` + state.changes.map(c =>
        `<div class="change${c.done?" resolved":""}" data-change-row="${c.id}">
          <span class="f">${esc(c.path)}</span>
          <span class="acts"><button class="yes" data-change="accept" data-id="${c.id}" aria-label="accept ${esc(c.path)}">✓</button>
          <button class="no" data-change="reject" data-id="${c.id}" aria-label="reject ${esc(c.path)}">✕</button></span>
        </div>`).join("");
    }
    body.innerHTML = seg + inner;
    return body;
  }
  function renderMoreSheet() {
    const items = [["overwatch","overwatch","attention queue"],["queue","queue","turn + tool queues"],
      ["automations","automations","scheduled runs"],["tools","tools","search, memory, skills…"],
      ["settings","settings","theme, endpoint, pairing"]];
    const b = $("#sheet-body"); if (!b) return;
    b.innerHTML = `<div style="display:grid;gap:8px">${items.map(([k,t,s]) =>
      `<button class="tool" data-more="${k}"><span class="g">·</span><span class="n">${t}</span><span class="s">${s}</span></button>`).join("")}
      <button class="tool" data-open-connect><span class="g">◈</span><span class="n">connect to daemon</span><span class="s">host, port, pairing code</span></button></div>`;
  }
  function renderConnectSheet() {
    const b = $("#sheet-body"); if (!b) return;
    b.innerHTML = `<p class="note">desktop auto-pairs from <code>~/.meept/dev_key</code>. ios has no shared filesystem and the daemon binds <b>127.0.0.1:8081</b> today — a phone cannot reach that. to proceed you need a reachable endpoint plus a way to trust its self-signed certificate.</p>
      <div class="field"><label for="c-host">daemon host</label><input id="c-host" value="192.168.1.40" inputmode="url" autocomplete="off"></div>
      <div class="field"><label for="c-port">port</label><input id="c-port" value="8081" inputmode="numeric"></div>
      <div class="field"><label for="c-code">pairing code</label><input id="c-code" placeholder="one-time code from the daemon console" autocomplete="off"></div>
      <p class="note" id="c-error" role="alert" style="color:var(--err)"></p>
      <button class="btn" data-pair>pair + store key in keychain</button>
      <p class="note">what the mockup proves: pairing is a first-class ios screen, and the connection chip must open it from anywhere.</p>`;
  }

  /* ---------------- actions ---------------- */
  function go(section) {
    state.section = section;
    const ph = $("#phone"); if (ph) ph.dataset.section = section;
    $$(".pane").forEach(p => p.classList.toggle("active", p.id === "pane-" + section));
    $$("[data-tab]").forEach(b => {
      const on = b.getAttribute("data-tab") === section;
      b.setAttribute("aria-current", on ? "page" : "false");
      if (b.classList.contains("tabbtn")) b.setAttribute("aria-selected", on ? "true" : "false");
    });
    const t = $("#pane-title"); if (t) t.textContent = section === "sessions" ? "sessions" : section;
    if (typeof window.onSection === "function") window.onSection(section);
  }
  function openChat(id) {
    state.session = id;
    renderChat();
    if (state.sidebarMode === "tray" && state.trayOpen) { state.trayOpen = false; renderSidebar(); }
    const cv = $("#chat-view"); if (cv) cv.classList.add("open");
    $$("[data-session]").forEach(r => r.setAttribute("aria-current", r.getAttribute("data-session") === id ? "true" : "false"));
  }
  function closeChat() { const cv = $("#chat-view"); if (cv) cv.classList.remove("open"); }
  function openSheet(name) {
    state.sheet = name;
    const sh = $("#sheet"); if (!sh) return;
    const title = $("#sheet-title");
    if (name === "context") { if (title) title.textContent = "context"; renderCtxSheet(); }
    else if (name === "connect") { if (title) title.textContent = "connect to daemon"; renderConnectSheet(); }
    else if (name === "more") { if (title) title.textContent = "more"; renderMoreSheet(); }
    sh.classList.add("open");
    const c = $("#sheet-conn"); if (c && name !== "connect") c.setAttribute("aria-pressed", "false");
  }
  function closeSheet() {
    state.sheet = null;
    const sh = $("#sheet"); if (sh) sh.classList.remove("open");
  }
  function refreshConn() {
    const chip = $("#conn-chip"); if (!chip) return;
    chip.classList.toggle("off", !state.connected);
    const st = $("#conn-state"); if (st) st.textContent = state.connected ? "connected" : "not paired";
    chip.setAttribute("aria-label", "connection: " + (state.connected ? "connected" : "not paired"));
  }
  async function send() {
    const inp = $("#chat-input"); if (!inp) return;
    const text = inp.value.trim(); if (!text) return;
    const st = $("#chat-stream .inner"); if (!st) return;
    st.insertAdjacentHTML("beforeend", bubble("user", `<p>${esc(text)}</p>`));
    inp.value = "";
    st.parentElement.scrollTop = st.parentElement.scrollHeight;
    await new Promise(r => setTimeout(r, 400));
    st.insertAdjacentHTML("beforeend", bubble("assistant", `<p>received: ${esc(text)}<br>this mockup reply is simulated — the real reply arrives over the daemon websocket.</p>`));
    st.parentElement.scrollTop = st.parentElement.scrollHeight;
  }
  function setLane(lane) {
    state.lane = lane;
    state.searchQuery = "";
    state.searchOpen = false;
    renderSessionChrome();
    renderCollections();
    renderSessionRows();
  }
  function toggleCollection(id) {
    state.activeCollection = state.activeCollection === id ? null : id;
    renderCollections();
    renderSessionRows();
  }

  /* ---------------- delegation ---------------- */
  document.addEventListener("click", async (ev) => {
    const t = ev.target.closest("[data-lane],[data-collection],[data-filter],[data-origin],[data-filter-open],[data-filter-close]," +
      "[data-search-toggle],[data-new-session],[data-collapse-column],[data-sidebar-open],[data-sidebar-tray-open],[data-sidebar-tray-close]," +
      "[data-composer-collapse],[data-composer-expand],[data-group-toggle],[data-tab],[data-session],[data-back]," +
      "[data-ctx],[data-close],[data-ctx-tab],[data-mode],[data-mic],[data-send],[data-pair],[data-change]," +
      "[data-toolcat],[data-tool],[data-more],[data-open-connect],[data-row],[data-branch],[data-act],[data-sheet]");
    if (!t) return;
    const d = t.dataset;
    if (d.lane !== undefined) setLane(d.lane);
    else if (d.collection !== undefined) toggleCollection(d.collection);
    else if (d.filter !== undefined) { state.filter = d.filter; renderSessionChrome(); renderSessionRows(); }
    else if (d.origin !== undefined) { state.origin = d.origin; renderSessionChrome(); renderSessionRows(); }
    else if (d.filterOpen !== undefined) { state.filterOpen = !state.filterOpen; renderSessionChrome(); }
    else if (d.filterClose !== undefined) { state.filterOpen = false; renderSessionChrome(); }
    else if (d.searchToggle !== undefined) {
      state.searchOpen = !state.searchOpen;
      if (!state.searchOpen) { state.searchQuery = ""; renderSessionRows(); renderCollections(); }
      renderSessionChrome();
      const inp = $("#session-search-input"); if (inp) inp.focus();
    }
    else if (d.newSession !== undefined) toast(state.lane === "collections" ? "new collection dialog" : "new session modal");
    else if (d.collapseColumn !== undefined) {
      if (state.sidebarMode === "tray") setTrayOpen(false);
      else setSidebarMode(state.sidebarMode === "strip" ? "docked" : "strip");
    }
    else if (d.sidebarOpen !== undefined) setSidebarMode("docked");
    else if (d.sidebarTrayOpen !== undefined) setTrayOpen(true);
    else if (d.sidebarTrayClose !== undefined) setTrayOpen(false);
    else if (d.composerCollapse !== undefined) setComposerCollapsed(true);
    else if (d.composerExpand !== undefined) {
      setComposerCollapsed(false);
      const inp = $("#chat-input"); if (inp) inp.focus();
    }
    else if (d.groupToggle !== undefined) {
      const p = d.groupToggle;
      state.collapsedGroups[p] = !state.collapsedGroups[p];
      renderSessionRows();
    }
    else if (d.sheet !== undefined) openSheet(d.sheet);
    else if (d.tab !== undefined) { go(d.tab); if (state.sheet === "more") closeSheet(); }
    else if (d.session !== undefined) openChat(d.session);
    else if (d.back !== undefined) closeChat();
    else if (d.ctx !== undefined) { openSheet("context"); const c = $("#sheet-conn"); if (c) c.setAttribute("aria-pressed","true"); }
    else if (d.close !== undefined) { closeSheet(); const c = $("#sheet-conn"); if (c) c.setAttribute("aria-pressed","false"); }
    else if (d.ctxTab !== undefined) { state.ctxTab = d.ctxTab; renderCtxSheet(); }
    else if (d.mode !== undefined) {
      const m = d.mode;
      if (m === "steer") {
        state.composer.steer = !state.composer.steer;
        showStatus("steer mode: " + (state.composer.steer ? "on" : "off"));
      } else if (m === "verbose") {
        state.composer.verbosity = (state.composer.verbosity + 1) % 3;
        showStatus("verbosity: " + VERBOSITY[state.composer.verbosity]);
      } else if (m === "tts") {
        state.composer.tts = !state.composer.tts;
        showStatus("tts: " + (state.composer.tts ? "on" : "off"));
      }
      renderComposer();
    }
    else if (d.mic !== undefined) {
      state.composer.mic = !state.composer.mic;
      showStatus("dictation: " + (state.composer.mic ? "listening" : "stopped"));
      renderComposer();
    }
    else if (d.send !== undefined) await send();
    else if (d.pair !== undefined) {
      const code = ($("#c-code") || {}).value || "";
      const err = $("#c-error");
      if (!code.trim()) { if (err) err.textContent = "enter the one-time pairing code shown in the daemon console"; return; }
      state.connected = true; refreshConn(); closeSheet(); toast("paired · api key stored in keychain");
    }
    else if (d.change !== undefined) {
      const ch = state.changes.find(c => c.id === d.id);
      if (ch && !ch.done) {
        ch.done = true;
        const rowEl = document.querySelector(`[data-change-row="${d.id}"]`);
        if (rowEl) rowEl.classList.add("resolved");
        const p = $("#changes-pending"); if (p) p.textContent = state.changes.filter(c => !c.done).length + " pending";
        toast((d.change === "accept" ? "accepted " : "rejected ") + ch.path);
      }
    }
    else if (d.toolcat !== undefined) { state.toolCat = d.toolcat; renderTools(); }
    else if (d.tool !== undefined) {
      state.tool = d.tool;
      renderTools();
      const tool = TOOLS.find(x => x.id === d.tool);
      if (tool) toast("opened " + tool.label);
    }
    else if (d.more !== undefined) { closeSheet(); go(d.more); }
    else if (d.openConnect !== undefined) { closeSheet(); openSheet("connect"); }
    else if (d.row !== undefined) {
      const grp = d.group; const id = d.row;
      if (grp === "overwatch") {
        const it = OVERWATCH.find(x => x.id === id);
        if (it && it.session) { go("sessions"); openChat(it.session); toast("opened " + it.session); }
      } else {
        state.openRows[id] = !state.openRows[id];
        const det = document.querySelector(`[data-detail="${id}"]`);
        if (det) det.style.display = state.openRows[id] ? "block" : "none";
        t.setAttribute("aria-expanded", String(!!state.openRows[id]));
      }
    }
    else if (d.branch !== undefined) {
      $$("[data-branch]").forEach(b => b.setAttribute("aria-selected", b === t ? "true" : "false"));
      toast("branch " + d.branch);
    }
    else if (d.act !== undefined) toast(d.act + " — wired on desktop, needs ios confirm dialog");
  });
  document.addEventListener("input", (ev) => {
    if (ev.target && ev.target.id === "session-search-input") {
      state.searchQuery = ev.target.value;
      renderSessionRows();
      renderCollections();
    }
  });
  /* slide-in tray edge-swipe gesture (pointer drag; touch and mouse) */
  let __swipe = null;
  document.addEventListener("pointerdown", (ev) => {
    if (state.sidebarMode !== "tray") return;
    const body = $(".body"); if (!body) return;
    const r = body.getBoundingClientRect();
    if (!state.trayOpen && ev.clientX - r.left <= 28) __swipe = { x: ev.clientX, dir: 1 };
    else if (state.trayOpen) __swipe = { x: ev.clientX, dir: -1 };
  });
  document.addEventListener("pointermove", (ev) => {
    if (!__swipe) return;
    const dx = ev.clientX - __swipe.x;
    if (__swipe.dir === 1 && dx > 34) { setTrayOpen(true); __swipe = null; }
    else if (__swipe.dir === -1 && dx < -40) { setTrayOpen(false); __swipe = null; }
  });
  document.addEventListener("pointerup", () => { __swipe = null; });
  document.addEventListener("pointercancel", () => { __swipe = null; });
  document.addEventListener("keydown", (ev) => {
    if (ev.key === "Escape") {
      if (state.filterOpen) { state.filterOpen = false; renderSessionChrome(); }
      closeSheet(); closeChat();
    }
    if (ev.key === "Enter" && ev.target && ev.target.id === "chat-input" && !ev.shiftKey) { ev.preventDefault(); send(); }
  });

  function init() {
    const q = new URLSearchParams(location.search);
    const cm = q.get("composer");
    if (cm === "docked" || cm === "tray" || cm === "peek") {
      state.composerMode = cm;
      state.composerCollapsed = cm !== "docked";
    }
    if (q.get("collapsed") === "0") state.composerCollapsed = false;
    const sb = q.get("sidebar");
    if (sb === "docked" || sb === "strip" || sb === "tray") state.sidebarMode = sb;
    if (q.get("tray") === "open") state.trayOpen = true;
    const or = q.get("orient");
    if (or === "landscape" || or === "portrait") manualOrient = or;
    applyOrientation();
    window.addEventListener("resize", () => { applyOrientation(); });
    buildSessionsPane();
    buildComposer();
    renderSections();
    renderChat();
    renderComposer();
    refreshConn();
    go(state.section);
    const view = new URLSearchParams(location.search).get("view");
    if (view === "chat") openChat(state.session);
    else if (view === "context") openSheet("context");
    else if (view === "connect") openSheet("connect");
    else if (view === "more") openSheet("more");
    else if (view === "collections") setLane("collections");
    else if (isLandscape()) openChat(state.session);
    window.addEventListener("orientationchange", () => { if (isLandscape()) openChat(state.session); });
    const pr = $("#phone").getBoundingClientRect();
    const cvr = $("#chat-view").getBoundingClientRect();
    const cwr = $(".composerwrap").getBoundingClientRect();
    document.body.dataset.metrics = JSON.stringify({ iw: innerWidth, ih: innerHeight,
      sw: document.documentElement.scrollWidth, px: pr.x, py: pr.y, pw: pr.width, ph: pr.height,
      mq: matchMedia("(max-width:520px)").matches,
      land: isLandscape(), orient: document.documentElement.dataset.orient,
      comp: (() => { const r = $(".c-rail"), e = $(".c-entrywrap"), ta = $("#chat-input");
        const h = (x) => x ? Math.round(x.getBoundingClientRect().height) : 0;
        return { rail: h(r), entry: h(e), ta: h(ta) }; })(),
      cv: { x: cvr.x, y: cvr.y, w: cvr.width, h: cvr.height },
      cw: { x: cwr.x, y: cwr.y, w: cwr.width, h: cwr.height } });
  }

  /* ---------------- self-test ---------------- */
  const sleep = (ms) => new Promise(r => setTimeout(r, ms));
  async function selfTest(variantChecks) {
    const out = [];
    const chk = (n, c) => out.push((c ? "PASS " : "FAIL ") + n);
    try {
      const navTo = window.navTo;
      if (typeof navTo === "function") {
        await navTo("plans");
        chk("nav to plans shows plans pane", $("#pane-plans").classList.contains("active") && !$("#pane-sessions").classList.contains("active"));
        await navTo("sessions");
        chk("nav back to sessions shows sessions pane", $("#pane-sessions").classList.contains("active"));
        if (isLandscape()) {
          const cv = $("#chat-view"), panes = $(".panes");
          chk("landscape split shows conversation beside the session list",
            getComputedStyle(cv).display !== "none" && getComputedStyle(cv).position === "static" && panes.getBoundingClientRect().width === 280);
          chk("landscape hides the push back button", getComputedStyle($("#chat-back")).display === "none");
        }
      } else chk("variant exposes navTo", false);

      // session column: lane tabs + collections
      chk("sessions lane renders 6 rows", $$("#session-list [data-session]").length === 6);
      chk("group header present for project", $$(".grouphead").length === 2);
      $('[data-lane="collections"]').click();
      chk("collections lane shows 3 collection rows", $$("#collection-list [data-collection]").length === 3);
      chk("collections lane hides sessions until a collection is picked", $$("#session-list [data-session]").length === 0 && $("#collections-hint").style.display !== "none");
      chk("collection row shows partial-count disclosure", $('#collection-list [data-collection="c3"] .csub').textContent.includes("showing 1 of 2 sessions"));
      $('#collection-list [data-collection="c1"]').click();
      chk("active collection filters feed to 2 members", $$("#session-list [data-session]").length === 2);
      chk("collection row marks active", $('#collection-list [data-collection="c1"]').getAttribute("aria-current") === "true");
      $('#collection-list [data-collection="c1"]').click();
      chk("tapping active collection clears filter", $$("#session-list [data-session]").length === 0);
      $('[data-lane="sessions"]').click();
      chk("sessions lane restores 6 rows", $$("#session-list [data-session]").length === 6);

      // filter popover + status pills + origin
      chk("filter summary reads current filter state", $("#filter-summary").textContent === "all · origin all · identity feed");
      $("#filter-summary").click();
      chk("filter popover opens", $("#filter-popover").hidden === false);
      $('[data-filter="needs review"]').click();
      chk("needs review leaves 2 rows", $$("#session-list [data-session]").length === 2);
      chk("filter summary updates", $("#filter-summary").textContent.startsWith("needs review ·"));
      $('[data-origin="voice"]').click();
      chk("origin voice narrows to 1 row", $$("#session-list [data-session]").length === 1);
      $('[data-filter="all"]').click();
      chk("filter all widens within origin", $$("#session-list [data-session]").length === 1);
      $('[data-origin="all"]').click();
      chk("origin all restores 6 rows", $$("#session-list [data-session]").length === 6);
      $("[data-filter-close]").click();
      chk("filter popover closes", $("#filter-popover").hidden === true);

      // header search
      $("#session-search-btn").click();
      chk("search icon opens inline search row", $("#search-row").hidden === false);
      $("#session-search-input").value = "kanban";
      $("#session-search-input").dispatchEvent(new Event("input", { bubbles: true }));
      chk("search filters rows to 1", $$("#session-list [data-session]").length === 1);
      $("#session-search-btn").click();
      chk("closing search restores 6 rows", $$("#session-list [data-session]").length === 6);

      // group collapse
      $('[data-group-toggle="meept"]').click();
      chk("group header collapses its rows", $$("#session-list [data-session]").length === 1);
      $('[data-group-toggle="meept"]').click();
      chk("group header expands its rows", $$("#session-list [data-session]").length === 6);

      // session select -> chat
      const before = $("#chat-title").textContent;
      document.querySelector('#session-list [data-session="s3"]').click();
      chk("row select opens chat", $("#chat-view").classList.contains("open"));
      chk("row select changes chat title", $("#chat-title").textContent !== before && $("#chat-title").textContent.includes("kanban"));
      chk("chat header has branch chip", $("#chat-branch").textContent === "main");
      $("#chat-back").click();
      chk("back closes chat", !$("#chat-view").classList.contains("open"));

      // composer icon rail
      document.querySelector('#session-list [data-session="s1"]').click();
      chk("composer has no text mode chips", $$("#chat-view .mode").length === 0 && $$("#chat-view [data-mode]").length === 3);
      $('[data-mode="steer"]').click();
      chk("steer toggles on with status line", $('[data-mode="steer"]').getAttribute("aria-pressed") === "true" && $("#composer-status").textContent === "steer mode: on");
      $('[data-mode="verbose"]').click();
      chk("verbose cycles normal -> verbose", $('[data-mode="verbose"]').getAttribute("aria-pressed") === "true" && $("#composer-status").textContent === "verbosity: verbose");
      chk("verbose glyph shows 3 bars", $('[data-mode="verbose"] .vbar').className.includes("l3"));
      $('[data-mode="verbose"]').click();
      chk("verbose cycles verbose -> quiet", $('[data-mode="verbose"]').getAttribute("aria-pressed") === "false" && $("#composer-status").textContent === "verbosity: quiet");
      $('[data-mode="verbose"]').click();
      chk("verbose returns to normal", $("#composer-status").textContent === "verbosity: normal");
      $('[data-mode="tts"]').click();
      chk("tts toggles on", $('[data-mode="tts"]').getAttribute("aria-pressed") === "true" && $("#composer-status").textContent === "tts: on");
      $("#chat-mic").click();
      chk("mic toggles recording label", $("#chat-mic").getAttribute("aria-label") === "stop dictation");

      // send + simulated reply
      const turnsBefore = $$("#chat-stream .turn").length;
      $("#chat-input").value = "ping from ios mockup";
      $("#chat-send").click();
      chk("send appends user bubble", $$("#chat-stream .turn").length === turnsBefore + 1 && $$("#chat-stream .turn.user").length > 0);
      await sleep(650);
      chk("simulated reply appends assistant bubble", $$("#chat-stream .turn").length === turnsBefore + 2);
      chk("send clears input", $("#chat-input").value === "");

      // composer collapse tray
      document.querySelector("[data-composer-collapse]").click();
      chk("composer collapse hides the entry and shows the tray bar",
        $("#phone").dataset.composerCollapsed === "true" &&
        getComputedStyle($(".traybar")).display === "flex" &&
        getComputedStyle($("#chat-view .c-row")).display === "none");
      document.querySelector(".traybar").click();
      chk("tray bar expands the composer again",
        $("#phone").dataset.composerCollapsed === "false" &&
        getComputedStyle($("#chat-view .c-row")).display === "flex");
      const railH = $(".c-rail").getBoundingClientRect().height;
      const entryH = $(".c-entrywrap").getBoundingClientRect().height;
      chk("text entry fills the composer row height (no dead whitespace beside the rail)",
        railH > 0 && Math.abs(entryH - railH) <= 2);

      // context sheet + tabs + change accept
      document.querySelector("[data-ctx]").click();
      chk("context button opens sheet", $("#sheet").classList.contains("open"));
      document.querySelector('[data-ctx-tab="changes"]').click();
      chk("ctx tab switches to changes", $$("[data-change-row]").length === 2);
      document.querySelector('[data-change="accept"]').click();
      chk("accept resolves change row", document.querySelector("[data-change-row]").classList.contains("resolved"));
      document.querySelector("[data-ctx-tab='plans']").click();
      chk("ctx tab switches to plans", $$("#sheet-body .card").length >= 4);
      $("#sheet .scrim").click();
      chk("scrim closes sheet", !$("#sheet").classList.contains("open"));

      // connect flow
      $("#conn-chip").click();
      chk("connection chip opens connect sheet", $("#sheet").classList.contains("open") && !!$("#c-code"));
      document.querySelector("[data-pair]").click();
      chk("empty pairing code is rejected", $("#c-error").textContent.length > 0 && state.connected);
      $("#c-code").value = "K7QX-2M4B";
      document.querySelector("[data-pair]").click();
      chk("valid pairing code connects and closes sheet", state.connected && !$("#sheet").classList.contains("open") && $("#conn-state").textContent === "connected");

      // tools directory
      await navTo("tools");
      chk("tools directory lists 10 entries", $$("#tools-list [data-tool]").length === 10);
      $('[data-toolcat="observe"]').click();
      chk("observe category leaves 2 tools", $$("#tools-list [data-tool]").length === 2);
      $('[data-toolcat="all"]').click();
      $('[data-tool="users"]').click();
      chk("tool select shows route and ios note", $("#tool-detail").textContent.includes("/tools/users") && /loopback/.test($("#tool-detail").textContent));

      // tools pane header rows exist for plans etc.
      chk("settings list renders", $$("#settings-list .rowitem").length === 6);

      // session column collapse strip (<<)
      document.querySelector("[data-collapse-column]").click();
      chk("<< collapses the session column to a strip",
        $("#phone").dataset.sidebar === "strip" &&
        getComputedStyle($(".panes")).display === "none" &&
        getComputedStyle($("#sidebar-strip")).display === "flex");
      $("#sidebar-strip").click();
      chk("strip handle reopens the session column",
        $("#phone").dataset.sidebar === "docked" && getComputedStyle($(".panes")).display !== "none");

      if (typeof variantChecks === "function") variantChecks(chk);
      await navTo("sessions");
      if (isLandscape()) {
        document.querySelector("[data-collapse-column]").click();
        chk("landscape strip pushes the conversation right instead of overlaying it",
          Math.round($("#chat-view").getBoundingClientRect().x) ===
          Math.round($("#sidebar-strip").getBoundingClientRect().right));
        chk("landscape collapsed strip hides the sessions word",
          getComputedStyle($("#sidebar-strip").querySelector("span:not(.strip-chev)")).display === "none");
        $("#sidebar-strip").click();
      }

      chk("no page horizontal overflow", document.documentElement.scrollWidth <= window.innerWidth);
      const ph = $("#phone");
      chk("phone has no horizontal scroll", ph.scrollWidth <= ph.clientWidth + 1);
      chk("no element wider than phone", Array.from(ph.querySelectorAll("*")).every(e => e.getBoundingClientRect().right <= ph.getBoundingClientRect().right + 1));
    } catch (e) {
      chk("selftest threw: " + (e && e.message), false);
    }
    document.body.dataset.selftest = out.join(" | ");
    return out;
  }
  if (location.search.includes("selftest")) {
    window.addEventListener("load", () => { setTimeout(() => selfTest(window.variantChecks), 80); });
  }

  return { state, go, openChat, closeChat, openSheet, closeSheet, toast, init, selfTest,
    setComposerMode, setComposerCollapsed, setSidebarMode, setTrayOpen, setOrientation,
    DATA:{SESSIONS,COLLECTIONS,PLANS,TASKS,AGENTS,OVERWATCH,QUEUE,AUTOMATIONS,TOOLS,SETTINGS} };
})();
window.M = M;
