#!/usr/bin/env node
// Meept GUI QA mock daemon.
//
// Serves the dataset in mock_dataset.json over HTTPS (and WS) with the wire
// shapes the Flutter GUI reads. No rate limit, no auth, permissive CORS.
//
// Usage:
//   node tool/mock_daemon/server.mjs [--port 18081] [--dataset path] [--less]
//
// TLS: a self-signed cert is created with openssl in
// /Volumes/tmp/meept-mock-daemon (override with --cert-dir). Launch the
// browser with --ignore-certificate-errors (or trust the cert).
//
// QA helpers:
//   POST /__qa/reset  -> restore the dataset from disk and return ok
//   GET  /__qa/state  -> snapshot of the mutable mock state
import http from 'node:http';
import https from 'node:https';
import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import crypto from 'node:crypto';
import { execFileSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
function arg(name, fallback) {
  const i = args.indexOf(name);
  return i >= 0 && i + 1 < args.length ? args[i + 1] : fallback;
}
const PORT = Number(arg('--port', process.env.MEEPT_QA_MOCK_PORT || 18081));
const HOST = arg('--host', '127.0.0.1');
const DATASET_PATH = path.resolve(arg('--dataset', path.join(__dirname, 'mock_dataset.json')));
const CERT_DIR = arg('--cert-dir', '/Volumes/tmp/meept-mock-daemon');
const LESS = args.includes('--less');

const datasetRaw = fs.readFileSync(DATASET_PATH, 'utf8');
const dataset = JSON.parse(datasetRaw);

let state;
function resetState() {
  const clone = JSON.parse(datasetRaw);
  state = {
    dataset: clone,
    sessions: clone.sessions.map((s) => ({ ...s })),
    messages: new Map(),
    nextMessageId: 10000,
    nextSessionSeq: 1,
    nextTurnSeq: 1,
    clientConfig: parseJson5ish(clone.config.client_json5),
    uiState: clone.config.ui_state_json5,
    mainConfig: clone.config.main_json5,
    modelsConfig: clone.config.models_json5,
    menubarConfig: clone.config.menubar_json5,
    orchestrator: { ...clone.config.orchestrator },
    dnd: clone.dnd?.enabled === true,
  };
  for (const s of state.sessions) {
    if (Array.isArray(s.messages)) {
      state.messages.set(s.id, s.messages.map((m) => ({ ...m })));
    } else if (s.generate_messages) {
      const templates = clone.message_templates || [];
      const total = s.generate_messages;
      const list = [];
      const base = Date.parse(s.created_at || '2026-12-01T09:00:00Z');
      for (let i = 0; i < total; i++) {
        const tpl = templates.length ? templates[i % templates.length] : { role: i % 2 ? 'assistant' : 'user', content: `message ${i + 1}` };
        list.push({
          id: i + 1,
          session_id: s.id,
          role: tpl.role,
          content: `${tpl.content}\n\n(fixture message ${i + 1} of ${total})`,
          timestamp: new Date(base + i * 60000).toISOString(),
        });
      }
      state.messages.set(s.id, list);
    } else {
      state.messages.set(s.id, []);
    }
  }
}
resetState();

function parseJson5ish(raw) {
  try {
    return JSON.parse(raw);
  } catch (_) {
    let cleaned = raw
      .replace(/\/\*[\s\S]*?\*\//g, '')
      .replace(/\/\/[^\n]*/g, '')
      .replace(/,\s*([}\]])/g, '$1');
    cleaned = cleaned.replace(/([{,]\s*)([A-Za-z_][A-Za-z0-9_]*)\s*:/g, '$1"$2":');
    cleaned = cleaned.replace(/'([^']*)'/g, '"$1"');
    return JSON.parse(cleaned);
  }
}

function deepMerge(target, patch) {
  if (patch === null || typeof patch !== 'object' || Array.isArray(patch)) return patch;
  const base = target && typeof target === 'object' && !Array.isArray(target) ? { ...target } : {};
  for (const [k, v] of Object.entries(patch)) {
    if (v === null) delete base[k];
    else base[k] = deepMerge(base[k], v);
  }
  return base;
}

function messagesFor(sessionId) {
  if (!state.messages.has(sessionId)) state.messages.set(sessionId, []);
  return state.messages.get(sessionId);
}

function sessionFor(sessionId) {
  return state.sessions.find((s) => s.id === sessionId);
}

// ---------------------------------------------------------------------------
// WebSocket (minimal RFC6455: text frames, ping/pong, close)
// ---------------------------------------------------------------------------
const sockets = new Set();

function wsSend(socket, payload) {
  if (socket.destroyed || !socket.writable) return;
  const data = Buffer.from(typeof payload === 'string' ? payload : JSON.stringify(payload));
  let header;
  if (data.length < 126) {
    header = Buffer.from([0x81, data.length]);
  } else if (data.length < 65536) {
    header = Buffer.alloc(4);
    header[0] = 0x81;
    header[1] = 126;
    header.writeUInt16BE(data.length, 2);
  } else {
    header = Buffer.alloc(10);
    header[0] = 0x81;
    header[1] = 127;
    header.writeBigUInt64BE(BigInt(data.length), 2);
  }
  try {
    socket.write(Buffer.concat([header, data]));
  } catch (_) {
    /* peer gone */
  }
}

function wsBroadcast(event) {
  for (const s of sockets) wsSend(s, event);
}

function handleWsUpgrade(req, socket, head) {
  const key = req.headers['sec-websocket-key'];
  if (!key) {
    socket.write('HTTP/1.1 400 Bad Request\r\n\r\n');
    socket.destroy();
    return;
  }
  const accept = crypto
    .createHash('sha1')
    .update(key + '258EAFA5-E914-47DA-95CA-C5AB0DC85B11')
    .digest('base64');
  const headers = [
    'HTTP/1.1 101 Switching Protocols',
    'Upgrade: websocket',
    'Connection: Upgrade',
    `Sec-WebSocket-Accept: ${accept}`,
  ];
  const proto = req.headers['sec-websocket-protocol'];
  if (typeof proto === 'string' && proto.trim() !== '') {
    headers.push(`Sec-WebSocket-Protocol: ${proto.split(',')[0].trim()}`);
  }
  headers.push('', '');
  socket.write(headers.join('\r\n'));
  sockets.add(socket);
  let buf = head && head.length ? Buffer.from(head) : Buffer.alloc(0);

  function processFrames() {
    while (buf.length >= 2) {
      const opcode = buf[0] & 0x0f;
      const masked = (buf[1] & 0x80) !== 0;
      let len = buf[1] & 0x7f;
      let offset = 2;
      if (len === 126) {
        if (buf.length < 4) return;
        len = buf.readUInt16BE(2);
        offset = 4;
      } else if (len === 127) {
        if (buf.length < 10) return;
        len = Number(buf.readBigUInt64BE(2));
        offset = 10;
      }
      const maskLen = masked ? 4 : 0;
      if (buf.length < offset + maskLen + len) return;
      let payload = buf.subarray(offset + maskLen, offset + maskLen + len);
      if (masked) {
        const mask = buf.subarray(offset, offset + 4);
        payload = Buffer.from(payload.map((b, i) => b ^ mask[i % 4]));
      }
      buf = buf.subarray(offset + maskLen + len);
      if (opcode === 0x8) {
        try {
          socket.write(Buffer.from([0x88, 0x00]));
        } catch (_) {}
        socket.end();
        return;
      }
      if (opcode === 0x9) {
        // ping -> pong
        try {
          socket.write(Buffer.concat([Buffer.from([0x8a, payload.length]), payload]));
        } catch (_) {}
        continue;
      }
      if (opcode === 0x1) {
        let msg;
        try {
          msg = JSON.parse(payload.toString('utf8'));
        } catch (_) {
          continue;
        }
        if (msg.type === 'ping') wsSend(socket, { type: 'pong' });
        else if (msg.type === 'subscribe') {
          wsSend(socket, { type: 'subscribed', data: { channel: msg.channel || 'all' } });
        } else if (msg.type === 'unsubscribe') {
          wsSend(socket, { type: 'unsubscribed', data: { channel: msg.channel || 'all' } });
        }
      }
    }
  }
  socket.on('data', (chunk) => {
    buf = Buffer.concat([buf, chunk]);
    try {
      processFrames();
    } catch (_) {
      /* ignore malformed frame */
    }
  });
  const drop = () => sockets.delete(socket);
  socket.on('close', drop);
  socket.on('error', drop);
  socket.on('end', drop);
  // Welcome frame matching handleWebSocket.
  wsSend(socket, { type: 'status', data: { connected: true } });
}

// ---------------------------------------------------------------------------
// HTTP helpers
// ---------------------------------------------------------------------------
function writeJson(res, status, body, req) {
  const payload = JSON.stringify(body);
  res.writeHead(status, {
    'Content-Type': 'application/json',
    'Content-Length': Buffer.byteLength(payload),
    'Access-Control-Allow-Origin': req?.headers?.origin || '*',
    'Access-Control-Allow-Methods': 'GET, POST, PUT, PATCH, DELETE, OPTIONS',
    'Access-Control-Allow-Headers': 'Content-Type, Authorization, X-API-Key, Accept',
    'Access-Control-Allow-Credentials': 'true',
  });
  res.end(payload);
}

async function readBody(req) {
  const chunks = [];
  for await (const c of req) chunks.push(c);
  const raw = Buffer.concat(chunks).toString('utf8');
  if (!raw) return {};
  try {
    return JSON.parse(raw);
  } catch (_) {
    return { _raw: raw };
  }
}

function listWrapper(key, list) {
  return { [key]: list, count: list.length };
}

// Wire-shape adapters: the dataset stays terse/readable; the server serves
// the canonical daemon shapes the Flutter models parse.
function mapTaskStep(s, tid, idx = 0) {
  const out = {
    id: s.id,
    task_id: s.task_id || tid,
    description: s.description ?? s.name ?? '',
    state: s.state ?? 'pending',
    result: s.result ?? s.output ?? '',
    created_at: s.created_at ?? null,
    sequence: s.sequence ?? s.seq ?? idx,
  };
  // Additive fields (tasks-visualization-fidelity IC1-IC3): carried through
  // only when the dataset supplies them so legacy-omitted rows stay legacy.
  if (s.completed_at !== undefined) out.completed_at = s.completed_at;
  if (s.agent_id !== undefined) out.agent_id = s.agent_id;
  if (s.conversation_id !== undefined) out.conversation_id = s.conversation_id;
  if (s.phase !== undefined) out.phase = s.phase;
  if (s.started_at !== undefined) out.started_at = s.started_at;
  if (Array.isArray(s.tool_calls)) out.tool_calls = s.tool_calls;
  if (s.token_usage !== undefined) out.token_usage = s.token_usage;
  if (Array.isArray(s.evidence)) out.evidence = s.evidence;
  if (Array.isArray(s.claims)) out.claims = s.claims;
  if (s.review_verdict !== undefined) out.review_verdict = s.review_verdict;
  if (s.review_reason !== undefined) out.review_reason = s.review_reason;
  return out;
}

function mapActivityRecord(r) {
  return {
    id: r.id ?? 'act-1',
    kind: r.kind ?? 'session',
    at: r.at ?? r.timestamp ?? '2026-12-27T09:30:00Z',
    summary: r.summary ?? r.message ?? '',
    agent_id: r.agent_id ?? '',
    task_id: r.task_id ?? '',
    plan_id: r.plan_id ?? '',
    session_id: r.session_id ?? '',
    details: r.details ?? {},
  };
}

function mapMemoryResult(m) {
  return {
    memory: {
      id: m.id ?? 'mem-1',
      content: m.content ?? '',
      type: m.type ?? m.kind ?? 'fact',
      category: m.category ?? 'qa',
      created_at: m.created_at ?? '2026-12-20T09:00:00Z',
      session_id: m.session_id ?? '',
      task_id: m.task_id ?? '',
    },
    relevance_score: m.relevance_score ?? m.score ?? 0.9,
    source: m.source ?? 'qa',
  };
}

function mapProposal(p) {
  return {
    id: p.id ?? 'prop-1',
    type: p.type ?? 'memory',
    target: p.target ?? p.title ?? '',
    change: p.change ?? p.summary ?? '',
    justification: p.justification ?? p.summary ?? '',
    confidence: p.confidence ?? 0.75,
    source: p.source ?? 'qa',
    status: p.status ?? p.state ?? 'open',
    created_at: p.created_at ?? '2026-12-26T09:00:00Z',
  };
}

function mapCalendarEvent(e) {
  return {
    id: e.id ?? 'cal-1',
    summary: e.summary ?? e.title ?? '',
    description: e.description ?? '',
    start: e.start && typeof e.start === 'object' ? e.start : { dateTime: e.start },
    end: e.end && typeof e.end === 'object' ? e.end : { dateTime: e.end },
  };
}

function mapPromptSummary(p) {
  return {
    name: p.name ?? '',
    tier: p.tier ?? 'project',
    source_path: p.source_path ?? `config/prompts/${p.name ?? ''}.md`,
    modified: p.modified ?? '2026-12-20T09:00:00Z',
  };
}

function mapJournalEntry(j) {
  return {
    id: j.id ?? 'journal-1',
    session_id: j.session_id ?? 'qa-chat-long',
    file_path: j.file_path ?? '',
    post_sha: j.post_sha ?? 'deadbeef',
    applied_at: j.applied_at ?? j.created_at ?? '2026-12-26T09:00:00Z',
    change_ids: j.change_ids ?? ['chg-qa-1'],
    pre_image_size: j.pre_image_size ?? 12,
  };
}

// Search wire helpers: mirror internal/services/search_service.go. Results
// carry `type` (not `kind`), relevance, and session_id on message rows; the
// keyword envelope is {results, count} (KeyCount = "count"), the semantic
// envelope {results, mode, err}. Scope and mode ("" = word index,
// "substring" = FTS5 trigram message index) are honored like the daemon.
function searchTruncate(text) {
  const s = String(text ?? '');
  return s.length > 200 ? `${s.slice(0, 200)}...` : s;
}

function searchClampRelevance(r) {
  const n = Number(r);
  if (!Number.isFinite(n) || n < 0) return 0;
  return n > 1 ? 1 : n;
}

function searchKeywordRelevance(query, title, desc) {
  const q = String(query ?? '').toLowerCase();
  if (!q) return 0;
  const lowerTitle = String(title ?? '').toLowerCase();
  const lowerDesc = String(desc ?? '').toLowerCase();
  if (!lowerTitle && !lowerDesc) return 0;
  let score = 0;
  if (lowerTitle.includes(q)) {
    score += 0.8;
    if (lowerTitle === q) score += 0.2;
    if (` ${lowerTitle} `.includes(` ${q} `)) score += 0.1;
  }
  if (lowerDesc.includes(q)) score += 0.4;
  return score;
}

function searchMessageMatches(query, content, substringMode) {
  const q = String(query ?? '').toLowerCase().trim();
  if (!q) return false;
  const lower = String(content ?? '').toLowerCase();
  if (substringMode) return lower.includes(q);
  const tokens = lower.split(/[^a-z0-9]+/i).filter(Boolean);
  const qTokens = q.split(/[^a-z0-9]+/i).filter(Boolean);
  return qTokens.length > 0 && qTokens.every((t) => tokens.includes(t));
}

function searchSessions(query) {
  const out = [];
  for (const s of state.dataset.sessions || []) {
    const score = searchKeywordRelevance(query, s.name, s.description);
    if (score <= 0) continue;
    const snippet = s.description || s.name || '';
    out.push({
      type: 'session',
      id: s.id,
      title: s.name || s.id,
      snippet: searchTruncate(snippet),
      relevance: score,
    });
  }
  return out;
}

function searchTasks(query) {
  const out = [];
  for (const t of state.dataset.tasks || []) {
    const score = searchKeywordRelevance(query, t.name, t.description);
    if (score <= 0) continue;
    const snippet = t.description || t.name || '';
    out.push({
      type: 'task',
      id: t.id,
      title: t.name || t.id,
      snippet: searchTruncate(snippet),
      relevance: score,
    });
  }
  return out;
}

function searchMemories(query) {
  const out = [];
  for (const m of state.dataset.memory || []) {
    const title = m.category || m.type || m.kind || 'memory';
    const content = m.content || '';
    const score = searchKeywordRelevance(query, title, content);
    if (score <= 0) continue;
    out.push({
      type: 'memory',
      id: m.id,
      title,
      snippet: searchTruncate(content),
      relevance: searchClampRelevance(m.relevance_score ?? m.score ?? score),
    });
  }
  return out;
}

function searchPlans(query) {
  const out = [];
  for (const p of state.dataset.plans || []) {
    const score = searchKeywordRelevance(query, p.title, p.description);
    if (score <= 0) continue;
    const snippet = p.description || p.title || '';
    out.push({
      type: 'plan',
      id: p.id,
      title: p.title || p.id,
      snippet: searchTruncate(snippet),
      relevance: score,
    });
  }
  return out;
}

function searchMessageLane(query, substringMode, limit) {
  const out = [];
  for (const s of state.sessions || []) {
    for (const m of messagesFor(s.id)) {
      if (!searchMessageMatches(query, m.content, substringMode)) continue;
      out.push({
        type: 'message',
        id: `${s.id}:${m.id}`,
        title: m.role || 'message',
        snippet: searchTruncate(m.content || ''),
        relevance: substringMode ? 0.6 : 0.5,
        session_id: s.id,
      });
      if (limit > 0 && out.length >= limit) break;
    }
    if (limit > 0 && out.length >= limit) break;
  }
  return out;
}

function finalizeSearchResults(results, limit) {
  const byKey = new Map();
  for (const r of results) {
    const key = `${r.type}:${r.id}`;
    const existing = byKey.get(key);
    if (!existing || r.relevance > existing.relevance) byKey.set(key, r);
  }
  const out = [...byKey.values()].sort((a, b) => {
    if (a.relevance !== b.relevance) return b.relevance - a.relevance;
    return a.type < b.type ? -1 : a.type > b.type ? 1 : 0;
  });
  return limit > 0 && out.length > limit ? out.slice(0, limit) : out;
}

function searchLimit(body) {
  const n = Number(body.limit);
  return Number.isFinite(n) && n > 0 ? Math.trunc(n) : 20;
}

function searchKeyword(body) {
  const query = String(body.query ?? body.q ?? '');
  const scope = String(body.scope ?? '') || 'all';
  const limit = searchLimit(body);
  const substringMode = body.mode === 'substring';
  const results = [];
  if (scope === 'all' || scope === 'sessions') {
    results.push(...searchSessions(query));
  }
  // Substring mode adds the message lane; the default word search stays
  // metadata-only, mirroring SearchService.Search.
  if (
    substringMode &&
    scope !== 'tasks' &&
    scope !== 'memories' &&
    scope !== 'plans'
  ) {
    results.push(...searchMessageLane(query, true, limit));
  }
  if (scope === 'all' || scope === 'tasks') results.push(...searchTasks(query));
  if (scope === 'all' || scope === 'memories') results.push(...searchMemories(query));
  if (scope === 'all' || scope === 'plans') results.push(...searchPlans(query));
  return finalizeSearchResults(results, limit);
}

function searchSemanticResponse(body) {
  const query = String(body.query ?? body.q ?? '');
  const origScope = String(body.scope ?? '') || 'all';
  // "sessions" and "messages" both map to the session message store
  // (search_service.go SearchSemantic); keep origScope for the metadata lane.
  const scope = origScope === 'sessions' ? 'messages' : origScope;
  const limit = searchLimit(body);
  const substringMode = body.mode === 'substring';
  // The mock has no embedding provider, so the honest daemon-equivalent
  // response mode is the keyword fallback (or substring when asked).
  const mode = substringMode ? 'substring' : 'keyword';
  const results = [];
  if (scope === 'all' || scope === 'messages') {
    results.push(...searchMessageLane(query, substringMode, limit));
    if (origScope === 'all' || origScope === 'sessions') {
      results.push(...searchSessions(query));
    }
  }
  if (scope === 'all' || scope === 'memories') {
    results.push(...searchMemories(query));
  }
  if (scope === 'all' || scope === 'tasks') results.push(...searchTasks(query));
  if (scope === 'all' || scope === 'plans') results.push(...searchPlans(query));
  return { results: finalizeSearchResults(results, limit), mode, err: '' };
}

function canonicalActivityRecords() {
  return (state.dataset.activity?.recent || []).map(mapActivityRecord);
}

function canonicalAgentsRoster() {
  const base = state.dataset.agents_roster?.agents || state.dataset.agents || [];
  const employees = (state.dataset.employees || []).filter((e) => !base.some((a) => a.id === e.id));
  return [...base, ...employees];
}

// ---------------------------------------------------------------------------
// Router
// ---------------------------------------------------------------------------
async function route(req, res) {
  const url = new URL(req.url, `https://${HOST}:${PORT}`);
  const p = url.pathname;
  const m = req.method;
  if (!LESS) console.log(`${m} ${p}${url.search}`);

  if (m === 'OPTIONS') {
    res.writeHead(204, {
      'Access-Control-Allow-Origin': req.headers.origin || '*',
      'Access-Control-Allow-Methods': 'GET, POST, PUT, PATCH, DELETE, OPTIONS',
      'Access-Control-Allow-Headers': 'Content-Type, Authorization, X-API-Key, Accept',
      'Access-Control-Allow-Credentials': 'true',
      'Access-Control-Max-Age': '600',
    });
    res.end();
    return;
  }

  // QA helpers.
  if (m === 'POST' && p === '/__qa/reset') {
    resetState();
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/__qa/state') {
    return writeJson(
      res,
      200,
      {
        sessions: state.sessions,
        tasks: state.dataset.tasks,
        clientConfig: state.clientConfig,
        orchestrator: state.orchestrator,
        dnd: state.dnd,
      },
      req
    );
  }

  // Health / status.
  if (m === 'GET' && (p === '/health' || p === '/api/v1/status')) {
    return writeJson(res, 200, { status: 'ok' }, req);
  }
  if (m === 'GET' && p === '/api/v1/daemon/status') {
    return writeJson(
      res,
      200,
      { status: 'ok', version: 'qa-mock', uptime_seconds: 42, http_enabled: true },
      req
    );
  }

  // --- config ---
  if (m === 'GET' && p === '/api/v1/config/client') {
    return writeJson(res, 200, { content: JSON.stringify(state.clientConfig, null, 2) }, req);
  }
  if (m === 'POST' && p === '/api/v1/config/client') {
    const body = await readBody(req);
    if (typeof body.content === 'string') state.clientConfig = parseJson5ish(body.content);
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'PATCH' && p === '/api/v1/config/client') {
    const body = await readBody(req);
    state.clientConfig = deepMerge(state.clientConfig, body);
    return writeJson(res, 200, state.clientConfig, req);
  }
  if (m === 'GET' && p === '/api/v1/config/ui-state') {
    return writeJson(res, 200, { content: state.uiState }, req);
  }
  if (m === 'PUT' && p === '/api/v1/config/ui-state') {
    const body = await readBody(req);
    if (typeof body.content === 'string') state.uiState = body.content;
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/api/v1/config/main') {
    return writeJson(
      res,
      200,
      { path: '/Volumes/tmp/meept-mock/meept.json5', content: state.mainConfig, writable: true },
      req
    );
  }
  if (m === 'POST' && p === '/api/v1/config/main') {
    const body = await readBody(req);
    if (typeof body.content === 'string') state.mainConfig = body.content;
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/api/v1/config/models') {
    return writeJson(res, 200, { content: state.modelsConfig }, req);
  }
  if (m === 'POST' && p === '/api/v1/config/models') {
    const body = await readBody(req);
    if (typeof body.content === 'string') state.modelsConfig = body.content;
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/api/v1/config/menubar') {
    return writeJson(res, 200, { content: state.menubarConfig }, req);
  }
  if (m === 'POST' && p === '/api/v1/config/menubar') {
    const body = await readBody(req);
    if (typeof body.content === 'string') state.menubarConfig = body.content;
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/api/v1/config/orchestrator') {
    return writeJson(res, 200, state.orchestrator, req);
  }
  if (m === 'PUT' && p === '/api/v1/config/orchestrator') {
    const body = await readBody(req);
    state.orchestrator = { ...state.orchestrator, ...body };
    return writeJson(res, 200, state.orchestrator, req);
  }
  if (m === 'GET' && p === '/api/v1/config/agents') {
    return writeJson(res, 200, { agents: state.dataset.agents }, req);
  }
  if (m === 'GET' && p === '/api/v1/models/default') {
    return writeJson(res, 200, state.dataset.model_default, req);
  }

  // --- sessions ---
  if (m === 'GET' && p === '/api/v1/sessions') {
    const archived = url.searchParams.get('archived');
    let list = state.sessions;
    if (archived === 'true' || archived === 'false') {
      list = list.filter((s) => String(s.archived === true) === archived);
    }
    return writeJson(res, 200, listWrapper('sessions', list), req);
  }
  if (m === 'POST' && p === '/api/v1/sessions') {
    const body = await readBody(req);
    const id = `qa-session-${state.nextSessionSeq++}`;
    const now = new Date().toISOString();
    const s = {
      id,
      name: body.name || 'new session',
      description: body.description || 'new session',
      conversation_id: `conv-${id}`,
      created_at: now,
      last_activity: now,
      attached_clients: [],
      archived: false,
      project_id: body.project_id || '',
      project_path: '',
      origin: 'gui',
      employee_id: '',
      agents: [],
      leaf_message_id: null,
      message_count: 0,
    };
    state.sessions.unshift(s);
    state.messages.set(id, []);
    return writeJson(res, 200, s, req);
  }
  let mm;
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)$/))) {
    const sid = decodeURIComponent(mm[1]);
    if (m === 'GET') {
      const s = sessionFor(sid);
      if (!s) return writeJson(res, 404, { error: `session not found: ${sid}` }, req);
      return writeJson(res, 200, s, req);
    }
    if (m === 'PATCH') {
      const body = await readBody(req);
      const s = sessionFor(sid);
      if (!s) return writeJson(res, 404, { error: `session not found: ${sid}` }, req);
      if (body.name !== undefined) s.name = body.name;
      if (body.description !== undefined) s.description = body.description;
      if (body.archived !== undefined) s.archived = body.archived === true;
      if (body.project_id !== undefined) s.project_id = body.project_id;
      return writeJson(res, 200, s, req);
    }
    if (m === 'DELETE') {
      const i = state.sessions.findIndex((s) => s.id === sid);
      if (i >= 0) state.sessions.splice(i, 1);
      state.messages.delete(sid);
      return writeJson(res, 200, { ok: true }, req);
    }
  }
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)\/messages$/)) && m === 'GET') {
    const sid = decodeURIComponent(mm[1]);
    const all = messagesFor(sid);
    const total = all.length;
    const offset = Number(url.searchParams.get('offset') || 0);
    const limit = Number(url.searchParams.get('limit') || 200);
    const slice = all.slice(offset, offset + limit);
    return writeJson(res, 200, { messages: slice, total }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)\/pending-changes$/)) && m === 'GET') {
    const sid = decodeURIComponent(mm[1]);
    return writeJson(res, 200, state.dataset.pending_changes?.[sid] || [], req);
  }
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)\/threads$/)) && m === 'GET') {
    const sid = decodeURIComponent(mm[1]);
    return writeJson(res, 200, { threads: state.dataset.threads?.[sid] || [] }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)\/plans$/)) && m === 'GET') {
    const sid = decodeURIComponent(mm[1]);
    const plans = (state.dataset.plans || []).filter((pl) => pl.session_id === sid);
    return writeJson(res, 200, { plans }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/sessions\/([^/]+)\/dispatch-trace$/)) && m === 'GET') {
    return writeJson(res, 200, { trace: [], decisions: [] }, req);
  }

  // --- projects / missions / attention ---
  if (m === 'GET' && p === '/api/v1/projects') {
    return writeJson(res, 200, listWrapper('projects', state.dataset.projects), req);
  }
  if (m === 'GET' && p === '/api/v1/missions') {
    return writeJson(
      res,
      200,
      { project: null, missions: state.dataset.missions || [], attention: state.dataset.attention || [] },
      req
    );
  }
  if ((mm = p.match(/^\/api\/v1\/projects\/([^/]+)\/missions$/)) && m === 'GET') {
    const pid = decodeURIComponent(mm[1]);
    const project = state.dataset.projects.find((x) => x.id === pid) || { id: pid, name: pid, mode: 'git', status: 'active' };
    const missions = (state.dataset.missions || []).filter((x) => x.project_id === pid);
    const attention = (state.dataset.attention || []).filter((x) => x.project_id === pid);
    return writeJson(res, 200, { project, missions, attention }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/projects\/([^/]+)\/status$/)) && m === 'GET') {
    const pid = decodeURIComponent(mm[1]);
    const st = state.dataset.project_status?.[pid];
    if (!st) return writeJson(res, 404, { error: `project status not found: ${pid}` }, req);
    return writeJson(res, 200, st, req);
  }
  if ((mm = p.match(/^\/api\/v1\/projects\/([^/]+)\/branches$/)) && m === 'GET') {
    return writeJson(
      res,
      200,
      {
        branches: [
          { name: 'main', current: true, is_current: true },
          { name: 'feature/qa', current: false, is_current: false },
        ],
        current: 'main',
      },
      req
    );
  }
  if ((mm = p.match(/^\/api\/v1\/projects\/([^/]+)\/checkout$/)) && m === 'POST') {
    return writeJson(res, 200, { ok: true }, req);
  }
  if (m === 'GET' && p === '/api/v1/attention') {
    const pid = url.searchParams.get('project_id') || '';
    const items = (state.dataset.attention || []).filter((x) => !pid || x.project_id === pid);
    return writeJson(res, 200, listWrapper('items', items), req);
  }

  // --- tasks ---
  if (m === 'GET' && p === '/api/v1/tasks') {
    const sid = url.searchParams.get('session_id');
    const tasks = (state.dataset.tasks || []).filter((t) => !sid || t.session_id === sid);
    return writeJson(res, 200, listWrapper('tasks', tasks), req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)\/steps$/)) && m === 'GET') {
    const tid = decodeURIComponent(mm[1]);
    const steps = (state.dataset.task_steps?.[tid] || []).map((s, i) => mapTaskStep(s, tid, i));
    return writeJson(res, 200, { steps }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/steps\/([^/]+)\/tool-calls$/)) && m === 'GET') {
    const stepId = decodeURIComponent(mm[1]);
    let found = null;
    let stepTaskId = '';
    for (const [tid, steps] of Object.entries(state.dataset.task_steps || {})) {
      const hit = (steps || []).find((s) => s.id === stepId);
      if (hit) {
        found = hit;
        stepTaskId = tid;
        break;
      }
    }
    if (!found) return writeJson(res, 404, { error: `step not found: ${stepId}` }, req);
    const mapped = mapTaskStep(found, stepTaskId);
    return writeJson(
      res,
      200,
      {
        step_id: mapped.id,
        conversation_id: mapped.conversation_id || '',
        calls: Array.isArray(mapped.tool_calls) ? mapped.tool_calls : [],
        source: 'step-conversation',
      },
      req
    );
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)\/draft$/)) && m === 'GET') {
    return writeJson(res, 200, { draft: '' }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)$/)) && m === 'GET') {
    const tid = decodeURIComponent(mm[1]);
    const t = (state.dataset.tasks || []).find((x) => x.id === tid);
    if (!t) return writeJson(res, 404, { error: `task not found: ${tid}` }, req);
    return writeJson(res, 200, t, req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)$/)) && m === 'PUT') {
    const tid = decodeURIComponent(mm[1]);
    const body = await readBody(req);
    const t = (state.dataset.tasks || []).find((x) => x.id === tid);
    if (!t) return writeJson(res, 404, { error: `task not found: ${tid}` }, req);
    if (body.name !== undefined) t.name = body.name;
    if (body.state !== undefined) t.state = body.state;
    return writeJson(res, 200, t, req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)\/cancel$/)) && m === 'POST') {
    return writeJson(res, 200, { status: 'cancelled' }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/tasks\/([^/]+)\/(approve|reject)$/)) && m === 'POST') {
    return writeJson(res, 200, { status: mm[2] === 'approve' ? 'approved' : 'rejected' }, req);
  }

  // --- agents ---
  if (m === 'GET' && p === '/api/v1/agents/roster') {
    const roster = canonicalAgentsRoster();
    return writeJson(res, 200, { agents: roster, count: roster.length }, req);
  }
  if (m === 'GET' && p === '/api/v1/agents') {
    return writeJson(res, 200, { agents: state.dataset.employees || [] }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/agents\/([^/]+)\/goals$/)) && m === 'GET') {
    const aid = decodeURIComponent(mm[1]);
    const goals = state.dataset.employee_goals?.[aid] || [];
    return writeJson(res, 200, { goals }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/agents\/([^/]+)\/review$/)) && m === 'GET') {
    return writeJson(res, 200, { drift_score: 0.12, recent_findings: [] }, req);
  }
  if (m === 'GET' && p === '/api/v1/acp/agents') {
    return writeJson(res, 200, { agents: [] }, req);
  }
  if (m === 'GET' && p === '/api/v1/acp/permissions') {
    return writeJson(res, 200, { permissions: [] }, req);
  }

  // --- skills / templates / prompts ---
  if (m === 'GET' && p === '/api/v1/skills') {
    return writeJson(res, 200, { skills: state.dataset.skills || [], count: (state.dataset.skills || []).length }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/skills\/([^/]+)\/ui$/)) && m === 'GET') {
    return writeJson(res, 200, { ui: null, forms: [] }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/skills\/([^/]+)\/execute$/)) && m === 'POST') {
    const body = await readBody(req);
    return writeJson(res, 200, { ok: true, status: 'ok', output: 'mock skill executed', params: body || {} }, req);
  }
  if (m === 'GET' && p === '/api/v1/templates') {
    return writeJson(res, 200, { templates: state.dataset.templates || [], count: (state.dataset.templates || []).length }, req);
  }
  if (m === 'GET' && p === '/api/v1/prompts') {
    const prompts = (state.dataset.prompts || []).map(mapPromptSummary);
    return writeJson(res, 200, { prompts, count: prompts.length }, req);
  }
  if (m === 'POST' && p === '/api/v1/prompts/validate') {
    const body = await readBody(req);
    return writeJson(res, 200, { name: body.name || '', valid: true, error: '' }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/prompts\/(.+)$/))) {
    const name = decodeURIComponent(mm[1]);
    const prompt = (state.dataset.prompts || []).find((x) => x.name === name || `${x.name}.md` === name);
    if (m === 'GET') {
      return writeJson(
        res,
        200,
        {
          name,
          tier: prompt?.tier ?? 'project',
          source_path: prompt?.source_path ?? `config/prompts/${name}.md`,
          content: prompt?.content ?? '',
          modified: prompt?.modified ?? '2026-12-20T09:00:00Z',
        },
        req
      );
    }
    if (m === 'PUT') {
      const body = await readBody(req);
      if (prompt) prompt.content = body.content ?? prompt.content;
      return writeJson(res, 200, { status: 'saved', path: `user:${name}.md` }, req);
    }
    if (m === 'DELETE') {
      return writeJson(res, 200, { status: 'deleted', name }, req);
    }
  }
  if (m === 'GET' && p === '/api/v1/plans') {
    const pid = url.searchParams.get('project_id');
    const plans = (state.dataset.plans || []).filter((pl) => !pid || pl.project_id === pid);
    return writeJson(res, 200, { plans, count: plans.length }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/plans\/([^/]+)$/)) && m === 'GET') {
    const id = decodeURIComponent(mm[1]);
    const plan = (state.dataset.plans || []).find((pl) => pl.id === id);
    if (!plan) return writeJson(res, 404, { error: `plan not found: ${id}` }, req);
    return writeJson(res, 200, plan, req);
  }

  // --- queue / scheduler / automations ---
  if (m === 'GET' && p === '/api/v1/queue/jobs') {
    return writeJson(res, 200, listWrapper('jobs', state.dataset.queue_jobs || []), req);
  }
  if (m === 'GET' && p === '/api/v1/queue/stats') {
    const qs = state.dataset.queue_stats || {};
    return writeJson(
      res,
      200,
      {
        ByState: {
          pending: qs.pending ?? 0,
          claimed: qs.claimed ?? 0,
          processing: qs.processing ?? qs.running ?? 0,
          completed: qs.completed ?? 0,
          failed: qs.failed ?? 0,
        },
        DeadCount: qs.dead_count ?? qs.DeadCount ?? 0,
      },
      req
    );
  }
  if (m === 'GET' && p === '/api/v1/scheduler/jobs') {
    return writeJson(res, 200, listWrapper('jobs', state.dataset.scheduler_jobs || []), req);
  }
  if ((mm = p.match(/^\/api\/v1\/scheduler\/jobs\/([^/]+)\/history$/)) && m === 'GET') {
    return writeJson(res, 200, { history: [] }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/scheduler\/jobs\/([^/]+)$/)) && m === 'GET') {
    const id = decodeURIComponent(mm[1]);
    const job = (state.dataset.scheduler_jobs || []).find((j) => j.id === id);
    if (!job) return writeJson(res, 404, { error: `scheduler job not found: ${id}` }, req);
    return writeJson(res, 200, job, req);
  }

  // --- metrics ---
  if (m === 'GET' && p === '/api/v1/metrics/live') {
    const live = state.dataset.metrics_live || {};
    const qs = state.dataset.queue_stats || {};
    const overview = state.dataset.activity?.overview || {};
    return writeJson(
      res,
      200,
      {
        timestamp: live.timestamp ?? '2026-12-27T10:00:00Z',
        active_agents: live.active_agents ?? overview.active_agents ?? 2,
        requests_per_sec: live.requests_per_sec ?? ((live.requests_per_minute ?? 0) / 60),
        queue_depth: live.queue_depth ?? qs.pending ?? 0,
        total_jobs: live.total_jobs ?? ((qs.pending ?? 0) + (qs.running ?? 0) + (qs.completed ?? 0)),
        running_jobs: live.running_jobs ?? qs.running ?? 0,
        pending_jobs: live.pending_jobs ?? qs.pending ?? 0,
        total_sessions: live.total_sessions ?? overview.total_sessions ?? 0,
        tokens_per_minute: live.tokens_per_minute ?? 0,
      },
      req
    );
  }
  if (m === 'GET' && p === '/api/v1/metrics/reviews') {
    return writeJson(res, 200, { group_by: 'day', rows: [], workflow_excluded: 0 }, req);
  }

  // --- memory / reflection / changes / calendar / activity / notifications ---
  if (m === 'GET' && p === '/api/v1/memory/recent') {
    const memories = (state.dataset.memory || []).map(mapMemoryResult);
    return writeJson(res, 200, { memories, count: memories.length }, req);
  }
  if (m === 'POST' && p === '/api/v1/memory/query') {
    const memories = (state.dataset.memory || []).map(mapMemoryResult);
    return writeJson(res, 200, { memories, count: memories.length }, req);
  }
  if (m === 'GET' && p === '/api/v1/memory/facts') {
    return writeJson(res, 200, { facts: [], count: 0 }, req);
  }
  if (m === 'GET' && p === '/api/v1/memory/review-queue') {
    return writeJson(res, 200, { items: [], count: 0 }, req);
  }
  if (m === 'POST' && p === '/api/v1/memory/auto-claims/purge') {
    return writeJson(res, 200, { purged: 0 }, req);
  }
  if (m === 'GET' && p === '/api/v1/reflection/proposals') {
    const proposals = (state.dataset.proposals || []).map(mapProposal);
    return writeJson(res, 200, { proposals, count: proposals.length }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/reflection\/proposals\/([^/]+)\/(apply|skip)$/)) && m === 'POST') {
    return writeJson(res, 200, { status: mm[2] === 'apply' ? 'applied' : 'skipped' }, req);
  }
  if (m === 'GET' && p === '/api/v1/changes/journal') {
    const entries = (state.dataset.changes_journal || []).map(mapJournalEntry);
    return writeJson(res, 200, { entries, count: entries.length }, req);
  }
  if ((mm = p.match(/^\/api\/v1\/changes\/journal\/([^/]+)\/revert$/)) && m === 'POST') {
    return writeJson(res, 200, { restored_path: '/Volumes/tmp/qa-project-1/README.md' }, req);
  }
  if (m === 'GET' && p === '/api/v1/calendar/today') {
    const events = (state.dataset.calendar_events || []).map(mapCalendarEvent);
    return writeJson(res, 200, { events, count: events.length }, req);
  }
  if (m === 'POST' && p === '/api/v1/calendar/events') {
    const body = await readBody(req);
    return writeJson(res, 200, { ok: true, event: body }, req);
  }
  if (m === 'GET' && p === '/api/v1/activity') {
    const records = canonicalActivityRecords();
    return writeJson(res, 200, { records, total: records.length }, req);
  }
  if (m === 'GET' && p === '/api/v1/activity/recent') {
    const records = canonicalActivityRecords();
    return writeJson(res, 200, { records, dropped: 0, total: records.length }, req);
  }
  if (m === 'GET' && p === '/api/v1/activity/overview') {
    const byAgent = canonicalAgentsRoster().map((a) => ({
      agent_id: a.id,
      runs: 1,
      drift_score: 0.12,
      findings_count: a.findings_count ?? 0,
    }));
    return writeJson(
      res,
      200,
      { by_agent: byAgent, generated_at: new Date().toISOString() },
      req
    );
  }
  if (m === 'GET' && p === '/api/v1/activity/findings') {
    const rawFindings = state.dataset.activity?.findings;
    const findings =
      Array.isArray(rawFindings) && rawFindings.length > 0
        ? rawFindings
        : [
            {
              id: 'finding-qa-1',
              employee_id: 'emp-companion',
              severity: 'warning',
              summary: 'qa fixture finding',
              resolved: false,
              created_at: '2026-12-27T09:00:00Z',
            },
          ];
    return writeJson(res, 200, { findings, total: findings.length }, req);
  }
  if (m === 'POST' && p === '/api/v1/search') {
    const body = await readBody(req);
    const query = String(body.query ?? body.q ?? '');
    if (!query) {
      return writeJson(res, 400, { error: 'invalid input: query is required' }, req);
    }
    const results = searchKeyword(body);
    return writeJson(res, 200, { results, count: results.length }, req);
  }
  if (m === 'POST' && p === '/api/v1/search/semantic') {
    const body = await readBody(req);
    const query = String(body.query ?? body.q ?? '');
    if (!query) {
      return writeJson(res, 400, { error: 'invalid input: query is required' }, req);
    }
    const resp = searchSemanticResponse(body);
    return writeJson(res, 200, { results: resp.results, mode: resp.mode, err: resp.err }, req);
  }
  if (m === 'GET' && p === '/api/v1/executions') {
    return writeJson(res, 200, { runs: [], total: 0 }, req);
  }
  if (m === 'GET' && p === '/api/v1/executions/histogram') {
    return writeJson(res, 200, { agent_id: url.searchParams.get('agent_id') || '', cells: [] }, req);
  }
  if (m === 'GET' && p === '/api/v1/notifications/dnd') {
    return writeJson(res, 200, { enabled: state.dnd }, req);
  }
  if (m === 'POST' && p === '/api/v1/notifications/dnd') {
    const body = await readBody(req);
    state.dnd = body.enabled === true;
    return writeJson(res, 200, { enabled: state.dnd }, req);
  }
  if (m === 'GET' && p === '/api/v1/intake/status') {
    return writeJson(res, 200, state.dataset.intake_status || {}, req);
  }
  if (m === 'GET' && p === '/api/v1/eval/runs') {
    return writeJson(res, 200, { runs: [] }, req);
  }

  // --- bus/call (best-effort generic RPC) ---
  if (m === 'POST' && p === '/api/v1/bus/call') {
    const body = await readBody(req);
    return writeJson(res, 200, { result: { ok: true, method: body.method || '', params: body.params || {} } }, req);
  }
  // --- pending change resolutions ---
  if ((mm = p.match(/^\/api\/v1\/pending-changes\/([^/]+)\/(accept|reject)$/)) && m === 'POST') {
    return writeJson(res, 200, { status: mm[2] === 'accept' ? 'applied' : 'rejected' }, req);
  }

  // --- chat submit (ack + scripted terminal reply over WS) ---
  if (m === 'POST' && p === '/api/v1/chat/submit') {
    const body = await readBody(req);
    const message = typeof body.message === 'string' ? body.message.trim() : '';
    if (!message) {
      return writeJson(
        res,
        200,
        { turn_id: '', conversation_id: body.conversation_id || '', session_id: body.session_id || '', accepted: false, note: 'message is required' },
        req
      );
    }
    const sessionId = body.session_id || body.conversation_id || 'qa-chat-short';
    const conversationId = body.conversation_id || sessionId;
    const turnId = body.turn_id || `turn-qa-${state.nextTurnSeq++}`;
    const now = new Date().toISOString();
    const userMsg = {
      id: state.nextMessageId++,
      session_id: sessionId,
      role: 'user',
      content: message,
      timestamp: now,
    };
    const all = messagesFor(sessionId);
    all.push(userMsg);
    const s = sessionFor(sessionId);
    if (s) {
      s.message_count = all.length;
      s.last_activity = now;
    }
    const reply = `mock reply to: ${message}`;
    const replyMsgId = state.nextMessageId++;
    setTimeout(() => {
      const replyAt = new Date().toISOString();
      all.push({
        id: replyMsgId,
        session_id: sessionId,
        role: 'assistant',
        content: reply,
        timestamp: replyAt,
      });
      wsBroadcast({
        type: 'agent_progress',
        data: {
          turn_id: turnId,
          conversation_id: conversationId,
          session_id: sessionId,
          status: 'completed',
          reply,
          error: '',
          duration_ms: 180,
          handler_case: 'echo',
          task_id: '',
          intent_type: 'chat',
          agent_id: 'qa-agent',
          classified_by: 'mock',
          model: 'qa-model-1',
          source_topic: 'turn.terminal',
          timestamp: replyAt,
        },
      });
    }, 220);
    return writeJson(
      res,
      200,
      {
        turn_id: turnId,
        conversation_id: conversationId,
        session_id: sessionId,
        accepted: true,
        note: 'accepted; result arrives via turn.terminal',
      },
      req
    );
  }

  // --- catch-all ---
  if (m === 'GET') {
    return writeJson(res, 200, {}, req);
  }
  return writeJson(res, 200, { ok: true }, req);
}

// ---------------------------------------------------------------------------
// TLS cert (self-signed) + server start
// ---------------------------------------------------------------------------
function ensureCert() {
  fs.mkdirSync(CERT_DIR, { recursive: true });
  const keyPath = path.join(CERT_DIR, 'key.pem');
  const certPath = path.join(CERT_DIR, 'cert.pem');
  if (!fs.existsSync(keyPath) || !fs.existsSync(certPath)) {
    execFileSync('openssl', [
      'req',
      '-x509',
      '-newkey',
      'rsa:2048',
      '-nodes',
      '-keyout',
      keyPath,
      '-out',
      certPath,
      '-days',
      '30',
      '-subj',
      '/CN=localhost',
      '-addext',
      'subjectAltName=DNS:localhost,IP:127.0.0.1',
    ], { stdio: 'ignore' });
  }
  return { key: fs.readFileSync(keyPath), cert: fs.readFileSync(certPath), certPath };
}

const { key, cert, certPath } = ensureCert();
const server = https.createServer({ key, cert }, (req, res) => {
  route(req, res).catch((e) => {
    console.error('route error', e);
    try {
      writeJson(res, 500, { error: String(e) }, req);
    } catch (_) {}
  });
});
server.on('upgrade', (req, socket) => {
  try {
    handleWsUpgrade(req, socket);
  } catch (_) {
    socket.destroy();
  }
});
server.listen(PORT, HOST, () => {
  console.log(`meept QA mock daemon listening on https://${HOST}:${PORT}`);
  console.log(`dataset: ${DATASET_PATH}`);
  console.log(`tls cert: ${certPath}`);
});
