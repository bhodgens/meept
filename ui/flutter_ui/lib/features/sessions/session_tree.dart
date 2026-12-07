import 'package:meept_ui/models/api_models.dart';

/// Bucket name assigned to sessions that are not bound to any project.
///
/// Mirrors the Go TUI's C4 constant so the bucket names match on both surfaces.
const String unboundBucket = 'unbound';

/// Bucket name for sessions with no employee binding (employee group mode)
/// or with no agent-attributed messages (agent group mode). C4 parity with
/// the TUI: 'unassigned' on the new axes, 'unbound' stays project-only.
const String unassignedBucket = 'unassigned';

/// Default per-bucket row cap before a show-more tile appears (C4).
const int bucketRowCap = 20;

/// How many extra rows one show-more press reveals (C4).
const int bucketShowMoreStep = 20;

/// Group-mode axes exposed by the sessions view controls (C4).
const List<String> groupModes = ['project', 'employee', 'agent'];

/// Namespace prefix for collapse/UI keys, per group mode. Collapse keys
/// are `prefix + bucket` so a project id can never collide with an
/// employee id or agent id across group modes ('proj:' / 'emp:' / 'ag:').
String bucketKeyPrefix(String groupMode) {
  switch (groupMode) {
    case 'employee':
      return 'emp:';
    case 'agent':
      return 'ag:';
    default:
      return 'proj:';
  }
}

/// Namespaced collapse key for [bucket] under [groupMode].
String collapseKey(String groupMode, String bucket) =>
    bucketKeyPrefix(groupMode) + bucket;

/// C4 grouping helper (shared algorithm, implemented twice).
///
/// ```
/// bucketFor(session, project)  = session.projectId if non-empty,
///                                else session.projectPath if non-empty,
///                                else "unbound"
/// bucketFor(session, employee) = session.employeeId if non-empty
///                                else "unassigned"
/// bucketFor(session, agent)    = first agents entry else "unassigned"
///                                (multi-agent sessions repeat under EVERY
///                                agent — see groupSessionsByBucket)
/// ```
///
/// Go counterpart: `internal/tui/models/sessions_tree.go`.
/// Dart counterpart: this file. Bucket NAMES must match across surfaces.
String bucketFor(Session session, {String groupMode = 'project'}) {
  if (groupMode == 'employee') {
    final employeeId = session.employeeId;
    return employeeId.isEmpty ? unassignedBucket : employeeId;
  }
  if (groupMode == 'agent') {
    // Single-bucket projection; agent mode groups via the repeat rule
    // below. Empty agents lands in 'unassigned'.
    return session.agents.isEmpty ? unassignedBucket : session.agents.first;
  }

  final projectId = session.projectId;
  if (projectId != null && projectId.isNotEmpty) return projectId;

  final projectPath = session.projectPath;
  if (projectPath != null && projectPath.isNotEmpty) return projectPath;

  return unboundBucket;
}

/// Group [sessions] into ordered C4 buckets for [groupMode].
///
/// Insertion order is preserved both for buckets (first session seen wins)
/// and for the sessions inside each bucket. In agent mode a session with
/// N agents appears under EVERY agent bucket (agents order preserved);
/// sessions with no agents land in 'unassigned'.
Map<String, List<Session>> groupSessionsByBucket(
  List<Session> sessions, {
  String groupMode = 'project',
}) {
  final groups = <String, List<Session>>{};
  for (final session in sessions) {
    if (groupMode == 'agent') {
      final keys = session.agents.isEmpty
          ? const [unassignedBucket]
          : session.agents;
      for (final key in keys) {
        groups.putIfAbsent(key, () => <Session>[]).add(session);
      }
      continue;
    }
    groups
        .putIfAbsent(
          bucketFor(session, groupMode: groupMode),
          () => <Session>[],
        )
        .add(session);
  }
  return groups;
}

/// Rows of a bucket visible for a given show-more count: the first
/// [shown] (default the [bucketRowCap] slice), clamped to the bucket size.
int visibleBucketCount(int total, int shown) {
  final cap = shown < bucketRowCap ? bucketRowCap : shown;
  return cap < total ? cap : total;
}
