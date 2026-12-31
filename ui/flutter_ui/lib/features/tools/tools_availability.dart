// Availability for the tools surface: ready / needs config / off.
//
// The tools hub needs one honest per-tool state, and since 2026-12-30 the
// DAEMON owns the answer: GET /api/v1/capabilities serves
// `{capabilities:[{id, state, reason, checked_at}]}` where state is
// `ready|needs_config|off` and reason is a short machine-ish justification
// (service presence, a config flag, the sidecar's transport error, or
// `unknown: no capability probe`). This file maps that wire vocabulary onto
// the row model the hub renders and does nothing else: it never derives a
// state from a probe of its own when the daemon answered.
//
// FALLBACK (older daemon): a daemon that predates the endpoint answers 404.
// Only then does this client fall back to the LOCAL probes the hub used
// before the endpoint existed, and it records that it did so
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
// Everything else has no local signal, so in fallback mode it stays `ready`
// by construction — exactly as before. Any OTHER failure (transport, 500,
// malformed body) is not a state either: the rows keep the ready-by-default
// shape and nothing is invented.
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/json5_ish.dart' show decodeJson5Object;
import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart' show SdkApiException, ToolCapability;
import '../home/tools_dropdown.dart' show kToolEntries;
import '../kanban/kanban_errors.dart' show KanbanConnectionException;
import '../kanban/kanban_provider.dart' show kanbanServiceProvider;

/// The three availability states a tool row can carry.
///
/// The words are the surface's vocabulary (`ready` / `needs config` / `off`);
/// each maps to one of the kit's four [SurfaceTone]s in the hub, so state is
/// never carried by colour alone.
enum ToolAvailability {
  /// The tool's dependencies answered (or there is nothing to ask).
  ready('ready'),

  /// A real signal says the tool's service is switched off in configuration.
  needsConfig('needs config'),

  /// A real config flag says the feature is disabled for this daemon.
  off('off');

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
}

/// Maps one served capability state onto the row model.
///
/// Total over the three wire states; an unknown state returns null so a new
/// daemon state never gets guessed at by an older client. Switching `off`
/// (or any case) to the wrong enum is caught by
/// test/features/tools/tools_availability_mapping_test.dart.
ToolAvailability? toolAvailabilityForCapabilityState(String state) {
  switch (state) {
    case 'ready':
      return ToolAvailability.ready;
    case 'needs_config':
      return ToolAvailability.needsConfig;
    case 'off':
      return ToolAvailability.off;
  }
  return null;
}

/// Availability per tool id, plus the reason for every observed state.
///
/// [observed] holds the states the daemon served; a directory id the daemon
/// did not mention is [ToolAvailability.ready] by construction ([forTool]),
/// so nothing can be fabricated by omission.
class ToolsAvailabilityState {
  const ToolsAvailabilityState({
    this.observed = const <String, ToolAvailability>{},
    this.notes = const <String, String>{},
    this.probing = false,
    this.source = AvailabilitySource.daemonCapabilities,
  });

  final Map<String, ToolAvailability> observed;

  /// Why, in the daemon's own words (a config flag name, a 503 body, the
  /// sidecar's transport error, or `unknown: no capability probe`).
  final Map<String, String> notes;

  /// True while a probe pass is in flight.
  final bool probing;

  /// Which answer this state is (daemon capabilities vs local fallback).
  final AvailabilitySource source;

  ToolAvailability forTool(String id) => observed[id] ?? ToolAvailability.ready;

  String? noteFor(String id) => notes[id];

  /// Count of directory tools in [availability] (topbar pills).
  int count(ToolAvailability availability) =>
      kToolEntries.where((entry) => forTool(entry.id) == availability).length;

  ToolsAvailabilityState copyWith({
    Map<String, ToolAvailability>? observed,
    Map<String, String>? notes,
    bool? probing,
    AvailabilitySource? source,
  }) {
    return ToolsAvailabilityState(
      observed: observed ?? this.observed,
      notes: notes ?? this.notes,
      probing: probing ?? this.probing,
      source: source ?? this.source,
    );
  }
}

/// Folds the daemon's capability rows into the row model.
///
/// A row with an unknown state, or with an id that is not a directory tool, is
/// ignored (never guessed). A non-empty reason becomes the tool's note.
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

/// Reads [ToolsAvailabilityState] from the daemon's capabilities endpoint,
/// falling back to the local probes only when the endpoint is absent.
///
/// One pass per call; the hub triggers a pass when it mounts and when the
/// operator refreshes.
class ToolsAvailabilityController
    extends StateNotifier<ToolsAvailabilityState> {
  ToolsAvailabilityController(this._ref)
    : super(const ToolsAvailabilityState());

  final Ref _ref;

  /// Ask the daemon. Never throws: a failure we cannot classify leaves the
  /// default (every row ready) and records nothing.
  Future<void> probe() async {
    if (state.probing) return;
    state = state.copyWith(probing: true);

    try {
      final rows = await _ref.read(sdkClientProvider).getCapabilities();
      if (!mounted) return;
      state = availabilityFromCapabilities(rows).copyWith(probing: false);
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
      state = const ToolsAvailabilityState();
    } catch (_) {
      if (!mounted) return;
      state = const ToolsAvailabilityState();
    }
  }

  /// The pre-endpoint derivation, kept ONLY as the older-daemon fallback.
  /// Same three signals as before, same honest limits: a probe that fails
  /// for a reason we cannot name leaves the tool at its default (`ready`).
  Future<ToolsAvailabilityState> _probeLocal() async {
    final observed = <String, ToolAvailability>{};
    final notes = <String, String>{};

    final config = await _readMainConfig();
    if (!mounted) {
      return const ToolsAvailabilityState(
        source: AvailabilitySource.localFallback,
      );
    }
    if (config != null) {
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
  /// is not a configuration state we can honestly name.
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
    } catch (_) {
      // Not a state we can name — leave the tool at ready.
    }
  }

  /// The calendar's permanent 503 is the one wire signal for a switched-off
  /// calendar service; a 500 or a transport failure is NOT a config state.
  Future<void> _probeCalendar(
    Map<String, ToolAvailability> observed,
    Map<String, String> notes,
  ) async {
    try {
      await _ref.read(sdkClientProvider).getCalendarTodayRaw();
      observed['calendar'] = ToolAvailability.ready;
    } on SdkApiException catch (e) {
      if (!e.isServiceUnavailable) return;
      observed['calendar'] = ToolAvailability.needsConfig;
      notes['calendar'] = e.serverMessage ?? 'calendar service not available';
    } catch (_) {
      // Not a state we can name — leave the tool at ready.
    }
  }
}

/// The availability the tools surface renders. Read it with `ref.watch`; call
/// `probe()` after mount and on refresh.
final toolsAvailabilityProvider =
    StateNotifierProvider<ToolsAvailabilityController, ToolsAvailabilityState>(
      (ref) => ToolsAvailabilityController(ref),
    );
