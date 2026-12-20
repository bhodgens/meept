import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../../models/api_models.dart'
    show ChatMessage, Plan, PlanPhase, Task, ToolCallRecord;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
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
        color: palette.surface,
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
          Semantics(
            label: 'close context panel',
            button: true,
            child: IconButton(
              tooltip: 'close context panel',
              iconSize: 14,
              visualDensity: VisualDensity.compact,
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints.tightFor(width: 24, height: 24),
              icon: Icon(Icons.close, color: palette.textMuted),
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
      return Text('loading plans', style: _note(palette.textMuted));
    }
    if (planState.error != null) {
      return Text(planState.error!.toLowerCase(), style: _note(palette.error));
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

/// Changes tab: one decision card per pending set, then the bulk picks.
///
/// Reads the same client call the changes tool panel uses; the card list is
/// the frontend projection (GUI-C5), so nothing here issues a new RPC.
///
/// Resolve (GUI-C5):
///  * `A` approves through `acceptPendingChange` — the exact path the changes
///    tool panel's accept button takes. The projection yields one card for the
///    session's whole pending set, so "approve all" and the card's `A` are the
///    same operation.
///  * `B` opens that panel through `openToolFromMenu`; review is never
///    reimplemented in the drawer (no second diff surface, no alert).
///
/// Approving the last change empties the set, so the pane falls back to its
/// empty state instead of leaving a `0` card.
class _ChangesBody extends ConsumerWidget {
  const _ChangesBody();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final note = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 11,
    );

    final sessionId = ref.watch(activeSessionProvider)?.id;
    if (sessionId == null || sessionId.isEmpty) {
      // No session means no pending set: the empty state, never a card.
      return const ChangeCardsPane(cards: [], onResolve: _ignoreResolve);
    }

    final entries = ref.watch(sessionPendingChangeEntriesProvider(sessionId));
    if (entries.isLoading) {
      return Text('loading changes', style: note);
    }
    if (entries.hasError) {
      return Text(
        'changes unavailable',
        style: note.copyWith(color: palette.error),
      );
    }

    final cards = ref.watch(changeCardsProvider(sessionId));
    return ChangeCardsPane(
      cards: cards,
      onResolve: (resolve) =>
          _resolve(context, ref, sessionId, resolve.optionKey),
      onBulkResolve: (optionKey) =>
          _resolve(context, ref, sessionId, optionKey),
    );
  }

  void _resolve(
    BuildContext context,
    WidgetRef ref,
    String sessionId,
    String optionKey,
  ) {
    if (optionKey == 'A') {
      unawaited(_approvePending(context, ref, sessionId));
      return;
    }
    // Option B: the existing changes tool panel. Without a router (a pane
    // pumped bare) there is nowhere to go, so the pick is a no-op rather than
    // a crash — the panel itself is the review surface.
    if (GoRouter.maybeOf(context) == null) return;
    unawaited(openToolFromMenu(context, ref, 'changes'));
  }

  /// Accepts every pending change in the session's set, one client call per
  /// entry, then invalidates the source provider so the count chip and the
  /// card list both re-derive. A failed accept is reported, not swallowed, and
  /// never retried here.
  Future<void> _approvePending(
    BuildContext context,
    WidgetRef ref,
    String sessionId,
  ) async {
    final entries = ref
        .read(sessionPendingChangeEntriesProvider(sessionId))
        .valueOrNull;
    if (entries == null || entries.isEmpty) return;

    final client = ref.read(sdkClientProvider);
    var applied = 0;
    String? failure;
    for (final entry in entries) {
      try {
        await client.acceptPendingChange(entry.id);
        applied++;
      } catch (e) {
        failure ??= '$e'.replaceFirst('SdkApiException: ', '');
      }
    }

    ref.invalidate(sessionPendingChangeEntriesProvider(sessionId));

    if (!context.mounted) return;
    final palette = CyberpunkColors.active;
    final messenger = ScaffoldMessenger.maybeOf(context);
    messenger?.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null
                  ? 'applied $applied of ${entries.length} changes'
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

void _ignoreResolve(ChangeResolve _) {}
