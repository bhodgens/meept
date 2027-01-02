// Automation detail pane — the mockup's `.detail` column, mounted beside the
// list (tasks width rule), not as a route: the list keeps its context.
//
// header (name, state badge + schedule + next) → RULE (trigger / target / on
// failure / permissions) → RECENT RECORDS (at / outcome / duration / result) →
// actions (run now / pause-resume / delete).
//
// Honesty rule for every field: the wire decides. `on failure` has no
// policy field on the scheduler wire (only the last error TEXT), so it renders
// `-`; `duration` on a receipt is the delivery latency the receipt clock
// actually supports, and the section says so instead of implying run time.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'automations_list.dart';

class AutomationDetailPane extends ConsumerWidget {
  const AutomationDetailPane({super.key, required this.selected});

  /// The selected rule, already narrowed to the visible rows by the tab.
  final AutomationJobView? selected;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final job = selected;
    if (job == null) {
      final palette = CyberpunkColors.active;
      return Padding(
        key: const ValueKey('automation-detail-empty'),
        padding: const EdgeInsets.fromLTRB(14, 24, 14, 0),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'select an automation',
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

    return _DetailBody(key: ValueKey('automation-detail-${job.id}'), job: job);
  }
}

class _DetailBody extends ConsumerStatefulWidget {
  const _DetailBody({super.key, required this.job});

  final AutomationJobView job;

  @override
  ConsumerState<_DetailBody> createState() => _DetailBodyState();
}

class _DetailBodyState extends ConsumerState<_DetailBody> {
  @override
  void initState() {
    super.initState();
    _loadRecords();
  }

  @override
  void didUpdateWidget(_DetailBody oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.job.id != widget.job.id) _loadRecords();
  }

  /// Kick the first history page for the selected rule. The list row's view
  /// is already fresh, so the pane does NOT re-fetch the job (a detail GET
  /// would only replace good data with the same data).
  void _loadRecords() {
    final id = widget.job.id;
    if (id.isEmpty) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (ref.read(automationDetailProvider(id)).records.isNotEmpty) return;
      ref.read(automationDetailProvider(id).notifier).loadHistory();
    });
  }

  @override
  Widget build(BuildContext context) {
    final job = widget.job;
    final detail = ref.watch(automationDetailProvider(job.id));

    return SingleChildScrollView(
      key: ValueKey('automation-detail-scroll-${job.id}'),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _DetailHeader(job: job),
          _Section(
            title: 'rule',
            child: _RuleBlock(job: job),
          ),
          _Section(
            title: 'recent records',
            trailing: detail.isLoadingHistory
                ? Text(
                    'loading…',
                    key: const ValueKey('automation-records-loading'),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 10,
                      color: CyberpunkColors.active.textMuted,
                    ),
                  )
                : null,
            child: _RecordsBlock(job: job, detail: detail),
          ),
          _ActionsRow(job: job),
        ],
      ),
    );
  }
}

class _DetailHeader extends StatelessWidget {
  const _DetailHeader({required this.job});

  final AutomationJobView job;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final tone = automationStateTone(job);
    return Container(
      key: const ValueKey('automation-detail-header'),
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 12),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            job.name.isEmpty ? job.id : job.name,
            key: const ValueKey('automation-detail-title'),
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodyMedium.copyWith(
              fontSize: 14,
              color: palette.textPrimary,
            ),
          ),
          const SizedBox(height: 5),
          Wrap(
            spacing: 12,
            runSpacing: 4,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              // The state badge: tone AND the word (never colour alone).
              Container(
                key: const ValueKey('automation-detail-badge'),
                padding: const EdgeInsets.symmetric(horizontal: 7, vertical: 1),
                decoration: BoxDecoration(
                  border: Border.all(color: tone.color.withValues(alpha: 0.6)),
                  borderRadius: BorderRadius.circular(4),
                ),
                child: Text(
                  job.nextLabel,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontSize: 10,
                    color: tone.color,
                  ),
                ),
              ),
              _muted(_headerLine()),
              _muted('last ${job.outcomeWord} · ${job.lastDurationLabel}'),
            ],
          ),
        ],
      ),
    );
  }

  Widget _muted(String text) => Text(
    text,
    style: CyberpunkTypography.bodySmall.copyWith(
      fontSize: 11,
      color: CyberpunkColors.active.textMuted,
    ),
  );

  /// `schedule · next <time>` only when the next-run label is a time (or
  /// `-`). The badge already spells `paused` / `ended` / `running`, so the
  /// muted line must not repeat `next paused` beside it.
  String _headerLine() {
    final next = job.nextLabel;
    if (next.startsWith('in ') || next == '-') {
      return '${job.scheduleLabel} · next $next';
    }
    return job.scheduleLabel;
  }
}

/// The rule block: only fields the wire carries, `-` where it carries none.
class _RuleBlock extends StatelessWidget {
  const _RuleBlock({required this.job});

  final AutomationJobView job;

  @override
  Widget build(BuildContext context) {
    return Column(
      key: const ValueKey('automation-detail-rule'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _kv(context, 'trigger', job.scheduleLabel),
        _kv(context, 'target', job.targetLabel),
        // No retry/notify policy exists on the scheduler wire — only the last
        // error text, which the outcome word already carries.
        _kv(context, 'on failure', '-'),
        _kv(
          context,
          'permissions',
          job.permission.isEmpty ? '-' : job.permission,
        ),
      ],
    );
  }

  Widget _kv(BuildContext context, String label, String value) {
    final palette = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 2),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 96,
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
              key: ValueKey('automation-detail-rule-$label'),
              maxLines: 3,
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

/// Recent delivery records: at / outcome / duration / result.
///
/// The receipt (`ScheduleDeliveryReceipt`) carries `scheduled_at`,
/// `delivered_at`, `status`, `prompt`, `message_id` and `recovery_note` — no
/// run start/end pair — so the duration column is the DELIVERY LATENCY
/// (`delivered_at - scheduled_at`) and the footer says exactly that.
class _RecordsBlock extends ConsumerWidget {
  const _RecordsBlock({required this.job, required this.detail});

  final AutomationJobView job;
  final AutomationDetailState detail;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final error = detail.historyError;
    if (detail.records.isEmpty) {
      if (detail.isLoadingHistory) {
        return Text(
          'loading records…',
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 11,
            color: palette.textMuted,
          ),
        );
      }
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SurfaceEmptyState(
            key: const ValueKey('automation-records-empty'),
            message: error == null
                ? 'no delivery records yet'
                : 'records unavailable: ${surfaceErrorLine(error)}',
          ),
          const SizedBox(height: 6),
          if (error != null) _link(context, 'retry', () => _reload(ref)),
        ],
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final record in detail.records.take(12))
          _RecordRow(jobId: job.id, record: record),
        const SizedBox(height: 6),
        Text(
          'duration = delivery latency (delivered - scheduled); the scheduler '
          'records no run duration',
          key: const ValueKey('automation-records-note'),
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 10,
            color: palette.textMuted,
          ),
        ),
        if (detail.hasMore || error != null) ...[
          const SizedBox(height: 6),
          _link(
            context,
            detail.hasMore ? 'load older' : 'retry',
            () => _reload(ref, older: detail.hasMore),
          ),
        ],
      ],
    );
  }

  void _reload(WidgetRef ref, {bool older = false}) {
    ref
        .read(automationDetailProvider(job.id).notifier)
        .loadHistory(older: older);
  }

  Widget _link(BuildContext context, String label, VoidCallback onTap) => Align(
    alignment: Alignment.centerLeft,
    child: Material(
      type: MaterialType.transparency,
      child: InkWell(
        key: ValueKey('automation-records-$label'),
        onTap: onTap,
        child: Text(
          label,
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 11,
            color: CyberpunkColors.active.accent,
          ),
        ),
      ),
    ),
  );
}

class _RecordRow extends StatelessWidget {
  const _RecordRow({required this.jobId, required this.record});

  final String jobId;
  final AutomationRecord record;

  /// Receipt status -> the surface's state word. The receipt vocabulary is
  /// pending / in_flight / delivered; anything else prints verbatim.
  String get _word {
    switch (record.status) {
      case 'delivered':
        return 'ok';
      case 'in_flight':
        return 'in flight';
      case '':
        return 'unknown';
      default:
        return record.status;
    }
  }

  SurfaceTone get _tone {
    switch (record.status) {
      case 'delivered':
        return SurfaceTone.ok;
      case 'in_flight':
      case 'pending':
        return SurfaceTone.warn;
      default:
        return SurfaceTone.neutral;
    }
  }

  /// Delivery latency, or `-` when either clock is missing.
  String get _duration {
    final scheduled = record.scheduledAt;
    final delivered = record.deliveredAt;
    if (scheduled == null || delivered == null) return '-';
    final delta = delivered.difference(scheduled);
    final seconds = delta.inSeconds;
    if (seconds < 0) return '-';
    if (seconds < 60) return '${seconds}s';
    if (seconds < 3600) return '${seconds ~/ 60}m${seconds % 60}s';
    return '${seconds ~/ 3600}h${(seconds % 3600) ~/ 60}m';
  }

  /// Result column: the recovery note is the audit trail when one exists,
  /// otherwise the prompt's first line, otherwise the receipt id.
  String get _result {
    if (record.recoveryNote.isNotEmpty) return record.recoveryNote;
    if (record.promptFirstLine.isNotEmpty) return record.promptFirstLine;
    if (record.messageId.isNotEmpty) return record.messageId;
    return '-';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: ValueKey('automation-record-${record.messageId}'),
      padding: const EdgeInsets.symmetric(vertical: 4),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(
            color: palette.border.withValues(alpha: 0.4),
            style: BorderStyle.solid,
          ),
        ),
      ),
      child: Row(
        children: [
          SizedBox(
            width: 66,
            child: Text(
              formatAutomationAge(record.scheduledAt),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: palette.textPrimary,
              ),
            ),
          ),
          SizedBox(
            width: 62,
            child: Text(
              _word,
              key: ValueKey('automation-record-outcome-${record.messageId}'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: _tone == SurfaceTone.neutral
                    ? palette.textMuted
                    : _tone.color,
              ),
            ),
          ),
          SizedBox(
            width: 50,
            child: Text(
              _duration,
              maxLines: 1,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: palette.textMuted,
              ),
            ),
          ),
          Expanded(
            child: Text(
              _result,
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
    );
  }
}

class _ActionsRow extends ConsumerWidget {
  const _ActionsRow({required this.job});

  final AutomationJobView job;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final paused = !job.enabled && !job.isEnded;
    return Padding(
      key: const ValueKey('automation-detail-actions'),
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 24),
      child: Wrap(
        spacing: 8,
        runSpacing: 8,
        children: [
          if (!job.isEnded)
            _ActionButton(
              key: const ValueKey('automation-action-run'),
              label: 'run now',
              primary: true,
              enabled: !job.isRunning,
              onPressed: () =>
                  ref.read(automationProvider.notifier).runNow(job.id),
            ),
          if (!job.isEnded)
            _ActionButton(
              key: const ValueKey('automation-action-pause-resume'),
              label: paused ? 'resume' : 'pause',
              onPressed: () {
                final notifier = ref.read(automationProvider.notifier);
                if (paused) {
                  notifier.resume(job.id);
                } else {
                  notifier.pause(job.id);
                }
              },
            ),
          _ActionButton(
            key: const ValueKey('automation-action-delete'),
            label: 'delete',
            onPressed: () async {
              final confirmed = await confirmAutomationDelete(context, job);
              if (confirmed != true || !context.mounted) return;
              await ref.read(automationProvider.notifier).delete(job.id);
            },
          ),
        ],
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
