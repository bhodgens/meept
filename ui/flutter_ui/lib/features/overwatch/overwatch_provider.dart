/// Overwatch Riverpod state (leaf 03, OW-C3).
///
/// Board state for the Overwatch tab: project mission rollups (OW-C1,
/// `GET /api/v1/projects/{id}/missions`) + the attention feed (OW-C2,
/// `GET /api/v1/attention`), polled every 15s WHILE THE TAB IS ACTIVE
/// only (same visibility-gated cadence pattern as
/// providers/execution_runs_provider.dart — the tab widget arms/releases
/// it, so a hidden tab never burns battery).
///
/// Rate-limit contract (2026-12-25 overwatch 429 storm fix, ROOT CAUSE
/// edition): the daemon caps each IP at 120 req/min (burst 30). The old
/// poll issued ONE missions GET PER PROJECT per cycle — 30-57 projects
/// blew the budget in one or two ticks and the daemon answered 429 for
/// every leg. The fix is one BATCHED request per cycle:
///  * the mission leg is a single `GET /api/v1/missions` (all-scope
///    project.missions); every mission in the payload carries
///    project_id/project_name, and the notifier groups client-side into
///    the same projectId -> ProjectMissionsResult map the board reads.
///    A full cycle is TWO requests (missions + attention), forever
///    independent of roster size;
///  * consecutive failing ticks still double the tick delay (15s -> 30s
///    -> 60s -> 120s -> 300s cap) and one fully-successful tick resets
///    it, so a briefly-limited daemon is given room to recover.
/// The per-project endpoint (`GET /api/v1/projects/{id}/missions`) stays
/// for drill-down surfaces, not for the poll.
///
/// Resilience contract (leaf 03 brief): every poll leg is best-effort: a
/// failure sets `error` + `stale` and KEEPS the last good data — the UI
/// shows an empty/stale state, it never crashes.
library;

import 'dart:async';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show debugPrint, visibleForTesting;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/api_models.dart' show Project;
import '../../providers/providers.dart'
    show
        ProjectScope,
        activeProjectProvider,
        currentProjectProvider,
        projectScopeProvider,
        projectsListProvider,
        sdkClientProvider;
import '../../services/sdk_client.dart';
import 'overwatch_models.dart';

/// Poll cadence pinned by OW-C3 (leaf doc task 3) — the FLOOR tick delay.
/// Consecutive failing ticks double the delay up to [overwatchPollCeiling]
/// (429 backoff; see the library doc contract).
const overwatchPollInterval = Duration(seconds: 15);

/// Ceiling for the failure-backoff tick delay (5 min).
const overwatchPollCeiling = Duration(seconds: 300);

/// Immutable board snapshot.
class OverwatchState {
  /// projectId -> latest OW-C1 payload (empty map until first success).
  final Map<String, ProjectMissionsResult> resultsByProject;

  /// Latest OW-C2 attention feed (unfiltered; attentionProvider filters).
  final List<AttentionItem> attention;

  final bool isLoading;

  /// Last poll error message, or null when the last poll fully succeeded.
  final String? error;

  /// True when the current data is from an older successful poll than the
  /// most recent (failed) one — drives the stale banner (leaf 03: "error
  /// state keeps last data (stale banner flag)").
  final bool stale;

  const OverwatchState({
    this.resultsByProject = const {},
    this.attention = const [],
    this.isLoading = false,
    this.error,
    this.stale = false,
  });

  OverwatchState copyWith({
    Map<String, ProjectMissionsResult>? resultsByProject,
    List<AttentionItem>? attention,
    bool? isLoading,
    Object? error = _unset,
    bool? stale,
  }) {
    return OverwatchState(
      resultsByProject: resultsByProject ?? this.resultsByProject,
      attention: attention ?? this.attention,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      stale: stale ?? this.stale,
    );
  }
}

const _unset = Object();

class OverwatchNotifier extends StateNotifier<OverwatchState> {
  OverwatchNotifier(this._client) : super(const OverwatchState());

  final SdkApiClient _client;
  Timer? _tickTimer;
  Timer? _initialTimer;
  bool _disposed = false;
  bool _refreshInFlight = false;
  bool _pollingActive = false;

  /// Current tick delay (doubles on consecutive failing ticks, resets on a
  /// fully-successful tick). Rate-limit backoff — see the library doc.
  Duration _tickDelay = overwatchPollInterval;

  /// True while the 15s-floor cadence is armed (activation-gate test pin).
  @visibleForTesting
  bool get isPollingActive => _pollingActive;

  /// Current failure-backoff tick delay (test pin for the 429 storm fix).
  @visibleForTesting
  Duration get tickDelay => _tickDelay;

  /// One timer tick, exposed for tests: runs [refresh] and applies the
  /// backoff decision (dedupe-aware — a null result leaves the delay).
  @visibleForTesting
  Future<void> debugTick() => _tick();

  /// Tab-driven pause/resume seam. Activation arms the cadence with a short
  /// first tick (1s); deactivation cancels both timers but keeps the last
  /// data so re-entry is instant. Idempotent.
  ///
  /// The first tick is a timer, not a synchronous refresh: the shell gate
  /// test pumps one frame with the real (unstubbed) sdk client, so a
  /// mount-time HTTP call would leave a Dio timeout timer pending at
  /// teardown. A pending fake-async timer that dispose() cancels is clean;
  /// an in-flight request is not.
  ///
  /// The cadence is a SELF-RESCHEDULING one-shot timer, not
  /// `Timer.periodic`: the delay is recomputed after every tick (failure
  /// backoff), which a periodic timer cannot express.
  void setPollingActive(bool active) {
    if (_disposed || _pollingActive == active) return;
    _pollingActive = active;
    if (active) {
      _initialTimer?.cancel();
      _initialTimer = Timer(const Duration(seconds: 1), () {
        _initialTimer = null;
        unawaited(_tick());
      });
      _scheduleTick();
    } else {
      _initialTimer?.cancel();
      _initialTimer = null;
      _tickTimer?.cancel();
      _tickTimer = null;
    }
  }

  void _scheduleTick() {
    _tickTimer?.cancel();
    if (!_pollingActive || _disposed) return;
    _tickTimer = Timer(_tickDelay, () async {
      // Await the tick BEFORE rescheduling: the tick recomputes _tickDelay
      // (failure backoff), so the next timer must read the NEW delay, and a
      // slow sweep never stacks overlapping ticks.
      await _tick();
      _scheduleTick();
    });
  }

  /// One timer tick: batched poll + failure backoff. Manual callers use
  /// [refresh] (immediate). A DEDUPED tick (another caller's poll already
  /// in flight, null result) leaves the cadence alone — only a real leg
  /// failure doubles the delay.
  Future<void> _tick() async {
    final ok = await refresh();
    if (_disposed) return;
    if (ok == null) return; // deduped: another poll covered this cycle
    if (ok) {
      _tickDelay = overwatchPollInterval;
    } else {
      final doubled = _tickDelay * 2;
      _tickDelay = doubled > overwatchPollCeiling
          ? overwatchPollCeiling
          : doubled;
    }
  }

  /// One board poll cycle: ONE batched missions GET + the attention feed —
  /// two requests total, independent of roster size (the 429-storm root
  /// fix; see the library doc). Each leg is independent and best-effort;
  /// failures keep the previous data and raise the stale flag (never
  /// crash). Returns true when every leg succeeded, false on FAILURE.
  ///
  /// Concurrent calls are SINGLE-FLIGHT: a caller arriving while one poll
  /// is in flight is DEDUPED — it returns null (distinct from a failure)
  /// so the timer's backoff logic can tell "a leg failed" (double the
  /// delay) from "another caller's poll already covered this tick" (leave
  /// the cadence alone). Before the null signal, a deduped tick counted as
  /// a failure and backed the cadence off even while the daemon was
  /// healthy.
  Future<bool?> refresh() async {
    if (_disposed) return false;
    if (_refreshInFlight) return null;
    _refreshInFlight = true;
    try {
      return await _refreshOnce();
    } finally {
      _refreshInFlight = false;
    }
  }

  Future<bool> _refreshOnce() async {
    // Capture the previous payload BEFORE the first await. A refresh can be
    // in flight when the notifier is disposed (teardown, or an armed tick that
    // lands as the screen closes); reading `state` after an await then throws
    // StateNotifier's "Tried to use OverwatchNotifier after `dispose` was
    // called". The failed-leg branch below keeps this snapshot instead of
    // re-reading `state`.
    final previousResults = state.resultsByProject;
    state = state.copyWith(isLoading: true);
    var legFailed = false;
    String? lastError;

    final results = <String, ProjectMissionsResult>{};
    try {
      final raw = await _getJson('/api/v1/missions');
      final missionsRaw = raw['missions'];
      if (missionsRaw is List) {
        // Client-side grouping of the one batched payload: mission
        // project_id -> board bucket. The per-project loop's result shape
        // (projectId -> ProjectMissionsResult) is preserved so board/tab
        // consumers are untouched. An empty project_id is the frozen
        // "Unassigned" bucket (the server names it in project_name).
        final buckets = <String, List<ProjectMission>>{};
        final names = <String, String>{};
        for (final m in missionsRaw) {
          if (m is! Map<String, dynamic>) continue;
          final mission = ProjectMission.fromJson(m);
          buckets.putIfAbsent(mission.projectId, () => []).add(mission);
          if (mission.projectName.isNotEmpty) {
            names.putIfAbsent(mission.projectId, () => mission.projectName);
          }
        }
        for (final entry in buckets.entries) {
          final pid = entry.key;
          results[pid] = ProjectMissionsResult(
            project: OverwatchProject(
              id: pid,
              name: names[pid] ?? pid,
              mode: '',
              status: '',
            ),
            missions: entry.value,
            attention: const [],
          );
        }
      }
      // The batched payload folds in a task-store attention half, but the
      // FEED (attention.list) is the frozen single count path (master Notes
      // pin) — the batch copy is deliberately NOT parsed here: using it as
      // a fallback would swap count sources and blank the pane when only
      // the feed leg fails.
    } catch (e) {
      legFailed = true;
      lastError = _describe(e);
      // Batch leg failed (404 on an older daemon, transient 429, ...):
      // keep every previous project payload rather than dropping cards.
      for (final entry in previousResults.entries) {
        results[entry.key] = entry.value;
      }
    }

    List<AttentionItem>? attention;
    try {
      final raw = await _getJson('/api/v1/attention');
      final items = raw['items'];
      attention = items is List
          ? items
                .map((e) => AttentionItem.fromJson(e as Map<String, dynamic>))
                .toList(growable: false)
          : const <AttentionItem>[];
    } catch (e) {
      legFailed = true;
      lastError = _describe(e);
    }

    if (_disposed) return false;
    state = state.copyWith(
      resultsByProject: results,
      attention: attention,
      isLoading: false,
      error: legFailed ? lastError : null,
      stale: legFailed,
    );
    return !legFailed;
  }

  /// Resolve action (OW-C3 provider surface): dispatch the item's
  /// `resolve.rpc` (or, leaf-07 option-level wiring, the tapped OPTION's
  /// own resolve envelope when it carries one) through the existing
  /// bus/call RPC proxy, then re-poll so the card clears from the same
  /// source that rendered it (no second count path — master Notes pin).
  /// Returns true on RPC success. Existing item-level callers are
  /// unchanged: [via] null keeps the frozen item.resolve path.
  Future<bool> resolveAttention(
    AttentionItem item, {
    AttentionResolve? via,
  }) async {
    return dispatchResolve(via ?? item.resolve);
  }

  /// Issue #292 budget-continue: raise task [taskId]'s cost cap to
  /// [newCapUsd] and resume the budget-stopped goal [goalId] through the
  /// registered goal.budget_continue RPC, then re-poll the feed (the
  /// attention ask clears from the same source that rendered it — the
  /// master Notes single-count-path rule). Returns true on RPC success;
  /// a failure surfaces the server's user-language refusal in `error`.
  Future<bool> budgetContinue(
    String goalId,
    String taskId,
    double newCapUsd, {
    String reason = 'operator continue from the overwatch drill pane',
  }) {
    return dispatchResolve(
      AttentionResolve(
        rpc: 'goal.budget_continue',
        params: {
          'goal_id': goalId,
          'task_id': taskId,
          'new_cap_usd': newCapUsd,
          'reason': reason,
        },
      ),
    );
  }

  /// Dispatch one resolve envelope, whatever surface read it (the attention
  /// pane's cards and the drawer's change cards both land here), then re-poll
  /// the feed. Returns true on RPC success.
  ///
  /// The journaled strip + card removal ride the re-poll; an option-level
  /// resolve for a NON-item resolve (e.g. task.reject while item resolve is
  /// task.approve) still re-polls the same feed — one refresh covers both the
  /// attention list and the affected mission's asks/step states (leaf 07 T1:
  /// no lingering journaled cards without waiting a poll).
  Future<bool> dispatchResolve(AttentionResolve resolve) async {
    if (resolve.rpc.isEmpty) return false;
    try {
      await _client.dio.post<Map<String, dynamic>>(
        '/api/v1/bus/call',
        data: {'method': resolve.rpc, 'params': resolve.params},
      );
    } on DioException catch (e) {
      if (!_disposed) {
        state = state.copyWith(
          error: 'resolve ${resolve.rpc} failed: ${_describe(e)}',
          stale: true,
        );
      }
      debugPrint('[overwatch] resolve ${resolve.rpc} failed: $e');
      return false;
    } catch (e) {
      if (!_disposed) {
        state = state.copyWith(error: 'resolve failed: $e', stale: true);
      }
      debugPrint('[overwatch] resolve ${resolve.rpc} failed: $e');
      return false;
    }
    unawaited(refresh());
    return true;
  }

  Future<Map<String, dynamic>> _getJson(String path) async {
    final response = await _client.dio.get<dynamic>(path);
    final data = response.data;
    if (data is Map<String, dynamic>) return data;
    throw FormatException('overwatch: non-map JSON body at $path');
  }

  static String _describe(Object e) {
    if (e is SdkApiException) {
      return '${e.message} (HTTP ${e.statusCode})';
    }
    if (e is DioException) {
      // Dio's built-in message is a multi-sentence essay ("This exception
      // was thrown because the response has a status code of 429 and
      // RequestOptions.validateStatus..."). Overwatch calls dio directly
      // (bypassing SdkApiClient._handleError), so compress here: server
      // user-language message first, then "http <code>", then the type.
      final data = e.response?.data;
      if (data is Map) {
        // Two server shapes: {"message": "..."} (flat) and
        // {"error": {code, message}} (the RPC error envelope — error is a
        // MAP, never cast it to String) and {"error": "..."} (legacy).
        final flat = data['message'];
        if (flat is String && flat.isNotEmpty) return flat;
        final err = data['error'];
        if (err is String && err.isNotEmpty) return err;
        if (err is Map) {
          final nested = err['message'];
          if (nested is String && nested.isNotEmpty) return nested;
        }
      }
      final code = e.response?.statusCode;
      if (code != null) return 'http $code';
      return e.type.name;
    }
    return '$e';
  }

  @override
  void dispose() {
    _disposed = true;
    _initialTimer?.cancel();
    _initialTimer = null;
    _tickTimer?.cancel();
    _tickTimer = null;
    super.dispose();
  }
}

/// Board state (polls while the Overwatch tab is active).
final overwatchProvider =
    StateNotifierProvider<OverwatchNotifier, OverwatchState>((ref) {
      final notifier = OverwatchNotifier(ref.watch(sdkClientProvider));
      // StateNotifierProvider disposes the notifier itself; no extra
      // ref.onDispose (double-dispose asserts in state_notifier).
      return notifier;
    });

/// Drilled-into project ('' / null = board mode). Board -> drill mode is
/// driven by this provider; the BOARD's project scope follows the app-wide
/// project context via [overwatchScopeProjectIdProvider].
final selectedProjectProvider = StateProvider<String?>((ref) => null);

/// The project id overwatch is scoped to:
///  - null (all projects) while the app-wide scope is global;
///  - the drilled project when in drill mode ([selectedProjectProvider]);
///  - otherwise the app-wide project context, resolved WITHOUT starting a
///    new projects fetch: explicit [activeProjectProvider] first, else the
///    daemon-active project mirrored by [currentProjectProvider] (refreshed
///    by the shell on connect — the same pair the top-bar picker renders).
///    null when no project resolves, which reads as the ALL view.
final overwatchScopeProjectIdProvider = Provider<String?>((ref) {
  // App-wide global scope = ALL projects; checked BEFORE drill so the top-bar
  // toggle is never silently overridden by a stale drill selection (B-08 /
  // A-18). The tab also clears the drill on a scope change.
  if (ref.watch(projectScopeProvider) == ProjectScope.global) return null;
  final drilled = ref.watch(selectedProjectProvider);
  if (drilled != null && drilled.isNotEmpty) return drilled;
  final explicit = ref.watch(activeProjectProvider);
  if (explicit != null) return explicit.id;
  final current = ref.watch(currentProjectProvider);
  return current.isActive ? current.id : null;
});

/// Adopt [id] as the app-wide active project so overwatch picks agree with
/// the shell top bar, plans, tasks and sessions. No-op when already active.
///
/// B-01 (bughunt 2026-12-31): the pick used to build a [Project] without
/// `localPath`, so project-scoped Tasks (which scope by `project_dir` under
/// the project's local path) dropped every task. The full catalog row is now
/// resolved from [projectsListProvider] (already-loaded value first, else
/// async fill) so the adopted project carries `localPath`.
void adoptOverwatchActiveProject(
  WidgetRef ref, {
  required String id,
  String? name,
  String? localPath,
  String mode = '',
  String status = 'active',
}) {
  if (id.isEmpty) return;
  final existing = ref.read(activeProjectProvider);
  if (existing?.id == id && (existing?.localPath ?? '').isNotEmpty) return;

  // Prefer the catalog's full row when it is ALREADY loaded (carries
  // localPath and the real name/mode/status). `ref.exists` avoids mounting
  // the autoDispose provider from a tap handler: reading it unconditionally
  // started a projects fetch on every pick (pending HTTP timers in fake-async
  // widget tests) and duplicated the shell top-bar picker's one fetch.
  if (ref.exists(projectsListProvider)) {
    final cached = ref.read(projectsListProvider).valueOrNull;
    if (cached != null) {
      for (final p in cached) {
        if (p.id != id) continue;
        if (existing?.id == id &&
            existing?.localPath == p.localPath &&
            existing?.name == p.name) {
          return;
        }
        ref.read(activeProjectProvider.notifier).state = p;
        return;
      }
    }
  }

  final notifier = ref.read(activeProjectProvider.notifier);
  final fallback = Project(
    id: id,
    name: (name == null || name.isEmpty) ? id : name,
    mode: mode.isEmpty ? 'git' : mode,
    status: status.isEmpty ? 'active' : status,
    localPath: localPath ?? '',
  );
  // R1-12 (bughunt 2026-12-31 iter-2): the guard used to compare only
  // id + localPath, so a same-id placeholder (localPath == '') kept its
  // bare-id name and dropped the real name/mode/status a later pick supplies.
  final changed =
      existing?.id != id ||
      (existing?.localPath ?? '') != fallback.localPath ||
      existing?.name != fallback.name ||
      existing?.mode != fallback.mode ||
      existing?.status != fallback.status;
  if (changed) {
    notifier.state = fallback;
  }
  // No eager catalog fetch here: the shell's top-bar picker watches
  // [projectsListProvider] (so the catalog loads in the real app), and the
  // overwatch tab upgrades a catalog-less active project through a listen
  // when that load lands. An eager future from a tap handler left pending
  // HTTP timers in fake-async widget tests and duplicated the picker's fetch.
}

/// Enter overwatch drill mode on [projectId] (mission-card tap, Enter, or an
/// attention evidence jump).
///
/// R1-01 (bughunt 2026-12-31 iter-2): the drill is a sub-view of project
/// scope — [overwatchScopeProjectIdProvider] and the tab both force the ALL
/// view while the app-wide scope is [ProjectScope.global], so writing only the
/// drill providers from the ALL ("all projects") view was a silent no-op.
/// Entering a drill from global now switches the app-wide scope to project and
/// adopts the project, so the drill actually opens and every other surface
/// (top bar, plans, tasks, sessions) agrees on the project.
void enterOverwatchDrill(
  WidgetRef ref, {
  required String projectId,
  String? name,
  String? localPath,
  String mode = '',
  String status = 'active',
  ProjectMission? mission,
}) {
  if (projectId.isEmpty) return;
  if (ref.read(projectScopeProvider) == ProjectScope.global) {
    ref.read(projectScopeProvider.notifier).state = ProjectScope.project;
  }
  adoptOverwatchActiveProject(
    ref,
    id: projectId,
    name: name,
    localPath: localPath,
    mode: mode,
    status: status,
  );
  ref.read(selectedProjectProvider.notifier).state = projectId;
  if (mission != null) {
    ref.read(selectedMissionProvider.notifier).state = mission;
  }
}

/// Currently selected mission inside the drilled project (detail pane focus
/// for leaf 05's panes).
final selectedMissionProvider = StateProvider<ProjectMission?>((ref) => null);

/// Leaf-07: the selected mission re-anchored to the LATEST poll. The
/// snapshot above freezes the payload at tap time; this derived view keeps
/// the drill panes honest across refreshes (after a resolve the asks/step
/// states in MissionPanes reflect the re-polled OW-C1 payload, falling
/// back to the snapshot when the mission id is no longer served).
final selectedMissionForProvider =
    StateProvider.family<ProjectMission?, String>((ref, goalId) {
      final snapshot = ref.watch(selectedMissionProvider);
      final byProject = ref.watch(overwatchProvider).resultsByProject;
      for (final result in byProject.values) {
        for (final mission in result.missions) {
          if (mission.goal.id == goalId) return mission;
        }
      }
      if (snapshot?.goal.id == goalId) return snapshot;
      return null;
    });

/// Attention feed scoped to the overwatch project scope
/// ([overwatchScopeProjectIdProvider]: drilled project, else app-wide active
/// project, else the local ALL view = every item). Same source as the board
/// asks badges (master Notes: never a second count path).
final attentionProvider = Provider<List<AttentionItem>>((ref) {
  final items = ref.watch(overwatchProvider).attention;
  final projectId = ref.watch(overwatchScopeProjectIdProvider);
  if (projectId == null || projectId.isEmpty) return items;
  return items.where((a) => a.projectId == projectId).toList(growable: false);
});
