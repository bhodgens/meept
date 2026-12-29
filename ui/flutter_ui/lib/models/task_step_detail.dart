// ===== Task evidence / step detail models (302-tree-outline drawer pane) =====
//
// The daemon's task documents carry far richer step JSON
// (internal/task/step.go: sequence, agent_id, review_verdict, evidence,
// claims, token_usage) than the legacy TaskStep freezed model in
// api_models.dart (id/taskId/description/status/output/createdAt only).
// These lightweight hand-rolled decoders mirror the wire shape without
// touching the generated model classes: they are additive (absent keys
// decode to defaults/empty) so legacy rows parse unchanged.

import 'package:flutter/foundation.dart';

/// One evidence row (pkg/models/evidence.go:42):
/// `{type, subject, value, timestamp, source}`.
@immutable
class StepEvidence {
  const StepEvidence({
    required this.type,
    required this.subject,
    required this.value,
    required this.timestamp,
    required this.source,
  });

  /// Evidence type (`file_exists`, `file_hash`, `process_exit`, …).
  final String type;

  /// The path/URL/query/command that was validated.
  final String subject;

  /// The evidence value (hash, exit code, output excerpt).
  final String value;

  /// RFC3339 timestamp of collection (raw string; never re-parsed).
  final String timestamp;

  /// The tool name that produced this evidence.
  final String source;

  static StepEvidence fromJson(Map<String, dynamic> json) => StepEvidence(
    type: json['type']?.toString() ?? '',
    subject: json['subject']?.toString() ?? '',
    value: json['value']?.toString() ?? '',
    timestamp: json['timestamp']?.toString() ?? '',
    source: json['source']?.toString() ?? '',
  );
}

/// One per-step tool-call ledger row (IC1 frozen wire shape):
/// `{tool, args_summary, result_size, duration_ms, error, timestamp}`.
/// `error` is omitted when empty; absent keys decode to defaults so legacy
/// rows parse unchanged.
@immutable
class StepToolCall {
  const StepToolCall({
    required this.tool,
    required this.argsSummary,
    this.resultSize = 0,
    this.durationMs = 0,
    this.error = '',
    this.timestamp = '',
  });

  final String tool;
  final String argsSummary;
  final int resultSize;
  final int durationMs;

  /// Non-empty when the tool call failed; renders in the palette error role.
  final String error;
  final String timestamp;

  bool get hasError => error.isNotEmpty;

  static StepToolCall fromJson(Map<String, dynamic> json) => StepToolCall(
    tool: json['tool']?.toString() ?? '',
    argsSummary: json['args_summary']?.toString() ?? '',
    resultSize: (json['result_size'] as num?)?.toInt() ?? 0,
    durationMs: (json['duration_ms'] as num?)?.toInt() ?? 0,
    error: json['error']?.toString() ?? '',
    timestamp: json['timestamp']?.toString() ?? '',
  );
}

/// A rich task step: the legacy TaskStep fields plus the introspection
/// surface the 302 drawer pane renders (sequence, agent, review verdict,
/// evidence rows, claims, token usage, phase, started_at, tool-call ledger).
@immutable
class TaskStepDetail {
  const TaskStepDetail({
    required this.id,
    required this.taskId,
    required this.description,
    required this.status,
    required this.sequence,
    this.output,
    this.agentId,
    this.reviewVerdict,
    this.reviewReason,
    this.dependsOn = const [],
    this.evidence = const [],
    this.claims = const [],
    this.tokenUsage = 0,
    this.createdAt,
    this.completedAt,
    this.conversationId,
    this.sessionId,
    this.phase,
    this.startedAt,
    this.toolCalls = const [],
  });

  final String id;
  final String taskId;
  final String description;

  /// Wire `state` (`pending|ready|scheduled|running|reviewing|approved|
  /// rejected|completed|failed|skipped|needs_info`).
  final String status;
  final int sequence;
  final String? output;
  final String? agentId;

  /// `approved | rejected | needs_info`; empty when never reviewed.
  final String? reviewVerdict;
  final String? reviewReason;
  final List<String> dependsOn;
  final List<StepEvidence> evidence;
  final List<String> claims;
  final int tokenUsage;
  final DateTime? createdAt;

  /// Wire `completed_at` — the terminal stamp. Null on every non-terminal
  /// step (a running step's live duration comes from [startedAt]).
  final DateTime? completedAt;

  /// Wire `conversation_id` (IC1) — empty/absent for legacy rows.
  final String? conversationId;

  /// Wire `session_id` (session-fidelity C-E2 step provenance) — the
  /// session that owns/launched the step; null/absent on legacy rows.
  final String? sessionId;

  /// Wire `phase` (IC2) — the plan phase that owns this step; null/absent on
  /// legacy rows so the tree falls back to its plain plan > task layout.
  final String? phase;

  /// Wire `started_at` (IC3, RFC3339) — stamped when the step enters
  /// running; null on pending steps and legacy rows.
  final DateTime? startedAt;

  /// Wire `tool_calls` (IC1) — the persisted per-step ledger when the steps
  /// payload carries it; the detail pane fetches the dedicated route.
  final List<StepToolCall> toolCalls;

  /// Whether this step is in an active execution state (live duration).
  ///
  /// The daemon stamps `started_at` when a step is dispatched
  /// (`StepScheduled`), so an executing step is briefly `scheduled` with a
  /// start stamp. That counts as active; a `scheduled` step without a
  /// `started_at` (not yet dispatched) stays inactive like pending.
  bool get isRunning {
    final s = status.toLowerCase();
    if (s == 'running' || s == 'executing' || s == 'testing') return true;
    if (s == 'scheduled') return startedAt != null;
    return false;
  }

  /// Wall-clock execution duration for terminal steps:
  /// `completed_at - started_at` (IC3), falling back to `created_at` for
  /// legacy rows that predate started_at. Null for non-terminal steps and
  /// when either timestamp is absent.
  Duration? get duration {
    final start = startedAt ?? createdAt;
    final end = completedAt;
    if (start == null || end == null) return null;
    final d = end.difference(start);
    return d.isNegative ? null : d;
  }

  /// Live elapsed duration for a running step: `now - started_at`. Null when
  /// the step is not running, already completed, or predates started_at.
  Duration? liveDurationAt(DateTime now) {
    if (!isRunning || completedAt != null) return null;
    final start = startedAt;
    if (start == null) return null;
    final d = now.toUtc().difference(start.toUtc());
    return d.isNegative ? Duration.zero : d;
  }

  static TaskStepDetail fromJson(Map<String, dynamic> json) {
    DateTime? parseDate(Object? raw) {
      if (raw is! String || raw.isEmpty) return null;
      return DateTime.tryParse(raw)?.toUtc();
    }

    String? str(Object? raw) {
      if (raw == null) return null;
      final s = raw.toString();
      return s.isEmpty ? null : s;
    }

    return TaskStepDetail(
      id: json['id']?.toString() ?? '',
      taskId: json['task_id']?.toString() ?? '',
      // The daemon's step wire uses `description`; the mock-daemon dataset
      // (and older tooling) ship the same text under `name`, so accept both.
      description:
          json['description']?.toString() ?? json['name']?.toString() ?? '',
      status:
          json['state']?.toString() ?? json['status']?.toString() ?? 'pending',
      sequence: (json['sequence'] as num?)?.toInt() ?? 0,
      output: str(json['result']),
      agentId: str(json['agent_id']),
      reviewVerdict: str(json['review_verdict']),
      reviewReason: str(json['review_reason']),
      dependsOn: [
        for (final d in (json['depends_on'] as List? ?? const []))
          if (d != null) d.toString(),
      ],
      evidence: [
        for (final e in (json['evidence'] as List? ?? const []))
          if (e is Map) StepEvidence.fromJson(Map<String, dynamic>.from(e)),
      ],
      claims: [
        for (final c in (json['claims'] as List? ?? const []))
          if (c != null) c.toString(),
      ],
      tokenUsage: (json['token_usage'] as num?)?.toInt() ?? 0,
      createdAt: parseDate(json['created_at']),
      completedAt: parseDate(json['completed_at']),
      conversationId: str(json['conversation_id']),
      sessionId: str(json['session_id']),
      phase: str(json['phase']),
      startedAt: parseDate(json['started_at']),
      toolCalls: [
        for (final c in (json['tool_calls'] as List? ?? const []))
          if (c is Map) StepToolCall.fromJson(Map<String, dynamic>.from(c)),
      ],
    );
  }
}
