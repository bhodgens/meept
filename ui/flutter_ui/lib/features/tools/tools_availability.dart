// Availability for the tools surface: ready / needs config / off / unknown.
//
// The tools hub needs one honest per-tool state, and since 2026-12-30 the
// DAEMON owns the answer: GET /api/v1/capabilities serves
// `{capabilities:[{id, state, reason, checked_at}]}` where state is
// `ready|needs_config|off|unknown` and reason is a short machine-ish
// justification (service presence, a config flag, the sidecar's transport
// error, `unknown: no capability probe`, `unknown: main config unreadable`).
// This file maps that wire vocabulary onto the row model the hub renders and
// does nothing else: it never derives a state from a probe of its own when the
// daemon answered.
//
// `unknown` is a first-class row state, not a flavour of `ready`: nobody could
// check, so the surface says so. A tool the state carries no observation for
// is `unknown` by default — never `ready` by omission ([ToolsAvailabilityState.forTool]).
//
// FALLBACK (older daemon): a daemon that predates the endpoint answers 404
// (or 405). Only then does this client fall back to the LOCAL probes the hub
// used before the endpoint existed, and it records that it did so
// ([ToolsAvailabilityState.source] == [AvailabilitySource.localFallback]).
// Those probes are unchanged:
//
//   calendar  GET /api/v1/calendar/today answering the daemon's permanent
//             503 `{"error":"calendar service not available"}`.
//   kanban    `[kanban].enabled` / `[kanban].sidecar_enabled` off the live
//             config document, plus a sidecar reachability probe whose
//             `KanbanConnectionException` is the "sidecar not running" signal.
//   users     `multiuser.enabled` off the same document.
//
// A tool with no local signal stays `unknown` in fallback mode (with the
// reason saying no local probe exists), because "ready by construction" is
// exactly the guess this file exists to stop making.
//
// ENDPOINT FAILURE (not absent): a 5xx, a transport error or a malformed body
// is NOT an older daemon. The client keeps the LAST KNOWN states (and records
// why they may be stale, [ToolsAvailabilityState.failure]); if there are none
// — the first load failed — every tool becomes `unknown` with that reason.
// It never resets the surface to `ready`.
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/json5_ish.dart' show decodeJson5Object;
import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart' show SdkApiException, ToolCapability;
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../home/tools_dropdown.dart' show kToolEntries;
import '../kanban/kanban_errors.dart' show KanbanConnectionException;
import '../kanban/kanban_provider.dart' show kanbanServiceProvider;

/// The four availability states a tool row can carry.
///
/// The words are the surface's vocabulary (`ready` / `needs config` / `off` /
/// `unknown`); each maps to one of the kit's four [SurfaceTone]s in the hub, so
/// state is never carried by colour alone.
enum ToolAvailability {
  /// The tool's dependencies answered (a real check said so).
  ready('ready'),

  /// A real signal says the tool's service is switched off in configuration.
  needsConfig('needs config'),

  /// A real config flag says the feature is disabled for this daemon.
  off('off'),

  /// Nobody could check: no probe exists, the config was unreadable, or the
  /// endpoint failed before any state was known. The reason says which.
  unknown('unknown');

  const ToolAvailability(this.label);

  /// The word rendered beside the dot.
  final String label;

  /// Key segment for `ValueKey('tool-row-state-<id>')`-style lookups.
  String get slug => label.replaceAll(' ', '-');
}

/// Where the rendered states came from. Kept on the state (not hidden in a
/// log line) so a report or a test can say which answer the surface showed.
enum AvailabilitySource {
  /// The daemon answered GET /api/v1/capabilities (the normal path).
  daemonCapabilities,

  /// The endpoint is absent (older daemon); the local probes ran instead.
  localFallback,

  /// The endpoint is present but failed (5xx / transport / malformed body).
  /// The rows are the last known states, or `unknown` when nothing was ever
  /// known — never a reset to `ready`.
  endpointFailed,
}

/// Maps one served capability state onto the row model.
///
/// Total over the four wire states; an unknown state returns null so a new
/// daemon state never gets guessed at by an older client (the row then stays
/// [ToolAvailability.unknown], which is honest). Switching a case to the wrong
/// enum is caught by test/features/tools/tools_availability_mapping_test.dart.
ToolAvailability? toolAvailabilityForCapabilityState(String state) {
  switch (state) {
    case 'ready':
      return ToolAvailability.ready;
    case 'needs_config':
      return ToolAvailability.needsConfig;
    case 'off':
      return ToolAvailability.off;
    case 'unknown':
      return ToolAvailability.unknown;
  }
  return null;
}

/// Availability per tool id, plus the reason for every observed state.
///
/// [observed] holds the states that were actually observed. A directory id the
/// state carries no observation for is [ToolAvailability.unknown]
/// ([forTool]) — the surface never claims `ready` by omission.
class ToolsAvailabilityState {
  const ToolsAvailabilityState({
    this.observed = const <String, ToolAvailability>{},
    this.notes = const <String, String>{},
    this.probing = false,
    this.source = AvailabilitySource.daemonCapabilities,
    this.failure,
  });

  /// Every directory tool `unknown`, each with the same reason. The honest
  /// answer when nothing could be checked at all.
  factory ToolsAvailabilityState.allUnknown(
    String reason, {
    AvailabilitySource source = AvailabilitySource.endpointFailed,
  }) {
    return ToolsAvailabilityState(
      observed: <String, ToolAvailability>{
        for (final entry in kToolEntries) entry.id: ToolAvailability.unknown,
      },
      notes: <String, String>{
        for (final entry in kToolEntries) entry.id: reason,
      },
      source: source,
      failure: reason,
    );
  }

  final Map<String, ToolAvailability> observed;

  /// Why, in the daemon's own words (a config flag name, a 503 body, the
  /// sidecar's transport error, or an `unknown: ...` explanation).
  final Map<String, String> notes;

  /// True while a probe pass is in flight.
  final bool probing;

  /// Which answer this state is (daemon capabilities vs local fallback vs a
  /// failed endpoint serving last-known rows).
  final AvailabilitySource source;

  /// Why the last capabilities request failed, when it did. Non-null means the
  /// rows are last-known (or unknown) and may be stale — the surface shows
  /// this instead of pretending the answer is current.
  final String? failure;

  ToolAvailability forTool(String id) =>
      observed[id] ?? ToolAvailability.unknown;

  String? noteFor(String id) => notes[id];

  /// Count of directory tools in [availability] (topbar pills).
  int count(ToolAvailability availability) =>
      kToolEntries.where((entry) => forTool(entry.id) == availability).length;

  ToolsAvailabilityState copyWith({
    Map<String, ToolAvailability>? observed,
    Map<String, String>? notes,
    bool? probing,
    AvailabilitySource? source,
    String? failure,
    bool clearFailure = false,
  }) {
    return ToolsAvailabilityState(
      observed: observed ?? this.observed,
      notes: notes ?? this.notes,
      probing: probing ?? this.probing,
      source: source ?? this.source,
      failure: clearFailure ? null : (failure ?? this.failure),
    );
  }
}

/// Folds the daemon's capability rows into the row model.
///
/// A row with an unknown wire state, or with an id that is not a directory
/// tool, is ignored (never guessed — the row stays `unknown`). A non-empty
/// reason becomes the tool's note.
ToolsAvailabilityState availabilityFromCapabilities(List<ToolCapability> rows) {
  final known = <String>{for (final entry in kToolEntries) entry.id};
  final observed = <String, ToolAvailability>{};
  final notes = <String, String>{};
  for (final row in rows) {
    if (!known.contains(row.id)) continue;
    final state = toolAvailabilityForCapabilityState(row.state);
    if (state == null) continue;
    observed[row.id] = state;
    if (row.reason.isNotEmpty) notes[row.id] = row.reason;
  }
  return ToolsAvailabilityState(observed: observed, notes: notes);
}

/// Reads [ToolsAvailabilityState] from the daemon's capabilities endpoint.
///
/// 404/405 means the endpoint is absent (older daemon) and the local probes
/// run. Any other failure keeps the last known states, or reports `unknown`
/// with the reason when nothing was known yet. One pass per call; the hub
/// triggers a pass when it mounts and when the operator refreshes.
class ToolsAvailabilityController
    extends StateNotifier<ToolsAvailabilityState> {
  ToolsAvailabilityController(this._ref)
    : super(const ToolsAvailabilityState());

  final Ref _ref;

  /// Ask the daemon. Never throws.
  Future<void> probe() async {
    if (state.probing) return;
    state = state.copyWith(probing: true);

    try {
      final rows = await _ref.read(sdkClientProvider).getCapabilities();
      if (!mounted) return;
      state = availabilityFromCapabilities(
        rows,
      ).copyWith(probing: false, clearFailure: true);
      return;
    } on SdkApiException catch (e) {
      if (!mounted) return;
      // 404/405: an older daemon without the endpoint. That is the ONLY
      // case the local probes run in; the state records the fallback.
      if (e.statusCode == 404 || e.statusCode == 405) {
        final fallback = await _probeLocal();
        if (!mounted) return;
        state = fallback.copyWith(
          probing: false,
          source: AvailabilitySource.localFallback,
        );
        return;
      }
      // The endpoint exists and failed. NOT an older daemon: never fall back
      // (local probes would answer a different question) and never reset to
      // ready.
      state = _endpointFailed(
        'capabilities endpoint failed: ${e.statusCode > 0 ? 'HTTP ${e.statusCode}' : e.message}',
      );
      return;
    } catch (e) {
      if (!mounted) return;
      state = _endpointFailed(
        surfaceErrorLine(
          'capabilities endpoint unreachable: ${surfaceErrorLine(e)}',
        ),
      );
    }
  }

  /// The state to render when the capabilities request failed.
  ///
  /// Last known states are kept (a stale row is still better than a confident
  /// lie) and [ToolsAvailabilityState.failure] carries why. With nothing ever
  /// observed — the first load failed — every tool is `unknown` with that
  /// reason.
  ToolsAvailabilityState _endpointFailed(String reason) {
    if (state.observed.isEmpty) {
      return ToolsAvailabilityState.allUnknown(reason);
    }
    return state.copyWith(
      probing: false,
      source: AvailabilitySource.endpointFailed,
      failure: reason,
    );
  }

  /// The pre-endpoint derivation, kept ONLY as the older-daemon fallback.
  /// Same three signals as before, same honest limits: a probe that fails for
  /// a reason we cannot name leaves the tool `unknown`, never `ready`.
  Future<ToolsAvailabilityState> _probeLocal() async {
    final observed = <String, ToolAvailability>{};
    final notes = <String, String>{};

    final config = await _readMainConfig();
    if (!mounted) {
      return const ToolsAvailabilityState(
        source: AvailabilitySource.localFallback,
      );
    }
    if (config == null) {
      // The document could not be read or parsed. Neither config-derived tool
      // has a signal, and dialling the sidecar blind would be a guess too, so
      // both are `unknown` with the reason — never `ready`.
      for (final id in const ['users', 'kanban']) {
        observed[id] = ToolAvailability.unknown;
        notes[id] = 'unknown: main config unreadable';
      }
    } else {
      _readUsersFlag(config, observed, notes);
      _readKanbanFlags(config, observed, notes);
    }

    // The sidecar probe only runs when the config did not already decide the
    // tool's state (a configured-off kanban must not dial a socket).
    if (!observed.containsKey('kanban')) {
      await _probeKanbanSidecar(observed, notes);
      if (!mounted) {
        return const ToolsAvailabilityState(
          source: AvailabilitySource.localFallback,
        );
      }
    }

    await _probeCalendar(observed, notes);
    if (!mounted) {
      return const ToolsAvailabilityState(
        source: AvailabilitySource.localFallback,
      );
    }

    // Everything the local probes have no signal for is `unknown` — the same
    // answer the daemon gives for tools it cannot probe.
    for (final entry in kToolEntries) {
      observed.putIfAbsent(entry.id, () => ToolAvailability.unknown);
      notes.putIfAbsent(
        entry.id,
        () => 'unknown: no local probe on this daemon',
      );
    }

    return ToolsAvailabilityState(
      observed: observed,
      notes: notes,
      source: AvailabilitySource.localFallback,
    );
  }

  /// The live daemon config document, or null when it cannot be read (no
  /// signal — never an invented state).
  Future<Map<String, dynamic>?> _readMainConfig() async {
    try {
      final file = await _ref.read(sdkClientProvider).getMainConfig();
      return decodeJson5Object(file.content);
    } catch (_) {
      return null;
    }
  }

  /// `multiuser.enabled` (default FALSE) is the flag the users panel reports:
  /// when it is not true, multi-user awareness is off for this daemon.
  void _readUsersFlag(
    Map<String, dynamic> config,
    Map<String, ToolAvailability> observed,
    Map<String, String> notes,
  ) {
    final multiuser = config['multiuser'];
    final enabled = multiuser is Map && multiuser['enabled'] == true;
    if (enabled) {
      observed['users'] = ToolAvailability.ready;
      return;
    }
    observed['users'] = ToolAvailability.off;
    notes['users'] = 'multi-user is off (multiuser.enabled = false)';
  }

  /// `[kanban].enabled` and `[kanban].sidecar_enabled` are DEFAULT-ON opt-out
  /// flags, so only an explicit `false` is a state. The board itself renders
  /// the same pair as its fix (`set [kanban].enabled=true and
  /// [kanban].sidecar_enabled=true`).
  void _readKanbanFlags(
    Map<String, dynamic> config,
    Map<String, ToolAvailability> observed,
    Map<String, String> notes,
  ) {
    final kanban = config['kanban'];
    final enabled = !(kanban is Map && kanban['enabled'] == false);
    final sidecar = !(kanban is Map && kanban['sidecar_enabled'] == false);
    if (enabled && sidecar) return;
    observed['kanban'] = ToolAvailability.needsConfig;
    notes['kanban'] = enabled
        ? 'kanban sidecar is switched off (kanban.sidecar_enabled = false)'
        : 'kanban is switched off (kanban.enabled = false)';
  }

  /// Transport failure to the loopback sidecar is the "sidecar not running"
  /// signal; every other failure (disabled RPC, bad token, unparsable body)
  /// is not a configuration state we can honestly name, so the row is
  /// `unknown` with the failure named.
  Future<void> _probeKanbanSidecar(
    Map<String, ToolAvailability> observed,
    Map<String, String> notes,
  ) async {
    try {
      await _ref.read(kanbanServiceProvider).listBoards();
      observed['kanban'] = ToolAvailability.ready;
    } on KanbanConnectionException catch (e) {
      observed['kanban'] = ToolAvailability.needsConfig;
      notes['kanban'] = 'kanban sidecar not reachable: ${e.message}';
    } catch (e) {
      observed['kanban'] = ToolAvailability.unknown;
      notes['kanban'] = surfaceErrorLine(
        'unknown: kanban sidecar probe failed (${surfaceErrorLine(e)})',
      );
    }
  }

  /// The calendar's permanent 503 is the one wire signal for a switched-off
  /// calendar service; a 500 or a transport failure is NOT a config state, so
  /// the row is `unknown` with the failure named.
  Future<void> _probeCalendar(
    Map<String, ToolAvailability> observed,
    Map<String, String> notes,
  ) async {
    try {
      await _ref.read(sdkClientProvider).getCalendarTodayRaw();
      observed['calendar'] = ToolAvailability.ready;
    } on SdkApiException catch (e) {
      if (!e.isServiceUnavailable) {
        observed['calendar'] = ToolAvailability.unknown;
        notes['calendar'] =
            'unknown: calendar probe failed (HTTP ${e.statusCode}); a non-503 '
            'is not a config signal';
        return;
      }
      observed['calendar'] = ToolAvailability.needsConfig;
      notes['calendar'] = e.serverMessage ?? 'calendar service not available';
    } catch (e) {
      observed['calendar'] = ToolAvailability.unknown;
      notes['calendar'] = surfaceErrorLine(
        'unknown: calendar probe failed (${surfaceErrorLine(e)})',
      );
    }
  }
}

/// The availability the tools surface renders. Read it with `ref.watch`; call
/// `probe()` after mount and on refresh.
final toolsAvailabilityProvider =
    StateNotifierProvider<ToolsAvailabilityController, ToolsAvailabilityState>(
      (ref) => ToolsAvailabilityController(ref),
    );
