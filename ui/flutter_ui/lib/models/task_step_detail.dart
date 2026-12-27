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

/// A rich task step: the legacy TaskStep fields plus the introspection
/// surface the 302 drawer pane renders (sequence, agent, review verdict,
/// evidence rows, claims, token usage).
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

  /// Wire `completed_at` — paired with [createdAt] the inspector can show a
  /// step duration. Null on every non-terminal step.
  final DateTime? completedAt;

  /// Wall-clock execution duration, when both timestamps are present.
  Duration? get duration {
    final start = createdAt;
    final end = completedAt;
    if (start == null || end == null) return null;
    final d = end.difference(start);
    return d.isNegative ? null : d;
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
      description: json['description']?.toString() ?? '',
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
    );
  }
}
