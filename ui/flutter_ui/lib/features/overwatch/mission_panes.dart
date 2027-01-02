/// Overwatch drill detail pane (leaf 05, plan 20261218-overwatch-tab).
///
/// Mirrors the LEFT pane of sketches/mission-control/mission-commander:
/// goal header (title + state pill + meta + phase chips), then a
/// GRAPH / COST / VERDICTS tab set over the selected mission's OW-C1
/// blocks. Colors ONLY via OverwatchColors getters (R4 no-hex gate);
/// data ONLY via fields present in overwatch_models.dart — display
/// values the payload lacks are reported as contract gaps in the leaf
/// report, never invented (see the verdicts[] note in _VerdictsTab and
/// the budget-cap note in _CostTab).
///
/// Leaf 07 composes this into the drill scaffold's detail slot (frozen
/// class name `MissionPanes`).
library;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../theme/typography.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'overwatch_models.dart';
import 'overwatch_provider.dart';
import 'overwatch_theme.dart';
import '../../theme/colors.dart';

/// Drill detail pane for the selected mission (or an explicit mission).
///
/// When [mission] is null it follows selectedMissionProvider; with no
/// mission selected it renders a quiet empty state (never crashes — the
/// provider may hold data from before a project switch).
class MissionPanes extends ConsumerStatefulWidget {
  final ProjectMission? mission;

  const MissionPanes({super.key, this.mission});

  @override
  ConsumerState<MissionPanes> createState() => _MissionPanesState();
}

enum _PaneTab { graph, cost, verdicts }

class _MissionPanesState extends ConsumerState<MissionPanes> {
  _PaneTab _tab = _PaneTab.graph;

  @override
  Widget build(BuildContext context) {
    final snapshot = widget.mission ?? ref.watch(selectedMissionProvider);
    // Leaf-07 T1: re-anchor the snapshot to the LATEST poll so a resolve's
    // re-poll updates the drill's asks/step/verdict states immediately
    // (journaled cards must not linger against stale mission data). Falls
    // back to the snapshot when the payload no longer serves the goal.
    final mission = snapshot == null
        ? null
        : ref.watch(selectedMissionForProvider(snapshot.goal.id)) ?? snapshot;
    if (mission == null) {
      return Center(
        key: const ValueKey('overwatch-mission-panes-empty'),
        child: Text(
          'no mission selected',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: OverwatchColors.textMuted,
          ),
        ),
      );
    }
    return Container(
      key: const ValueKey('overwatch-mission-panes'),
      color: OverwatchColors.background,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _GoalHeader(mission: mission),
          _TabBar(
            selected: _tab,
            rightLabel: _tabCountLabel(mission),
            onSelect: (tab) => setState(() => _tab = tab),
          ),
          Expanded(
            child: IndexedStack(
              index: _tab.index,
              children: [
                _GraphTab(mission: mission),
                _CostTab(mission: mission),
                _VerdictsTab(mission: mission),
              ],
            ),
          ),
        ],
      ),
    );
  }

  /// Mockup #tabcount: per-tab summary shown on the tab strip.
  String _tabCountLabel(ProjectMission mission) {
    switch (_tab) {
      case _PaneTab.graph:
        return '${mission.tasks.length} tasks · ${_stepCount(mission)} steps';
      case _PaneTab.cost:
        return '\$${mission.rollup.costUsd.toStringAsFixed(2)} rollup';
      case _PaneTab.verdicts:
        return '${_verdictRows(mission).length} review rows';
    }
  }
}

// ===== shared state-string mapping (wire enums verbatim) =====

/// goal.state <- employee.GoalState: active|paused|retired|blocked.
/// plan/task states extend it with pending|planning|awaiting_approval|
/// executing|testing|completed|failed|rejected|cancelled|in_progress.
class _StateRole {
  final Color color;

  /// true when the pane should pulse/emphasise (mockup blink roles).
  final bool live;

  const _StateRole(this.color, {this.live = false});
}

_StateRole _stateRole(String state) {
  switch (state) {
    case 'active':
    case 'in_progress':
    case 'executing':
    case 'running':
    case 'scheduled':
      return _StateRole(OverwatchColors.stateActive, live: true);
    case 'testing':
    case 'reviewing':
      return _StateRole(OverwatchColors.info, live: true);
    case 'awaiting_approval':
    case 'blocked':
      return _StateRole(OverwatchColors.attention);
    case 'failed':
    case 'rejected':
      return _StateRole(OverwatchColors.stateFailed);
    case 'completed':
    case 'approved':
    case 'confirmed':
      return _StateRole(OverwatchColors.stateCompleted);
    case 'retired':
    case 'cancelled':
    case 'skipped':
    default:
      return _StateRole(OverwatchColors.statePending);
  }
}

/// Step state -> mockup step class (done/run/fail/queue).
enum _StepMark { done, run, fail, queue }

_StepMark _stepMark(String state) {
  switch (state) {
    case 'completed':
    case 'approved':
      return _StepMark.done;
    case 'running':
    case 'reviewing':
    case 'scheduled':
      return _StepMark.run;
    case 'failed':
    case 'rejected':
      return _StepMark.fail;
    default:
      return _StepMark.queue;
  }
}

Color _stepMarkColor(_StepMark mark) {
  switch (mark) {
    case _StepMark.done:
      return OverwatchColors.stateCompleted;
    case _StepMark.run:
      return OverwatchColors.stateActive;
    case _StepMark.fail:
      return OverwatchColors.stateFailed;
    case _StepMark.queue:
      return OverwatchColors.textMuted;
  }
}

int _stepCount(ProjectMission mission) =>
    mission.tasks.fold(0, (sum, t) => sum + t.steps.length);

/// Steps whose depends_on within the same task are not yet done — the
/// model-derivable blocked-on source (leaf doc: "from pending+unmet-dep").
List<String> _unmetDeps(MissionTask task, MissionStep step) {
  const doneStates = {'completed', 'approved'};
  final byId = {for (final s in task.steps) s.id: s};
  return step.dependsOn
      .where((d) => !doneStates.contains(byId[d]?.state))
      .toList(growable: false);
}

/// VERDICTS rows. Preferred source: the payload's C3 verdicts[] block
/// (leaf 07 gap-1 fold-in — judge_model_id/created_at render for real).
/// Older daemons without the key fall back to rows derived from step
/// states, flagged by the gap note (leaf 05 honest-gap posture).
class _VerdictRow {
  final String subjectId;
  final String verdictLabel;
  final Color color;

  /// revision pointer: this step revises [revOf], or a later step revises it.
  final String revisionNote;

  /// payload rows: the judging model + verdict timestamp ('' on derived rows).
  final String judgeModelId;
  final String createdAt;

  /// True when this row came from the verdicts[] payload, not step states.
  final bool fromPayload;

  const _VerdictRow(
    this.subjectId,
    this.verdictLabel,
    this.color,
    this.revisionNote, {
    this.judgeModelId = '',
    this.createdAt = '',
    this.fromPayload = false,
  });
}

/// Frozen category vocabulary (internal/modelrating/catalog.go): 'pass' is
/// the verdict-free row; every other category is a defect.
bool _isPassVerdict(String category) => category == 'pass';

List<_VerdictRow> _verdictRows(ProjectMission mission) {
  if (mission.verdicts.isNotEmpty) {
    return [
      for (final v in mission.verdicts)
        _VerdictRow(
          v.subjectId,
          v.verdict,
          _isPassVerdict(v.verdict)
              ? OverwatchColors.stateCompleted
              : OverwatchColors.error,
          '',
          judgeModelId: v.judgeModelId,
          createdAt: v.createdAt,
          fromPayload: true,
        ),
    ];
  }
  final rows = <_VerdictRow>[];
  for (final task in mission.tasks) {
    for (final step in task.steps) {
      final revises = mission.tasks
          .expand((t) => t.steps)
          .where((s) => s.revisionOf == step.id)
          .map((s) => s.id)
          .toList(growable: false);
      final revNote = step.revisionOf.isNotEmpty
          ? 'revision of ${step.revisionOf}'
          : revises.isNotEmpty
          ? '-> ${revises.first}'
          : '';
      switch (step.state) {
        case 'approved':
        case 'completed':
          rows.add(
            _VerdictRow(
              '${task.id}/${step.id}',
              'pass',
              OverwatchColors.stateCompleted,
              revNote,
            ),
          );
          break;
        case 'rejected':
          rows.add(
            _VerdictRow(
              '${task.id}/${step.id}',
              'rejected',
              OverwatchColors.stateFailed,
              revNote,
            ),
          );
          break;
        case 'failed':
          rows.add(
            _VerdictRow(
              '${task.id}/${step.id}',
              'failed',
              OverwatchColors.error,
              revNote,
            ),
          );
          break;
        case 'reviewing':
          rows.add(
            _VerdictRow(
              '${task.id}/${step.id}',
              'pending review',
              OverwatchColors.info,
              revNote,
            ),
          );
          break;
        default:
          // pending/ready/running/scheduled/skipped steps carry no verdict.
          break;
      }
    }
  }
  return rows;
}

// ===== header: title, state pill, meta, phase chips =====

class _GoalHeader extends StatelessWidget {
  final ProjectMission mission;

  const _GoalHeader({required this.mission});

  @override
  Widget build(BuildContext context) {
    final goal = mission.goal;
    final role = _stateRole(goal.state);
    final phases = [
      for (final plan in mission.plans)
        for (final phase in plan.phases) MapEntry(plan.title, phase),
    ];
    return Container(
      key: const ValueKey('overwatch-goal-header'),
      padding: const EdgeInsets.fromLTRB(18, 14, 18, 10),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: OverwatchColors.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Flexible(
                child: Text(
                  goal.objective.isEmpty ? goal.id : goal.objective,
                  key: const ValueKey('overwatch-goal-title'),
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.headlineSmall.copyWith(
                    color: OverwatchColors.textPrimary,
                  ),
                ),
              ),
              const SizedBox(width: 12),
              _StatePill(label: goal.state, color: role.color),
            ],
          ),
          const SizedBox(height: 7),
          Wrap(
            spacing: 22,
            runSpacing: 4,
            children: [
              if (mission.plans.isNotEmpty)
                _meta('plan', mission.plans.first.id),
              _meta('employee', goal.employeeId),
              _meta('rounds', '${goal.roundsStarted}/${goal.maxRounds}'),
              _meta('health', goal.health),
              _meta('tier', '${goal.autonomyTier}'),
              _metaNum(
                'cost rollup',
                '\$${mission.rollup.costUsd.toStringAsFixed(2)}',
              ),
            ],
          ),
          // Issue #292 budget-continue: a blocked goal offers the cap-raise
          // + resume action inline in the drill header. The continue
          // raises the tripped task's cap past both the current cap and
          // the spent amount (the server refuses anything less with a
          // user-language error, which the inline error line renders).
          if (goal.state == 'blocked' && mission.tasks.isNotEmpty)
            _BudgetContinueRow(mission: mission),
          if (phases.isNotEmpty) ...[
            const SizedBox(height: 12),
            SingleChildScrollView(
              key: const ValueKey('overwatch-phase-strip'),
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (final entry in phases)
                    Padding(
                      padding: const EdgeInsets.only(right: 6),
                      child: _PhaseChip(
                        label: entry.value.name,
                        tooltip: entry.key.isEmpty
                            ? entry.value.name
                            : '${entry.key} · ${entry.value.name}',
                        role: _stateRole(entry.value.state),
                        deps: entry.value.dependsOn,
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

  Widget _meta(String label, String value) => _metaRow(label, value, false);

  Widget _metaNum(String label, String value) => _metaRow(label, value, true);

  Widget _metaRow(String label, String value, bool emphasize) {
    return Text.rich(
      TextSpan(
        children: [
          TextSpan(
            text: '$label ',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
          TextSpan(
            text: value,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: emphasize
                  ? OverwatchColors.textPrimary
                  : OverwatchColors.textPrimary.withValues(alpha: 0.8),
            ),
          ),
        ],
      ),
    );
  }
}

class _StatePill extends StatelessWidget {
  final String label;
  final Color color;

  const _StatePill({required this.label, required this.color});

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(color: color.withValues(alpha: 0.5)),
        borderRadius: BorderRadius.circular(2),
      ),
      child: Text(
        label.toUpperCase(),
        style: CyberpunkTypography.label.copyWith(
          fontSize: 10,
          letterSpacing: 1.6,
          color: color,
        ),
      ),
    );
  }
}

/// Issue #292 continue action row: rendered on a blocked goal's drill
/// header. Tapping continue raises the first task's per-task cost cap to
/// 2x the goal's rollup cost (always past both the configured cap and
/// the recorded spend in practice) and resumes the goal through
/// goal.budget_continue. Failures render inline with the server's
/// user-language refusal verbatim — never a silent no-op.
class _BudgetContinueRow extends ConsumerStatefulWidget {
  final ProjectMission mission;

  const _BudgetContinueRow({required this.mission});

  @override
  ConsumerState<_BudgetContinueRow> createState() => _BudgetContinueRowState();
}

class _BudgetContinueRowState extends ConsumerState<_BudgetContinueRow> {
  bool _inFlight = false;
  String? _error;

  Future<void> _continue() async {
    if (_inFlight) return;
    final mission = widget.mission;
    if (mission.tasks.isEmpty) {
      setState(() {
        _error = 'continue refused: no tasks on this mission';
      });
      return;
    }
    final newCap = (mission.rollup.costUsd * 2).clamp(0.01, double.infinity);
    // E-14: raising the budget cap spends money past the configured cap and
    // resumes the goal, so confirm first and show the exact cap being
    // authorised. Cancel is a no-op.
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        key: const ValueKey('overwatch-budget-continue-confirm-dialog'),
        title: const Text('raise budget cap and resume?'),
        content: Text(
          'goal ${mission.goal.id}: raise the per-task cost cap '
          '${mission.rollup.budgetCapUsd == null ? 'to \$${newCap.toStringAsFixed(2)}' : 'from \$${mission.rollup.budgetCapUsd!.toStringAsFixed(2)} to \$${newCap.toStringAsFixed(2)}'} '
          '(2x the \$${mission.rollup.costUsd.toStringAsFixed(2)} rolled-up spend) '
          'and resume the goal?',
        ),
        actions: [
          TextButton(
            key: const ValueKey('overwatch-budget-continue-cancel'),
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: const Text('cancel'),
          ),
          FilledButton(
            key: const ValueKey('overwatch-budget-continue-confirm'),
            onPressed: () => Navigator.of(dialogContext).pop(true),
            child: const Text('raise cap + resume'),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    setState(() {
      _inFlight = true;
      _error = null;
    });
    final ok = await ref
        .read(overwatchProvider.notifier)
        .budgetContinue(mission.goal.id, mission.tasks.first.id, newCap);
    if (!mounted) return;
    setState(() {
      _inFlight = false;
      if (ok) {
        _error = null;
      } else {
        final err = ref.read(overwatchProvider).error;
        _error = 'continue refused: ${err ?? 'rpc error'}'.toLowerCase();
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    return Padding(
      key: const ValueKey('overwatch-budget-continue-row'),
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          OutlinedButton(
            key: const ValueKey('overwatch-budget-continue'),
            onPressed: _inFlight ? null : _continue,
            style: OutlinedButton.styleFrom(
              padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
              side: BorderSide(color: OverwatchColors.attention),
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(2),
              ),
            ),
            child: _inFlight
                ? SizedBox(
                    width: 12,
                    height: 12,
                    child: CircularProgressIndicator(
                      strokeWidth: 2,
                      color: OverwatchColors.accent,
                    ),
                  )
                : Text(
                    'continue (raise cap + resume)',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: OverwatchColors.attention,
                    ),
                  ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              _error == null
                  ? 'raise the cost cap past the spent amount and resume this goal'
                  : _error!,
              key: _error == null
                  ? null
                  : const ValueKey('overwatch-budget-continue-error'),
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: _error == null
                    ? OverwatchColors.textMuted
                    : OverwatchColors.error,
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _PhaseChip extends StatelessWidget {
  final String label;
  final String tooltip;
  final _StateRole role;
  final List<String> deps;

  const _PhaseChip({
    required this.label,
    required this.tooltip,
    required this.role,
    required this.deps,
  });

  @override
  Widget build(BuildContext context) {
    final depText = deps.isEmpty ? '' : '  dep ${deps.join(', ')} -> $label';
    return Tooltip(
      message: deps.isEmpty ? tooltip : '$tooltip$depText',
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 9, vertical: 3),
        decoration: BoxDecoration(
          border: Border.all(color: role.color.withValues(alpha: 0.5)),
          borderRadius: BorderRadius.circular(2),
          color: role.live
              ? role.color.withValues(alpha: 0.12)
              : CyberpunkColors.blackTransparent(0.0),
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Container(
              width: 5,
              height: 5,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: role.color,
              ),
            ),
            const SizedBox(width: 6),
            ConstrainedBox(
              constraints: const BoxConstraints(maxWidth: 140),
              child: Text(
                label,
                overflow: TextOverflow.ellipsis,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 10,
                  letterSpacing: 0.8,
                  color: role.color,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}

// ===== tab strip =====

class _TabBar extends StatelessWidget {
  final _PaneTab selected;
  final String rightLabel;
  final ValueChanged<_PaneTab> onSelect;

  const _TabBar({
    required this.selected,
    required this.rightLabel,
    required this.onSelect,
  });

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        // C2/C5: three tab buttons plus the tab-count label overflow a narrow
        // drill pane (the stacked phone body, or the 1/3 split at 794pt).
        // Below 420pt the tabs tighten their padding and the count label
        // ellipsizes in the remaining space. Desktop widths keep 16pt tab
        // padding and the 18pt gutter byte-for-byte.
        final compact = constraints.maxWidth < 420;
        final tabPadding = compact ? 10.0 : 16.0;
        return Container(
          padding: EdgeInsets.symmetric(horizontal: compact ? 8 : 18),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: OverwatchColors.border)),
          ),
          child: Row(
            children: [
              for (final tab in _PaneTab.values)
                _tabButton(_paneTabName(tab), tab, tabPadding),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  rightLabel,
                  key: const ValueKey('overwatch-pane-tabcount'),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  textAlign: TextAlign.right,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 10,
                    letterSpacing: 1,
                    color: OverwatchColors.textMuted,
                  ),
                ),
              ),
            ],
          ),
        );
      },
    );
  }

  String _paneTabName(_PaneTab tab) {
    switch (tab) {
      case _PaneTab.graph:
        return 'graph';
      case _PaneTab.cost:
        return 'cost';
      case _PaneTab.verdicts:
        return 'verdicts';
    }
  }

  Widget _tabButton(String label, _PaneTab tab, double horizontalPadding) {
    final sel = tab == selected;
    return Semantics(
      button: true,
      selected: sel,
      label: label,
      onTap: () => onSelect(tab),
      child: ExcludeSemantics(
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            key: ValueKey('overwatch-pane-tab-$label'),
            onTap: () => onSelect(tab),
            excludeFromSemantics: true,
            child: Container(
              // C4: iOS tabs reach the 44pt touch floor; desktop keeps the
              // compact 9pt-padded strip.
              constraints: isIosPlatform
                  ? const BoxConstraints(minHeight: kIosTouchTarget)
                  : null,
              alignment: Alignment.center,
              padding: EdgeInsets.symmetric(
                horizontal: horizontalPadding,
                vertical: isIosPlatform ? 4 : 9,
              ),
              decoration: BoxDecoration(
                border: Border(
                  bottom: BorderSide(
                    color: sel
                        ? OverwatchColors.info
                        : CyberpunkColors.blackTransparent(0.0),
                    width: 2,
                  ),
                ),
              ),
              child: Text(
                label.toUpperCase(),
                style: CyberpunkTypography.label.copyWith(
                  fontSize: 11,
                  letterSpacing: 1.8,
                  color: sel
                      ? OverwatchColors.info
                      : OverwatchColors.textMuted.withValues(alpha: 0.7),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

// ===== GRAPH tab =====

class _GraphTab extends StatelessWidget {
  final ProjectMission mission;

  const _GraphTab({required this.mission});

  @override
  Widget build(BuildContext context) {
    final taskCount = mission.tasks.length;
    final stepTotal = _stepCount(mission);
    return ListView(
      key: const ValueKey('overwatch-graph-body'),
      padding: const EdgeInsets.fromLTRB(18, 14, 18, 40),
      children: [
        for (final task in mission.tasks) _TaskCard(task: task),
        // end-of-graph marker so trailing blank space reads intentional.
        Padding(
          padding: const EdgeInsets.only(top: 22, left: 2),
          child: Text(
            '// end of graph - $taskCount task${taskCount == 1 ? '' : 's'}, '
            '$stepTotal steps',
            key: const ValueKey('overwatch-graph-end'),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              letterSpacing: 1.2,
              color: OverwatchColors.textMuted.withValues(alpha: 0.7),
            ),
          ),
        ),
      ],
    );
  }
}

class _TaskCard extends StatelessWidget {
  final MissionTask task;

  const _TaskCard({required this.task});

  @override
  Widget build(BuildContext context) {
    final role = _stateRole(task.state);
    // blocked-on: pending/ready steps with unmet deps (mockup .blk marker).
    final blockedSteps = task.steps
        .where((s) => _stepMark(s.state) == _StepMark.queue)
        .where((s) => _unmetDeps(task, s).isNotEmpty)
        .toList(growable: false);
    return Container(
      key: ValueKey('overwatch-task-${task.id}'),
      margin: const EdgeInsets.only(bottom: 14),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border.all(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.fromLTRB(12, 9, 12, 9),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: OverwatchColors.border)),
            ),
            child: Row(
              children: [
                // left rail state accent (mockup .task border-left).
                Container(
                  width: 2,
                  height: 14,
                  margin: const EdgeInsets.only(right: 10),
                  color: role.color,
                ),
                Text(
                  task.id,
                  style: CyberpunkTypography.bodyMedium.copyWith(
                    color: OverwatchColors.textPrimary,
                  ),
                ),
                const SizedBox(width: 10),
                Text(
                  task.assignedAgent.toUpperCase(),
                  style: CyberpunkTypography.label.copyWith(
                    fontSize: 10,
                    letterSpacing: 1.2,
                    color: OverwatchColors.textMuted,
                  ),
                ),
                if (blockedSteps.isNotEmpty) ...[
                  const SizedBox(width: 10),
                  Flexible(
                    child: Text(
                      '⛌ blocked on '
                      '${_unmetDeps(task, blockedSteps.first).join(', ')}',
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        fontSize: 10,
                        color: OverwatchColors.attention,
                      ),
                    ),
                  ),
                ],
                const Spacer(),
                Text(
                  '${task.progress.completed}/${task.progress.total}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: OverwatchColors.textMuted,
                  ),
                ),
                const SizedBox(width: 10),
                Text(
                  task.state,
                  style: CyberpunkTypography.label.copyWith(
                    fontSize: 10,
                    letterSpacing: 1.4,
                    color: role.color,
                  ),
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(12, 6, 12, 10),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (final step in task.steps) _StepRow(task: task, step: step),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _StepRow extends StatelessWidget {
  final MissionTask task;
  final MissionStep step;

  const _StepRow({required this.task, required this.step});

  @override
  Widget build(BuildContext context) {
    final mark = _stepMark(step.state);
    final color = _stepMarkColor(mark);
    final unmet = _unmetDeps(task, step);
    final depText = step.dependsOn.isEmpty
        ? null
        : 'dep ${step.dependsOn.join(', ')} -> ${step.id}';
    return Padding(
      key: ValueKey('overwatch-step-${task.id}/${step.id}'),
      padding: const EdgeInsets.symmetric(vertical: 5),
      child: Row(
        children: [
          // left rail connector tick (mockup .step::before).
          Container(width: 12, height: 1, color: OverwatchColors.border),
          const SizedBox(width: 9),
          Container(
            width: 9,
            height: 9,
            decoration: BoxDecoration(
              borderRadius: BorderRadius.circular(2),
              border: Border.all(
                color: color,
                width: 1,
                strokeAlign: BorderSide.strokeAlignCenter,
              ),
              color: mark == _StepMark.queue
                  ? CyberpunkColors.blackTransparent(0.0)
                  : color.withValues(alpha: mark == _StepMark.run ? 0.5 : 1.0),
            ),
          ),
          const SizedBox(width: 10),
          SizedBox(
            width: 44,
            child: Text(
              step.id,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
          Expanded(
            child: Text(
              step.state,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodyMedium.copyWith(
                fontSize: 11.5,
                color: mark == _StepMark.fail
                    ? OverwatchColors.stateFailed
                    : OverwatchColors.textPrimary.withValues(alpha: 0.85),
              ),
            ),
          ),
          if (depText != null) ...[
            const SizedBox(width: 8),
            Text(
              depText,
              key: ValueKey('overwatch-step-dep-${task.id}/${step.id}'),
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                // unmet deps read amber (blocked-on), met read dim.
                color: unmet.isEmpty
                    ? OverwatchColors.textMuted.withValues(alpha: 0.7)
                    : OverwatchColors.attention,
              ),
            ),
          ],
          if (step.revisionOf.isNotEmpty) ...[
            const SizedBox(width: 8),
            Text(
              'rev ${step.revisionOf}',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 9,
                color: OverwatchColors.info,
              ),
            ),
          ],
        ],
      ),
    );
  }
}

// ===== COST tab =====

class _CostTab extends StatelessWidget {
  final ProjectMission mission;

  const _CostTab({required this.mission});

  @override
  Widget build(BuildContext context) {
    final rollup = mission.rollup;
    final cap = rollup.budgetCapUsd;
    // Issue #290: the cap rides the rollup (spent == cost_usd from ONE
    // response). Absent (null) = no cap set — the pane stays exactly the
    // pre-#290 rendering (no line, no note). Present: a 'budget cap' bar
    // sized spent/cap (over-cap clamps full-width red) plus the header
    // cap figure, red over-cap, muted otherwise.
    final overCap = cap != null && cap > 0 && rollup.costUsd > cap;
    final bars = <(String, String, double)>[
      ('cost usd', '\$${rollup.costUsd.toStringAsFixed(2)}', 1.0),
      (
        'tokens sent',
        _compact(rollup.tokensSent),
        _ratio(rollup.tokensSent, rollup.tokensSent + rollup.tokensRecv),
      ),
      (
        'tokens recv',
        _compact(rollup.tokensRecv),
        _ratio(rollup.tokensRecv, rollup.tokensSent + rollup.tokensRecv),
      ),
      ('calls', '${rollup.calls}', _ratio(rollup.calls, 1 + rollup.calls)),
      ('errors', '${rollup.errors}', _ratio(rollup.errors, 1 + rollup.calls)),
    ];
    return ListView(
      key: const ValueKey('overwatch-cost-body'),
      padding: const EdgeInsets.fromLTRB(18, 14, 18, 40),
      children: [
        ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 640),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                crossAxisAlignment: CrossAxisAlignment.baseline,
                textBaseline: TextBaseline.alphabetic,
                children: [
                  Text(
                    '\$${rollup.costUsd.toStringAsFixed(2)}',
                    key: const ValueKey('overwatch-cost-total'),
                    style: CyberpunkTypography.headlineLarge.copyWith(
                      color: overCap
                          ? OverwatchColors.error
                          : OverwatchColors.textPrimary,
                    ),
                  ),
                  const Spacer(),
                  if (cap != null && cap > 0)
                    Text(
                      'cap \$${cap.toStringAsFixed(2)}'
                      '${overCap ? ' - spent over cap' : ''}',
                      key: const ValueKey('overwatch-cost-cap'),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        fontSize: 11,
                        color: overCap
                            ? OverwatchColors.error
                            : OverwatchColors.textMuted,
                      ),
                    ),
                ],
              ),
              const SizedBox(height: 20),
              for (final bar in bars)
                _CostBar(label: bar.$1, value: bar.$2, fraction: bar.$3),
              // Issue #290: the spent/cap bar — rendered only when a cap
              // is set on the goal (older payloads keep the mission-level
              // list unchanged).
              if (cap != null && cap > 0) ...[
                const SizedBox(height: 16),
                _BreakdownSection(
                  title: 'budget cap',
                  costs: {'cap': cap},
                  total: cap,
                  overSpent: rollup.costUsd > cap,
                  spentLabel:
                      'spent \$${rollup.costUsd.toStringAsFixed(2)} of cap',
                ),
              ],
              // Issue #291 breakdown: per-task / per-plan USD bars under
              // the mission summary, sized against the rollup total.
              // Rendered only when the payload carries attributed rows
              // (older daemons keep the mission-level-only pane).
              if (rollup.perTask.isNotEmpty) ...[
                const SizedBox(height: 16),
                _BreakdownSection(
                  title: 'per task',
                  costs: rollup.perTask,
                  total: rollup.costUsd,
                ),
              ],
              if (rollup.perPlan.isNotEmpty) ...[
                const SizedBox(height: 16),
                _BreakdownSection(
                  title: 'per plan',
                  costs: rollup.perPlan,
                  total: rollup.costUsd,
                ),
              ],
              const SizedBox(height: 18),
              Container(
                padding: const EdgeInsets.only(left: 12),
                decoration: BoxDecoration(
                  border: Border(
                    left: BorderSide(color: OverwatchColors.border, width: 2),
                  ),
                ),
                child: Text.rich(
                  TextSpan(
                    children: [
                      const TextSpan(text: 'missions on board: '),
                      TextSpan(
                        text:
                            '${mission.plans.length} plans · '
                            '${mission.tasks.length} tasks · '
                            '${_stepCount(mission)} steps · '
                            '${mission.asks} open asks',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: OverwatchColors.textPrimary,
                        ),
                      ),
                    ],
                    style: CyberpunkTypography.bodySmall.copyWith(
                      height: 1.6,
                      color: OverwatchColors.textMuted,
                    ),
                  ),
                ),
              ),
            ],
          ),
        ),
      ],
    );
  }

  static double _ratio(num part, num total) {
    if (total <= 0) return 0;
    return (part / total).clamp(0.0, 1.0).toDouble();
  }

  static String _compact(int n) {
    if (n >= 1000000) return '${(n / 1000000).toStringAsFixed(1)}m';
    if (n >= 1000) return '${(n / 1000).toStringAsFixed(1)}k';
    return '$n';
  }
}

class _CostBar extends StatelessWidget {
  final String label;
  final String value;
  final double fraction;

  /// Issue #290: forced error-color fill (the spent-over-cap line);
  /// null falls back to the existing errors/label rule below.
  final bool? over;

  const _CostBar({
    required this.label,
    required this.value,
    required this.fraction,
    this.over,
  });

  @override
  Widget build(BuildContext context) {
    final overBar = over ?? (label == 'errors' && fraction > 0);
    return Padding(
      padding: const EdgeInsets.only(bottom: 12),
      child: Row(
        children: [
          SizedBox(
            width: 150,
            child: Text(
              label,
              textAlign: TextAlign.right,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: OverwatchColors.textPrimary.withValues(alpha: 0.8),
              ),
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Container(
              height: 22,
              key: ValueKey('overwatch-cost-bar-$label'),
              decoration: BoxDecoration(
                border: Border.all(color: OverwatchColors.border),
                color: OverwatchColors.surface,
              ),
              alignment: Alignment.centerLeft,
              child: FractionallySizedBox(
                widthFactor: fraction.clamp(0.0, 1.0),
                child: Container(
                  color:
                      (overBar ? OverwatchColors.error : OverwatchColors.info)
                          .withValues(alpha: 0.85),
                ),
              ),
            ),
          ),
          const SizedBox(width: 10),
          SizedBox(
            width: 62,
            child: Text(
              value,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: OverwatchColors.textPrimary,
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Issue #291 breakdown block: a titled list of USD bars, one per key
/// (task id / plan id), each sized against the mission's total rollup
/// cost. Palette getters only (no-hex gate).
///
/// Issue #290: the 'budget cap' section reuses the same bar anatomy for
/// the spent-over-cap line — [overSpent] flips the bar to the error
/// color and [spentLabel] replaces the key label with the human
/// 'spent $X of cap' figure (the bar's value column keeps the cap USD).
class _BreakdownSection extends StatelessWidget {
  final String title;
  final Map<String, double> costs;
  final double total;
  final bool overSpent;
  final String? spentLabel;

  const _BreakdownSection({
    required this.title,
    required this.costs,
    required this.total,
    this.overSpent = false,
    this.spentLabel,
  });

  @override
  Widget build(BuildContext context) {
    final entries = costs.entries.toList(growable: false)
      ..sort((a, b) => b.value.compareTo(a.value));
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          title,
          key: ValueKey('overwatch-cost-breakdown-$title'),
          style: CyberpunkTypography.label.copyWith(
            fontSize: 10,
            letterSpacing: 1.6,
            color: overSpent
                ? OverwatchColors.error
                : OverwatchColors.textMuted,
          ),
        ),
        const SizedBox(height: 8),
        for (final e in entries)
          _CostBar(
            label: spentLabel ?? e.key,
            value: '\$${e.value.toStringAsFixed(2)}',
            fraction: total <= 0 ? 0 : (e.value / total).clamp(0.0, 1.0),
            over: overSpent,
          ),
      ],
    );
  }
}

// ===== VERDICTS tab =====

class _VerdictsTab extends StatelessWidget {
  final ProjectMission mission;

  const _VerdictsTab({required this.mission});

  @override
  Widget build(BuildContext context) {
    final rows = _verdictRows(mission);
    return ListView(
      key: const ValueKey('overwatch-verdicts-body'),
      padding: const EdgeInsets.fromLTRB(18, 14, 18, 40),
      children: [
        // Honest gap note ONLY when the payload carries no verdicts[]
        // block (older daemon): rows then derive from step states. With
        // the leaf-07 fold-in present, rows come straight from the C3
        // verdict rows (judge model + timestamp render below).
        if (mission.verdicts.isEmpty)
          Container(
            key: const ValueKey('overwatch-verdicts-gapnote'),
            margin: const EdgeInsets.only(bottom: 14),
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
            decoration: BoxDecoration(
              border: Border.all(color: OverwatchColors.border),
              borderRadius: BorderRadius.circular(3),
            ),
            child: Text(
              'verdicts block not in payload - rows derived from step '
              'states; judge model unavailable',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
        if (rows.isEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 20),
            child: Text(
              '// no verdicted steps yet',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                letterSpacing: 1.2,
                color: OverwatchColors.textMuted.withValues(alpha: 0.7),
              ),
            ),
          ),
        for (final row in rows)
          Container(
            key: ValueKey('overwatch-verdict-row-${row.subjectId}'),
            margin: const EdgeInsets.only(bottom: 8),
            decoration: BoxDecoration(
              color: OverwatchColors.surface,
              border: Border.all(color: OverwatchColors.border),
              borderRadius: BorderRadius.circular(3),
            ),
            child: IntrinsicHeight(
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  // left verdict accent (mockup .vrow border-left).
                  Container(
                    width: 2,
                    decoration: BoxDecoration(
                      color: row.color.withValues(alpha: 0.7),
                      borderRadius: const BorderRadius.only(
                        topLeft: Radius.circular(3),
                        bottomLeft: Radius.circular(3),
                      ),
                    ),
                  ),
                  Expanded(
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 10,
                      ),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          SizedBox(
                            width: 84,
                            child: Text(
                              row.subjectId,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                fontSize: 11,
                                color: OverwatchColors.textPrimary,
                              ),
                            ),
                          ),
                          _VerdictBadge(
                            label: row.verdictLabel,
                            color: row.color,
                          ),
                          const SizedBox(width: 12),
                          Expanded(
                            child: Text(
                              // Payload rows (leaf 07 fold-in) render the
                              // real judge model + timestamp; derived rows
                              // keep the revision note / honest label.
                              row.fromPayload
                                  ? [
                                      if (row.judgeModelId.isNotEmpty)
                                        'judge ${row.judgeModelId}',
                                      if (row.createdAt.isNotEmpty)
                                        row.createdAt,
                                    ].join(' · ')
                                  : row.revisionNote.isEmpty
                                  ? 'state-derived verdict'
                                  : row.revisionNote,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                fontSize: 11,
                                height: 1.55,
                                color: row.fromPayload
                                    ? OverwatchColors.textMuted
                                    : row.revisionNote.isEmpty
                                    ? OverwatchColors.textMuted
                                    : OverwatchColors.info,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
      ],
    );
  }
}

class _VerdictBadge extends StatelessWidget {
  final String label;
  final Color color;

  const _VerdictBadge({required this.label, required this.color});

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(color: color.withValues(alpha: 0.5)),
        borderRadius: BorderRadius.circular(2),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.label.copyWith(
          fontSize: 9,
          letterSpacing: 1,
          color: color,
        ),
      ),
    );
  }
}
