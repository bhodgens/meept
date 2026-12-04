import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../models/api_models.dart';
import '../services/sdk_client.dart';
import 'providers.dart';

const _unset = Object();

/// Tracks quota episode state for one agent.
class AgentQuotaState {
  /// Whether the agent is currently blocked (tier 2 / 24h).
  final bool quotaBlocked;

  /// Epoch milliseconds when the quota unblocks (null means no wait).
  final int? quotaWaitUntilEpoch;

  /// The daemon's UTC offset (in minutes) embedded in the event's RFC3339
  /// unblock time (M9 timezone convention: producers Format(time.RFC3339),
  /// so the offset rides on the wire). Surfaces render the DAEMON's
  /// wall-clock by default — the offset is what makes that possible after
  /// the time has been normalized to epoch millis. Null only when no
  /// unblock time was parsed alongside the epoch (defensive; the parser
  /// fills both from the same string).
  final int? quotaWaitUntilOffsetMinutes;

  /// Fallback model carrying work while the primary waits out its reset
  /// (event fallback_model; null when the backend sent none).
  final String? fallbackModel;

  /// Notify escalation tier from the latest quota event
  /// ("warn" | "action_recommended" | "blocked"). The backend sends ""
  /// on initial entry (to == quota_wait/blocked); tier firings arrive
  /// later as to == "" events. Null when never specified.
  final String? escalation;

  /// Parked-turn class from the tree 03 leaf 04 park event payload
  /// ("quota" | "throttle"; null on legacy events and tier refreshes).
  /// Selects the wait label: quota (or absent) → "quota_wait · reset
  /// HH:MM", throttle → "quota_wait · throttle retry HH:MM".
  final String? waitClass;

  /// Park lifecycle reason (I-M8): "quota_wait" | "throttle_wait" |
  /// "throttle_resumed" | "throttle_give_up"; null on legacy events. A
  /// give-up renders the give-up badge instead of a wait label.
  final String? reason;

  const AgentQuotaState({
    required this.quotaBlocked,
    this.quotaWaitUntilEpoch,
    this.quotaWaitUntilOffsetMinutes,
    this.fallbackModel,
    this.escalation,
    this.waitClass,
    this.reason,
  });

  /// Sentinel-aware copyWith (I-M8 stale-badge fix).
  ///
  /// Every nullable field defaults to the [_unset] marker, giving three
  /// distinct outcomes that the previous null-preserving signature could
  /// not express:
  ///
  ///   omitted            → field preserved (same as before)
  ///   explicitly `null`  → field CLEARED
  ///   a value            → field set
  ///
  /// The old `String? x` parameters made `copyWith(x: null)` identical to
  /// omitting x, so a clear/park event that carried an empty reason or
  /// resume time could never clear stale badge state. Callers decide
  /// absent-vs-explicit from the wire payload (see [AgentNotifier]).
  AgentQuotaState copyWith({
    bool? quotaBlocked,
    Object? quotaWaitUntilEpoch = _unset,
    Object? quotaWaitUntilOffsetMinutes = _unset,
    Object? fallbackModel = _unset,
    Object? escalation = _unset,
    Object? waitClass = _unset,
    Object? reason = _unset,
  }) {
    return AgentQuotaState(
      quotaBlocked: quotaBlocked ?? this.quotaBlocked,
      quotaWaitUntilEpoch: identical(quotaWaitUntilEpoch, _unset)
          ? this.quotaWaitUntilEpoch
          : quotaWaitUntilEpoch as int?,
      quotaWaitUntilOffsetMinutes:
          identical(quotaWaitUntilOffsetMinutes, _unset)
          ? this.quotaWaitUntilOffsetMinutes
          : quotaWaitUntilOffsetMinutes as int?,
      fallbackModel: identical(fallbackModel, _unset)
          ? this.fallbackModel
          : fallbackModel as String?,
      escalation: identical(escalation, _unset)
          ? this.escalation
          : escalation as String?,
      waitClass: identical(waitClass, _unset)
          ? this.waitClass
          : waitClass as String?,
      reason: identical(reason, _unset) ? this.reason : reason as String?,
    );
  }
}

/// State tracked by AgentNotifier
class AgentState {
  final List<Agent> agents;
  final bool isLoading;
  final String? error;

  /// Per-agent quota episode data keyed by agent id.
  final Map<String, AgentQuotaState> quotaEpisodes;

  /// Event-sourced C-RS5 supervisor category per agent id (bughunt
  /// C-5 GUI half): set/cleared by agent.model_escalated progress
  /// frames, mirroring the TUI panel's supervisorCategories cache.
  /// The roster serves no supervisor_category, so this map is the ONLY
  /// source of the element on both surfaces.
  final Map<String, String> supervisorCategories;

  /// acp executor references keyed by agent id -> executor agent id
  /// (acp-employees phase 3 display parity; additive M11 roster keys,
  /// bughunt 2026-11-19). On the roster path this derives from each row's
  /// executor_agent (bots AND employees may carry it); on the legacy
  /// 404-fallback path it is enriched from the employee list. Agents with
  /// the default local executor are absent.
  final Map<String, String> employeeExecutors;

  const AgentState({
    this.agents = const [],
    this.isLoading = false,
    this.error,
    this.quotaEpisodes = const {},
    this.supervisorCategories = const {},
    this.employeeExecutors = const {},
  });

  AgentState copyWith({
    List<Agent>? agents,
    bool? isLoading,
    Object? error = _unset,
    Map<String, AgentQuotaState>? quotaEpisodes,
    Map<String, String>? supervisorCategories,
    Map<String, String>? employeeExecutors,
  }) {
    return AgentState(
      agents: agents ?? this.agents,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      quotaEpisodes: quotaEpisodes ?? this.quotaEpisodes,
      supervisorCategories: supervisorCategories ?? this.supervisorCategories,
      employeeExecutors: employeeExecutors ?? this.employeeExecutors,
    );
  }
}

/// StateNotifier that manages agent loading from the daemon
class AgentNotifier extends StateNotifier<AgentState> {
  AgentNotifier({required this.sdkClient}) : super(const AgentState());

  final SdkApiClient sdkClient;

  /// Fetch the unified agents list for the agents tab (M17).
  ///
  /// Primary source: GET /api/v1/agents/roster — the daemon's merged
  /// agent/bot/employee roster (frozen C1 rows: id, name, type, status,
  /// active_count, daily_cost_cents, role, description, enabled, plus the
  /// additive M11 keys executor_agent, drift_score, findings_count,
  /// last_invocation — zero-omitted, absent last_invocation = never run).
  /// Old daemons without the route answer 404; fall back to the legacy
  /// config-dir agent specs (/api/v1/config/agents) so the tab still
  /// lists agents (without bots/employees or live counters).
  Future<void> loadAgents() async {
    state = state.copyWith(isLoading: true, error: null);
    // True only when the roster route itself is absent (404, old daemon).
    // Any other failure rethrows: no silent fallback, no enrichment.
    var rosterAbsent = false;
    try {
      List<Map<String, dynamic>> rawAgents;
      try {
        final roster = await sdkClient.getAgentsRoster();
        final rows = (roster['agents'] as List?) ?? const [];
        rawAgents = rows
            .whereType<Map>()
            .map((r) => Map<String, dynamic>.from(r))
            .toList(growable: false);
      } on SdkApiException catch (e) {
        if (e.statusCode != 404) rethrow;
        // Old daemon: no roster route — legacy config agents list.
        rosterAbsent = true;
        rawAgents = await sdkClient.listAgents();
      }
      // Agent.fromJson maps the C1 + M11 keys onto the model
      // (type/status/role/active_count/daily_cost_cents/executor_agent/
      // drift_score/findings_count/last_invocation decode directly);
      // unknown keys are ignored, so legacy config rows parse unchanged.
      final agents = rawAgents
          .map((a) => Agent.fromJson(a))
          .toList(growable: false);
      // The roster carries executor_agent per row (M11), so the exec
      // badge map derives from the decoded models — no second
      // listEmployees() round trip on the roster path. Empty/whitespace
      // references stay absent, matching the TUI's TrimSpace semantics.
      final executors = <String, String>{
        for (final a in agents)
          if (a.executorAgent.trim().isNotEmpty) a.id: a.executorAgent.trim(),
      };
      state = state.copyWith(
        agents: agents,
        isLoading: false,
        employeeExecutors: executors,
      );
    } catch (e) {
      state = state.copyWith(isLoading: false, error: e.toString());
      return;
    }
    // Legacy-only enrichment: old daemons have no roster route, so their
    // executor references still come from the employee list. The roster
    // path above already carries them; non-404 failures never reach here.
    if (rosterAbsent) {
      await _loadEmployeeExecutors();
    }
  }

  /// Legacy-fallback-only fetch of the employee roster's acp executor
  /// references (acp-employees phase 3 display parity). Called ONLY when
  /// the unified roster route 404s (old daemon) — the roster path carries
  /// executor_agent per row and needs no second call. The tile
  /// badge/detail line only renders when an employee id matches a roster
  /// agent id; the roster call failing (employees disabled, route 404)
  /// silently leaves the map unchanged — it must never surface as an
  /// agents-tab error.
  Future<void> _loadEmployeeExecutors() async {
    Map<String, String> executors;
    try {
      final employees = await sdkClient.listEmployees();
      executors = {
        for (final e in employees)
          if ((e['id'] as String?) case final String id when id.isNotEmpty)
            if ((e['executor_agent'] as String?) case final String ex
                when ex.trim().isNotEmpty)
              id: ex.trim(),
      };
    } catch (_) {
      return;
    }
    // Stamp the references onto the decoded models too: the tile badge
    // and goals-pane detail line read Agent.executorAgent (the roster
    // path decodes it directly; legacy config rows carry no M11 keys).
    final agents = [
      for (final a in state.agents)
        if (executors[a.id] case final String ex)
          a.copyWith(executorAgent: ex)
        else
          a,
    ];
    state = state.copyWith(agents: agents, employeeExecutors: executors);
  }

  /// Apply an agent.model_escalated progress frame to the supervisor
  /// element state (bughunt C-5 GUI half — the mirror of the TUI's
  /// supervisorStateMsg apply in internal/tui/agents_panel.go). A
  /// payload carrying supervisor_category sets the element; a
  /// supervisor-classified frame WITHOUT the key (plain escalation)
  /// clears it. The category is normalized lowercase at the store
  /// boundary (the render lowercases defensively too — repo UI rule).
  void handleSupervisorEvent({
    required String agentId,
    String? supervisorCategory,
  }) {
    if (agentId.isEmpty) return;
    final categories = Map<String, String>.from(state.supervisorCategories);
    final cat = (supervisorCategory ?? '').trim().toLowerCase();
    if (cat.isEmpty) {
      if (!categories.containsKey(agentId)) return;
      categories.remove(agentId);
    } else {
      categories[agentId] = cat;
    }
    state = state.copyWith(supervisorCategories: categories);
  }

  /// Apply a quota-status agent_progress event to [state].
  ///
  /// Valid transitions:
  ///  - to == 'quota_wait'  -> set quotaWaitUntilEpoch, quotaBlocked=false
  ///  - to == 'blocked'     -> set quotaBlocked=true, keep unblock time
  ///  - to == 'running'     -> clear the episode for this agent
  ///  - to == ''            -> tier escalation refresh (12h warn /
  ///     20h action_recommended): update unblock time + escalation tier on
  ///     the existing episode; ignored when no episode exists. A
  ///     throttle_give_up reason (I-M8) stores the reason instead of
  ///     refreshing (the badge switches to the give-up label) and never
  ///     wipes the episode.
  ///
  /// Field semantics within an event (I-M8): a field ABSENT from the wire
  /// (null) preserves the stored value; a field explicitly carrying an
  /// empty string clears it. This is what lets genuinely-clear events
  /// reset stale badge state while refresh events leave untouched fields
  /// alone.
  void handleQuotaEvent({
    required String agentId,
    required String to,
    String? unblockAt,
    String? fallbackModel,
    String? escalation,
    String? waitClass,
    String? reason,
  }) {
    // Normalize: backend sends "" for absent values; treat as null.
    final esc = (escalation == null || escalation.isEmpty) ? null : escalation;
    final cls = (waitClass == null || waitClass.isEmpty) ? null : waitClass;
    final rsn = (reason == null || reason.isEmpty) ? null : reason;
    final episodes = Map<String, AgentQuotaState>.from(state.quotaEpisodes);
    switch (to) {
      case 'quota_wait':
      case 'blocked':
        final blocked = to == 'blocked';
        final epoch = _parseQuotaEpoch(unblockAt);
        episodes[agentId] = AgentQuotaState(
          quotaBlocked: blocked,
          quotaWaitUntilEpoch: epoch,
          quotaWaitUntilOffsetMinutes: _parseQuotaOffsetMinutes(unblockAt),
          fallbackModel: (fallbackModel == null || fallbackModel.isEmpty)
              ? null
              : fallbackModel,
          escalation: esc,
          waitClass: cls,
          reason: rsn,
        );
        break;
      case 'running':
        // Clear episode — quota was resolved.
        episodes.remove(agentId);
        break;
      case '':
        // Tier escalation refresh (12h warn / 20h action_recommended fire
        // with to == "") or a throttle give-up. The episode persists;
        // absent wire fields preserve, explicitly empty ones clear
        // (sentinel copyWith). Ignored when no episode exists — there is
        // nothing to escalate or give up on.
        final existing = episodes[agentId];
        if (existing == null) return;
        episodes[agentId] = existing.copyWith(
          quotaWaitUntilEpoch: unblockAt == null
              ? _unset
              : _parseQuotaEpoch(unblockAt),
          quotaWaitUntilOffsetMinutes: unblockAt == null
              ? _unset
              : _parseQuotaOffsetMinutes(unblockAt),
          fallbackModel: _optionalOrClear(fallbackModel),
          escalation: _optionalOrClear(escalation),
          waitClass: _optionalOrClear(waitClass),
          reason: _optionalOrClear(reason),
        );
        break;
      default:
        // Unknown transition — ignore silently.
        return;
    }
    state = state.copyWith(quotaEpisodes: episodes);
  }

  /// Wire-optional string → copyWith sentinel: absent (null) preserves the
  /// stored value, an explicitly empty string clears it, a value sets it.
  static Object? _optionalOrClear(String? raw) {
    if (raw == null) return _unset;
    if (raw.isEmpty) return null;
    return raw;
  }

  static int? _parseQuotaEpoch(String? iso) {
    if (iso == null || iso.isEmpty) return null;
    try {
      return DateTime.tryParse(iso)?.millisecondsSinceEpoch;
    } catch (_) {
      return null;
    }
  }

  /// The daemon's UTC offset embedded in the RFC3339 string, in minutes.
  ///
  /// This is a STRING-level parse, deliberately: Dart's DateTime.tryParse
  /// normalizes any explicit offset to UTC (isUtc == true), so
  /// parsed.timeZoneOffset would always be 0 and could never recover the
  /// daemon zone. Go producers Format(time.RFC3339) which always ends in
  /// "Z" or "+hh:mm"/"-hh:mm" — match those directly. Null when the string
  /// carries neither form.
  static int? _parseQuotaOffsetMinutes(String? iso) {
    if (iso == null || iso.isEmpty) return null;
    if (iso.endsWith('Z') || iso.endsWith('z')) return 0;
    final m = RegExp(r'([+-])(\d{2}):?(\d{2})$').firstMatch(iso);
    if (m == null) return null;
    final sign = m.group(1) == '-' ? -1 : 1;
    final hours = int.parse(m.group(2)!);
    final minutes = int.parse(m.group(3)!);
    return sign * (hours * 60 + minutes);
  }
}

/// Agent state provider
final agentProvider = StateNotifierProvider<AgentNotifier, AgentState>((ref) {
  final client = ref.watch(sdkClientProvider);
  return AgentNotifier(sdkClient: client);
});
