import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'queue_list.dart' show confirmQueueCancel;
import 'queue_tab.dart';

/// Queue job detail pane — the mockup's `.detail` column.
///
/// header (id · kind, state badge, agent, attempt n/m, last activity) →
/// FAILURE (bounded block, only when the job carries an error) → ATTEMPTS →
/// CONTEXT (task / session / project / priority) → PAYLOAD (kept from the
/// previous surface: the wire carries it and the pane could copy it) →
/// actions (retry / cancel / open task).
///
/// The wire carries no per-attempt event log, so ATTEMPTS shows the job's
/// real clock fields (created / last update / next retry) rather than
/// inventing attempt events.
class QueueDetail extends ConsumerWidget {
  const QueueDetail({super.key, required this.selected});

  /// The selected job, already narrowed to the visible rows by the tab.
  final QueueJobView? selected;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final job = selected;
    if (job == null) {
      final palette = CyberpunkColors.active;
      return Padding(
        key: const ValueKey('queue-detail-empty'),
        padding: const EdgeInsets.fromLTRB(14, 24, 14, 0),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'select a job',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 12,
                color: palette.textMuted,
              ),
            ),
            Text(
              '[j / k / enter]',
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: palette.textMuted,
              ),
            ),
          ],
        ),
      );
    }

    final tone = queueToneForState(job.state);

    return SingleChildScrollView(
      key: const ValueKey('queue-detail'),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _DetailHeader(job: job, tone: tone),
          if (job.error.isNotEmpty) _FailureBlock(error: job.error),
          _Section(
            title: 'attempts',
            child: _AttemptsTimeline(job: job),
          ),
          _Section(
            title: 'context',
            child: _ContextGrid(job: job),
          ),
          if (job.payload != null && job.payload!.isNotEmpty)
            _PayloadSection(job: job),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 24),
            child: Wrap(
              spacing: 8,
              runSpacing: 8,
              children: [
                if (!job.isTerminal)
                  _ActionButton(
                    key: const ValueKey('queue-action-retry'),
                    label: 'retry',
                    primary: true,
                    onPressed: () =>
                        ref.read(queueViewProvider.notifier).retry(job),
                  ),
                if (!job.isTerminal)
                  _ActionButton(
                    key: const ValueKey('queue-action-cancel'),
                    label: 'cancel',
                    onPressed: () async {
                      final confirmed = await confirmQueueCancel(context, job);
                      if (confirmed != true || !context.mounted) return;
                      await ref.read(queueViewProvider.notifier).cancel(job);
                    },
                  ),
                _ActionButton(
                  key: const ValueKey('queue-action-open-task'),
                  label: 'open task →',
                  enabled: job.taskId.isNotEmpty,
                  onPressed: () => openQueueTask(context, ref, job.taskId),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _DetailHeader extends StatelessWidget {
  const _DetailHeader({required this.job, required this.tone});

  final QueueJobView job;
  final SurfaceTone tone;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final lastActivity = job.updatedAt ?? job.createdAt;
    return Container(
      key: const ValueKey('queue-detail-header'),
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '${job.id} · ${job.type}',
            key: const ValueKey('queue-detail-title'),
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodyMedium.copyWith(
              fontSize: 14,
              color: palette.textPrimary,
            ),
          ),
          const SizedBox(height: 4),
          Wrap(
            spacing: 14,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              // The state badge: colour AND the word (never colour alone).
              Container(
                key: const ValueKey('queue-detail-badge'),
                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
                decoration: BoxDecoration(
                  color: tone.color.withValues(alpha: 0.12),
                  border: Border.all(color: tone.color.withValues(alpha: 0.6)),
                  borderRadius: BorderRadius.circular(4),
                ),
                child: Text(
                  job.stateWord,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 10,
                    color: tone.color,
                  ),
                ),
              ),
              Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    'agent',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: palette.textMuted,
                    ),
                  ),
                  const SizedBox(width: 5),
                  Text(
                    job.agent,
                    key: const ValueKey('queue-detail-agent'),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: palette.textMuted,
                    ),
                  ),
                ],
              ),
              Text(
                'attempt ${job.attempts}',
                key: const ValueKey('queue-detail-attempt'),
                maxLines: 1,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.textMuted,
                ),
              ),
              Text(
                'last activity ${formatQueueAge(lastActivity)}',
                key: const ValueKey('queue-detail-age'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.textMuted,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

/// A bounded failure block: the daemon's error text in a scrollable, height-
/// capped box (mockup `pre` — a 40-line stack trace must not push the actions
/// off the pane).
class _FailureBlock extends StatelessWidget {
  const _FailureBlock({required this.error});

  final String error;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('queue-detail-failure'),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.5)),
        ),
      ),
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'failure',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              letterSpacing: .8,
              color: palette.textMuted,
            ),
          ),
          const SizedBox(height: 8),
          Container(
            key: const ValueKey('queue-detail-failure-body'),
            width: double.infinity,
            constraints: const BoxConstraints(maxHeight: 120),
            padding: const EdgeInsets.all(8),
            decoration: BoxDecoration(
              color: palette.background,
              border: Border.all(color: palette.error.withValues(alpha: 0.6)),
              borderRadius: BorderRadius.circular(6),
            ),
            child: SingleChildScrollView(
              child: SelectableText(
                error,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.error,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _AttemptsTimeline extends StatelessWidget {
  const _AttemptsTimeline({required this.job});

  final QueueJobView job;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final rows = <({String what, String when})>[
      // The wire carries no per-attempt log, so the timeline lists the job's
      // clock fields without an attempt index: repeating `#${retryCount+1}`
      // on every row made four identical `#1` lines for a fresh job.
      (what: 'created', when: formatQueueAge(job.createdAt)),
      if (job.updatedAt != null)
        (
          what: 'last update · ${job.stateWord}',
          when: formatQueueAge(job.updatedAt),
        ),
      if (job.nextRetryAt != null)
        (what: 'retry scheduled', when: formatQueueAge(job.nextRetryAt)),
      if (job.claimedBy.isNotEmpty) (what: 'worker ${job.claimedBy}', when: ''),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (index, row) in rows.indexed)
          Container(
            key: ValueKey('queue-detail-attempt-$index'),
            padding: const EdgeInsets.symmetric(vertical: 4),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(
                  color: palette.border.withValues(alpha: 0.4),
                ),
              ),
            ),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    row.what,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: palette.textMuted,
                    ),
                  ),
                ),
                SizedBox(
                  width: 74,
                  child: Text(
                    row.when,
                    textAlign: TextAlign.right,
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
  }
}

class _ContextGrid extends StatelessWidget {
  const _ContextGrid({required this.job});

  final QueueJobView job;

  @override
  Widget build(BuildContext context) {
    return Column(
      key: const ValueKey('queue-detail-context'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _kv('task', job.taskId.isEmpty ? '-' : job.taskId),
        _kv('session', job.sessionId.isEmpty ? '-' : job.sessionId),
        _kv('project', job.project.isEmpty ? '-' : job.project),
        _kv('priority', job.priorityName),
      ],
    );
  }

  Widget _kv(String label, String value) {
    final palette = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 92,
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: palette.textMuted,
              ),
            ),
          ),
          Expanded(
            child: SelectableText(
              value,
              maxLines: 2,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 12,
                color: palette.textPrimary,
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Retained from the previous surface (the mockup drops it): the wire carries
/// the job payload and the pane could copy it, so hiding it would lose a real
/// capability. Quiet — muted mono under its own eyebrow.
class _PayloadSection extends StatelessWidget {
  const _PayloadSection({required this.job});

  final QueueJobView job;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final text = formatQueuePayload(job.payload!);
    return _Section(
      title: 'payload',
      trailing: IconButton(
        tooltip: 'copy payload',
        icon: const Icon(Icons.copy, size: 14),
        padding: EdgeInsets.zero,
        // C4: 44pt touch floor on iOS, compact desktop target otherwise.
        constraints: BoxConstraints(
          minWidth: isIosPlatform ? kIosTouchTarget : 28,
          minHeight: isIosPlatform ? kIosTouchTarget : 24,
        ),
        color: palette.textMuted,
        onPressed: () => Clipboard.setData(ClipboardData(text: text)),
      ),
      child: Container(
        width: double.infinity,
        constraints: const BoxConstraints(maxHeight: 160),
        padding: const EdgeInsets.all(8),
        decoration: BoxDecoration(
          color: palette.background,
          border: Border.all(color: palette.border),
          borderRadius: BorderRadius.circular(6),
        ),
        child: SingleChildScrollView(
          child: SelectableText(
            text,
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: palette.textMuted,
            ),
          ),
        ),
      ),
    );
  }
}

class _Section extends StatelessWidget {
  const _Section({required this.title, required this.child, this.trailing});

  final String title;
  final Widget child;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.5)),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  title,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 10,
                    letterSpacing: .8,
                    color: palette.textMuted,
                  ),
                ),
              ),
              if (trailing != null) trailing!,
            ],
          ),
          const SizedBox(height: 8),
          child,
        ],
      ),
    );
  }
}

class _ActionButton extends StatelessWidget {
  const _ActionButton({
    super.key,
    required this.label,
    required this.onPressed,
    this.primary = false,
    this.enabled = true,
  });

  final String label;
  final VoidCallback? onPressed;
  final bool primary;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = !enabled
        ? palette.textMuted
        : primary
        ? palette.accent
        : palette.textPrimary;
    return TextButton(
      onPressed: enabled ? onPressed : null,
      style: TextButton.styleFrom(
        foregroundColor: color,
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
        // C4: 44pt touch floor on iOS; desktop keeps the compact 28pt button.
        minimumSize: Size(0, isIosPlatform ? kIosTouchTarget : 28),
        tapTargetSize: MaterialTapTargetSize.shrinkWrap,
        backgroundColor: CyberpunkColors.blackTransparent(0.0),
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(6),
          side: BorderSide(
            color: !enabled
                ? palette.border
                : primary
                ? palette.accent
                : palette.border,
          ),
        ),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: color,
        ),
      ),
    );
  }
}
