/// Session steer model (session-citizens decision b, 2026-12-28).
///
/// Three actions: observe (always), control (pause / resume / hang up),
/// interject (explicit, never default). Read-only by default for voice and
/// agent origins; employee standing chat and human origins stay steerable.
library;

import '../models/api_models.dart' show Session;

/// Origins whose sessions are read-only by default (no human steering).
const Set<String> kReadOnlySessionOrigins = {'voice', 'agent'};

/// Whether a session with [origin] is read-only for the composer by default.
bool isReadOnlySessionOrigin(String origin) =>
    kReadOnlySessionOrigins.contains(origin.trim().toLowerCase());

/// Whether [session] is read-only by default.
bool isReadOnlySession(Session? session) =>
    session != null && isReadOnlySessionOrigin(session.origin);

/// Origin chip text for a session row / header: '' for human origins and the
/// legacy unstamped bucket, else the origin word itself (`voice`, `employee`,
/// `agent`, `mcp`, `telegram`, `daemon`).
String sessionOriginChip(Session s) {
  final origin = s.origin.trim().toLowerCase();
  if (origin.isEmpty) return '';
  if (origin == 'tui' || origin == 'cli' || origin == 'gui') return '';
  return origin;
}

/// Owner employee/agent id of a session: the explicit `employee_id`, else the
/// standing employee session id shape `emp-sess-<id>`, else the first calling
/// agent id for agent-origin sessions, else ''.
String sessionOwnerId(Session s) {
  if (s.employeeId.isNotEmpty) return s.employeeId;
  if (s.id.startsWith('emp-sess-')) {
    return s.id.substring('emp-sess-'.length);
  }
  if (s.origin == 'agent' && s.agents.isNotEmpty) return s.agents.first;
  return '';
}

/// Status dot for a session row: running when the run tracker says so, error
/// on error, otherwise quiet.
enum SessionRowDot { ok, running, error }

/// Typed status the row renders, derived from the tracker map.
SessionRowDot sessionRowDot(String sessionId, Map<String, dynamic> runStates) {
  switch (runStates[sessionId]) {
    case 'running':
      return SessionRowDot.running;
    case 'error':
      return SessionRowDot.error;
    default:
      return SessionRowDot.ok;
  }
}
