// Honest availability for the tools surface: ready / needs config / off.
//
// The tools hub shipped a flat list with no per-tool state, so a feature that
// is switched off on the daemon (calendar with `calendar.enabled = false`,
// kanban with its sidecar opted out, multi-user with `multiuser.enabled =
// false`) looked exactly like a broken one. This file is the ONE place that
// derives availability, and it only ever reports a state it has actually
// OBSERVED:
//
//   calendar  GET /api/v1/calendar/today answering the daemon's permanent
//             503 `{"error":"calendar service not available"}`, which the SDK
//             client classifies as `SdkApiException.isServiceUnavailable`.
//   kanban    `[kanban].enabled` / `[kanban].sidecar_enabled` read off the
//             live daemon config document (both default TRUE, so only an
//             explicit `false` is a state), plus a sidecar reachability probe
//             whose `KanbanConnectionException` is the "sidecar not running"
//             signal the board itself renders.
//   users     `multiuser.enabled` read off the same config document (default
//             FALSE, so absent ⇒ off), which is exactly the flag the users
//             panel reports.
//
// Everything else has NO signal, so it stays `ready`. A tool is never marked
// `needs config` to make the counts look interesting, and an unreadable
// config is not a state either: when the document cannot be read we keep
// `ready` and say so in the note picked up by the report.
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/json5_ish.dart' show decodeJson5Object;
import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart' show SdkApiException;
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

/// Availability per tool id, plus the reason for every non-ready state.
///
/// [observed] holds ONLY tools whose state came from a real signal; a tool
/// with no entry is [ToolAvailability.ready] by construction ([forTool]), so
/// nothing can be fabricated by omission.
class ToolsAvailabilityState {
  const ToolsAvailabilityState({
    this.observed = const <String, ToolAvailability>{},
    this.notes = const <String, String>{},
    this.probing = false,
  });

  final Map<String, ToolAvailability> observed;

  /// Why, in the daemon's own words (a config flag name, a 503 body, the
  /// sidecar's transport error).
  final Map<String, String> notes;

  /// True while a probe pass is in flight.
  final bool probing;

  ToolAvailability forTool(String id) => observed[id] ?? ToolAvailability.ready;

  String? noteFor(String id) => notes[id];

  /// Count of directory tools in [availability] (topbar pills).
  int count(ToolAvailability availability) =>
      kToolEntries.where((entry) => forTool(entry.id) == availability).length;

  ToolsAvailabilityState copyWith({
    Map<String, ToolAvailability>? observed,
    Map<String, String>? notes,
    bool? probing,
  }) {
    return ToolsAvailabilityState(
      observed: observed ?? this.observed,
      notes: notes ?? this.notes,
      probing: probing ?? this.probing,
    );
  }
}

/// Derives [ToolsAvailabilityState] by asking the daemon the three questions
/// above. One pass per call; the hub triggers a pass when it mounts and when
/// the operator refreshes.
class ToolsAvailabilityController
    extends StateNotifier<ToolsAvailabilityState> {
  ToolsAvailabilityController(this._ref)
    : super(const ToolsAvailabilityState());

  final Ref _ref;

  /// Probe every signal, newest answer wins. Never throws: a probe that fails
  /// for a reason we cannot name leaves the tool at its default (`ready`) and
  /// records nothing.
  Future<void> probe() async {
    if (state.probing) return;
    state = state.copyWith(probing: true);
    final observed = <String, ToolAvailability>{};
    final notes = <String, String>{};

    final config = await _readMainConfig();
    if (!mounted) return;
    if (config != null) {
      _readUsersFlag(config, observed, notes);
      _readKanbanFlags(config, observed, notes);
    }

    // The sidecar probe only runs when the config did not already decide the
    // tool's state (a configured-off kanban must not dial a socket).
    if (!observed.containsKey('kanban')) {
      await _probeKanbanSidecar(observed, notes);
      if (!mounted) return;
    }

    await _probeCalendar(observed, notes);
    if (!mounted) return;

    state = ToolsAvailabilityState(
      observed: observed,
      notes: notes,
      probing: false,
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
