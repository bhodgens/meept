import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../core/poll_guard.dart';
import '../../models/api_models.dart';
import '../../providers/providers.dart';
import '../../services/voice_service.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../home/widgets/session_column.dart' show relativeSessionTime;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'agents_tab.dart' show EmployeeGoal;
import 'new_employee_dialog.dart';

/// Live voice status client for the employee dashboard's calls tab.
///
/// The voice page builds its own [VoiceService] inside [voiceProvider]; this
/// provider exposes the same storage-backed construction as an overridable
/// seam so widget tests never hit the network.
final voiceServiceProvider = Provider<VoiceServiceContract>((ref) {
  final storage = ref.watch(storageProvider);
  // SEC-3 (#512): rebuild the client when the API key rotates or clears so a
  // captured bearer token never outlives the credential it came from.
  ref.watch(storageIdentityRevisionProvider);
  final service = VoiceService.fromDefaults(storage: storage);
  ref.onDispose(service.dispose);
  return service;
});

/// Agents -> list tab: employee roster on the left, employee dashboard
/// (overview | calls | sessions | goals) on the right, plus the
/// '+ new employee' modal launcher.
class AgentsListTab extends ConsumerStatefulWidget {
  const AgentsListTab({super.key, this.debugOnBuild});

  /// Test seam (FQ-14): called on every build of the tab so widget tests can
  /// pin that an unchanged voice poll does not schedule a rebuild.
  @visibleForTesting
  final VoidCallback? debugOnBuild;

  @override
  ConsumerState<AgentsListTab> createState() => AgentsListTabState();
}

/// Public so the widget tests can read the ticker's audit trail and the
/// single-flight latch: a DROPPED tick issues no request, so the armed
/// intervals are the only observable a tick-count pin can key on (FQ-3).
class AgentsListTabState extends ConsumerState<AgentsListTab> {
  static const Duration _voicePollInterval = Duration(seconds: 2);

  String? _selectedId;
  String _dashTab = 'overview';

  /// Jittered 2s live-call cadence (rl-polls): every interval is
  /// [_voicePollInterval] +/-15% so several tabs/clients do not align.
  late final PollJitterTicker _voiceTicker = PollJitterTicker(
    interval: _voicePollInterval,
    onTick: () => unawaited(_refreshLiveCalls()),
  );

  /// Single-flight latch (rl-polls): a tick that lands while the previous
  /// `status()` is still open is DROPPED, never queued.
  final PollGuard _voiceGuard = PollGuard();

  /// The jittered live-call intervals armed so far, oldest first - the
  /// ticker's own audit trail. Test seam: pumping `last` fires exactly the
  /// tick that is already armed, whatever the jitter drew, so a tick-count
  /// pin does not depend on how many ticks a fixed window happens to carry.
  @visibleForTesting
  List<Duration> get debugVoicePollIntervals => _voiceTicker.scheduledIntervals;

  /// True while a live-call `status()` is open (the [PollGuard] latch).
  @visibleForTesting
  bool get debugVoicePollInFlight => _voiceGuard.inFlight;

  bool _voicePollingActive = false;
  List<VoiceSessionRow> _liveCalls = const [];
  String? _voiceCallsError;

  List<EmployeeGoal> _goals = const [];
  bool _goalsLoading = false;
  String? _goalsError;
  String? _goalsForId;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(agentProvider.notifier).loadAgents();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncVoicePolling();
  }

  @override
  void dispose() {
    _voiceTicker.dispose();
    _voicePollingActive = false;
    super.dispose();
  }

  /// Drives the 2s live-call poll from this tab's real visibility (FQ-3).
  /// Hosts that keep the tab alive while hidden (IndexedStack) wrap the
  /// child in Visibility, so `Visibility.of` reports the hidden state and
  /// the timer + requests stay cold until the tab is actually shown. With
  /// no Visibility ancestor (bare-mounted widget tests) it returns true.
  void _syncVoicePolling() {
    if (!mounted) return;
    final visible = Visibility.of(context);
    if (visible == _voicePollingActive) return;
    _voicePollingActive = visible;
    _voiceTicker.pause();
    if (!visible) return;
    _refreshLiveCalls();
    _voiceTicker.start();
  }

  /// Fetches live voice calls once. Single-flight ([PollGuard]: a tick that
  /// lands while the previous `status()` is still open is dropped) and
  /// change-gated (identical rows or an unchanged error never schedule a
  /// rebuild). A failed fetch flips to an explicit unavailable state instead
  /// of leaving `_liveCalls` empty, which the calls tab used to render as
  /// "no calls".
  Future<void> _refreshLiveCalls() async {
    if (!mounted) return;
    await _voiceGuard.run(() async {
      try {
        final rows = await ref.read(voiceServiceProvider).status();
        if (!mounted) return;
        final next = rows
            .where((r) => r.employeeId.isNotEmpty)
            .toList(growable: false);
        if (_voiceCallsError == null && _sameVoiceRows(_liveCalls, next)) {
          return;
        }
        setState(() {
          _liveCalls = next;
          _voiceCallsError = null;
        });
      } catch (e) {
        if (!mounted) return;
        final message = surfaceErrorLine(e);
        if (_voiceCallsError == message && _liveCalls.isEmpty) return;
        setState(() {
          _liveCalls = const [];
          _voiceCallsError = message;
        });
      }
    });
  }

  /// Field-wise comparison of two live-call snapshots. [VoiceSessionRow] has
  /// no value equality, so every 2s poll would otherwise hand setState a
  /// fresh list instance and rebuild the whole roster + dashboard.
  static bool _sameVoiceRows(List<VoiceSessionRow> a, List<VoiceSessionRow> b) {
    if (identical(a, b)) return true;
    if (a.length != b.length) return false;
    for (var i = 0; i < a.length; i++) {
      final x = a[i];
      final y = b[i];
      if (x.callId != y.callId ||
          x.employeeId != y.employeeId ||
          x.targetName != y.targetName ||
          x.targetDisplay != y.targetDisplay ||
          x.target != y.target ||
          x.sinceRfc3339 != y.sinceRfc3339 ||
          x.leg != y.leg) {
        return false;
      }
    }
    return true;
  }

  Future<void> _loadGoals(String employeeId) async {
    setState(() {
      _goalsLoading = true;
      _goalsError = null;
      _goalsForId = employeeId;
      _goals = const [];
    });
    try {
      final raw = await ref
          .read(sdkClientProvider)
          .listEmployeeGoals(employeeId);
      final goals = raw.map(EmployeeGoal.fromJson).toList(growable: false);
      if (!mounted || _goalsForId != employeeId) return;
      setState(() {
        _goals = goals;
        _goalsLoading = false;
        _goalsError = null;
      });
    } catch (e) {
      if (!mounted || _goalsForId != employeeId) return;
      setState(() {
        _goals = const [];
        _goalsLoading = false;
        _goalsError = surfaceErrorLine(e);
      });
    }
  }

  void _maybeLoadGoals(String employeeId) {
    if (!mounted) return;
    if (_goalsForId == employeeId) return;
    _loadGoals(employeeId);
  }

  void _selectAgent(Agent agent) {
    setState(() => _selectedId = agent.id);
    ref.read(activeAgentProvider.notifier).state = agent;
  }

  void _openSession(Session session) {
    ref.read(activeSessionProvider.notifier).state = session;
    if (mounted) context.go('/');
  }

  Future<void> _hangUp(String callId) async {
    try {
      await ref.read(voiceServiceProvider).end(callId);
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(content: Text('hang up failed: ${surfaceErrorLine(e)}')),
        );
      }
      return;
    }
    if (!mounted) return;
    await _refreshLiveCalls();
  }

  Future<void> _openNewEmployee() async {
    final created = await showDialog<bool>(
      context: context,
      builder: (_) => const NewEmployeeDialog(),
    );
    if (created == true && mounted) {
      await ref.read(agentProvider.notifier).loadAgents();
    }
  }

  @override
  Widget build(BuildContext context) {
    widget.debugOnBuild?.call();
    final palette = CyberpunkColors.active;
    final agentState = ref.watch(agentProvider);
    final sessions = ref.watch(sessionProvider).sessions;
    final agents = agentState.agents;

    Agent? selected;
    if (agents.isNotEmpty) {
      final idx = agents.indexWhere((a) => a.id == _selectedId);
      selected = idx >= 0 ? agents[idx] : agents.first;
    }
    if (selected != null && _goalsForId != selected.id) {
      final id = selected.id;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        _maybeLoadGoals(id);
      });
    }

    Widget body;
    if (agentState.isLoading && agents.isEmpty) {
      body = const Center(child: CircularProgressIndicator());
    } else if (agentState.error != null && agents.isEmpty) {
      body = Center(
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Text(
            surfaceErrorLine(agentState.error!),
            style: CyberpunkTypography.bodySmall.copyWith(color: palette.error),
          ),
        ),
      );
    } else if (agents.isEmpty) {
      body = Center(
        child: Text(
          'no agents available',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
      );
    } else {
      body = LayoutBuilder(
        builder: (context, constraints) {
          final narrow = constraints.maxWidth < 760;
          if (!narrow) {
            // Desktop: 250pt roster beside the dashboard, unchanged.
            return Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                SizedBox(
                  width: 250,
                  child: _buildRoster(palette, agents, selected),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: selected == null
                      ? const SizedBox.shrink()
                      : _buildDashboard(palette, selected, sessions),
                ),
              ],
            );
          }
          // Below 760pt: single pane, roster list first; selecting an agent
          // opens its dashboard with a back affordance.
          Agent? narrowSelected;
          for (final a in agents) {
            if (a.id == _selectedId) {
              narrowSelected = a;
              break;
            }
          }
          if (narrowSelected == null) {
            return _buildRoster(palette, agents, null);
          }
          if (_goalsForId != narrowSelected.id) {
            final id = narrowSelected.id;
            WidgetsBinding.instance.addPostFrameCallback((_) {
              _maybeLoadGoals(id);
            });
          }
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _buildNarrowBackBar(palette, narrowSelected),
              const SizedBox(height: 8),
              Expanded(
                child: _buildDashboard(palette, narrowSelected, sessions),
              ),
            ],
          );
        },
      );
    }

    return Padding(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          _buildListHeader(palette),
          const SizedBox(height: 8),
          Expanded(child: body),
        ],
      ),
    );
  }

  /// iOS narrow-width detail affordance: returns from the agent dashboard to
  /// the roster list. Keyed `ios-panel-back` and >=44pt (gate pin).
  Widget _buildNarrowBackBar(AppPalette palette, Agent agent) {
    return Row(
      children: [
        SizedBox(
          width: kIosTouchTarget,
          height: kIosTouchTarget,
          child: InkWell(
            key: const ValueKey('ios-panel-back'),
            onTap: () {
              setState(() => _selectedId = null);
            },
            borderRadius: BorderRadius.circular(4),
            child: Icon(Icons.arrow_back, size: 18, color: palette.primary),
          ),
        ),
        const SizedBox(width: 4),
        Expanded(
          child: Text(
            agent.name.toLowerCase(),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
            ),
          ),
        ),
      ],
    );
  }

  Widget _buildListHeader(AppPalette palette) {
    return Row(
      children: [
        Expanded(
          child: Text(
            'roster + employee dashboard',
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 11, color: palette.textMuted),
          ),
        ),
        const SizedBox(width: 6),
        Tooltip(
          message: 'refresh employees',
          child: InkWell(
            key: const ValueKey('agents-list-refresh'),
            onTap: () => ref.read(agentProvider.notifier).loadAgents(),
            borderRadius: BorderRadius.circular(4),
            child: Padding(
              padding: EdgeInsets.all(isIosPlatform ? 14 : 6),
              child: Icon(Icons.refresh, size: 16, color: palette.primary),
            ),
          ),
        ),
        const SizedBox(width: 6),
        _MiniButton(
          key: const ValueKey('agents-new-employee'),
          label: '+ new employee',
          solid: true,
          palette: palette,
          onTap: _openNewEmployee,
        ),
      ],
    );
  }

  Widget _buildRoster(AppPalette palette, List<Agent> agents, Agent? selected) {
    return Container(
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      clipBehavior: Clip.antiAlias,
      child: ListView.builder(
        padding: EdgeInsets.zero,
        itemCount: agents.length,
        itemBuilder: (context, i) {
          final agent = agents[i];
          final live = _liveCalls.any((r) => r.employeeId == agent.id);
          return _RosterRow(
            key: ValueKey('agent-roster-row-${agent.id}'),
            agent: agent,
            selected: selected?.id == agent.id,
            live: live,
            palette: palette,
            onTap: () => _selectAgent(agent),
          );
        },
      ),
    );
  }

  Widget _buildDashboard(
    AppPalette palette,
    Agent agent,
    List<Session> sessions,
  ) {
    final liveCalls = _liveCalls
        .where((r) => r.employeeId == agent.id)
        .toList(growable: false);
    final voiceSessions = _voiceSessionsFor(agent, sessions);
    final dashSessions = _sessionsFor(agent, sessions);

    Widget content;
    switch (_dashTab) {
      case 'calls':
        content = _buildCallsTab(palette, agent, liveCalls, voiceSessions);
        break;
      case 'sessions':
        content = _buildSessionsTab(palette, agent, dashSessions);
        break;
      case 'goals':
        content = _buildGoalsTab(palette, agent);
        break;
      default:
        content = _buildOverviewTab(palette, agent, sessions, liveCalls);
    }
    return SingleChildScrollView(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildDashboardHeader(palette, agent),
          const SizedBox(height: 8),
          _buildDashTabs(palette),
          const SizedBox(height: 8),
          content,
        ],
      ),
    );
  }

  Widget _buildDashboardHeader(AppPalette palette, Agent agent) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          agent.name.toLowerCase(),
          style: CyberpunkTypography.headlineMedium.copyWith(
            color: palette.primary,
            fontSize: 16,
          ),
        ),
        const SizedBox(height: 2),
        Text(
          _dashboardSubtitle(agent),
          style: TextStyle(fontSize: 11, color: palette.textMuted),
        ),
      ],
    );
  }

  String _dashboardSubtitle(Agent agent) {
    final parts = <String>[];
    final type = agent.type.trim().isEmpty
        ? 'agent'
        : agent.type.trim().toLowerCase();
    parts.add(type);
    if (agent.role.trim().isNotEmpty) {
      parts.add(agent.role.trim().toLowerCase());
    }
    if (agent.voiceLegs.isNotEmpty) {
      final tokens = agent.voiceLegs
          .map((v) => v.ttsVoice.isEmpty ? v.leg : '${v.ttsVoice}·${v.leg}')
          .join(' + ');
      parts.add('voice: $tokens');
    }
    return parts.join(' · ');
  }

  Widget _buildDashTabs(AppPalette palette) {
    const tabs = ['overview', 'calls', 'sessions', 'goals'];
    return Container(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Wrap(
        children: [
          for (final tab in tabs)
            InkWell(
              key: ValueKey('agent-dash-tab-$tab'),
              onTap: () => setState(() => _dashTab = tab),
              child: Container(
                constraints: isIosPlatform
                    ? const BoxConstraints(
                        minWidth: kIosTouchTarget,
                        minHeight: kIosTouchTarget,
                      )
                    : null,
                alignment: isIosPlatform ? Alignment.center : null,
                padding: EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: isIosPlatform ? 0 : 7,
                ),
                decoration: BoxDecoration(
                  border: Border(
                    bottom: BorderSide(
                      color: _dashTab == tab
                          ? palette.primary
                          : palette.background.withValues(alpha: 0),
                      width: 2,
                    ),
                  ),
                ),
                child: Text(
                  tab,
                  style: TextStyle(
                    fontSize: 11,
                    color: _dashTab == tab
                        ? palette.primary
                        : palette.textMuted,
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  // ------------------------------------------------------------------
  // Overview
  // ------------------------------------------------------------------

  Widget _buildOverviewTab(
    AppPalette palette,
    Agent agent,
    List<Session> allSessions,
    List<VoiceSessionRow> liveCalls,
  ) {
    final cost = '\$${(agent.dailyCostCents / 100).toStringAsFixed(2)}';
    final goalsReady = _goalsForId == agent.id && !_goalsLoading;
    final goalsFailed = goalsReady && _goalsError != null;
    final goalsHealthy = goalsReady && !goalsFailed
        ? _goals.where((g) => g.health == 'healthy').length
        : 0;
    final recent = _sessionsIncludingVoiceFor(
      agent,
      allSessions,
    ).take(5).toList(growable: false);

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: _DashCard(
                key: const ValueKey('agent-overview-now'),
                palette: palette,
                heading: 'now',
                child: _nowContent(
                  palette,
                  agent,
                  liveCalls,
                  voiceUnavailable: _voiceCallsError != null,
                ),
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: _DashCard(
                key: const ValueKey('agent-overview-today'),
                palette: palette,
                heading: 'today',
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      '$cost · ${agent.activeCount} active',
                      style: TextStyle(
                        fontSize: 12,
                        color: palette.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      goalsFailed
                          ? 'goals unavailable'
                          : goalsReady
                          ? '$goalsHealthy goals healthy'
                          : 'loading goals…',
                      key: const ValueKey('agent-overview-goals-status'),
                      style: TextStyle(
                        fontSize: 10,
                        color: goalsFailed ? palette.error : palette.textMuted,
                      ),
                    ),
                  ],
                ),
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: _DashCard(
                key: const ValueKey('agent-overview-next'),
                palette: palette,
                heading: 'next',
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      'no scheduled work',
                      style: TextStyle(
                        fontSize: 12,
                        color: palette.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      'nothing on the calendar',
                      style: TextStyle(fontSize: 10, color: palette.textMuted),
                    ),
                  ],
                ),
              ),
            ),
          ],
        ),
        const SizedBox(height: 10),
        _subhead(palette, 'recent sessions & calls'),
        if (recent.isEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 6),
            child: Text(
              'no recent sessions or calls',
              style: TextStyle(fontSize: 11, color: palette.textMuted),
            ),
          )
        else
          Container(
            decoration: BoxDecoration(
              color: palette.surface,
              border: Border.all(color: palette.border),
              borderRadius: BorderRadius.circular(8),
            ),
            clipBehavior: Clip.antiAlias,
            child: Column(
              children: [
                for (final session in recent)
                  _SessionTile(
                    key: ValueKey('agent-recent-row-${session.id}'),
                    palette: palette,
                    session: session,
                    showVoiceBadge: true,
                    onTap: () => _openSession(session),
                  ),
              ],
            ),
          ),
        const SizedBox(height: 10),
        _subhead(palette, 'description'),
        Container(
          padding: const EdgeInsets.all(12),
          decoration: BoxDecoration(
            color: palette.surface,
            border: Border.all(color: palette.border),
            borderRadius: BorderRadius.circular(8),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                'role: ${agent.role.trim().isEmpty ? 'not set' : agent.role.trim().toLowerCase()}',
                style: TextStyle(fontSize: 11, color: palette.textPrimary),
              ),
              const SizedBox(height: 4),
              Text(
                agent.description.trim().isEmpty
                    ? 'no description'
                    : agent.description.trim(),
                style: TextStyle(fontSize: 11, color: palette.textMuted),
              ),
            ],
          ),
        ),
      ],
    );
  }

  Widget _nowContent(
    AppPalette palette,
    Agent agent,
    List<VoiceSessionRow> liveCalls, {
    bool voiceUnavailable = false,
  }) {
    if (voiceUnavailable) {
      return Text(
        'voice status unavailable',
        key: const ValueKey('agent-now-unavailable'),
        style: TextStyle(fontSize: 12, color: palette.error),
      );
    }
    if (liveCalls.isNotEmpty) {
      final row = liveCalls.first;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              _LiveBadge(palette: palette),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  'call · ${row.displayTarget}',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 12, color: palette.textPrimary),
                ),
              ),
            ],
          ),
          if (liveCalls.length > 1) ...[
            const SizedBox(height: 2),
            Text(
              '+${liveCalls.length - 1} more live',
              style: TextStyle(fontSize: 10, color: palette.textMuted),
            ),
          ],
        ],
      );
    }
    final status = agent.activeCount > 0
        ? 'running · ${agent.activeCount} active'
        : 'idle';
    return Text(
      status,
      style: TextStyle(fontSize: 12, color: palette.textPrimary),
    );
  }

  // ------------------------------------------------------------------
  // Calls
  // ------------------------------------------------------------------

  Widget _buildCallsTab(
    AppPalette palette,
    Agent agent,
    List<VoiceSessionRow> liveCalls,
    List<Session> voiceSessions,
  ) {
    // FQ-3: a failed status fetch is an explicit unavailable state, never
    // the old catch-and-return that rendered the empty "no calls" branch.
    if (_voiceCallsError != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'voice status unavailable',
            key: const ValueKey('agent-calls-unavailable'),
            style: TextStyle(fontSize: 11, color: palette.error),
          ),
          const SizedBox(height: 2),
          Text(
            _voiceCallsError!,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 10, color: palette.textMuted),
          ),
        ],
      );
    }
    final cards = <Widget>[];
    // FQ-14: a live VoiceSessionRow carries no session id, so there is no
    // proven association between a live call and an ended voice session.
    // The old positional pairing (i-th live call -> i-th session) could
    // open an unrelated session; live cards no longer offer "open call".
    for (final row in liveCalls) {
      cards.add(
        _LiveCallCard(
          key: ValueKey('agent-call-card-live-${row.callId}'),
          palette: palette,
          row: row,
          onHangUp: () => _hangUp(row.callId),
        ),
      );
    }
    for (final session in voiceSessions) {
      cards.add(
        _EndedCallCard(
          key: ValueKey('agent-call-card-session-${session.id}'),
          palette: palette,
          session: session,
          onOpen: () => _openSession(session),
        ),
      );
    }
    if (cards.isEmpty) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: Text(
          'no calls',
          style: TextStyle(fontSize: 11, color: palette.textMuted),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: cards,
    );
  }

  // ------------------------------------------------------------------
  // Sessions
  // ------------------------------------------------------------------

  Widget _buildSessionsTab(
    AppPalette palette,
    Agent agent,
    List<Session> sessions,
  ) {
    if (sessions.isEmpty) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: Text(
          'no sessions',
          style: TextStyle(fontSize: 11, color: palette.textMuted),
        ),
      );
    }
    final activeId = ref.watch(activeSessionProvider)?.id;
    return Container(
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        children: [
          for (final session in sessions)
            _SessionTile(
              key: ValueKey('agent-session-row-${session.id}'),
              palette: palette,
              session: session,
              selected: session.id == activeId,
              onTap: () => _openSession(session),
            ),
        ],
      ),
    );
  }

  // ------------------------------------------------------------------
  // Goals
  // ------------------------------------------------------------------

  Widget _buildGoalsTab(AppPalette palette, Agent agent) {
    final ready = _goalsForId == agent.id;
    if (!ready || _goalsLoading) {
      return const SizedBox(
        height: 80,
        child: Center(child: CircularProgressIndicator()),
      );
    }
    if (_goalsError != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'goals unavailable',
            key: const ValueKey('agent-goals-unavailable'),
            style: CyberpunkTypography.bodySmall.copyWith(color: palette.error),
          ),
          const SizedBox(height: 2),
          Text(
            _goalsError!,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(fontSize: 10, color: palette.textMuted),
          ),
        ],
      );
    }
    if (_goals.isEmpty) {
      return SizedBox(
        height: 60,
        child: Center(
          child: Text(
            'no goals',
            style: TextStyle(fontSize: 11, color: palette.textMuted),
          ),
        ),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final goal in _goals) _GoalTile(palette: palette, goal: goal),
      ],
    );
  }

  // ------------------------------------------------------------------
  // Session helpers
  // ------------------------------------------------------------------

  static DateTime _sessionWhen(Session s) => s.lastActivity ?? s.createdAt;

  List<Session> _sessionsIncludingVoiceFor(Agent agent, List<Session> all) {
    final out = all
        .where((s) => s.employeeId == agent.id || s.agents.contains(agent.id))
        .toList();
    out.sort((a, b) => _sessionWhen(b).compareTo(_sessionWhen(a)));
    return out;
  }

  /// Non-voice sessions bound to [agent] (employee_id == agent.id or the
  /// agents list contains agent.id), newest first.
  List<Session> _sessionsFor(Agent agent, List<Session> all) {
    final out = all
        .where(
          (s) =>
              s.origin != 'voice' &&
              (s.employeeId == agent.id || s.agents.contains(agent.id)),
        )
        .toList();
    out.sort((a, b) => _sessionWhen(b).compareTo(_sessionWhen(a)));
    return out;
  }

  /// Voice-origin sessions bound to [agent], newest first.
  List<Session> _voiceSessionsFor(Agent agent, List<Session> all) {
    final out = all
        .where((s) => s.origin == 'voice' && s.employeeId == agent.id)
        .toList();
    out.sort((a, b) => _sessionWhen(b).compareTo(_sessionWhen(a)));
    return out;
  }

  Widget _subhead(AppPalette palette, String label) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Text(
        label,
        style: TextStyle(fontSize: 10, color: palette.textMuted),
      ),
    );
  }
}

String _sessionMeta(Session session) {
  final count = session.messageCount ?? 0;
  final when = relativeSessionTime(session.lastActivity ?? session.createdAt);
  return '$count msgs · $when';
}

/// Roster row styled like the sessions sidebar row: 46px height, 3px primary
/// left rule on selection, status dot, name + type badge, meta line, hover
/// background.
class _RosterRow extends StatefulWidget {
  const _RosterRow({
    super.key,
    required this.agent,
    required this.selected,
    required this.live,
    required this.palette,
    required this.onTap,
  });

  final Agent agent;
  final bool selected;
  final bool live;
  final AppPalette palette;
  final VoidCallback onTap;

  @override
  State<_RosterRow> createState() => _RosterRowState();
}

class _RosterRowState extends State<_RosterRow> {
  bool _hovering = false;

  Color _dotColor() {
    final palette = widget.palette;
    if (widget.live) return palette.success;
    final status = widget.agent.status.trim().toLowerCase();
    if (status == 'error') return palette.error;
    if (status == 'running' || widget.agent.activeCount > 0) {
      return palette.success;
    }
    return palette.textMuted;
  }

  String _statusLabel() {
    if (widget.live) return 'running call';
    final status = widget.agent.status.trim().toLowerCase();
    return status.isEmpty ? 'idle' : status;
  }

  @override
  Widget build(BuildContext context) {
    final palette = widget.palette;
    final agent = widget.agent;
    final cost = '\$${(agent.dailyCostCents / 100).toStringAsFixed(2)}';
    return Semantics(
      selected: widget.selected,
      button: true,
      child: InkWell(
        onTap: widget.onTap,
        child: MouseRegion(
          onEnter: (_) {
            if (!_hovering) setState(() => _hovering = true);
          },
          onExit: (_) {
            if (_hovering) setState(() => _hovering = false);
          },
          child: Container(
            height: 46,
            decoration: BoxDecoration(
              color: widget.selected
                  ? palette.surfaceAlt
                  : (_hovering ? palette.surfaceAlt : null),
              border: Border(
                left: BorderSide(
                  color: widget.selected
                      ? palette.primary
                      : palette.background.withValues(alpha: 0),
                  width: 3,
                ),
              ),
            ),
            padding: const EdgeInsets.only(
              left: 9,
              right: 8,
              top: 7,
              bottom: 7,
            ),
            child: Row(
              children: [
                Container(
                  width: 6,
                  height: 6,
                  decoration: BoxDecoration(
                    color: _dotColor(),
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Column(
                    mainAxisAlignment: MainAxisAlignment.center,
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Row(
                        children: [
                          Flexible(
                            child: Text(
                              agent.name.toLowerCase(),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: 11.5,
                                color: palette.textPrimary,
                              ),
                            ),
                          ),
                          const SizedBox(width: 5),
                          _TypeBadge(
                            palette: palette,
                            agentId: agent.id,
                            type: agent.type,
                          ),
                        ],
                      ),
                      const SizedBox(height: 2),
                      Text(
                        '${_statusLabel()} · $cost today',
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 10,
                          color: palette.textMuted,
                        ),
                      ),
                    ],
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _TypeBadge extends StatelessWidget {
  const _TypeBadge({
    required this.palette,
    required this.agentId,
    required this.type,
  });

  final AppPalette palette;
  final String agentId;
  final String type;

  @override
  Widget build(BuildContext context) {
    final label = type.trim().isEmpty ? 'agent' : type.trim().toLowerCase();
    final Color color;
    switch (label) {
      case 'employee':
        color = palette.primaryGlow;
        break;
      case 'bot':
        color = palette.warning;
        break;
      default:
        color = palette.primary;
    }
    return Container(
      key: ValueKey('agent-type-badge-$agentId'),
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(label, style: TextStyle(fontSize: 9, color: color)),
    );
  }
}

class _LiveBadge extends StatelessWidget {
  const _LiveBadge({required this.palette});

  final AppPalette palette;

  @override
  Widget build(BuildContext context) {
    return Container(
      key: const ValueKey('agent-live-badge'),
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: palette.success,
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        'live',
        style: TextStyle(
          fontSize: 9,
          fontWeight: FontWeight.w600,
          color: palette.background,
        ),
      ),
    );
  }
}

class _VoiceBadge extends StatelessWidget {
  const _VoiceBadge({required this.palette});

  final AppPalette palette;

  @override
  Widget build(BuildContext context) {
    final color = palette.success;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.12),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text('voice', style: TextStyle(fontSize: 9, color: color)),
    );
  }
}

class _DashCard extends StatelessWidget {
  const _DashCard({
    super.key,
    required this.palette,
    required this.heading,
    required this.child,
  });

  final AppPalette palette;
  final String heading;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            heading,
            style: TextStyle(fontSize: 10, color: palette.textMuted),
          ),
          const SizedBox(height: 4),
          child,
        ],
      ),
    );
  }
}

class _SessionTile extends StatefulWidget {
  const _SessionTile({
    super.key,
    required this.palette,
    required this.session,
    required this.onTap,
    this.selected = false,
    this.showVoiceBadge = false,
  });

  final AppPalette palette;
  final Session session;
  final VoidCallback onTap;
  final bool selected;
  final bool showVoiceBadge;

  @override
  State<_SessionTile> createState() => _SessionTileState();
}

class _SessionTileState extends State<_SessionTile> {
  bool _hovering = false;

  @override
  Widget build(BuildContext context) {
    final palette = widget.palette;
    final session = widget.session;
    final title = session.title.isEmpty ? 'unnamed' : session.title;
    return InkWell(
      onTap: widget.onTap,
      child: MouseRegion(
        onEnter: (_) {
          if (!_hovering) setState(() => _hovering = true);
        },
        onExit: (_) {
          if (_hovering) setState(() => _hovering = false);
        },
        child: Container(
          height: 46,
          decoration: BoxDecoration(
            color: widget.selected
                ? palette.surfaceAlt
                : (_hovering ? palette.surfaceAlt : null),
            border: Border(
              left: BorderSide(
                color: widget.selected
                    ? palette.primary
                    : palette.background.withValues(alpha: 0),
                width: 3,
              ),
            ),
          ),
          padding: const EdgeInsets.only(left: 9, right: 8, top: 7, bottom: 7),
          child: Row(
            children: [
              Container(
                width: 6,
                height: 6,
                decoration: BoxDecoration(
                  color: palette.textMuted,
                  shape: BoxShape.circle,
                ),
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  mainAxisAlignment: MainAxisAlignment.center,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Row(
                      children: [
                        Flexible(
                          child: Text(
                            title,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 11.5,
                              color: palette.textPrimary,
                            ),
                          ),
                        ),
                        if (widget.showVoiceBadge &&
                            session.origin == 'voice') ...[
                          const SizedBox(width: 5),
                          _VoiceBadge(palette: palette),
                        ],
                      ],
                    ),
                    const SizedBox(height: 2),
                    Text(
                      _sessionMeta(session),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 10, color: palette.textMuted),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _LiveCallCard extends StatelessWidget {
  const _LiveCallCard({
    super.key,
    required this.palette,
    required this.row,
    required this.onHangUp,
  });

  final AppPalette palette;
  final VoiceSessionRow row;
  final VoidCallback onHangUp;

  @override
  Widget build(BuildContext context) {
    final title =
        '${row.leg.isEmpty ? 'voice' : row.leg} call · ${row.displayTarget}';
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              _LiveBadge(palette: palette),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: palette.textPrimary,
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Text(
                'live now',
                style: TextStyle(fontSize: 10, color: palette.textMuted),
              ),
            ],
          ),
          if (row.displayTarget.isNotEmpty) ...[
            const SizedBox(height: 6),
            Text(
              row.displayTarget,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 10, color: palette.textMuted),
            ),
          ],
          const SizedBox(height: 8),
          Row(
            children: [
              _MiniButton(
                key: ValueKey('agent-call-hangup-${row.callId}'),
                label: 'hang up',
                color: palette.error,
                palette: palette,
                onTap: onHangUp,
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _EndedCallCard extends StatelessWidget {
  const _EndedCallCard({
    super.key,
    required this.palette,
    required this.session,
    required this.onOpen,
  });

  final AppPalette palette;
  final Session session;
  final VoidCallback onOpen;

  @override
  Widget build(BuildContext context) {
    final title = session.title.isEmpty ? 'voice call' : session.title;
    return Container(
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  title,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(
                    fontSize: 12,
                    fontWeight: FontWeight.w600,
                    color: palette.textPrimary,
                  ),
                ),
              ),
              const SizedBox(width: 8),
              Text(
                _sessionMeta(session),
                style: TextStyle(fontSize: 10, color: palette.textMuted),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Row(
            children: [
              _MiniButton(
                key: ValueKey('agent-call-open-${session.id}'),
                label: 'open call',
                palette: palette,
                onTap: onOpen,
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _GoalTile extends StatelessWidget {
  const _GoalTile({required this.palette, required this.goal});

  final AppPalette palette;
  final EmployeeGoal goal;

  Color get _healthColor => switch (goal.health) {
    'healthy' => palette.success,
    'at_risk' => palette.warning,
    'broken' => palette.error,
    _ => palette.textMuted,
  };

  @override
  Widget build(BuildContext context) {
    return Container(
      key: ValueKey('agent-goal-card-${goal.id}'),
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.all(10),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.circle, size: 8, color: _healthColor),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  goal.title.toLowerCase(),
                  maxLines: 2,
                  overflow: TextOverflow.ellipsis,
                  style: TextStyle(fontSize: 11, color: palette.textPrimary),
                ),
              ),
              const SizedBox(width: 6),
              Text(
                goal.health.toLowerCase(),
                style: TextStyle(fontSize: 10, color: _healthColor),
              ),
            ],
          ),
          if (goal.gateCommand.isNotEmpty) ...[
            const SizedBox(height: 4),
            Text(
              'gate: ${goal.gateCommand}',
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(fontSize: 10, color: palette.textMuted),
            ),
          ],
        ],
      ),
    );
  }
}

class _MiniButton extends StatelessWidget {
  const _MiniButton({
    super.key,
    required this.label,
    required this.palette,
    required this.onTap,
    this.solid = false,
    this.color,
  });

  final String label;
  final AppPalette palette;
  final VoidCallback? onTap;
  final bool solid;
  final Color? color;

  @override
  Widget build(BuildContext context) {
    final accent = color ?? palette.primary;
    final ios = isIosPlatform;
    return InkWell(
      onTap: onTap,
      borderRadius: BorderRadius.circular(4),
      child: Container(
        constraints: ios
            ? const BoxConstraints(
                minWidth: kIosTouchTarget,
                minHeight: kIosTouchTarget,
              )
            : null,
        alignment: ios ? Alignment.center : null,
        padding: EdgeInsets.symmetric(horizontal: 10, vertical: ios ? 0 : 5),
        decoration: BoxDecoration(
          color: solid ? accent : null,
          border: Border.all(color: solid ? accent : accent),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Text(
          label,
          style: TextStyle(
            fontSize: 11,
            fontWeight: solid ? FontWeight.w600 : FontWeight.w400,
            color: solid ? palette.background : accent,
          ),
        ),
      ),
    );
  }
}
