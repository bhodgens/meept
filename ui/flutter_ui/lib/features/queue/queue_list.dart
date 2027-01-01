import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import 'queue_tab.dart';

/// Queue jobs list — one row per job on the [SurfaceRow] anatomy:
///
///   dot · state word · id · kind · agent · attempts · age · kebab
///
/// The attempts column is fixed-width and never wraps (its own column, mockup
/// `.retry`). The row degrades in two steps instead of dropping words: below
/// 680px the agent column goes (it moves into the compact meta line), and
/// below 560px the row folds onto two lines — the state word, id, attempts
/// and kebab stay on line one, kind/agent/age move to line two. Nothing that
/// carries meaning is ever hidden.
class QueueList extends ConsumerStatefulWidget {
  const QueueList({
    super.key,
    required this.jobs,
    required this.filterActive,
    required this.searchActive,
    required this.isLoading,
    required this.hasError,
    required this.onShowAll,
  });

  /// Rows to render (already filtered by the tab).
  final List<QueueJobView> jobs;
  final bool filterActive;
  final bool searchActive;
  final bool isLoading;
  final bool hasError;

  /// The empty state's escape hatch ("show all").
  final VoidCallback onShowAll;

  @override
  ConsumerState<QueueList> createState() => _QueueListState();
}

class _QueueListState extends ConsumerState<QueueList> {
  final FocusNode _focusNode = FocusNode(debugLabel: 'queue-list');
  int _cursor = -1;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _focusNode.context != null) _focusNode.requestFocus();
    });
  }

  @override
  void dispose() {
    _focusNode.dispose();
    super.dispose();
  }

  /// Footer hint parity ("j/k navigate · enter select"): j/k and the arrow
  /// keys move the cursor and select the job (detail follows); enter selects
  /// the current row.
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final jobs = widget.jobs;
    if (jobs.isEmpty) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final down =
        key == LogicalKeyboardKey.arrowDown || key == LogicalKeyboardKey.keyJ;
    final up =
        key == LogicalKeyboardKey.arrowUp || key == LogicalKeyboardKey.keyK;
    final select =
        key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter;
    if (!down && !up && !select) return KeyEventResult.ignored;

    var current = _cursor;
    if (current < 0 || current >= jobs.length) {
      final active = ref.read(activeQueueJobProvider);
      current = active == null ? -1 : jobs.indexWhere((j) => j.id == active.id);
    }
    final int next;
    if (select) {
      next = current < 0 ? 0 : current;
    } else if (down) {
      next = (current + 1).clamp(0, jobs.length - 1);
    } else {
      next = (current < 0 ? jobs.length : current - 1).clamp(
        0,
        jobs.length - 1,
      );
    }
    setState(() => _cursor = next);
    ref.read(activeQueueJobProvider.notifier).state = jobs[next];
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final activeId = ref.watch(activeQueueJobProvider)?.id;

    // The Focus wraps EVERY branch (spinner / empty / rows): the list owns the
    // j-k-enter grammar, and a mount that starts on the spinner must still be
    // the key target once the first page lands (the shell sends keys to the
    // list, not to the newly-built subtree).
    return Focus(
      focusNode: _focusNode,
      onKeyEvent: _handleKey,
      child: _body(activeId),
    );
  }

  Widget _body(String? activeId) {
    if (widget.isLoading && widget.jobs.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }

    if (widget.jobs.isEmpty) {
      // A failed load already prints its reason on the surface error line —
      // an empty state under it would read as "there are no jobs".
      if (widget.hasError) return const SizedBox.shrink();
      final filtered = widget.filterActive || widget.searchActive;
      return Padding(
        padding: const EdgeInsets.fromLTRB(14, 24, 14, 0),
        child: Align(
          alignment: Alignment.topLeft,
          child: SurfaceEmptyState(
            message: filtered ? 'no jobs match this filter' : 'no jobs',
            escapeLabel: filtered ? 'show all' : null,
            onEscape: filtered ? widget.onShowAll : null,
          ),
        ),
      );
    }

    return LayoutBuilder(
      builder: (context, constraints) {
        final width = constraints.maxWidth;
        // Two degradation steps, no dropped words (see the class doc).
        final compact = width < 560;
        final showAgent = !compact && width >= 680;
        return ListView.builder(
          key: const ValueKey('queue-rows'),
          itemCount: widget.jobs.length,
          itemBuilder: (context, index) {
            final job = widget.jobs[index];
            return _QueueRow(
              key: ValueKey('queue-row-${job.id}'),
              job: job,
              selected: job.id == activeId,
              showAgent: showAgent,
              compact: compact,
            );
          },
        );
      },
    );
  }
}

class _QueueRow extends ConsumerWidget {
  const _QueueRow({
    super.key,
    required this.job,
    required this.selected,
    required this.showAgent,
    required this.compact,
  });

  final QueueJobView job;
  final bool selected;
  final bool showAgent;
  final bool compact;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final tone = queueToneForState(job.state);
    final running = job.state == 'claimed' || job.state == 'processing';

    final dot = SizedBox(
      width: 14,
      child: Center(
        child: SurfaceStateDot(
          key: ValueKey('queue-row-dot-${job.id}'),
          tone: tone,
          glow: running,
        ),
      ),
    );
    final stateWord = SizedBox(
      // 82px fits the longest state word (`dead letter`, 11 chars at 11px
      // monospace ≈ 73px) without ellipsis.
      width: 82,
      child: Text(
        job.stateWord,
        key: ValueKey('queue-row-state-${job.id}'),
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: tone == SurfaceTone.neutral ? palette.textMuted : tone.color,
        ),
      ),
    );
    final id = Text(
      job.shortId,
      key: ValueKey('queue-row-id-${job.id}'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textMuted,
      ),
    );
    final kind = Text(
      job.type,
      key: ValueKey('queue-row-kind-${job.id}'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 12,
        color: palette.textPrimary,
      ),
    );
    // Attempts: its OWN fixed column, `n/m`, never wraps.
    final attempts = SizedBox(
      width: 46,
      child: Text(
        job.attempts,
        key: ValueKey('queue-row-attempts-${job.id}'),
        maxLines: 1,
        softWrap: false,
        overflow: TextOverflow.clip,
        textAlign: TextAlign.right,
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: palette.textMuted,
        ),
      ),
    );
    final age = Text(
      formatQueueAge(job.createdAt),
      key: ValueKey('queue-row-age-${job.id}'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      textAlign: TextAlign.right,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textMuted,
      ),
    );
    final kebab = SizedBox(
      width: 28,
      child: SurfaceKebab(
        key: ValueKey('queue-row-kebab-${job.id}'),
        tooltip: 'actions for ${job.id}',
        items: queueJobMenuItems(job),
        onSelected: (id) => onQueueJobMenu(context, ref, job, id),
      ),
    );

    final Widget line;
    if (compact) {
      line = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              dot,
              const SizedBox(width: 8),
              stateWord,
              const SizedBox(width: 8),
              Expanded(child: id),
              const SizedBox(width: 8),
              attempts,
              const SizedBox(width: 8),
              SizedBox(width: 60, child: age),
              kebab,
            ],
          ),
          const SizedBox(height: 4),
          Padding(
            padding: const EdgeInsets.only(left: 22),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    '${job.type} · ${job.agent}',
                    key: ValueKey('queue-row-meta-${job.id}'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: palette.textMuted,
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      );
    } else {
      line = Row(
        children: [
          dot,
          const SizedBox(width: 8),
          stateWord,
          const SizedBox(width: 8),
          SizedBox(width: 100, child: id),
          const SizedBox(width: 10),
          Expanded(child: kind),
          if (showAgent) ...[
            const SizedBox(width: 10),
            SizedBox(
              width: 110,
              child: Text(
                job.agent,
                key: ValueKey('queue-row-agent-${job.id}'),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.textMuted,
                ),
              ),
            ),
          ],
          const SizedBox(width: 10),
          attempts,
          const SizedBox(width: 10),
          SizedBox(width: 72, child: age),
          kebab,
        ],
      );
    }

    return Material(
      type: MaterialType.transparency,
      child: InkWell(
        key: ValueKey('queue-row-tap-${job.id}'),
        onTap: () => ref.read(activeQueueJobProvider.notifier).state = job,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 9),
          decoration: BoxDecoration(
            color: selected ? palette.accent.withValues(alpha: 0.12) : null,
            border: Border(
              left: BorderSide(
                color: selected
                    ? palette.accent
                    : CyberpunkColors.blackTransparent(0.0),
                width: 2,
              ),
              bottom: BorderSide(color: palette.border.withValues(alpha: 0.5)),
            ),
          ),
          child: line,
        ),
      ),
    );
  }
}

/// The row/detail menu items a job offers. Retry and open-task are reversible
/// (one click); cancel destroys the job, so it is confirmed by
/// [onQueueJobMenu].
List<SurfaceMenuItem> queueJobMenuItems(QueueJobView job) => [
  if (!job.isTerminal) const SurfaceMenuItem('retry', 'retry'),
  if (!job.isTerminal)
    const SurfaceMenuItem('cancel', 'cancel', destructive: true),
  if (job.taskId.isNotEmpty) const SurfaceMenuItem('open-task', 'open task'),
];

/// Dispatch one row-menu action through the controller. Cancel asks first
/// (principle 6: destructive actions confirm, reversible ones do not).
Future<void> onQueueJobMenu(
  BuildContext context,
  WidgetRef ref,
  QueueJobView job,
  String action,
) async {
  switch (action) {
    case 'retry':
      await ref.read(queueViewProvider.notifier).retry(job);
      break;
    case 'cancel':
      final confirmed = await confirmQueueCancel(context, job);
      if (confirmed != true || !context.mounted) return;
      await ref.read(queueViewProvider.notifier).cancel(job);
      break;
    case 'open-task':
      await openQueueTask(context, ref, job.taskId);
      break;
  }
}

/// Confirm dialog for the destructive cancel. Returns true only on confirm.
Future<bool?> confirmQueueCancel(BuildContext context, QueueJobView job) {
  final palette = CyberpunkColors.active;
  return showDialog<bool>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      key: const ValueKey('queue-cancel-dialog'),
      backgroundColor: palette.surface,
      title: Text(
        'cancel ${job.id}?',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
        ),
      ),
      content: Text(
        'the job is terminated as failed with "cancelled from queue surface". '
        'this cannot be undone.',
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: palette.textMuted,
        ),
      ),
      actions: [
        TextButton(
          key: const ValueKey('queue-cancel-dismiss'),
          onPressed: () => Navigator.of(dialogContext).pop(false),
          child: const Text('keep'),
        ),
        TextButton(
          key: const ValueKey('queue-cancel-confirm'),
          onPressed: () => Navigator.of(dialogContext).pop(true),
          child: Text(
            'cancel job',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: palette.error,
            ),
          ),
        ),
      ],
    ),
  );
}
