// voice_page.dart - the voice feature page (voice-local-leg leaf 13b).
//
// GUI half of push-to-talk parity: drives the SAME voice.local.* RPC
// control plane as the TUI (leaf 13a) and the CLI, through the daemon's
// HTTP bus/call bridge. Employee picker + start button (voice.local.open),
// a 2s live status poll (voice.local.status, both legs), and an end
// button per live call (voice.local.end).
//
// Error envelopes surface VERBATIM: every [VoiceServiceException]
// message is the daemon's own string (e.g. the disabled-leg refusal
// "voice: local leg is disabled" when voice.local.enabled=false) and is
// rendered as-is, never re-mapped.
import 'dart:async';
import 'dart:math';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../core/poll_guard.dart';
import '../../providers/providers.dart';
import '../../services/voice_audio.dart';
import '../../services/voice_service.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/command_menu.dart';
import '../../widgets/tool_panel_shell.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;

/// Poll cadence for the live status list (leaf 13b T2: 2s).
const Duration voiceStatusPollInterval = Duration(seconds: 2);

/// Rendered telemetry rows kept per call (bughunt C-12): the feed buffer
/// is bounded so a chatty call cannot grow the widget tree forever.
const int voiceEventFeedMaxRows = 200;

/// Voice page state held by [VoicePageNotifier].
class VoicePageState {
  /// Employees offered by the picker (employee roster ids/names).
  final List<Map<String, String>> employees;

  /// Live calls from the latest voice.local.status snapshot (both legs).
  final List<VoiceSessionRow> sessions;

  final bool isLoading;
  final bool opening;

  /// The daemon's verbatim error envelope message, or null. Rendered
  /// as-is; the GUI never re-maps it.
  final String? error;

  /// Last one-line status note (start/end outcomes).
  final String? note;

  /// The opening-lane / inbound-hold status line (leaf 10 parity, the
  /// GUI half of the TUI's status-bar element), or null until the first
  /// config fetch resolves. A failed fetch stays null and renders
  /// nothing - the status surface never invents state.
  final String? openingStatus;

  /// Telemetry rows per live call (bughunt C-12), call_id -> newest-last
  /// lines from the bounded voice.local.events poller. The map carries
  /// ONLY live calls; a call that leaves the status snapshot drops its
  /// subscription and its rows on the next status refresh.
  final Map<String, List<VoiceEventRow>> events;

  /// Call ids whose ring produced a haru_leg_attached event (bughunt
  /// C-4/G-4 parity): the row's leg column renders "local haru" instead
  /// of plain "local" — the GUI mirror of the TUI's
  /// VoiceSessionModel.ApplyHaruEvent leg flip (internal/tui/models/
  /// voice.go). Derived from the same telemetry ring the feed renders;
  /// cleared when the call leaves the status snapshot.
  final Set<String> haruAttached;

  const VoicePageState({
    this.employees = const [],
    this.sessions = const [],
    this.isLoading = false,
    this.opening = false,
    this.error,
    this.note,
    this.openingStatus,
    this.events = const {},
    this.haruAttached = const {},
  });

  @override
  String toString() => 'VoicePageState(openingStatus: $openingStatus)';

  VoicePageState copyWith({
    List<Map<String, String>>? employees,
    List<VoiceSessionRow>? sessions,
    bool? isLoading,
    bool? opening,
    Object? error = _unset,
    Object? note = _unset,
    Object? openingStatus = _unset,
    Map<String, List<VoiceEventRow>>? events,
    Set<String>? haruAttached,
  }) {
    return VoicePageState(
      employees: employees ?? this.employees,
      sessions: sessions ?? this.sessions,
      isLoading: isLoading ?? this.isLoading,
      opening: opening ?? this.opening,
      error: identical(error, _unset) ? this.error : (error as String?),
      note: identical(note, _unset) ? this.note : (note as String?),
      openingStatus: identical(openingStatus, _unset)
          ? this.openingStatus
          : (openingStatus as String?),
      events: events ?? this.events,
      haruAttached: haruAttached ?? this.haruAttached,
    );
  }
}

const _unset = Object();

/// StateNotifier driving the voice page: employee list, start, 2s status
/// poll, per-session end.
///
/// The status poll is visibility-gated (POL-03): the constructor starts
/// NO requests and arms NO timers — [setPollingActive] is driven by the
/// page's mount/visibility (same contract as overwatch_provider /
/// execution_runs_provider), so the 2s cadence runs only while the page
/// is actually visible and costs zero when the app is elsewhere.
///
/// rl-polls additions on top of that gate: the cadence is a jittered
/// ticker (+/-15%, [PollJitterTicker]), a tick that lands while the
/// previous status request is unresolved is DROPPED ([PollGuard]), and
/// the per-call telemetry subscriptions are paused/resumed with the page
/// so their (now 1s) cadence never runs behind a hidden page either.
class VoicePageNotifier extends StateNotifier<VoicePageState> {
  VoicePageNotifier({
    required this.voiceService,
    this.employeeLister,
    this._random,
  }) : super(const VoicePageState(isLoading: true));

  final VoiceServiceContract voiceService;

  /// Employee-list seam. Defaults to the employee roster
  /// (SdkApiClient.listEmployees) via [rosterEmployeeLister]; tests
  /// inject a fake.
  final Future<List<Map<String, dynamic>>> Function()? employeeLister;

  /// Seed seam for the poller jitter RNG (tests inject a seeded Random).
  final Random? _random;

  late final PollJitterTicker _pollTicker = PollJitterTicker(
    interval: voiceStatusPollInterval,
    onTick: () => unawaited(_polledRefreshStatus()),
    random: _random,
  );

  /// Single-flight latch for the status poll tick (rl-polls): a tick that
  /// fires while the previous status() is unresolved is dropped.
  final PollGuard _statusGuard = PollGuard();

  Timer? _firstTickTimer;
  bool _disposed = false;
  bool _pollingActive = false;

  /// One-time bootstrap flag: employees + opening status load on the
  /// first activation, never again (re-entry refreshes status only).
  bool _bootstrapped = false;

  final Map<String, VoiceEventsSubscription> _eventSubs = {};

  /// True while the visibility-gated 2s poll cadence is armed (test pin).
  @visibleForTesting
  bool get isPollingActive => _pollingActive;

  /// True while the page owns at least one telemetry subscription (test
  /// pin for the visibility pause/resume contract).
  @visibleForTesting
  int get telemetrySubscriptionCount => _eventSubs.length;

  /// True when every owned telemetry subscription is armed (test pin).
  @visibleForTesting
  bool get allTelemetryActive =>
      _eventSubs.values.every((s) => s.isActive) && _eventSubs.isNotEmpty;

  /// The jittered status-poll intervals scheduled so far (test pin for the
  /// cadence and its +/-15% bounds).
  @visibleForTesting
  List<Duration> get statusPollIntervals => _pollTicker.scheduledIntervals;

  void _checkMounted() {
    assert(() {
      if (_disposed) {
        throw StateError('VoicePageNotifier was used after dispose');
      }
      return true;
    }());
  }

  /// Page-driven pause/resume seam (POL-03). Activation arms the 2s
  /// cadence with a short first tick (1s); deactivation cancels both
  /// timers but keeps the cached state so re-entry is instant.
  /// Idempotent: repeated calls with the same value are no-ops.
  ///
  /// The first tick is a timer, not a synchronous refresh: a mount-time
  /// HTTP call would leave a Dio timeout timer pending at teardown (the
  /// documented overwatch_provider.dart rationale). A pending fake-async
  /// timer that dispose() cancels is clean; an in-flight request is not.
  ///
  /// rl-polls: activation/deactivation also starts/pauses every per-call
  /// telemetry subscription, so the 1s ring polls cost nothing while the
  /// page is hidden.
  void setPollingActive(bool active) {
    if (_disposed || _pollingActive == active) return;
    _pollingActive = active;
    if (active) {
      _firstTickTimer?.cancel();
      _firstTickTimer = Timer(const Duration(seconds: 1), () {
        _firstTickTimer = null;
        if (!_pollingActive || _disposed) return;
        if (!_bootstrapped) {
          _bootstrapped = true;
          unawaited(_loadEmployees());
          unawaited(_refreshOpeningStatus());
        }
        // Guarded like every other tick: the bootstrap refresh is load too,
        // and a status request that is still open when the first periodic
        // tick fires must not be stacked on.
        unawaited(_polledRefreshStatus());
      });
      _pollTicker.start();
      for (final sub in _eventSubs.values) {
        sub.setActive(true);
      }
    } else {
      _firstTickTimer?.cancel();
      _firstTickTimer = null;
      _pollTicker.pause();
      for (final sub in _eventSubs.values) {
        sub.setActive(false);
      }
    }
  }

  @override
  void dispose() {
    _disposed = true;
    _pollTicker.dispose();
    _firstTickTimer?.cancel();
    for (final sub in _eventSubs.values) {
      sub.stop();
    }
    _eventSubs.clear();
    super.dispose();
  }

  /// One poll TICK of the status list, single-flight (rl-polls): a tick
  /// that fires while the previous poll's status() is unresolved is
  /// dropped instead of stacking a second GET. Explicit refreshes
  /// ([startCall]/[endCall]/[refresh]) deliberately bypass this latch —
  /// those are user actions, not ticks.
  Future<void> _polledRefreshStatus() async {
    if (_disposed || !_pollingActive) return;
    await _statusGuard.run(_refreshStatus);
  }

  /// One opening-status fetch: the daemon's main config through
  /// [VoiceServiceContract.mainConfigRaw], parsed by
  /// parseVoiceOpeningStatusInput, rendered by voiceOpeningStatusLine -
  /// the GUI half of the TUI's status-bar opening element (leaf 10
  /// parity). Display-only: fetched once at construction and on the
  /// manual refresh action, no poll loop (a config toggle shows up on
  /// the next page mount, matching the TUI's construction-time read).
  /// Any failure leaves the line null and renders nothing - a failed
  /// status surface never invents state and never surfaces as an error
  /// (the call plane's own errors own the error row).
  Future<void> _refreshOpeningStatus() async {
    _checkMounted();
    try {
      final raw = await voiceService.mainConfigRaw();
      if (_disposed) return;
      final input = parseVoiceOpeningStatusInput(raw);
      state = state.copyWith(
        openingStatus: input == null
            ? null
            : voiceOpeningStatusLine(
                enabled: input.enabled,
                holdMs: input.holdMs,
                cls: input.cls,
              ),
      );
    } catch (_) {
      if (_disposed) return;
      state = state.copyWith(openingStatus: null);
    }
  }

  /// Employees for the picker, from the employee roster (the same list
  /// `meept voice local --list` shows). Roster failure degrades to an
  /// empty picker with a note - the voice RPC plane itself stays usable
  /// (open still accepts any employee id the daemon knows).
  Future<void> _loadEmployees() async {
    _checkMounted();
    final lister = employeeLister;
    if (lister == null) {
      state = state.copyWith(isLoading: false);
      return;
    }
    try {
      final raw = await lister();
      final employees = raw
          .map(
            (e) => {
              'id': (e['id'] as String?) ?? '',
              'name': (e['name'] as String?) ?? (e['id'] as String?) ?? '',
            }.cast<String, String>(),
          )
          .where((e) => e['id']!.isNotEmpty)
          .toList(growable: false);
      _checkMounted();
      state = state.copyWith(employees: employees, isLoading: false);
    } catch (e) {
      _checkMounted();
      // Roster is best-effort only; never block the voice plane on it.
      state = state.copyWith(
        isLoading: false,
        note: 'employee list unavailable - type an employee id below',
      );
    }
  }

  /// One voice.local.status refresh. An error here does NOT kill the
  /// poll: the next tick retries (transient daemon reconnects are
  /// normal), the message just surfaces until the next good snapshot.
  /// Each good snapshot reconciles the telemetry subscriptions against
  /// the live call set (bughunt C-12): new call ids gain a bounded
  /// poller, vanished call ids lose theirs (and their rendered rows).
  Future<void> _refreshStatus() async {
    _checkMounted();
    try {
      final sessions = await voiceService.status();
      if (_disposed) return;
      _reconcileEventSubscriptions(sessions);
      state = state.copyWith(sessions: sessions, error: null);
    } on VoiceServiceException catch (e) {
      if (_disposed) return;
      state = state.copyWith(error: e.message);
    } catch (e) {
      if (_disposed) return;
      state = state.copyWith(error: surfaceErrorLine(e));
    }
  }

  /// Start/stop the per-call telemetry pollers so they exactly cover the
  /// live call set (bughunt C-12). Rows append into state.events keyed
  /// by call id (newest last, bounded).
  void _reconcileEventSubscriptions(List<VoiceSessionRow> sessions) {
    final live = <String>{};
    for (final row in sessions) {
      if (row.callId.isEmpty) continue;
      live.add(row.callId);
      if (!_eventSubs.containsKey(row.callId)) {
        final sub = VoiceEventsSubscription(
          voiceService: voiceService,
          callId: row.callId,
          onRows: (rows) => _appendEventRows(row.callId, rows),
        )..start();
        _eventSubs[row.callId] = sub;
      }
    }
    for (final id in _eventSubs.keys.toList(growable: false)) {
      if (!live.contains(id)) {
        _eventSubs.remove(id)?.stop();
        final events = Map.of(state.events)..remove(id);
        final haru = Set.of(state.haruAttached)..remove(id);
        state = state.copyWith(events: events, haruAttached: haru);
      }
    }
  }

  /// Append one poll batch to a call's telemetry feed (newest last),
  /// keeping the rendered buffer bounded. A haru_leg_attached row in the
  /// batch also flips the call's leg column to "local haru" (C-4/G-4:
  /// the GUI half of the TUI's ApplyHaruEvent leg flip — same ring, same
  /// state, same status semantics).
  void _appendEventRows(String callId, List<VoiceEventRow> rows) {
    if (_disposed) return;
    final existing = state.events[callId] ?? const <VoiceEventRow>[];
    final merged = <VoiceEventRow>[...existing, ...rows];
    if (merged.length > voiceEventFeedMaxRows) {
      merged.removeRange(0, merged.length - voiceEventFeedMaxRows);
    }
    final events = Map.of(state.events)..[callId] = List.unmodifiable(merged);
    final sawHaruAttach = rows.any((r) => r.kind == 'haru_leg_attached');
    if (sawHaruAttach) {
      final haru = Set.of(state.haruAttached)..add(callId);
      state = state.copyWith(events: events, haruAttached: haru);
    } else {
      state = state.copyWith(events: events);
    }
  }

  /// voice.local.open for the picked employee, then an immediate status
  /// refresh so the new call row appears without waiting a tick.
  Future<void> startCall(String employeeId, String label) async {
    _checkMounted();
    if (employeeId.isEmpty) {
      state = state.copyWith(note: 'pick or type an employee id first');
      return;
    }
    state = state.copyWith(opening: true, error: null, note: null);
    try {
      final open = await voiceService.open(employeeId, label);
      if (_disposed) return;
      state = state.copyWith(
        opening: false,
        note: 'call ${open.callId} open (session ${open.sessionId})',
      );
      await _refreshStatus();
    } on VoiceServiceException catch (e) {
      if (_disposed) return;
      // Verbatim pass-through: this is the named refusal surface
      // (disabled leg, unknown employee, busy, duplicate).
      state = state.copyWith(opening: false, error: e.message);
    } catch (e) {
      if (_disposed) return;
      state = state.copyWith(opening: false, error: surfaceErrorLine(e));
    }
  }

  /// voice.local.end for one call row, then refresh.
  Future<void> endCall(String callId) async {
    _checkMounted();
    try {
      await voiceService.end(callId);
      if (_disposed) return;
      state = state.copyWith(note: 'call $callId ended');
      await _refreshStatus();
    } on VoiceServiceException catch (e) {
      if (_disposed) return;
      state = state.copyWith(error: e.message);
    } catch (e) {
      if (_disposed) return;
      state = state.copyWith(error: surfaceErrorLine(e));
    }
  }

  /// Manual refresh (the shell's refresh action).
  Future<void> refresh() async {
    _checkMounted();
    await _refreshStatus();
    await _refreshOpeningStatus();
  }
}

/// voiceProvider: a [VoiceService]-backed notifier. The service reads the
/// same storage-backed host/port/API key as every other panel (matching
/// SdkApiClient.storage) but talks voice.local.* over the bus/call
/// bridge; the employee picker lists the employee roster.
final voiceProvider = StateNotifierProvider<VoicePageNotifier, VoicePageState>((
  ref,
) {
  final sdk = ref.watch(sdkClientProvider);
  // NOTE: no ref.onDispose(notifier.dispose) here - StateNotifierProvider
  // already disposes the notifier itself; an extra dispose is a
  // double-dispose (state_notifier's mounted assert fires).
  return VoicePageNotifier(
    voiceService: VoiceService.fromDefaults(
      storage: ref.watch(storageProvider),
    ),
    employeeLister: () => sdk.listEmployees(),
  );
});

/// The browser audio capture/playback lifecycle (leaf 13b T4). Web
/// builds get the getUserMedia/MediaRecorder + WebAudio pipeline; native
/// and tests get the unsupported stub through the conditional factory.
/// Overridden in widget tests that exercise capture/playback states.
final voiceAudioProvider = Provider<VoiceAudio>((ref) {
  final audio = createVoiceAudio();
  ref.onDispose(() => unawaited(audio.dispose()));
  return audio;
});

/// The voice feature page (leaf 13b). Reachable at /tools/voice.
class VoicePage extends ConsumerStatefulWidget {
  const VoicePage({super.key});

  @override
  ConsumerState<VoicePage> createState() => _VoicePageState();
}

class _VoicePageState extends ConsumerState<VoicePage> {
  /// Held instance (not `ref` in dispose — flutter_riverpod 2.x asserts
  /// not-disposed inside every ref member during teardown; same lesson
  /// as overwatch_tab.dart / agents_tab.dart).
  VoicePageNotifier? _notifier;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _syncPolling());
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncPolling();
  }

  /// Drives the 2s status poll cadence from this page's real visibility
  /// (POL-03). With NO Visibility ancestor (plain widget tests pump the
  /// page directly) Visibility.of returns true by contract, so a
  /// bare-mounted page polls like before.
  void _syncPolling() {
    if (!mounted) return;
    final visible = Visibility.of(context);
    // Deferred past the frame: arming the poll touches provider state
    // during didChangeDependencies/build would trip riverpod's "modify a
    // provider while building" assert (overwatch_tab's documented shape).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final notifier = ref.read(voiceProvider.notifier);
      _notifier = notifier;
      notifier.setPollingActive(visible);
    });
  }

  @override
  void dispose() {
    // Pause, don't kill: the notifier may outlive this widget (other
    // hosts), and re-entry should show cached data instantly.
    _notifier?.setPollingActive(false);
    _notifier = null;
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(voiceProvider);

    return ToolPanelShell(
      title: 'voice',
      icon: Icons.graphic_eq,
      actions: [
        IconButton(
          icon: const Icon(Icons.refresh, size: 18),
          color: CyberpunkColors.orangePrimary,
          tooltip: 'refresh status',
          // C4: the 44pt touch floor is iOS-only; desktop keeps the compact
          // default button size.
          constraints: isIosPlatform
              ? const BoxConstraints(
                  minWidth: kIosTouchTarget,
                  minHeight: kIosTouchTarget,
                )
              : null,
          onPressed: () => ref.read(voiceProvider.notifier).refresh(),
        ),
      ],
      child: _VoiceBody(state: state),
    );
  }
}

class _VoiceBody extends ConsumerWidget {
  final VoicePageState state;

  const _VoiceBody({required this.state});

  /// Below this width or height the body becomes one scrollable column
  /// and the live-calls card sizes to its content instead of taking the
  /// remaining body height. iPhone portrait body is 340pt wide and
  /// landscape is 342pt tall; desktop keeps the expanded layout.
  static const double _compactExtent = 420;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final compact =
            constraints.maxWidth < _compactExtent ||
            constraints.maxHeight < _compactExtent;
        final top = <Widget>[
          // Verbatim daemon error envelope (disabled leg, busy, ...).
          if (state.error != null)
            Container(
              margin: const EdgeInsets.fromLTRB(16, 12, 16, 0),
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                color: CyberpunkColors.darkGray,
                border: Border.all(
                  color: CyberpunkColors.redAlert.withValues(alpha: 0.6),
                ),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Text(
                state.error!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.redAlert,
                ),
              ),
            ),
          if (state.openingStatus != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
              child: Text(
                // The opening-lane / inbound-hold status element (leaf 10
                // parity, the GUI half of the TUI's status-bar line).
                // Display-only, lowercase, middle-dot separator - the
                // literals are pinned by both parity tests.
                state.openingStatus!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                ),
              ),
            ),
          if (state.note != null)
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
              child: Text(
                state.note!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                ),
              ),
            ),
          const SizedBox(height: 8),
          // ignore: prefer_const_constructors
          _VoiceZoneCard(
            title: 'capture',
            help: 'record microphone audio in the browser for this call; unavailable on desktop builds',
            child: const _VoiceAudioRow(),
          ),
          // ignore: prefer_const_constructors
          _VoiceZoneCard(
            title: 'start a local call',
            help: 'pick the employee that answers this call, then start a local voice leg on the sidecar',
            child: const _VoiceStartRow(),
          ),
          const SizedBox(height: 8),
        ];
        Widget liveCalls({required bool expand}) => _VoiceZoneCard(
          title: 'live calls (both legs, 2s poll)',
          help: 'every active call across local and phone legs, refreshed from the daemon every two seconds',
          expand: expand,
          child: _VoiceSessionList(
            sessions: state.sessions,
            events: state.events,
            haruAttached: state.haruAttached,
            shrinkWrap: !expand,
          ),
        );
        if (!compact) {
          // Desktop width/height: the live-calls card owns the remaining
          // body height and scrolls its own list.
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              ...top,
              Expanded(child: liveCalls(expand: true)),
            ],
          );
        }
        // Phone widths and short landscape heights: the whole body scrolls
        // as one column, so every card is reachable without an overflow.
        return SingleChildScrollView(
          padding: const EdgeInsets.only(bottom: 16),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [...top, liveCalls(expand: false)],
          ),
        );
      },
    );
  }
}

/// Card-styled body zone with a lowercase heading and plain-words tooltip.
class _VoiceZoneCard extends StatelessWidget {
  final String title;
  final String help;
  final Widget child;
  final bool expand;

  const _VoiceZoneCard({
    required this.title,
    required this.help,
    required this.child,
    this.expand = false,
  });

  @override
  Widget build(BuildContext context) {
    final heading = Padding(
      padding: const EdgeInsets.fromLTRB(12, 10, 12, 6),
      child: Tooltip(
        message: help,
        child: Semantics(
          label: '$title: $help',
          child: Text(
            title,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ),
    );
    return Container(
      margin: const EdgeInsets.fromLTRB(16, 8, 16, 0),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray,
        border: Border.all(
          color: CyberpunkColors.midGray.withValues(alpha: 0.5),
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        mainAxisSize: expand ? MainAxisSize.max : MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          heading,
          if (expand) Expanded(child: child) else child,
        ],
      ),
    );
  }
}

/// Mic capture row (leaf 13b T4): start/stop browser mic capture behind
/// the [VoiceAudio] lifecycle. On unsupported platforms (native, tests)
/// the row degrades to a lowercase note; capture state is widget-local.
class _VoiceAudioRow extends ConsumerStatefulWidget {
  const _VoiceAudioRow();

  @override
  ConsumerState<_VoiceAudioRow> createState() => _VoiceAudioRowState();
}

class _VoiceAudioRowState extends ConsumerState<_VoiceAudioRow> {
  bool _capturing = false;
  String? _audioNote;

  @override
  Widget build(BuildContext context) {
    final supported = ref.watch(voiceAudioProvider).isSupported;

    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // C2: the status text and the capture control wrap onto a second
          // run below ~420pt instead of overflowing the card.
          Wrap(
            spacing: 12,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Icon(
                    Icons.mic,
                    size: 16,
                    color: _capturing
                        ? CyberpunkColors.redAlert
                        : CyberpunkColors.active.textMuted,
                  ),
                  const SizedBox(width: 8),
                  Text(
                    _capturing ? 'mic capturing...' : 'mic idle',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: _capturing
                          ? CyberpunkColors.redAlert
                          : CyberpunkColors.active.textMuted,
                    ),
                  ),
                ],
              ),
              if (supported)
                TextButton(
                  style: TextButton.styleFrom(
                    // C4: 44pt touch floor on iOS; desktop keeps the compact
                    // default button size.
                    minimumSize: isIosPlatform
                        ? const Size(kIosTouchTarget, kIosTouchTarget)
                        : null,
                  ),
                  onPressed: () => unawaited(_toggleCapture()),
                  child: Text(
                    _capturing ? 'stop capture' : 'start capture',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.orangePrimary,
                    ),
                  ),
                )
              else
                Text(
                  'capture unavailable on this platform',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                    fontSize: 10,
                  ),
                ),
            ],
          ),
          if (_audioNote != null)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: Text(
                _audioNote!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.redAlert,
                  fontSize: 10,
                ),
                overflow: TextOverflow.ellipsis,
              ),
            ),
        ],
      ),
    );
  }

  Future<void> _toggleCapture() async {
    final audio = ref.read(voiceAudioProvider);
    try {
      if (_capturing) {
        final result = await audio.stopCapture();
        if (!mounted) return;
        setState(() {
          _capturing = false;
          _audioNote =
              'captured ${result.bytes.length} bytes (${result.mimeType})';
        });
      } else {
        await audio.startCapture();
        if (!mounted) return;
        setState(() {
          _capturing = true;
          _audioNote = null;
        });
      }
    } on VoiceAudioException catch (e) {
      if (!mounted) return;
      setState(() {
        _capturing = false;
        _audioNote = e.message;
      });
    }
  }
}

/// Employee picker + start button (voice.local.open).
class _VoiceStartRow extends ConsumerStatefulWidget {
  const _VoiceStartRow();

  @override
  ConsumerState<_VoiceStartRow> createState() => _VoiceStartRowState();
}

class _VoiceStartRowState extends ConsumerState<_VoiceStartRow> {
  static const _manualIdOption = '__manual_id__';

  final _labelController = TextEditingController();
  final _manualIdController = TextEditingController();
  String? _pickedEmployeeId;
  bool _manualSelected = false;
  final _manualIdFocus = FocusNode();

  @override
  void dispose() {
    _labelController.dispose();
    _manualIdController.dispose();
    _manualIdFocus.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(voiceProvider);
    final notifier = ref.read(voiceProvider.notifier);
    final employees = state.employees;
    final rosterIds = employees
        .map((e) => (e['id'] ?? '').toString())
        .where((id) => id.isNotEmpty)
        .toSet();
    final showManual = _manualSelected || rosterIds.isEmpty;
    final dropdownValue = _manualSelected
        ? _manualIdOption
        : (_pickedEmployeeId != null && rosterIds.contains(_pickedEmployeeId)
              ? _pickedEmployeeId
              : null);

    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 4, 12, 12),
      child: LayoutBuilder(
        builder: (context, constraints) {
          // C2: below ~420pt the picker and fields wrap onto separate runs
          // and the fixed 140pt fields never exceed the card width.
          final narrow = constraints.maxWidth < 420;
          final fieldWidth = narrow ? min(140.0, constraints.maxWidth) : 140.0;
          return Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Wrap(
                spacing: 12,
                runSpacing: 8,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  // One employee picker: roster entries plus the manual escape.
                  Semantics(
                    label: 'employee, choose who answers the call',
                    child: Tooltip(
                      message: 'pick the employee that answers this call, or choose manual id... to type one',
                      child: MeeptSelect<String>(
                        hint: 'employee...',
                        value: dropdownValue,
                        options: [
                          for (final e in employees)
                            if (((e['id'] ?? '').toString()).isNotEmpty)
                              MeeptMenuOption<String>(
                                value: (e['id'] ?? '').toString(),
                                label:
                                    (e['name'] ?? e['id']).toString() ==
                                        (e['id'] ?? '').toString()
                                    ? (e['id'] ?? '').toString()
                                    : '${e['name']} (${e['id']})',
                              ),
                          const MeeptMenuOption<String>(
                            value: _manualIdOption,
                            label: 'manual id...',
                          ),
                        ],
                        onSelected: (id) {
                          setState(() {
                            if (id == _manualIdOption) {
                              _manualSelected = true;
                            } else {
                              _manualSelected = false;
                              _pickedEmployeeId = id;
                            }
                          });
                        },
                      ),
                    ),
                  ),
                  // Manual id entry: only shown once manual id... is chosen
                  // (or when the roster is empty and there is nothing to pick).
                  if (showManual)
                    SizedBox(
                      width: fieldWidth,
                      child: Tooltip(
                        message: 'type the employee id to call when the roster has no match',
                        child: TextField(
                          focusNode: _manualIdFocus,
                          controller: _manualIdController,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: CyberpunkColors.active.textPrimary,
                          ),
                          decoration: InputDecoration(
                            hintText: 'employee id',
                            hintStyle: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.active.textMuted,
                            ),
                            isDense: true,
                          ),
                        ),
                      ),
                    ),
                  SizedBox(
                    width: fieldWidth,
                    child: Tooltip(
                      message: 'optional short label shown on the call row; leave empty for none',
                      child: TextField(
                        controller: _labelController,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.active.textPrimary,
                        ),
                        decoration: InputDecoration(
                          hintText: 'label (optional)',
                          hintStyle: CyberpunkTypography.bodySmall.copyWith(
                            color: CyberpunkColors.active.textMuted,
                          ),
                          isDense: true,
                        ),
                      ),
                    ),
                  ),
                  state.opening
                      ? const SizedBox(
                          width: 20,
                          height: 20,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : Tooltip(
                          message:
                              'open a local voice leg for the chosen employee',
                          child: ElevatedButton.icon(
                            icon: const Icon(Icons.call, size: 16),
                            label: const Text(
                              'start',
                              style: CyberpunkTypography.bodySmall,
                            ),
                            style: ElevatedButton.styleFrom(
                              backgroundColor: CyberpunkColors.darkGray,
                              foregroundColor: CyberpunkColors.orangePrimary,
                              // C4: 44pt touch floor on iOS; desktop keeps the
                              // compact default button size.
                              minimumSize: isIosPlatform
                                  ? const Size(kIosTouchTarget, kIosTouchTarget)
                                  : null,
                            ),
                            onPressed: () {
                              final id = showManual
                                  ? _manualIdController.text.trim()
                                  : _pickedEmployeeId ??
                                        (employees.isNotEmpty
                                            ? (employees.first['id'] ?? '')
                                                  .toString()
                                            : '');
                              unawaited(
                                notifier.startCall(
                                  id,
                                  _labelController.text.trim(),
                                ),
                              );
                            },
                          ),
                        ),
                ],
              ),
            ],
          );
        },
      ),
    );
  }
}

/// Live session list with an end button per row and the per-call
/// telemetry feed beneath each call's header (bughunt C-12).
class _VoiceSessionList extends StatelessWidget {
  final List<VoiceSessionRow> sessions;
  final Map<String, List<VoiceEventRow>> events;

  /// Call ids whose ring produced a haru_leg_attached event (C-4/G-4):
  /// those rows render the leg name "local haru" — the TUI's
  /// StatusLine leg column, mirrored.
  final Set<String> haruAttached;

  /// When true the list lays out as a plain column sized to its content
  /// (used inside the phone/landscape body scroll view); when false it is
  /// its own scrolling [ListView] (desktop body column).
  final bool shrinkWrap;

  const _VoiceSessionList({
    required this.sessions,
    required this.events,
    this.haruAttached = const {},
    this.shrinkWrap = false,
  });

  @override
  Widget build(BuildContext context) {
    if (sessions.isEmpty) {
      return Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16),
        child: Text(
          'no live calls',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.active.textMuted,
          ),
        ),
      );
    }
    if (shrinkWrap) {
      return Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final row in sessions)
              _VoiceSessionRowTile(
                row: row,
                events: events[row.callId] ?? const <VoiceEventRow>[],
                haruAttached: haruAttached.contains(row.callId),
              ),
          ],
        ),
      );
    }
    return ListView.builder(
      padding: const EdgeInsets.symmetric(horizontal: 16),
      itemCount: sessions.length,
      itemBuilder: (context, index) {
        final row = sessions[index];
        return _VoiceSessionRowTile(
          row: row,
          events: events[row.callId] ?? const <VoiceEventRow>[],
          haruAttached: haruAttached.contains(row.callId),
        );
      },
    );
  }
}

class _VoiceSessionRowTile extends ConsumerWidget {
  final VoiceSessionRow row;
  final List<VoiceEventRow> events;

  /// True when this call's ring produced a haru_leg_attached event
  /// (C-4/G-4): the leg column renders "local haru" instead of the raw
  /// snapshot leg, matching the TUI's status token
  /// (internal/tui/models/voice.go StatusLine).
  final bool haruAttached;

  const _VoiceSessionRowTile({
    required this.row,
    required this.events,
    this.haruAttached = false,
  });

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return Container(
      margin: const EdgeInsets.symmetric(vertical: 4),
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray,
        border: Border.all(color: CyberpunkColors.midGray, width: 1),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                row.leg == 'local' ? Icons.graphic_eq : Icons.phone,
                size: 16,
                color: CyberpunkColors.orangePrimary,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      // contact-display leaf 03: render the display pair
                      // (displayTarget falls back to the legacy raw
                      // target, then 'unknown') - never a client-side
                      // number.
                      '${row.employeeId} -> ${row.displayTarget}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.active.textPrimary,
                      ),
                      overflow: TextOverflow.ellipsis,
                    ),
                    Text(
                      // C-4/G-4 parity: a call whose ring produced a
                      // haru_leg_attached event renders the haru leg
                      // name ("local haru"), the TUI status token's
                      // leg column. Other legs render the snapshot
                      // value verbatim (phone, legacy local rows).
                      haruAttached && row.leg == 'local'
                          ? 'local haru - since ${row.sinceRfc3339}'
                          : '${row.leg} - since ${row.sinceRfc3339}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.active.textMuted,
                        fontSize: 10,
                      ),
                      overflow: TextOverflow.ellipsis,
                    ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              TextButton(
                style: TextButton.styleFrom(
                  // C4: 44pt touch floor on iOS; desktop keeps the compact
                  // default button size.
                  minimumSize: isIosPlatform
                      ? const Size(kIosTouchTarget, kIosTouchTarget)
                      : null,
                ),
                onPressed: () => unawaited(
                  ref.read(voiceProvider.notifier).endCall(row.callId),
                ),
                child: Text(
                  'end',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                ),
              ),
            ],
          ),
          // Telemetry feed (bughunt C-12): one line per event,
          // newest last, empty while the ring has not produced any.
          if (events.isNotEmpty) ...[
            const Divider(height: 12),
            for (final ev in events)
              Padding(
                padding: const EdgeInsets.symmetric(vertical: 1),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    if (ev.isBargeIn) ...[
                      Icon(
                        Icons.bolt,
                        size: 12,
                        color: CyberpunkColors.redAlert,
                      ),
                      const SizedBox(width: 4),
                    ],
                    Expanded(
                      child: Text(
                        ev.line,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: ev.isBargeIn
                              ? CyberpunkColors.redAlert
                              : CyberpunkColors.active.textMuted,
                          fontSize: 10,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        ],
      ),
    );
  }
}
