import 'package:freezed_annotation/freezed_annotation.dart';

part 'api_models.freezed.dart';
part 'api_models.g.dart';

// ===== UI-Only Panel Models =====

/// Memory search result model matching backend MemoryResult structure.
class MemoryResultModel {
  final String id;
  final String content;
  final String type;
  final String category;
  final double relevanceScore;
  final String source;
  final DateTime createdAt;
  final String? sessionId;
  final String? taskId;

  MemoryResultModel({
    required this.id,
    required this.content,
    required this.type,
    required this.category,
    required this.relevanceScore,
    required this.source,
    required this.createdAt,
    this.sessionId,
    this.taskId,
  });

  factory MemoryResultModel.fromJson(Map<String, dynamic> json) {
    final memory = json['memory'] as Map<String, dynamic>? ?? {};
    return MemoryResultModel(
      id: memory['id'] as String? ?? '',
      content: memory['content'] as String? ?? '',
      type: memory['type'] as String? ?? '',
      category: memory['category'] as String? ?? '',
      relevanceScore: (json['relevance_score'] as num?)?.toDouble() ?? 0.0,
      source: json['source'] as String? ?? '',
      createdAt: memory['created_at'] != null
          ? DateTime.parse(memory['created_at'] as String)
          : DateTime.now(),
      sessionId: memory['session_id'] as String?,
      taskId: memory['task_id'] as String?,
    );
  }
}

/// Terminal command history entry.
class CommandEntry {
  final String id;
  final String command;
  final String output;
  final String stderr;
  final int exitCode;
  final DateTime timestamp;
  final String workingDir;
  final bool success;

  CommandEntry({
    required this.id,
    required this.command,
    required this.output,
    required this.stderr,
    required this.exitCode,
    required this.timestamp,
    required this.workingDir,
    required this.success,
  });

  factory CommandEntry.fromJson(Map<String, dynamic> json) {
    return CommandEntry(
      id: json['id'] as String? ?? '',
      command: json['command'] as String? ?? '',
      output: json['output'] as String? ?? '',
      stderr: json['stderr'] as String? ?? '',
      exitCode: json['exit_code'] as int? ?? 0,
      timestamp: DateTime.parse(
        json['timestamp'] as String? ?? DateTime.now().toIso8601String(),
      ),
      workingDir: json['working_dir'] as String? ?? '',
      success: json['success'] as bool? ?? true,
    );
  }
}

/// Calendar event model (Google Calendar format).
class CalendarEvent {
  final String id;
  final String summary;
  final String? description;
  final String? location;
  final DateTime start;
  final DateTime end;

  CalendarEvent({
    required this.id,
    required this.summary,
    this.description,
    this.location,
    required this.start,
    required this.end,
  });

  factory CalendarEvent.fromJson(Map<String, dynamic> json) {
    final startVal = json['start'] ?? {};
    final endVal = json['end'] ?? {};
    return CalendarEvent(
      id: json['id'] as String? ?? '',
      summary: json['summary'] as String? ?? '',
      description: json['description'] as String?,
      location: json['location'] as String?,
      start:
          DateTime.tryParse(
            (startVal['dateTime'] as String?) ??
                (startVal['date'] as String?) ??
                '',
          ) ??
          DateTime.now(),
      end:
          DateTime.tryParse(
            (endVal['dateTime'] as String?) ??
                (endVal['date'] as String?) ??
                '',
          ) ??
          DateTime.now(),
    );
  }
}

// ===== Quota payload =====

/// Quota payload attached to an agent_progress event (agent.quota_wait bus).
///
/// Fields come from internal/agent/quota_episode.go:QuotaEvent and
/// internal/agent/parked_turn.go:ParkTurnEvent.
class AgentQuotaPayload {
  /// Agent id (copied from the top-level agent_id).
  final String agentId;

  /// Transition target: "quota_wait", "blocked", or "running".
  final String to;

  /// Park lifecycle reason (I-M8): "quota_wait" | "throttle_wait" |
  /// "throttle_resumed" | "throttle_give_up"; null when the backend sent
  /// none (legacy events). A give-up renders the give-up badge instead of
  /// a wait label.
  final String? reason;

  /// Optional RFC3339 unblock time with the DAEMON's UTC offset embedded
  /// (producers Format(time.RFC3339)). Null when clearing.
  final String? unblockAt;

  /// Escalation tier label ("warn", "action_recommended", "blocked", "").
  final String? escalation;

  /// Fallback model name suggested by the backend.
  final String? fallbackModel;

  /// Parked-turn class (tree 03 leaf 04): "quota" | "throttle"; null when
  /// the backend sent none (legacy events, tier refreshes, clears).
  final String? waitClass;

  const AgentQuotaPayload({
    required this.agentId,
    required this.to,
    this.reason,
    this.unblockAt,
    this.escalation,
    this.fallbackModel,
    this.waitClass,
  });

  factory AgentQuotaPayload.fromJson(Map<String, dynamic> json) {
    // H10 (bughunt 2026-09-04): park events serialize the retry time as
    // "resume_at" (ParkTurnEvent.ResumeAt); quota-episode events use
    // "unblock_at" (QuotaEvent.UnblockAt). Read BOTH so the agents-tab
    // wait label renders for every parked-turn class.
    final unblockAt =
        (json['unblock_at'] as String?) ?? (json['resume_at'] as String?);
    return AgentQuotaPayload(
      agentId: json['agent_id'] as String? ?? '',
      to: json['to'] as String? ?? '',
      reason: json['reason'] as String?,
      unblockAt: unblockAt,
      escalation: json['escalation'] as String?,
      fallbackModel: json['fallback_model'] as String?,
      waitClass: json['class'] as String?,
    );
  }
}

// ===== Agent Progress Model =====

/// Represents a real-time agent progress event from the WebSocket stream.
///
/// Populated from the `{type: "agent_progress", data: {...}}` messages
/// sent by the backend's progress synthesizer.
class AgentProgress {
  final String agentId;
  final String message;
  final int tier; // VerbosityLevel: 0=Quiet, 1=Normal, 2=Verbose
  final String? sourceEvent;
  final DateTime timestamp;

  /// Progress stage from the daemon ("thinking", "executing", "streaming",
  /// "complete", …). Empty for legacy events without a stage field.
  final String stage;

  /// For stage=="streaming": the assistant text accumulated so far. The
  /// GUI renders this as a live preview until the final chat_message lands.
  final String? textSoFar;

  /// Quota state carried by this event (set when type=="agent_progress"
  /// arrives on the agent.quota_wait bus topic). Null means no quota data.
  final AgentQuotaPayload? quota;

  /// ACP harness attribution (acp-employees dim 3A). The ACP executor
  /// streams harness updates onto the `agent.progress` bus topic tagged
  /// `stage: "acp"` plus `acp_agent` (catalog harness id, e.g. "hermes")
  /// and `persona` (optional) — internal/agent/acp_executor.go
  /// publishACPUpdate. Empty [acpAgent] means this frame is not ACP and
  /// the indicator keeps the plain agent shape. The WS relay classifies
  /// raw `agent.progress` frames as `agent_progress` directly
  /// (transformBusEventToWS exact-match case, 2026-10-24), so these
  /// frames arrive on the progress subscription without a client-side
  /// event-type workaround.
  final String acpAgent;
  final String persona;

  /// True when this frame carries ACP harness attribution.
  bool get isAcp => acpAgent.isNotEmpty;

  /// Attribution label for the chat progress indicator, mirroring the
  /// TUI's `acpAttribution` (internal/tui/models/chat.go): "<agent>[/<persona>]
  /// · acp <harness>", lowercase per the repo UI-text rule. Falls back to
  /// the plain agent id when no harness id is present.
  String get displayLabel {
    final agent = agentId.toLowerCase();
    if (acpAgent.isEmpty || agent.isEmpty) return agent;
    final p = persona.toLowerCase();
    final actor = p.isNotEmpty ? '$agent/$p' : agent;
    return '$actor · acp ${acpAgent.toLowerCase()}';
  }

  AgentProgress({
    required this.agentId,
    required this.message,
    required this.tier,
    this.sourceEvent,
    required this.timestamp,
    this.stage = '',
    this.textSoFar,
    this.quota,
    this.acpAgent = '',
    this.persona = '',
  });

  factory AgentProgress.fromJson(Map<String, dynamic> json) {
    // The server sends a flat {type, session_id, agent_id, message, tier, ...}
    // message directly (not wrapped in a "data" envelope).
    final data = json['data'] as Map<String, dynamic>?;

    // Coerce tier defensively: some backends send it as a string ("1") which
    // would throw on `as num`. Fall back to 1 (Normal) on parse failure.
    int coerceTier(dynamic v) {
      if (v is num) return v.toInt();
      if (v is String) return int.tryParse(v) ?? 1;
      return 1;
    }

    return AgentProgress(
      agentId: (data?['agent_id'] ?? json['agent_id'] ?? '') as String,
      message:
          (data?['message'] ??
                  json['message'] ??
                  // acp frames (agent.progress stage=acp) carry their update
                  // text under "detail", not "message".
                  data?['detail'] ??
                  json['detail'] ??
                  '')
              as String,
      tier: coerceTier(data?['tier'] ?? json['tier'] ?? 1),
      sourceEvent: (data?['source_event'] ?? json['source_event']) as String?,
      stage: (data?['stage'] ?? json['stage'] ?? '') as String,
      acpAgent: (data?['acp_agent'] ?? json['acp_agent'] ?? '') as String,
      persona: (data?['persona'] ?? json['persona'] ?? '') as String,
      textSoFar: json['text_so_far'] as String?,
      quota: json['to'] != null ? AgentQuotaPayload.fromJson(json) : null,
      timestamp:
          DateTime.tryParse(
            data?['timestamp'] as String? ??
                json['timestamp'] as String? ??
                DateTime.now().toIso8601String(),
          ) ??
          DateTime.now(),
    );
  }
}

// ===== Chat Models =====

// ===== Multimodal Content Part Models =====

/// One block of a multimodal message. Either text or imageUrl is non-null.
///
/// Hand-rolled (not freezed) to avoid forcing a build_runner run for every
/// edit and to keep the JSON shape under our direct control.
class ChatMessagePart {
  final String type; // 'text' | 'image_url'
  final String? text;
  final ImageRefData? imageUrl;

  const ChatMessagePart({required this.type, this.text, this.imageUrl});

  ChatMessagePart.text(String t) : type = 'text', text = t, imageUrl = null;

  ChatMessagePart.image(ImageRefData r)
    : type = 'image_url',
      text = null,
      imageUrl = r;

  Map<String, dynamic> toJson() {
    final json = <String, dynamic>{'type': type};
    if (type == 'text' && text != null) {
      json['text'] = text;
    } else if (type == 'image_url' && imageUrl != null) {
      json['image_url'] = imageUrl!.toJson();
    }
    return json;
  }

  factory ChatMessagePart.fromJson(Map<String, dynamic> json) {
    final type = json['type'] as String? ?? 'text';
    if (type == 'text') {
      return ChatMessagePart(type: type, text: json['text'] as String?);
    }
    final imgJson = json['image_url'] as Map<String, dynamic>?;
    return ChatMessagePart(
      type: type,
      imageUrl: imgJson != null ? ImageRefData.fromJson(imgJson) : null,
    );
  }
}

/// Image reference with optional cached description.
class ImageRefData {
  final String url;
  final String? description;
  final String? mimeType;
  final int? width;
  final int? height;

  const ImageRefData({
    required this.url,
    this.description,
    this.mimeType,
    this.width,
    this.height,
  });

  Map<String, dynamic> toJson() {
    final json = <String, dynamic>{'url': url};
    if (description != null) json['description'] = description;
    if (mimeType != null) json['mime_type'] = mimeType;
    if (width != null) json['width'] = width;
    if (height != null) json['height'] = height;
    return json;
  }

  factory ImageRefData.fromJson(Map<String, dynamic> json) {
    return ImageRefData(
      url: json['url'] as String? ?? '',
      description: json['description'] as String?,
      mimeType: json['mime_type'] as String?,
      width: (json['width'] as num?)?.toInt(),
      height: (json['height'] as num?)?.toInt(),
    );
  }
}

/// UI-side representation of an uploaded attachment awaiting send.
class Attachment {
  final String uploadId;
  final String filename;
  final String mimeType;
  final int sizeBytes;

  const Attachment({
    required this.uploadId,
    required this.filename,
    required this.mimeType,
    required this.sizeBytes,
  });
}

/// C4 persisted tool-call row (frozen wire shape: id, name, args_summary,
/// result_summary, at). Structured objects, never stringified -- the
/// 05-navigation trace-expand gate pins the row keys through
/// ChatMessage.toJson()['tool_calls'].
class ToolCallRecord {
  final String id;
  final String name;
  final String argsSummary;
  final String resultSummary;
  final String at;

  const ToolCallRecord({
    this.id = '',
    required this.name,
    this.argsSummary = '',
    this.resultSummary = '',
    this.at = '',
  });

  factory ToolCallRecord.fromJson(Map<String, dynamic> json) {
    return ToolCallRecord(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      argsSummary: json['args_summary'] as String? ?? '',
      resultSummary: json['result_summary'] as String? ?? '',
      at: json['at'] as String? ?? '',
    );
  }

  /// Legacy wire entries arrived as bare name strings; keep them
  /// parseable (name-only row) so history never drops a call.
  factory ToolCallRecord.fromLegacy(dynamic v) {
    if (v is Map) {
      return ToolCallRecord.fromJson(Map<String, dynamic>.from(v));
    }
    return ToolCallRecord(name: v.toString());
  }

  Map<String, dynamic> toJson() => {
    'id': id,
    'name': name,
    'args_summary': argsSummary,
    'result_summary': resultSummary,
    'at': at,
  };
}

/// C4 tool_calls list codec: rows serialize as plain structured maps
/// ({id,name,args_summary,result_summary,at}) and accept both the C4
/// object shape and legacy bare-name strings on the way in.
List<ToolCallRecord>? _toolCallsFromJson(List<dynamic>? rows) =>
    rows?.map(ToolCallRecord.fromLegacy).toList(growable: false);

List<Map<String, dynamic>>? _toolCallsToJson(List<ToolCallRecord>? rows) =>
    rows?.map((c) => c.toJson()).toList(growable: false);

@freezed
abstract class ChatMessage with _$ChatMessage {
  const ChatMessage._();

  /// Role for a client-side transcript notice — a control event (e.g. a
  /// cancelled turn), not a chat turn. Rendered in the muted notice style by
  /// [ChatMessageBubble] and never sent to the model.
  static const String noticeRole = 'notice';

  const factory ChatMessage({
    required String id,
    required String role,
    required String content,
    required DateTime timestamp,
    @JsonKey(name: 'session_id') String? sessionId,
    @JsonKey(
      name: 'tool_calls',
      fromJson: _toolCallsFromJson,
      toJson: _toolCallsToJson,
    )
    List<ToolCallRecord>? toolCalls,
    @Default([]) List<ChatMessagePart> parts,
    // C1 dedupe identity (04-clutter/02, gate T7): the turn/task a reply
    // belongs to, so the GUI keys render-once on (turn_id, task_id)
    // instead of last-bubble content. Defaults to '' and are ALWAYS
    // emitted by toJson (round-trip survives the identity).
    @JsonKey(name: 'turn_id') @Default('') String turnId,
    @JsonKey(name: 'task_id') @Default('') String taskId,
    // C1 correlation fields (05-navigation T3, gate chat_correlation):
    // the terminal's dispatch evidence rides the reply bubble so the
    // mode chip + trace/route affordances have a key to hang on.
    // Defaults to '' and are ALWAYS emitted by toJson.
    @JsonKey(name: 'intent_type') @Default('') String intentType,
    @JsonKey(name: 'handler_case') @Default('') String handlerCase,
    @JsonKey(name: 'classified_by') @Default('') String classifiedBy,
    // 06-planning gate T4 (F13c): the typed mode signal the mode chip
    // renders (plan / quick_plan / direct / recall). '' when absent.
    @JsonKey(name: 'suggested_mode') @Default('') String suggestedMode,
  }) = _ChatMessage;

  factory ChatMessage.fromJson(Map<String, dynamic> json) =>
      _$ChatMessageFromJson(json);

  /// Dedupe identity key (C1): the (turn_id, task_id) pair this message
  /// carries, or null when it carries no turn identity at all (older
  /// wire frames -- the notifier then falls back to content pairing).
  String? get dedupeKey {
    if (turnId.isEmpty && taskId.isEmpty) return null;
    return 'turn:$turnId|task:$taskId';
  }

  /// Parse from a backend session.Message (int64 ID, RFC3339 timestamp).
  factory ChatMessage.fromBackendMessage(Map<String, dynamic> json) {
    // Normalise the timestamp field so the generated fromJson can handle it.
    final ts = json['timestamp'];
    String isoTimestamp;
    if (ts is String) {
      isoTimestamp = ts;
    } else if (ts is num) {
      isoTimestamp = DateTime.fromMillisecondsSinceEpoch(ts.toInt())
          .toIso8601String();
    } else {
      isoTimestamp = DateTime.now().toIso8601String();
    }

    // Build a normalised map that matches the freezed JSON schema.
    return ChatMessage.fromJson({
      'id': _toStringId(json['id']),
      'role': json['role'] as String? ?? 'assistant',
      'content': json['content'] as String? ?? '',
      'timestamp': isoTimestamp,
      'session_id': json['session_id'] as String?,
      // C4: persisted tool calls stay structured rows
      // {id,name,args_summary,result_summary,at}; legacy name-string
      // entries are upgraded to name-only rows instead of being dropped.
      'tool_calls': json['tool_calls'],
      'parts':
          (json['parts'] as List?)
              ?.map((p) => ChatMessagePart.fromJson(p as Map<String, dynamic>))
              .map((p) => p.toJson())
              .toList() ??
          const [],
      // Defensive identity read (04-clutter/02): the wire fields land
      // with 05-navigation/01; absent until then = '' = content pairing.
      'turn_id': json['turn_id'] as String? ?? '',
      'task_id': json['task_id'] as String? ?? '',
      // C1 correlation fields ride the persisted message so restored
      // transcripts keep their mode chip / trace / route affordances.
      'intent_type': json['intent_type'] as String? ?? '',
      'handler_case': json['handler_case'] as String? ?? '',
      'classified_by': json['classified_by'] as String? ?? '',
      'suggested_mode': json['suggested_mode'] as String? ?? '',
    });
  }

  static String _toStringId(dynamic id) {
    if (id is String) return id;
    if (id is int) return id.toString();
    if (id is num) return id.toInt().toString();
    return id?.toString() ?? '';
  }
}

// ===== Session Designation Enums =====

/// Session designation status, mirroring Go `DesignationStatus`.
enum DesignationStatus {
  none('none'),
  waitingHuman('waiting_human'),
  humanResponded('human_responded'),
  botThinking('bot_thinking'),
  requiresApproval('requires_approval');

  final String value;
  const DesignationStatus(this.value);

  factory DesignationStatus.fromValue(String v) {
    return DesignationStatus.values.firstWhere(
      (e) => e.value == v,
      orElse: () => DesignationStatus.none,
    );
  }
}

/// Designation priority, mirroring the Go `priority` field.
enum SessionPriority { urgent, high, normal, low }

/// Map a raw string from the backend to a [SessionPriority].
SessionPriority _parsePriority(String v) {
  return switch (v) {
    'urgent' => SessionPriority.urgent,
    'high' => SessionPriority.high,
    'normal' => SessionPriority.normal,
    'low' => SessionPriority.low,
    _ => SessionPriority.normal,
  };
}

extension SessionPriorityX on SessionPriority {
  /// API parameter value for this priority level.
  String get apiValue => switch (this) {
    SessionPriority.urgent => 'urgent',
    SessionPriority.high => 'high',
    SessionPriority.normal => 'normal',
    SessionPriority.low => 'low',
  };
}

/// Priority ordering for sorting designated sessions.
/// Lower value = higher priority (should appear first).
int priorityOrder(SessionPriority p) {
  return switch (p) {
    SessionPriority.urgent => 0,
    SessionPriority.high => 1,
    SessionPriority.normal => 2,
    SessionPriority.low => 3,
  };
}

// Mirrors `internal/session/designation.go:SessionDesignation`.
/// Hand-rolled (not freezed) because freezed doesn't handle nested
/// polymorphic types well in the Flutter target.
class SessionDesignation {
  final DesignationStatus status;
  final String reason;
  final SessionPriority priority;
  final DateTime createdAt;
  final DateTime updatedAt;
  final DateTime? acknowledgedAt;

  const SessionDesignation({
    required this.status,
    required this.reason,
    required this.priority,
    required this.createdAt,
    required this.updatedAt,
    this.acknowledgedAt,
  });

  factory SessionDesignation.fromJson(Map<String, dynamic> json) {
    final statusRaw = json['status'] as String? ?? 'none';
    final priorityRaw = json['priority'] as String? ?? 'normal';
    return SessionDesignation(
      status: DesignationStatus.fromValue(statusRaw),
      reason: json['reason'] as String? ?? '',
      priority: _parsePriority(priorityRaw),
      createdAt:
          DateTime.tryParse(json['created_at'] as String? ?? '') ??
          DateTime.now(),
      updatedAt:
          DateTime.tryParse(json['updated_at'] as String? ?? '') ??
          DateTime.now(),
      acknowledgedAt: json['acknowledged_at'] != null
          ? DateTime.tryParse(json['acknowledged_at'] as String)
          : null,
    );
  }

  bool get isAcknowledged => acknowledgedAt != null;
  bool get hasReason => reason.isNotEmpty;
}

// ===== Session Models =====

/// Parse a `designation` object from JSON.
SessionDesignation? _parseDesignation(dynamic v) {
  if (v == null) return null;
  return SessionDesignation.fromJson(v as Map<String, dynamic>);
}

/// Serialize a [SessionDesignation] to a plain JSON map.
Map<String, dynamic>? _serializeDesignation(SessionDesignation? v) {
  if (v == null) return null;
  return {
    'status': v.status.value,
    'reason': v.reason,
    'priority': v.priority.apiValue,
    'created_at': v.createdAt.toIso8601String(),
    'updated_at': v.updatedAt.toIso8601String(),
    if (v.acknowledgedAt != null)
      'acknowledged_at': v.acknowledgedAt!.toIso8601String(),
  };
}

@freezed
abstract class DetectionContext with _$DetectionContext {
  const factory DetectionContext({
    @JsonKey(name: 'cwd') String? cwd,
    @JsonKey(name: 'detected_project_id') String? detectedProjectId,
    @JsonKey(name: 'cli_args') List<String>? cliArgs,
  }) = _DetectionContext;

  factory DetectionContext.fromJson(Map<String, dynamic> json) =>
      _$DetectionContextFromJson(json);
}

@freezed
abstract class Session with _$Session {
  const Session._();

  const factory Session({
    required String id,

    /// Backend field name is 'name'; stored as 'title' in the Dart model.
    @JsonKey(name: 'name') required String title,
    String? description,
    @JsonKey(name: 'conversation_id') String? conversationId,
    @JsonKey(name: 'created_at') required DateTime createdAt,
    @JsonKey(name: 'last_activity') DateTime? lastActivity,
    @JsonKey(name: 'attached_clients') List<String>? attachedClients,
    @JsonKey(
      name: 'designation',
      fromJson: _parseDesignation,
      toJson: _serializeDesignation,
    )
    SessionDesignation? designation,
    @Default(false) @JsonKey(name: 'archived') bool archived,
    @JsonKey(name: 'project_id') String? projectId,
    @JsonKey(name: 'project_path') String? projectPath,

    /// Creation origin stamped by the daemon (session-origin-views C1):
    /// 'tui' | 'cli' | 'gui' | 'voice' | 'employee' | 'agent' | 'mcp' |
    /// 'telegram' | 'daemon'; '' = legacy/unknown. Old daemons omit the
    /// key entirely — _normaliseSessionJson defaults it.
    @Default('') @JsonKey(name: 'origin') String origin,

    /// Backend field 'employee_id' ('' when the session is not bound to
    /// an employee). Drives the employee group-mode buckets (C4).
    @Default('') @JsonKey(name: 'employee_id') String employeeId,

    /// DISTINCT non-empty session_messages.agent_id values (C3). Empty
    /// when no agent authored messages yet. Drives the agent group-mode
    /// buckets (C4) — a session repeats under every agent.
    @Default(<String>[]) @JsonKey(name: 'agents') List<String> agents,
    @JsonKey(name: 'worktree_id') String? worktreeId,
    @JsonKey(name: 'worktree_path') String? worktreePath,
    @JsonKey(name: 'detection_context') DetectionContext? detectionContext,

    /// Backend field: leaf_message_id (*int64, omitted when null).
    /// Null means the session has no messages — i.e. it's empty.
    @JsonKey(name: 'leaf_message_id') int? leafMessageId,

    /// Lineage links (session-fidelity C-E1/C-E2): parent session id,
    /// link kind (fork|delegate|continuation), and parent message id.
    /// Absent on legacy daemons/root sessions -> defaults.
    @Default('') @JsonKey(name: 'parent_session_id') String parentSessionId,
    @Default('') @JsonKey(name: 'parent_kind') String parentKind,
    @Default(0) @JsonKey(name: 'parent_message_id') int parentMessageId,

    /// Backend field: total persisted message count (issue #283). The list
    /// endpoint carries it on EVERY row from one store call, so the session
    /// column renders `N msgs` without a per-row count request (the N+1 this
    /// replaced).
    ///
    /// NULLABLE ON PURPOSE: an older daemon omits the key entirely. Null then
    /// means "unknown", and the row HIDES the count instead of falling back
    /// to a per-session fetch. 0 is a real value and renders as `0 msgs`.
    @JsonKey(name: 'message_count') int? messageCount,
  }) = _Session;

  factory Session.fromJson(Map<String, dynamic> json) =>
      _$SessionFromJson(_normaliseSessionJson(json));

  /// Normalise backend JSON before freezed parsing.
  ///
  /// Display precedence (H5, TUI parity — internal/tui/models/sessions.go
  /// renders `Description` first and falls back to `Name` only when it is
  /// empty): a non-empty description WINS over the auto-generated name.
  /// `description` is the user/summary field — session rename PATCHes it
  /// (SessionNotifier.renameSession), and the summarizer/refresher write
  /// the human-readable summary there while `name` stays the single-word
  /// auto label. Preferring the name made every rename revert on reload.
  /// Sessions with no description keep the name; a missing/generic name
  /// with no description still lands on 'Untitled'.
  static Map<String, dynamic> _normaliseSessionJson(Map<String, dynamic> json) {
    final name =
        json['name'] as String? ?? json['title'] as String? ?? 'Untitled';
    final description = (json['description'] as String?)?.trim();

    final displayTitle = (description != null && description.isNotEmpty)
        ? description
        : (name.isEmpty ? 'Untitled' : name);

    // Defensive origin/agents coercion (session-origin-views C3): OLD
    // daemons omit both keys, and a key may arrive with an unexpected
    // runtime type — never let that throw in fromJson.
    final originRaw = json['origin'];
    final agentsRaw = json['agents'];
    return {
      ...json,
      'name': displayTitle,
      'origin': originRaw is String ? originRaw : '',
      'agents': agentsRaw is List
          ? agentsRaw
                .whereType<String>()
                .where((a) => a.isNotEmpty)
                .toList(growable: false)
          : const <String>[],
    };
  }
}

// ===== Task Models =====

@freezed
abstract class Task with _$Task {
  const Task._();

  const factory Task({
    required String id,

    /// Backend field name is 'name'; stored as 'title' in the Dart model.
    @JsonKey(name: 'name') required String title,
    required String description,

    /// Backend field name is 'state'; stored as 'status' in the Dart model.
    @JsonKey(name: 'state') required String status,
    @JsonKey(name: 'agent_id') String? agentId,
    @JsonKey(name: 'session_id') String? sessionId,
    @JsonKey(name: 'created_at') required DateTime createdAt,
    @JsonKey(name: 'updated_at') DateTime? updatedAt,
    @JsonKey(name: 'completed_at') DateTime? completedAt,
    Map<String, dynamic>? metadata,
    @JsonKey(name: 'total_jobs') int? totalJobs,
    @JsonKey(name: 'completed_jobs') int? completedJobs,
    @JsonKey(name: 'failed_jobs') int? failedJobs,
    List<TaskStep>? steps,
    // 302-tree-outline introspection fields (additive; absent keys decode
    // to defaults so legacy rows parse unchanged). Wire shape:
    // internal/task/task.go:49 (project_dir, goal_id, assigned_agent —
    // the last already normalised into agent_id above — token_usage)
    // and internal/plan/plan.go:65 (task_id, goal_id on the plan side).
    @JsonKey(name: 'project_dir') String? projectDir,
    @JsonKey(name: 'goal_id') String? goalId,
    @JsonKey(name: 'token_usage') int? tokenUsage,
    @JsonKey(name: 'linked_sessions') List<String>? linkedSessions,
    // Plan join fields (IC2, tasks-visualization-fidelity): GET /api/v1/tasks
    // rows carry plan_id and the denormalized plan_name resolved from
    // Plan.GoalID == Task.GoalID; both are additive and omitted on tasks with
    // no matching plan, so legacy rows decode to null. The drawer prefers
    // planName and falls back to the planProvider join (by goalId/plan.id).
    @JsonKey(name: 'plan_id') String? planId,
    @JsonKey(name: 'plan_name') String? planName,
    @JsonKey(name: 'started_at') DateTime? startedAt,
  }) = _Task;

  factory Task.fromJson(Map<String, dynamic> json) =>
      _$TaskFromJson(_normaliseTaskJson(json));

  /// True when this task belongs to the session identified by [sessionId] or
  /// [conversationId].
  ///
  /// The daemon's task rows carry the session link as `linked_sessions`
  /// (the `session_tasks` join, `internal/task/store.go`), and the wire has
  /// no `session_id` field (`internal/task/task.go` Task struct). Rows may
  /// hold either the session id (`session-...`) or the conversation id
  /// (`conv-...`) depending on the write path, so both are matched. The
  /// legacy `session_id` field is accepted too (older daemons, test
  /// fixtures).
  bool isLinkedToSession(String sessionId, {String? conversationId}) {
    bool match(String? v) =>
        v != null &&
        v.isNotEmpty &&
        (v == sessionId ||
            (conversationId != null &&
                conversationId.isNotEmpty &&
                v == conversationId));
    if (match(this.sessionId)) return true;
    final linked = linkedSessions;
    if (linked != null) {
      for (final l in linked) {
        if (match(l)) return true;
      }
    }
    return false;
  }

  /// Daemon `task.get` steps_error: the step listing failed while the task
  /// row itself loaded (G-04 wire field). Stashed into [metadata] during
  /// normalisation so the generated freezed constructor stays unchanged.
  String? get stepsError {
    final raw = metadata?['steps_error'];
    if (raw is String && raw.trim().isNotEmpty) return raw.trim();
    return null;
  }

  /// Normalise backend JSON before freezed parsing.
  static Map<String, dynamic> _normaliseTaskJson(Map<String, dynamic> json) {
    final rawMeta = json['metadata'];
    Map<String, dynamic>? meta;
    final stepsErr = json['steps_error'];
    if (stepsErr is String && stepsErr.trim().isNotEmpty) {
      meta = rawMeta is Map
          ? Map<String, dynamic>.from(rawMeta)
          : <String, dynamic>{};
      meta['steps_error'] = stepsErr;
    }
    return {
      ...json,
      'name': json['name'] as String? ?? json['title'] as String? ?? '',
      'state':
          json['state'] as String? ?? json['status'] as String? ?? 'pending',
      'agent_id':
          json['agent_id'] as String? ?? json['assigned_agent'] as String?,
      if (meta != null) 'metadata': meta,
    };
  }
}

@freezed
abstract class TaskStep with _$TaskStep {
  const factory TaskStep({
    required String id,
    @JsonKey(name: 'task_id') required String taskId,
    required String description,
    @JsonKey(name: 'state') required String status,
    @JsonKey(name: 'result') String? output,
    @JsonKey(name: 'created_at') DateTime? createdAt,
  }) = _TaskStep;

  factory TaskStep.fromJson(Map<String, dynamic> json) =>
      _$TaskStepFromJson(json);
}

// ===== Agent Models =====

/// One voice leg of an employee (plan voice-agent-visibility, contract C3).
/// Wire keys are snake_case from the C1 roster payload: `leg`, `tts_voice`.
/// `haru` is tri-state: ABSENT decodes to null (inherit), never false.
@freezed
abstract class VoiceLeg with _$VoiceLeg {
  const factory VoiceLeg({
    @Default('') String leg,
    @JsonKey(name: 'tts_voice') @Default('') String ttsVoice,
    bool? haru,
  }) = _VoiceLeg;

  factory VoiceLeg.fromJson(Map<String, dynamic> json) =>
      _$VoiceLegFromJson(json);
}

@freezed
abstract class Agent with _$Agent {
  const factory Agent({
    required String id,
    required String name,
    @Default('') String description,
    @Default(true) bool enabled,
    String? prompt,
    Map<String, dynamic>? frontmatter,
    // C1 roster fields (from agents.roster / RosterEntry) used for GUI
    // parity with the TUI agents panel: tier discriminator, live status,
    // role, active count and daily spend.
    @Default('') String type,
    @Default('') String status,
    @Default('') String role,
    @JsonKey(name: 'active_count') @Default(0) int activeCount,
    @JsonKey(name: 'daily_cost_cents') @Default(0) int dailyCostCents,
    // Additive M11 roster keys (bughunt 2026-11-19, internal/rpc/roster.go):
    // executor_agent + last_invocation ride bots AND employees; drift_score
    // + findings_count are employee-only; registry agents carry none. All
    // four are zero-omitted on the wire, so absent keys decode to the
    // defaults below (legacy config rows parse unchanged). last_invocation
    // uses omitzero daemon-side: ABSENT = never run = null (never a
    // '0001-01-01...' zero time). drift_score reads 0 until a production
    // writer lands — display it honestly, never invent data.
    @JsonKey(name: 'executor_agent') @Default('') String executorAgent,
    @JsonKey(name: 'drift_score') @Default(0.0) double driftScore,
    @JsonKey(name: 'findings_count') @Default(0) int findingsCount,
    @JsonKey(name: 'last_invocation') DateTime? lastInvocation,
    // C3 voice visibility (plan voice-agent-visibility): roster rows for
    // voice-bound employees carry their legs; absent key -> empty (R5).
    @JsonKey(name: 'voice_legs') @Default([]) List<VoiceLeg> voiceLegs,
  }) = _Agent;

  factory Agent.fromJson(Map<String, dynamic> json) => _$AgentFromJson(json);
}

// ===== Queue/Job Models =====

@freezed
abstract class Job with _$Job {
  const factory Job({
    required String id,
    required String type,

    /// Backend field name is 'state'; stored as 'status' in the Dart model.
    @JsonKey(name: 'state') required String status,
    @JsonKey(name: 'agent_id') String? agentId,
    Map<String, dynamic>? payload,
    @JsonKey(name: 'created_at') required DateTime createdAt,
    @JsonKey(name: 'completed_at') DateTime? completedAt,
    @JsonKey(name: 'retry_count') @Default(0) int retryCount,
    String? error,
  }) = _Job;

  factory Job.fromJson(Map<String, dynamic> json) =>
      _$JobFromJson(_normaliseJobJson(json));

  /// Normalise backend JSON before freezed parsing.
  static Map<String, dynamic> _normaliseJobJson(Map<String, dynamic> json) {
    return {
      ...json,
      'state':
          json['state'] as String? ?? json['status'] as String? ?? 'pending',
    };
  }
}

// ===== Skill/Tool Models =====

@freezed
abstract class Skill with _$Skill {
  const factory Skill({
    required String slug,
    required String name,
    required String description,
    @Default('') String category,
    @Default([]) List<String> capabilities,
    @Default([]) List<String> tags,
    @Default(true) bool enabled,
  }) = _Skill;

  factory Skill.fromJson(Map<String, dynamic> json) => _$SkillFromJson(json);
}

// ===== Metrics Models =====

@freezed
abstract class MetricsSnapshot with _$MetricsSnapshot {
  const factory MetricsSnapshot({
    required DateTime timestamp,
    @JsonKey(name: 'active_agents') @Default(0) int activeAgents,
    @JsonKey(name: 'requests_per_sec') @Default(0.0) double requestsPerSec,
    @JsonKey(name: 'token_usage_rate') @Default(0.0) double tokenUsageRate,
    @JsonKey(name: 'queue_depth') @Default(0) int queueDepth,
    @JsonKey(name: 'total_sessions') @Default(0) int totalSessions,
    @JsonKey(name: 'total_jobs') @Default(0) int totalJobs,
    @JsonKey(name: 'running_jobs') @Default(0) int runningJobs,
    @JsonKey(name: 'pending_jobs') @Default(0) int pendingJobs,
    @Default('') String version,
    Map<String, dynamic>? metadata,
  }) = _MetricsSnapshot;

  factory MetricsSnapshot.fromJson(Map<String, dynamic> json) =>
      _$MetricsSnapshotFromJson(_normaliseMetricsJson(json));

  /// Normalise backend JSON before freezed parsing.
  static Map<String, dynamic> _normaliseMetricsJson(Map<String, dynamic> json) {
    if (json['timestamp'] == null) {
      return {...json, 'timestamp': DateTime.now().toIso8601String()};
    }
    return json;
  }
}

// ===== Metrics Usage Models (GET /api/v1/metrics/live) =====
//
// The live endpoint also reports per-model and per-agent usage under the
// top-level keys `models`, `agents`, and `totals`. Those keys are optional:
// an older daemon (or the degraded 503 path) omits them entirely. The
// classes below parse defensively so a missing or malformed section
// degrades to a note instead of crashing the whole panel.

/// Tolerant JSON number reader: returns 0 for null, wrong types, or a
/// non-numeric string. Never throws, so a single bad row cannot blank the
/// metrics panel.
int _metricIntOrZero(Object? value) {
  if (value is int) return value;
  if (value is num) return value.toInt();
  if (value is String) return int.tryParse(value) ?? 0;
  return 0;
}

/// Tolerant JSON double reader; see [_metricIntOrZero].
double _metricDoubleOrZero(Object? value) {
  if (value is double) return value;
  if (value is num) return value.toDouble();
  if (value is String) return double.tryParse(value) ?? 0;
  return 0;
}

/// Tolerant JSON string reader: returns '' for null or non-string values.
String _metricStringOrEmpty(Object? value) {
  if (value is String) return value;
  if (value == null) return '';
  return value.toString();
}

/// Copy [value] into a `Map<String, dynamic>` when it really is a map.
/// Returns null for null / non-map values (the caller treats that as
/// "section absent"). String keys are copied; non-string keys are dropped.
Map<String, dynamic>? _metricStringMap(Object? value) {
  if (value is Map<String, dynamic>) return value;
  if (value is Map) {
    final out = <String, dynamic>{};
    for (final entry in value.entries) {
      final key = entry.key;
      if (key is String) out[key] = entry.value;
    }
    return out;
  }
  return null;
}

/// One row of the `models` array: per-model call and token usage.
class ModelUsage {
  final String id;
  final int calls;
  final int tokensIn;
  final int tokensOut;
  final double avgLatencyMs;
  final double costUsd;
  final String costStatus;

  const ModelUsage({
    required this.id,
    this.calls = 0,
    this.tokensIn = 0,
    this.tokensOut = 0,
    this.avgLatencyMs = 0,
    this.costUsd = 0,
    this.costStatus = '',
  });

  factory ModelUsage.fromJson(Map<String, dynamic> json) => ModelUsage(
    id: _metricStringOrEmpty(json['id']),
    calls: _metricIntOrZero(json['calls']),
    tokensIn: _metricIntOrZero(json['tokens_in']),
    tokensOut: _metricIntOrZero(json['tokens_out']),
    avgLatencyMs: _metricDoubleOrZero(json['avg_latency_ms']),
    costUsd: _metricDoubleOrZero(json['cost_usd']),
    costStatus: _metricStringOrEmpty(json['cost_status']),
  );

  /// Parse the `models` array.
  ///
  /// Returns null when [raw] is absent or not a list (older daemon /
  /// degraded payload) so the panel can show a "not reported" note;
  /// returns an empty list when the key is present but empty. Rows with no
  /// usable id are skipped so one malformed entry cannot blank the table.
  static List<ModelUsage>? parseList(Object? raw) {
    if (raw is! List) return null;
    final out = <ModelUsage>[];
    for (final item in raw) {
      final map = _metricStringMap(item);
      if (map == null) continue;
      final usage = ModelUsage.fromJson(map);
      if (usage.id.isEmpty) continue;
      out.add(usage);
    }
    return out;
  }
}

/// One row of the `agents` array: per-agent state and task counts.
class AgentUsage {
  final String id;
  final String state;
  final int tasksCompleted;
  final int tasksFailed;

  const AgentUsage({
    required this.id,
    this.state = '',
    this.tasksCompleted = 0,
    this.tasksFailed = 0,
  });

  factory AgentUsage.fromJson(Map<String, dynamic> json) => AgentUsage(
    id: _metricStringOrEmpty(json['id']),
    state: _metricStringOrEmpty(json['state']),
    tasksCompleted: _metricIntOrZero(json['tasks_completed']),
    tasksFailed: _metricIntOrZero(json['tasks_failed']),
  );

  /// Parse the `agents` array; same absent/empty semantics as
  /// [ModelUsage.parseList].
  static List<AgentUsage>? parseList(Object? raw) {
    if (raw is! List) return null;
    final out = <AgentUsage>[];
    for (final item in raw) {
      final map = _metricStringMap(item);
      if (map == null) continue;
      final usage = AgentUsage.fromJson(map);
      if (usage.id.isEmpty) continue;
      out.add(usage);
    }
    return out;
  }
}

/// The `totals` object: aggregate call and token counts across all models.
class MetricsTotals {
  final int calls;
  final int tokensIn;
  final int tokensOut;

  const MetricsTotals({this.calls = 0, this.tokensIn = 0, this.tokensOut = 0});

  factory MetricsTotals.fromJson(Map<String, dynamic> json) => MetricsTotals(
    calls: _metricIntOrZero(json['calls']),
    tokensIn: _metricIntOrZero(json['tokens_in']),
    tokensOut: _metricIntOrZero(json['tokens_out']),
  );

  /// Parse the `totals` object. Returns null when absent / not a map;
  /// returns a zeroed instance when present but empty.
  static MetricsTotals? parse(Object? raw) {
    final map = _metricStringMap(raw);
    if (map == null) return null;
    return MetricsTotals.fromJson(map);
  }
}

// ===== Review Verdict Grades (GET /api/v1/metrics/reviews) =====
//
// C6 (model-rating-metrics-plan): the reviews endpoint returns
// {window, group_by, rows: [{group, verdicts, defects, pass_rate, label}],
// workflow_excluded}. Rows degrade to an empty list on any store error,
// so the panel's grades section can always render (possibly empty).

/// One row of the `rows` array: verdict counts for one group (model,
/// judge, category, or rubric depending on the request's `group_by`).
class ReviewGradeRow {
  final String group;
  final int verdicts;
  final int defects;
  final double passRate;

  /// Human-readable group display name ('' when the daemon sends none).
  final String label;

  const ReviewGradeRow({
    required this.group,
    this.verdicts = 0,
    this.defects = 0,
    this.passRate = 0,
    this.label = '',
  });

  factory ReviewGradeRow.fromJson(Map<String, dynamic> json) => ReviewGradeRow(
    group: _metricStringOrEmpty(json['group']),
    verdicts: _metricIntOrZero(json['verdicts']),
    defects: _metricIntOrZero(json['defects']),
    passRate: _metricDoubleOrZero(json['pass_rate']),
    label: _metricStringOrEmpty(json['label']),
  );

  /// Parse the `rows` array. Returns null when [raw] is absent or not a
  /// list (degraded payload) so the panel can show a "not reported" note;
  /// returns an empty list when the key is present but empty. Rows with
  /// no usable group are skipped so one malformed entry cannot blank the
  /// table.
  static List<ReviewGradeRow>? parseList(Object? raw) {
    if (raw is! List) return null;
    final out = <ReviewGradeRow>[];
    for (final item in raw) {
      final map = _metricStringMap(item);
      if (map == null) continue;
      final row = ReviewGradeRow.fromJson(map);
      if (row.group.isEmpty) continue;
      out.add(row);
    }
    return out;
  }

  /// Display name: the daemon-supplied label when present, else the raw
  /// group key (the CLI/menubar use the same fallback).
  String get displayName => label.isNotEmpty ? label : group;
}

/// Decoded GET /api/v1/metrics/reviews response. The window/groupBy echo
/// and workflowExcluded count ride along so a future window switcher can
/// reuse the same payload.
class ReviewGrades {
  final String window;
  final String groupBy;
  final List<ReviewGradeRow> rows;
  final int workflowExcluded;

  const ReviewGrades({
    required this.window,
    required this.groupBy,
    this.rows = const [],
    this.workflowExcluded = 0,
  });

  factory ReviewGrades.fromJson(Map<String, dynamic> json) => ReviewGrades(
    window: _metricStringOrEmpty(json['window']),
    groupBy: _metricStringOrEmpty(json['group_by']),
    rows: ReviewGradeRow.parseList(json['rows']) ?? const [],
    workflowExcluded: _metricIntOrZero(json['workflow_excluded']),
  );
}

/// One row of the `breakdown` array (issue #168 follow-up): review count
/// for one model x category pair. Returned when the reviews endpoint is
/// queried with `group_by=model_category`; the plain `rows` array stays
/// empty in that mode. JSON keys map verbatim.
class ReviewBreakdownRow {
  final String model;
  final String category;
  final int count;

  const ReviewBreakdownRow({
    required this.model,
    required this.category,
    this.count = 0,
  });

  factory ReviewBreakdownRow.fromJson(Map<String, dynamic> json) =>
      ReviewBreakdownRow(
        model: _metricStringOrEmpty(json['model']),
        category: _metricStringOrEmpty(json['category']),
        count: _metricIntOrZero(json['count']),
      );

  /// Parse the `breakdown` array. Returns null when [raw] is absent or not
  /// a list (degraded payload); returns an empty list when present but
  /// empty. Malformed entries are skipped so one bad row cannot blank the
  /// rest of the section.
  static List<ReviewBreakdownRow>? parseList(Object? raw) {
    if (raw is! List) return null;
    final out = <ReviewBreakdownRow>[];
    for (final item in raw) {
      final map = _metricStringMap(item);
      if (map == null) continue;
      final row = ReviewBreakdownRow.fromJson(map);
      if (row.model.isEmpty && row.category.isEmpty) continue;
      out.add(row);
    }
    return out;
  }
}

// ===== Plan Models =====

@freezed
abstract class Plan with _$Plan {
  const factory Plan({
    required String id,
    required String title,
    @Default('') String description,
    @JsonKey(name: 'file_path') @Default('') String filePath,
    @JsonKey(name: 'project_id') String? projectID,
    required String state,
    @JsonKey(name: 'created_at') required DateTime createdAt,
    @JsonKey(name: 'updated_at') required DateTime updatedAt,
    @JsonKey(name: 'approved_at') DateTime? approvedAt,
    @JsonKey(name: 'confirmed_at') DateTime? confirmedAt,
    @JsonKey(name: 'approved_by') String? approvedBy,
    @JsonKey(name: 'confirmed_by') String? confirmedBy,
    @JsonKey(name: 'task_id') String? taskID,
    @JsonKey(name: 'source_session') String? sourceSession,
    // 302-tree-outline plan/task join (internal/plan/plan.go:69): the
    // goal a plan fulfills; tasks carry the same key, so the drawer's
    // tasks tab groups tasks under their plan via goal_id. Absent on
    // legacy rows ('no goal' is legacy-legal) — decodes to null.
    @JsonKey(name: 'goal_id') String? goalId,
    @JsonKey(name: 'revision_count') @Default(0) int revisionCount,
    // Plan -> worktree/branch binding recorded at per-phase provisioning
    // (internal/plan/plan.go WorktreePath/WorktreeBranch; the Go struct
    // omits both when empty, so legacy daemons decode to null). The
    // branches drawer prefers [worktreeBranch] to mark the plan's branch
    // and falls back to the source session's recorded branch when null.
    @JsonKey(name: 'worktree_path') String? worktreePath,
    @JsonKey(name: 'worktree_branch') String? worktreeBranch,
    @Default([]) List<PlanPhase> phases,
  }) = _Plan;

  factory Plan.fromJson(Map<String, dynamic> json) => _$PlanFromJson(json);
}

@freezed
abstract class PlanPhase with _$PlanPhase {
  const factory PlanPhase({
    required String id,
    @JsonKey(name: 'plan_id') required String planID,
    required String name,
    required int sequence,
    @JsonKey(name: 'total_steps') @Default(0) int totalSteps,
    @JsonKey(name: 'completed_steps') @Default(0) int completedSteps,
    @JsonKey(name: 'failed_steps') @Default(0) int failedSteps,
    required String state,
    @Default([]) List<PlanArtifact> produces,
    @Default([]) List<PlanArtifact> consumes,
  }) = _PlanPhase;

  factory PlanPhase.fromJson(Map<String, dynamic> json) =>
      _$PlanPhaseFromJson(json);
}

@freezed
abstract class PlanArtifact with _$PlanArtifact {
  const factory PlanArtifact({
    required String name,
    required String kind,
    @Default('') String description,
    @Default(false) bool required,
  }) = _PlanArtifact;

  factory PlanArtifact.fromJson(Map<String, dynamic> json) =>
      _$PlanArtifactFromJson(json);
}

// ===== Search Models =====

enum SearchScope { all, sessions, messages, tasks, memories, plans }

extension SearchScopeX on SearchScope {
  String get displayName => switch (this) {
    SearchScope.all => 'all',
    SearchScope.sessions => 'sessions',
    SearchScope.messages => 'messages',
    SearchScope.tasks => 'tasks',
    SearchScope.memories => 'memories',
    SearchScope.plans => 'plans',
  };

  /// API parameter value for this scope.  Note: this must NOT be named
  /// `name` because Dart 2.15+ enums have a built-in `Enum.name` getter
  /// that shadows any extension getter with the same name.
  String get apiValue => switch (this) {
    SearchScope.all => '',
    SearchScope.sessions => 'sessions',
    SearchScope.messages => 'messages',
    SearchScope.tasks => 'tasks',
    SearchScope.memories => 'memories',
    SearchScope.plans => 'plans',
  };
}

enum SearchResultType { session, message, task, memory, plan }

extension SearchResultTypeX on SearchResultType {
  String get displayName => switch (this) {
    SearchResultType.session => 'sessions',
    SearchResultType.message => 'messages',
    SearchResultType.task => 'tasks',
    SearchResultType.memory => 'memories',
    SearchResultType.plan => 'plans',
  };
}

@freezed
abstract class SearchResults with _$SearchResults {
  const factory SearchResults({@Default([]) List<SearchResultItem> results}) =
      _SearchResults;

  factory SearchResults.fromJson(Map<String, dynamic> json) =>
      _$SearchResultsFromJson(json);
}

@freezed
abstract class SearchResultItem with _$SearchResultItem {
  const factory SearchResultItem({
    required SearchResultType type,
    required String id,
    required String title,
    @Default('') String snippet,
    @Default(0.0) double relevance,
    // Set for message results: the containing session, so the UI can
    // navigate to it directly. The wire key is the daemon's `session_id`.
    @JsonKey(name: 'session_id') @Default('') String sessionId,
  }) = _SearchResultItem;

  factory SearchResultItem.fromJson(Map<String, dynamic> json) =>
      _$SearchResultItemFromJson(json);
}

/// Results from the semantic search endpoint (`POST /api/v1/search/semantic`).
///
/// Kept separate from [SearchResults] so existing keyword-only callers are
/// unaffected by the additional `mode`/`err` fields.
@freezed
abstract class SemanticSearchResults with _$SemanticSearchResults {
  const factory SemanticSearchResults({
    @Default([]) List<SearchResultItem> results,
    @Default('semantic') String mode,
    @Default('') String err,
  }) = _SemanticSearchResults;

  factory SemanticSearchResults.fromJson(Map<String, dynamic> json) =>
      _$SemanticSearchResultsFromJson(json);
}

// ===== Project Models =====

/// Project model matching the daemon's `GET /api/v1/projects` response.
///
/// Mirrors `internal/project/types.go:Project`. Hand-rolled (not freezed)
/// to avoid forcing a build_runner run for a single panel fix, matching the
/// pattern used by [MemoryResultModel] above.
class Project {
  final String id;
  final String name;
  final String mode; // "git" or "local"
  final String branch;
  final String localPath;
  final String status; // "active", "archived", "error"

  const Project({
    required this.id,
    required this.name,
    this.mode = 'git',
    this.branch = '',
    this.localPath = '',
    this.status = 'active',
  });

  factory Project.fromJson(Map<String, dynamic> json) {
    return Project(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? json['id'] as String? ?? '',
      mode: json['mode'] as String? ?? 'git',
      branch: json['branch'] as String? ?? '',
      localPath: json['local_path'] as String? ?? '',
      status: json['status'] as String? ?? 'active',
    );
  }
}

// ===== Branch Models =====

@freezed
abstract class BranchInfo with _$BranchInfo {
  const factory BranchInfo({
    required String name,
    @JsonKey(name: 'is_current') @Default(false) bool isCurrent,
    @JsonKey(name: 'is_head') @Default(false) bool isHead,
  }) = _BranchInfo;

  factory BranchInfo.fromJson(Map<String, dynamic> json) =>
      _$BranchInfoFromJson(json);
}

// ===== Skill UI Descriptor Models =====

@freezed
abstract class SkillFormField with _$SkillFormField {
  const factory SkillFormField({
    required String name,
    required String label,
    @Default('text') String type,
    @Default(false) bool required,
    @JsonKey(name: 'default_value') String? defaultValue,
    @Default([]) List<String> options,
  }) = _SkillFormField;

  factory SkillFormField.fromJson(Map<String, dynamic> json) =>
      _$SkillFormFieldFromJson(json);
}

@freezed
abstract class SkillUiDescriptor with _$SkillUiDescriptor {
  const factory SkillUiDescriptor({
    @JsonKey(name: 'ui_type') @Default('form') String uiType,
    @JsonKey(name: 'form_fields') @Default([]) List<SkillFormField> formFields,
    List<String>? actions,
  }) = _SkillUiDescriptor;

  factory SkillUiDescriptor.fromJson(Map<String, dynamic> json) =>
      _$SkillUiDescriptorFromJson(json);
}

// ===== Skill Execution Models =====

@freezed
abstract class SkillExecuteResult with _$SkillExecuteResult {
  const factory SkillExecuteResult({
    required String output,
    required bool success,
    String? error,
  }) = _SkillExecuteResult;

  factory SkillExecuteResult.fromJson(Map<String, dynamic> json) =>
      _$SkillExecuteResultFromJson(json);
}

// ===== Eval Models =====

/// Eval run record matching C1 contract from internal/eval/store.go.
/// Raw shape so callers can inspect without a full typed model.
class EvalRun {
  final String id;
  final String kind;
  final bool passed;
  final int k;
  final String modelId;
  final String taskId;
  final String createdAt;

  EvalRun({
    required this.id,
    required this.kind,
    required this.passed,
    required this.k,
    required this.modelId,
    required this.taskId,
    required this.createdAt,
  });

  factory EvalRun.fromJson(Map<String, dynamic> json) {
    return EvalRun(
      id: '${json['id'] ?? ''}',
      kind: '${json['kind'] ?? 'pass_k'}',
      passed: json['passed'] as bool? ?? false,
      k: (json['k'] as num?)?.toInt() ?? 0,
      modelId: '${json['model_id'] ?? ''}',
      taskId: '${json['task_id'] ?? ''}',
      createdAt: '${json['created_at'] ?? ''}',
    );
  }
}

/// Memory fact row from the memory_facts store.
class MemoryFact {
  final String key;
  final String value;
  final String kind;
  final String updatedAt;

  MemoryFact({
    required this.key,
    required this.value,
    required this.kind,
    required this.updatedAt,
  });

  factory MemoryFact.fromJson(Map<String, dynamic> json) {
    return MemoryFact(
      key: '${json['key'] ?? ''}',
      value: '${json['value'] ?? ''}',
      kind: '${json['kind'] ?? ''}',
      updatedAt: '${json['updated_at'] ?? ''}',
    );
  }
}

// ===== Automations (scheduler) =====

/// One scheduler job as rendered by the automations tab/list.
///
/// Parsed from the raw `GET /api/v1/scheduler/jobs` item (the C5
/// `ListJobsResponse` shape landed by leaf 04/01): the nine original keys
/// plus additive `type`, `timing`, `one_shot_failed`, `target`,
/// `last_run_session_id`, `floor_ends_at`, `floor_seconds`, and the whole
/// stored `JobConfig` under `config`. Fields the item lacks but the stored
/// config carries (`permission`, `updated_at`, `one_shot_fired_at`) are
/// read from `config` as a fallback, so older daemons that omit the
/// additive keys still parse — every read is tolerant
/// (`as String? ?? ''`, `as bool? ?? false`), mirroring
/// `QueueJobView.fromJson` in features/queue/queue_tab.dart.
class AutomationJobView {
  final String id;
  final String name;
  final String schedule;
  final String jobType;

  /// Wire value of the timing kind: `daily` | `weekly` | `at` | `every` |
  /// `after` | `rrule`, or `cron`/`''` when the job has no TimingSpec
  /// (schedule is a raw cron/@every string). Empty never throws.
  final String timingKind;
  final String timingTimeZone;
  final bool enabled;
  final bool isRunning;
  final DateTime? nextRun;
  final DateTime? lastRun;
  final String lastError;
  final int runCount;
  final bool oneShotFailed;
  final DateTime? oneShotFiredAt;
  final String targetKind;
  final String targetSessionId;
  final String lastRunSessionId;
  final DateTime? floorEndsAt;
  final int floorSeconds;
  final String permission;
  final DateTime? updatedAt;
  final List<String> tags;

  /// The prompt text (agent jobs), used by the tab's local search filter.
  final String prompt;

  /// Owner agent id of the job's agent_config (empty for non-agent jobs).
  final String agentId;

  /// Working root the automation ran in (agent_config.session_root, a
  /// directory path); used to place the automation under its project group.
  final String sessionRoot;

  /// Raw `timing` sub-object (nil-tolerant) for the friendly label helper.
  final Map<String, dynamic> timing;

  /// Set client-side by AutomationNotifier when a mutation (typically
  /// run-now) fails; the list surfaces it inline (floor refusals ride this
  /// path). Never serialized — not part of the wire payload.
  String lastActionError;

  AutomationJobView({
    required this.id,
    required this.name,
    required this.schedule,
    this.jobType = '',
    this.timingKind = '',
    this.timingTimeZone = '',
    this.enabled = false,
    this.isRunning = false,
    this.nextRun,
    this.lastRun,
    this.lastError = '',
    this.runCount = 0,
    this.oneShotFailed = false,
    this.oneShotFiredAt,
    this.targetKind = '',
    this.targetSessionId = '',
    this.lastRunSessionId = '',
    this.floorEndsAt,
    this.floorSeconds = 0,
    this.permission = '',
    this.updatedAt,
    this.tags = const [],
    this.prompt = '',
    this.agentId = '',
    this.sessionRoot = '',
    this.timing = const {},
    this.lastActionError = '',
  });

  static Map<String, dynamic> _mapField(Object? raw) =>
      raw is Map ? Map<String, dynamic>.from(raw) : const {};

  static DateTime? _dateField(Object? raw) =>
      raw is String ? DateTime.tryParse(raw) : null;

  factory AutomationJobView.fromJson(Map<String, dynamic> json) {
    final config = _mapField(json['config']);
    final timing = _mapField(json['timing'] ?? config['timing']);
    final target = _mapField(json['target'] ?? config['target']);
    final agentConfig = _mapField(config['agent_config']);
    final tagsRaw = config['tags'] ?? json['tags'];
    final tags = tagsRaw is List
        ? tagsRaw.whereType<String>().toList(growable: false)
        : const <String>[];

    return AutomationJobView(
      id: json['id'] as String? ?? '',
      name: json['name'] as String? ?? '',
      schedule:
          json['schedule'] as String? ?? config['schedule'] as String? ?? '',
      jobType: json['type'] as String? ?? config['type'] as String? ?? '',
      timingKind: timing['kind'] as String? ?? '',
      timingTimeZone: timing['time_zone'] as String? ?? '',
      enabled: json['enabled'] as bool? ?? config['enabled'] as bool? ?? false,
      isRunning: json['is_running'] as bool? ?? false,
      nextRun: _dateField(json['next_run']),
      lastRun: _dateField(json['last_run'] ?? config['last_run_at']),
      lastError:
          json['last_error'] as String? ??
          config['last_error'] as String? ??
          '',
      runCount:
          (json['run_count'] as num? ?? config['run_count'] as num?)?.toInt() ??
          0,
      oneShotFailed:
          json['one_shot_failed'] as bool? ??
          config['one_shot_failed'] as bool? ??
          false,
      oneShotFiredAt: _dateField(config['one_shot_fired_at']),
      targetKind: target['kind'] as String? ?? '',
      targetSessionId: target['session_id'] as String? ?? '',
      lastRunSessionId:
          json['last_run_session_id'] as String? ??
          config['last_run_session_id'] as String? ??
          '',
      floorEndsAt: _dateField(json['floor_ends_at'] ?? config['floor_ends_at']),
      floorSeconds:
          (json['floor_seconds'] as num? ?? config['floor_seconds'] as num?)
              ?.toInt() ??
          0,
      permission: config['permission'] as String? ?? '',
      updatedAt: _dateField(config['updated_at']),
      tags: tags,
      prompt: agentConfig['prompt'] as String? ?? '',
      agentId: agentConfig['agent_id'] as String? ?? '',
      sessionRoot: agentConfig['session_root'] as String? ?? '',
      timing: timing,
    );
  }

  /// Recurring schedules (cron string or a recurring timing kind) vs the
  /// one-shot `at`/`after` kinds.
  bool get isRecurring {
    if (timingKind == 'daily' ||
        timingKind == 'weekly' ||
        timingKind == 'every' ||
        timingKind == 'rrule') {
      return true;
    }
    return timingKind.isEmpty && schedule.isNotEmpty;
  }

  /// dsh-parity client-side `ended` rule (orchestrator ruling R8):
  /// one-shot fired, one-shot failed, or a disabled `at` one-shot.
  bool get isEnded {
    return oneShotFailed ||
        oneShotFiredAt != null ||
        (!enabled && timingKind == 'at');
  }

  /// The short lowercase status word shown in the row.
  String get statusLabel {
    if (isEnded) return 'ended';
    return enabled ? 'enabled' : 'paused';
  }
}
