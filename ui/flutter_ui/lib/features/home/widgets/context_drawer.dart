import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../models/api_models.dart'
    show ChatMessage, Plan, PlanPhase, Task, ToolCallRecord;
import '../../../providers/providers.dart';
import '../../overwatch/overwatch_provider.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/loading.dart' show LoadingNote;
import '../tools_dropdown.dart' show openToolFromMenu;
import 'change_card.dart';

/// GUI-C2: drawer width when open. The shell owns the 0-when-closed half of
/// the contract (`gui_shell.dart`), so this widget always fills its slot.
const double kContextDrawerWidth = 340;

/// Drawer tabs, in render order (GUI-C2 / branch 03 orchestrator).
enum ContextTab { plan, tools, changes }

/// Stable test handle for the drawer container.
const Key kContextDrawerKey = ValueKey('context-drawer');

Key contextTabKey(ContextTab tab) => ValueKey('drawer-tab-${tab.name}');

Key contextTabBodyKey(ContextTab tab) => ValueKey('drawer-body-${tab.name}');

/// Collapsible plan | tools | changes drawer.
///
/// The shell mounts this at [kContextDrawerWidth] and renders the slot at
/// exactly 0 width while collapsed, so this widget never has to know whether
/// it is visible. Tab selection lives in the shell ([tab] + [onTab]) so the
/// open/closed toggle can unmount the body without losing the chosen tab.
class ContextDrawer extends ConsumerWidget {
  const ContextDrawer({
    super.key,
    required this.tab,
    required this.onTab,
    required this.onClose,
  });

  /// Selected tab.
  final ContextTab tab;

  /// Tab pick. The shell stores the new value.
  final ValueChanged<ContextTab> onTab;

  /// Close button pick. The shell owns the collapsed state.
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;

    return Container(
      key: kContextDrawerKey,
      decoration: BoxDecoration(
        // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
        // drawer is transparent over the shell-level BackgroundImage, not
        // an opaque surface.
        // Right edge of the grid: the drawer sits against the window.
        border: Border(left: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _DrawerHeader(tab: tab, onTab: onTab, onClose: onClose),
          // The body scrolls on its own so the header stays put.
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(12, 8, 12, 16),
              child: KeyedSubtree(
                key: contextTabBodyKey(tab),
                child: switch (tab) {
                  ContextTab.plan => const _PlanBody(),
                  ContextTab.tools => const _ToolsBody(),
                  ContextTab.changes => const _ChangesBody(),
                },
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Three pill tabs plus the close affordance.
class _DrawerHeader extends StatelessWidget {
  const _DrawerHeader({
    required this.tab,
    required this.onTab,
    required this.onClose,
  });

  final ContextTab tab;
  final ValueChanged<ContextTab> onTab;
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      padding: const EdgeInsets.fromLTRB(10, 8, 6, 8),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
          Expanded(
            child: Row(
              children: [
                for (final value in ContextTab.values)
                  Padding(
                    padding: const EdgeInsets.only(right: 4),
                    child: _TabPill(
                      key: contextTabKey(value),
                      label: value.name,
                      selected: value == tab,
                      onTap: () => onTab(value),
                    ),
                  ),
              ],
            ),
          ),
          // Owner ruling 2026-12-25: the close control is a '>' COLLAPSE
          // chevron, not an 'x'. Collapsing leaves the shell's reopen strip
          // (a '<' chevron) in place, so the drawer can always be expanded
          // again with a single click.
          Semantics(
            label: 'collapse context panel',
            button: true,
            child: IconButton(
              tooltip: 'collapse context panel',
              iconSize: 14,
              visualDensity: VisualDensity.compact,
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints.tightFor(width: 24, height: 24),
              icon: Icon(Icons.chevron_right, color: palette.textMuted),
              onPressed: onClose,
            ),
          ),
        ],
      ),
    );
  }
}

/// One header tab. `InkWell` gives the focus ring and the Enter/Space
/// activation for free; the transparent `Material` keeps it usable when the
/// drawer is pumped without a `Material` ancestor.
class _TabPill extends StatelessWidget {
  const _TabPill({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = selected ? palette.primary : palette.textMuted;

    return Semantics(
      button: true,
      selected: selected,
      label: label,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(10),
          focusColor: palette.primary.withValues(alpha: 0.12),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              borderRadius: BorderRadius.circular(10),
            ),
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: foreground,
                fontSize: 11,
                fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Small uppercase-free section heading (`leaves`, `blockers`).
class _SectionLabel extends StatelessWidget {
  const _SectionLabel(this.text, {required this.color});

  final String text;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Text(
      text,
      style: CyberpunkTypography.label.copyWith(
        color: color,
        fontSize: 10,
        letterSpacing: 0.8,
      ),
    );
  }
}

/// label / value grid: 56px label column, value ellipsised.
class _KeyValueGrid extends StatelessWidget {
  const _KeyValueGrid({required this.rows});

  final List<(String, String)> rows;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final row in rows)
          Padding(
            padding: const EdgeInsets.only(bottom: 3),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 52,
                  child: Text(
                    row.$1,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                    ),
                  ),
                ),
                Expanded(
                  child: Text(
                    row.$2,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }
}

/// One leaf row: status dot + name + the status word.
class _StatusRow extends StatelessWidget {
  const _StatusRow({required this.name, required this.status, this.detail});

  final String name;

  /// `done | run | todo`.
  final String status;

  /// Optional trailing count (`completed/total`).
  final String? detail;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = switch (status) {
      'done' => palette.secondary,
      'run' => palette.warning,
      _ => palette.textMuted,
    };
    return Padding(
      padding: const EdgeInsets.only(bottom: 3),
      child: Row(
        children: [
          Container(
            width: 6,
            height: 6,
            decoration: BoxDecoration(color: color, shape: BoxShape.circle),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: Text(
              name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontSize: 11,
              ),
            ),
          ),
          if (detail != null && detail!.isNotEmpty) ...[
            const SizedBox(width: 6),
            Text(
              detail!,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 10,
                fontFamily: 'monospace',
              ),
            ),
          ],
          const SizedBox(width: 6),
          Text(
            status,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: color,
              fontSize: 10,
            ),
          ),
        ],
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// plan tab
// ---------------------------------------------------------------------------

/// Plan snapshot projected from the providers `PlansTab` already loads:
/// `planProvider` (plan rows + phases), `taskProvider` (the plan's bound task,
/// used for its owner) and `activeSessionProvider` (session scoping).
///
/// No load is triggered here and no RPC is added: the plans section owns
/// fetching, and an empty provider renders `no active plan`.
class _PlanBody extends ConsumerWidget {
  const _PlanBody();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final planState = ref.watch(planProvider);
    final session = ref.watch(activeSessionProvider);
    final tasks = ref.watch(taskProvider).tasks;

    if (planState.isLoading) {
      return const LoadingNote('loading plans');
    }
    if (planState.error != null) {
      return Text(
        'plans unavailable: ${_oneLine(planState.error!)}',
        key: const ValueKey('drawer-plan-error'),
        style: _note(palette.error),
      );
    }

    final plan = _activePlan(planState.plans, session?.id);
    if (plan == null) {
      return Text('no active plan', style: _note(palette.textMuted));
    }

    final phase = _activePhase(plan);
    final owner = _ownerOf(plan, tasks);
    final blockers = [
      for (final p in plan.phases)
        if (p.state == 'failed') 'phase ${p.name.toLowerCase()} failed',
    ];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _KeyValueGrid(
          rows: [
            ('plan', plan.title.toLowerCase()),
            ('phase', phase == null ? '-' : _phaseLabel(phase)),
            ('leaf', _leafLabel(phase)),
            ('owner', owner ?? '-'),
            ('gate', '-'),
          ],
        ),
        const SizedBox(height: 14),
        _SectionLabel('leaves', color: palette.primary),
        const SizedBox(height: 4),
        if (plan.phases.isEmpty)
          Text('none.', style: _note(palette.textMuted))
        else
          for (final p in plan.phases)
            _StatusRow(
              name: p.name.toLowerCase(),
              status: _phaseStatus(p.state),
              detail: '${p.completedSteps}/${p.totalSteps}',
            ),
        const SizedBox(height: 14),
        _SectionLabel('blockers', color: palette.primary),
        const SizedBox(height: 4),
        if (blockers.isEmpty)
          Text('none.', style: _note(palette.textMuted))
        else
          for (final line in blockers)
            Padding(
              padding: const EdgeInsets.only(bottom: 2),
              child: Text(line, style: _note(palette.warning)),
            ),
      ],
    );
  }

  static TextStyle _note(Color color) =>
      CyberpunkTypography.bodySmall.copyWith(color: color, fontSize: 11);

  /// One-line error: Dio's 429/timeout essays wrap the useful first line.
  static String _oneLine(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 160) s = '${s.substring(0, 157)}…';
    return s;
  }
}

/// The plan the drawer describes: a live plan wins, then the newest
/// session-bound plan, then the newest plan at all.
Plan? _activePlan(List<Plan> plans, String? sessionId) {
  if (plans.isEmpty) return null;
  const live = {'executing', 'approved', 'pending_approval', 'completed'};
  for (final plan in plans) {
    if (live.contains(plan.state) && plan.phases.isNotEmpty) return plan;
  }
  if (sessionId != null && sessionId.isNotEmpty) {
    for (final plan in plans) {
      if (plan.sourceSession == sessionId) return plan;
    }
  }
  return plans.first;
}

/// First phase that has not finished, else the last one.
PlanPhase? _activePhase(Plan plan) {
  if (plan.phases.isEmpty) return null;
  for (final phase in plan.phases) {
    if (phase.state != 'completed' && phase.state != 'confirmed') {
      return phase;
    }
  }
  return plan.phases.last;
}

String _phaseLabel(PlanPhase phase) =>
    '${phase.sequence} ${phase.name.toLowerCase()}';

/// A phase's leaves are its steps, and the plans API ships step COUNTS rather
/// than named steps, so the leaf row reports where execution sits inside the
/// active phase.
String _leafLabel(PlanPhase? phase) {
  if (phase == null || phase.totalSteps <= 0) return '-';
  final index = phase.completedSteps >= phase.totalSteps
      ? phase.totalSteps
      : phase.completedSteps + 1;
  return 'step $index/${phase.totalSteps}';
}

/// `done | run | todo` — the drawer's three status words.
String _phaseStatus(String state) {
  switch (state) {
    case 'completed':
    case 'confirmed':
      return 'done';
    case 'approved':
    case 'executing':
    case 'in_progress':
    case 'running':
      return 'run';
    default:
      return 'todo';
  }
}

/// Owner of the plan: the agent the plan's bound task is assigned to. The
/// plans API carries no owner field of its own.
String? _ownerOf(Plan plan, List<Task> tasks) {
  final taskId = plan.taskID;
  if (taskId == null || taskId.isEmpty) return null;
  for (final task in tasks) {
    if (task.id != taskId) continue;
    final agentId = task.agentId;
    if (agentId != null && agentId.isNotEmpty) return agentId.toLowerCase();
  }
  return null;
}

// ---------------------------------------------------------------------------
// tools tab
// ---------------------------------------------------------------------------

/// Current turn's tool calls: the newest message that carries any.
///
/// `ChatMessage.toolCalls` is the only tool-call list the GUI receives, and a
/// `ToolCallRecord` carries no duration — only its `at` stamp — so a row's
/// duration is the gap to the NEXT call's stamp, the only timing evidence the
/// wire carries. A row without usable stamps renders `-`, never a guess.
class _ToolsBody extends ConsumerWidget {
  const _ToolsBody();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final session = ref.watch(activeSessionProvider);
    final sessionId = session?.id;
    final note = Text(
      'no tool calls this turn',
      style: CyberpunkTypography.bodySmall.copyWith(
        color: palette.textMuted,
        fontSize: 11,
      ),
    );

    if (sessionId == null || sessionId.isEmpty) return note;

    final calls = _currentTurnCalls(
      ref.watch(chatProvider(sessionId)).messages,
    );
    if (calls.isEmpty) return note;

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (var i = 0; i < calls.length; i++)
          _ToolCallRow(
            name: calls[i].name,
            target: calls[i].argsSummary,
            durationMs: _toolDurationMs(calls[i].at, _nextStamp(calls, i)),
          ),
      ],
    );
  }
}

List<ToolCallRecord> _currentTurnCalls(List<ChatMessage> messages) {
  for (final message in messages.reversed) {
    final calls = message.toolCalls;
    if (calls != null && calls.isNotEmpty) return calls;
  }
  return const [];
}

String _nextStamp(List<ToolCallRecord> calls, int index) {
  for (var i = index + 1; i < calls.length; i++) {
    final at = calls[i].at;
    if (at.isNotEmpty) return at;
  }
  return '';
}

/// `null` when either stamp is missing or unparseable.
int? _toolDurationMs(String start, String end) {
  if (start.isEmpty || end.isEmpty) return null;
  final from = DateTime.tryParse(start);
  final to = DateTime.tryParse(end);
  if (from == null || to == null) return null;
  final delta = to.difference(from).inMilliseconds;
  return delta < 0 ? null : delta;
}

/// name | target | duration, all monospace.
class _ToolCallRow extends StatelessWidget {
  const _ToolCallRow({
    required this.name,
    required this.target,
    required this.durationMs,
  });

  final String name;
  final String target;
  final int? durationMs;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final style = CyberpunkTypography.bodySmall.copyWith(
      fontFamily: 'monospace',
      fontSize: 10.5,
    );
    final duration = durationMs == null ? '-' : '$durationMs ms';
    return Padding(
      padding: const EdgeInsets.only(bottom: 3),
      child: Row(
        children: [
          Text(
            name.toLowerCase(),
            style: style.copyWith(color: palette.secondary),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: Text(
              target.toLowerCase(),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: style.copyWith(color: palette.textMuted),
            ),
          ),
          const SizedBox(width: 6),
          Text(duration, style: style.copyWith(color: palette.textMuted)),
        ],
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// changes tab
// ---------------------------------------------------------------------------

/// Changes tab: the attention feed's `changes` kind as decision cards, then
/// the bulk picks.
///
/// Data source (issue #286): [changeCardsProvider] reads the OW-C2 attention
/// feed (`attention.list`, kind `changes`) — the pending-changes registry no
/// longer feeds a card anywhere. The feed's 15s poll is armed by the overwatch
/// tab's visibility gate, so the drawer asks for one read when the tab opens;
/// otherwise the cards would sit empty until that tab was visited.
///
/// Resolve, per option-level wiring (the leaf-07 rule):
///  * `A` (`changes.accept`, the item-level envelope) takes the existing
///    accept call the changes tool panel's button takes (`acceptPendingChange`,
///    the same server path the RPC binds), which is why it is dispatched by
///    verb rather than through the generic bridge.
///  * `B` (`changes.reject`, the option's OWN envelope) is dispatched through
///    that rpc via the bus/call bridge. Before this, B could only re-open the
///    tool panel, so reject was unreachable from the card.
///  * an option the feed gives no resolve is rendered disabled by the card and
///    never reaches this code.
/// Either pick re-polls the feed (the card disappears) and invalidates the
/// pending-changes counts, so the footer chip and the status bar follow.
class _ChangesBody extends ConsumerStatefulWidget {
  const _ChangesBody();

  @override
  ConsumerState<_ChangesBody> createState() => _ChangesBodyState();
}

class _ChangesBodyState extends ConsumerState<_ChangesBody> {
  /// `changes.accept`: the verb with a dedicated client call (the accept path
  /// the changes tool panel uses).
  static const String _acceptRpc = 'changes.accept';

  /// One-line error for the degraded state (Dio essays wrap the useful part).
  static String _errorLine(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 140) s = '${s.substring(0, 137)}…';
    return s;
  }

  /// Timer armed on mount that performs the one feed read (POL-05). The
  /// refresh must NOT fire at mount time: overwatch_provider's activation
  /// contract (its `setPollingActive` doc) forbids a mount-time HTTP call —
  /// it would leave a Dio timeout timer pending at teardown. A one-shot
  /// 1s timer is the documented activation shape; dispose() cancels it.
  Timer? _feedReadTimer;

  @override
  void initState() {
    super.initState();
    // One feed read when the tab opens, deferred onto a one-shot timer per
    // the overwatch activation contract (see [_feedReadTimer]). A failure
    // leaves the stale/error treatment to the provider's own state.
    _feedReadTimer = Timer(const Duration(seconds: 1), () {
      _feedReadTimer = null;
      if (!mounted) return;
      unawaited(ref.read(overwatchProvider.notifier).refresh());
    });
  }

  @override
  void dispose() {
    _feedReadTimer?.cancel();
    _feedReadTimer = null;
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final note = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 11,
    );

    final cards = ref.watch(changeCardsProvider);
    final feed = ref.watch(overwatchProvider);
    if (cards.isEmpty && feed.isLoading) {
      return const LoadingNote('loading changes');
    }
    if (cards.isEmpty && feed.error != null) {
      return Text(
        'changes unavailable: ${_errorLine(feed.error!)}',
        key: const ValueKey('drawer-changes-error'),
        style: note.copyWith(color: palette.error),
      );
    }

    return Column(
      key: const ValueKey('drawer-changes-body'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Count chip: the same card list, so the number can never disagree
        // with the cards under it.
        Align(alignment: Alignment.centerLeft, child: _countChip(cards.length)),
        const SizedBox(height: 8),
        ChangeCardsPane(
          cards: cards,
          onResolve: (picked) => unawaited(_resolveCard(picked)),
          onBulkResolve: (optionKey) => unawaited(_bulkPick(optionKey, cards)),
        ),
      ],
    );
  }

  Widget _countChip(int count) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('drawer-changes-count'),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        '$count changes',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: count > 0 ? palette.warning : palette.secondary,
          fontSize: 10.5,
        ),
      ),
    );
  }

  /// The card's option with [key], or null when the card has no such row.
  static ChangeOption? _optionOf(ChangeCardModel card, String key) {
    for (final option in card.options) {
      if (option.key == key) return option;
    }
    return null;
  }

  /// Dispatch one card's option through the rpc the feed named.
  ///
  /// Returns null on success (and on the no-op case a disabled row cannot
  /// reach), or a failure message.
  Future<String?> _dispatch(ChangeCardModel card, String optionKey) async {
    final option = _optionOf(card, optionKey);
    final resolve = option?.resolve;
    if (option == null || !option.enabled || resolve == null) return null;
    if (resolve.rpc.isEmpty) return null;

    final client = ref.read(sdkClientProvider);
    final notifier = ref.read(overwatchProvider.notifier);
    final changeId = resolve.params['id'];
    String? failure;
    try {
      if (resolve.rpc == _acceptRpc &&
          changeId is String &&
          changeId.isNotEmpty) {
        await client.acceptPendingChange(changeId);
      } else if (!await notifier.dispatchResolve(resolve)) {
        // dispatchResolve already re-polled the feed, so this is report-only.
        failure = 'resolve failed: ${resolve.rpc}';
        return failure;
      }
    } catch (e) {
      failure = '$e'.replaceFirst('SdkApiException: ', '');
    }
    // A reply that looked like a failure may still have landed server-side;
    // re-polling either way keeps the card honest (one refresh path).
    unawaited(notifier.refresh());
    return failure;
  }

  Future<void> _resolveCard(ChangeResolve picked) async {
    final resolve = _optionOf(picked.card, picked.optionKey)?.resolve;
    if (resolve == null || resolve.rpc.isEmpty) return;
    final failure = await _dispatch(picked.card, picked.optionKey);
    if (!mounted) return;
    // The counts derive from the registry, not the feed: drop the cached
    // entries so the footer chip and status bar re-read them.
    ref.invalidate(sessionPendingChangeEntriesProvider);
    _report(failure: failure, rpc: resolve.rpc);
  }

  Future<void> _bulkPick(String optionKey, List<ChangeCardModel> cards) async {
    if (optionKey != 'A') {
      // Review one by one: the existing changes tool panel is the review
      // surface — never a second diff renderer in the drawer.
      if (GoRouter.maybeOf(context) == null) return;
      unawaited(openToolFromMenu(context, ref, 'changes'));
      return;
    }
    var applied = 0;
    var eligible = 0;
    String? failure;
    for (final card in cards) {
      if (_optionOf(card, 'A')?.resolve == null) continue;
      eligible++;
      final result = await _dispatch(card, 'A');
      if (result == null) {
        applied++;
      } else {
        failure ??= result;
      }
    }
    if (!mounted) return;
    ref.invalidate(sessionPendingChangeEntriesProvider);
    _reportBulk(applied: applied, total: eligible, failure: failure);
  }

  /// Outcome word for a single resolve, lowercase (`accepted the change`).
  static String _doneWord(String rpc) {
    switch (rpc.split('.').last) {
      case 'accept':
        return 'accepted the change';
      case 'reject':
        return 'rejected the change';
      default:
        return 'resolved via $rpc';
    }
  }

  void _report({required String? failure, required String rpc}) {
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    final palette = CyberpunkColors.active;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null ? _doneWord(rpc) : 'resolve failed: $failure')
              .toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: failure == null ? palette.textPrimary : palette.error,
          ),
        ),
        backgroundColor: palette.surface,
        duration: const Duration(seconds: 3),
      ),
    );
  }

  void _reportBulk({
    required int applied,
    required int total,
    required String? failure,
  }) {
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    final palette = CyberpunkColors.active;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null
                  ? 'applied $applied of $total changes'
                  : 'apply failed: $failure')
              .toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: failure == null ? palette.textPrimary : palette.error,
          ),
        ),
        backgroundColor: palette.surface,
        duration: const Duration(seconds: 3),
      ),
    );
  }
}
