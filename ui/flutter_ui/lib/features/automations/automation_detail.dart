import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:intl/intl.dart';
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/background_image.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'automations_list.dart';

/// Automation detail page (leaf 04/03): a full-screen route
/// (`/automations/detail`, `extra` carries the [AutomationJobView]) with
/// two tabs — `rules` (schedule / timing / target / permission /
/// delivery-floor) and `records` (paged delivery receipts with
/// conversation links). dsh parity R4: "every run is a chat entry" —
/// each record links to the session its delivery landed in.
///
/// Route convention (same as `/settings` and the tool panels): a
/// full-screen route entered with `go()` (extra carries the job view) and
/// `onExit: guardRouteExit`, so a system pop behaves like every other
/// panel exit. The in-app back control and delete return explicitly to
/// `/automations`.
class AutomationDetailPage extends ConsumerStatefulWidget {
  const AutomationDetailPage({super.key, required this.job});

  final AutomationJobView job;

  @override
  ConsumerState<AutomationDetailPage> createState() =>
      _AutomationDetailPageState();
}

class _AutomationDetailPageState extends ConsumerState<AutomationDetailPage> {
  @override
  void initState() {
    super.initState();
    // Seed from the list row so the page paints instantly, then pull the
    // C5 single-GET detail + the first history page (deferred out of the
    // build phase — modifying a provider during build throws).
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final notifier = ref.read(
        automationDetailProvider(widget.job.id).notifier,
      );
      notifier.seed(widget.job);
      notifier.fetchDetail();
    });
  }

  AutoDisposeStateNotifierProvider<
    AutomationDetailNotifier,
    AutomationDetailState
  >
  _detailProvider(String id) => automationDetailProvider(id);

  @override
  Widget build(BuildContext context) {
    final detail = ref.watch(_detailProvider(widget.job.id));
    // Prefer the freshly fetched detail; fall back to the row view.
    final job = detail.job ?? widget.job;
    // The list notifier carries the pinned run-now refusal text.
    final listJobs = ref.watch(automationProvider).jobs;
    final pinned = listJobs
        .where((j) => j.id == job.id)
        .map((j) => j.lastActionError)
        .firstWhere((e) => e.isNotEmpty, orElse: () => '');
    final ended = job.isEnded;

    return BackgroundImage(
      child: Scaffold(
        backgroundColor: CyberpunkColors.blackTransparent(0.0),
        appBar: AppBar(
          backgroundColor: CyberpunkColors.darkGray,
          leading: IconButton(
            key: const ValueKey('automation-detail-back'),
            icon: const Icon(Icons.arrow_back, size: 18),
            tooltip: 'back',
            // The route is entered with go() (single-entry stack, like
            // every full-screen panel), so the way back is an explicit
            // navigation to the automations tab, not a navigator pop.
            onPressed: () => context.go('/automations'),
          ),
          title: Text(
            (job.name.isEmpty ? job.id : job.name).toLowerCase(),
            key: ValueKey('automation-detail-${job.id}'),
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.orangePrimary,
              fontFamily: 'SourceCodePro',
            ),
            overflow: TextOverflow.ellipsis,
          ),
          actions: [
            _DetailActionsMenu(
              job: job,
              ended: ended,
              onMutated: () =>
                  ref.read(_detailProvider(job.id).notifier).fetchDetail(),
            ),
          ],
        ),
        body: DefaultTabController(
          length: 2,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              TabBar(
                // lowercase tab labels (repo UI rule), same chip feel as
                // the list's enabled|paused|ended|all row.
                tabs: const [
                  Tab(text: 'rules'),
                  Tab(text: 'records'),
                ],
                labelColor: CyberpunkColors.orangePrimary,
                unselectedLabelColor: CyberpunkColors.active.textMuted,
                indicatorColor: CyberpunkColors.orangePrimary,
              ),
              if (pinned.isNotEmpty)
                Padding(
                  padding: const EdgeInsets.fromLTRB(16, 8, 16, 0),
                  child: Text(
                    pinned.toLowerCase(),
                    key: ValueKey('automation-${job.id}-detail-error'),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.redAlert,
                    ),
                  ),
                ),
              Expanded(
                child: TabBarView(
                  children: [
                    _RulesTab(job: job, detailError: detail.error),
                    _RecordsTab(job: job, detail: detail),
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

/// Rules tab: labeled rows, each omitted when its source field is
/// missing/empty (older daemons) — never renders `null`.
class _RulesTab extends StatelessWidget {
  const _RulesTab({required this.job, this.detailError});

  final AutomationJobView job;
  final String? detailError;

  @override
  Widget build(BuildContext context) {
    final rawItem = <String, dynamic>{
      'schedule': job.schedule,
      'timing': job.timing,
      'config': const <String, dynamic>{},
    };
    final now = DateTime.now();
    final floorLocked =
        job.floorEndsAt != null && job.floorEndsAt!.isAfter(now);
    // Which session id the target row may link to (C2: new_once reserves
    // an id at create; `new` only has one after the first run).
    final linkedSessionId = switch (job.targetKind) {
      'session' => job.targetSessionId,
      'new_once' =>
        job.targetSessionId.isNotEmpty
            ? job.targetSessionId
            : job.lastRunSessionId,
      'new' => job.lastRunSessionId,
      _ => '',
    };
    final pendingCreation =
        job.targetKind == 'new_once' && linkedSessionId.isEmpty;

    return ListView(
      padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
      children: [
        if (detailError != null)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: Text(
              'refresh failed: ${surfaceErrorLine(detailError!).toLowerCase()}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.yellowWarning,
              ),
            ),
          ),
        _row('name', job.name.isEmpty ? job.id : job.name),
        if (job.schedule.isNotEmpty || job.timing.isNotEmpty) ...[
          _row('schedule', friendlyScheduleLabel(rawItem)),
          if (job.schedule.isNotEmpty) _rowMuted('cron', job.schedule),
        ],
        if (job.timingKind.isNotEmpty) _row('timing kind', job.timingKind),
        if (job.jobType.isNotEmpty) _row('type', job.jobType),
        _row(
          'status',
          '',
          trailing: _pill(
            job.statusLabel,
            job.isEnded
                ? CyberpunkColors.active.textMuted
                : job.enabled
                ? CyberpunkColors.greenSuccess
                : CyberpunkColors.yellowWarning,
            'automation-detail-status',
          ),
        ),
        if (job.nextRun != null && !job.isEnded)
          _row('next run', _localTimestamp(job.nextRun!)),
        if (job.lastRun != null)
          _row('last run', _localTimestamp(job.lastRun!)),
        _row('runs', '${job.runCount}'),
        if (job.lastError.isNotEmpty) _rowMuted('last error', job.lastError),
        _row('permission', job.permission.isEmpty ? 'inherit' : job.permission),
        if (floorLocked)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Text(
              'delivery floor: locked until ${_localTimestamp(job.floorEndsAt!)}',
              key: const ValueKey('automation-detail-floor-hint'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.yellowWarning,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
        if (job.targetKind.isNotEmpty)
          Padding(
            padding: const EdgeInsets.symmetric(vertical: 4),
            child: Row(
              children: [
                SizedBox(
                  width: 110,
                  child: Text(
                    'target',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.active.textMuted,
                    ),
                  ),
                ),
                Text(
                  job.targetKind,
                  style: CyberpunkTypography.bodyMedium.copyWith(
                    fontFamily: 'SourceCodePro',
                  ),
                ),
                const SizedBox(width: 8),
                if (linkedSessionId.isNotEmpty)
                  ConversationLink(
                    sessionId: linkedSessionId,
                    label: 'session ${shortSessionId(linkedSessionId)}',
                    key: ValueKey(
                      'automation-target-session-${job.id}-$linkedSessionId',
                    ),
                  )
                else if (pendingCreation)
                  _pill(
                    'pending creation',
                    CyberpunkColors.active.textMuted,
                    'automation-detail-pending-creation',
                  ),
              ],
            ),
          ),
        if (job.prompt.isNotEmpty)
          _rowMuted('prompt', job.prompt.split('\n').first.trim()),
        if (job.tags.isNotEmpty) _row('tags', job.tags.join(', ')),
        if (job.updatedAt != null)
          _rowMuted('updated', _localTimestamp(job.updatedAt!)),
      ],
    );
  }

  Widget _row(String label, String value, {Widget? trailing}) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 110,
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          ),
          Expanded(
            child: value.isEmpty
                ? const SizedBox.shrink()
                : SelectableText(
                    value,
                    style: CyberpunkTypography.bodyMedium.copyWith(
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
          ),
          if (trailing != null) trailing,
        ],
      ),
    );
  }

  Widget _rowMuted(String label, String value) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 110,
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          ),
          Expanded(
            child: SelectableText(
              value,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _pill(String text, Color color, String key) {
    return Container(
      key: ValueKey(key),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.2),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        text,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontFamily: 'SourceCodePro',
        ),
      ),
    );
  }
}

/// Records tab: the delivery receipts for one job, newest-first, paged
/// via the exclusive message_id cursor (04/01 history route).
class _RecordsTab extends ConsumerWidget {
  const _RecordsTab({required this.job, required this.detail});

  final AutomationJobView job;
  final AutomationDetailState detail;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final notifier = ref.read(automationDetailProvider(job.id).notifier);

    if (detail.isLoadingHistory && detail.records.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }
    if (detail.records.isEmpty) {
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              'no deliveries yet',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
            if (detail.historyError != null)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  'error: ${surfaceErrorLine(detail.historyError!).toLowerCase()}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                ),
              ),
          ],
        ),
      );
    }

    return ListView.builder(
      key: const ValueKey('automation-records-list'),
      padding: const EdgeInsets.symmetric(vertical: 8),
      itemCount: detail.records.length + (detail.hasMore ? 1 : 0),
      itemBuilder: (context, index) {
        if (index == detail.records.length) {
          return Padding(
            padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
            child: Align(
              alignment: Alignment.centerLeft,
              child: TextButton(
                key: const ValueKey('automation-records-load-more'),
                onPressed: detail.isLoadingHistory
                    ? null
                    : () => notifier.loadHistory(older: true),
                child: Text(
                  'load more',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.orangePrimary,
                  ),
                ),
              ),
            ),
          );
        }
        return _RecordRow(record: detail.records[index]);
      },
    );
  }
}

class _RecordRow extends StatelessWidget {
  const _RecordRow({required this.record});

  final AutomationRecord record;

  @override
  Widget build(BuildContext context) {
    final rowKey = record.messageId.isEmpty
        ? 'automation-record-${record.scheduleId}-${record.scheduledAt?.millisecondsSinceEpoch ?? 0}'
        : 'automation-record-${record.messageId}';
    return Container(
      key: ValueKey(rowKey),
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 10),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(
            color: CyberpunkColors.midGray.withValues(alpha: 0.15),
            width: 1,
          ),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              _statusPill(record.status),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  () {
                    final scheduled = record.scheduledAt != null
                        ? 'scheduled ${_localTimestamp(record.scheduledAt!)}'
                        : '';
                    final delivered = record.deliveredAt != null
                        ? 'delivered ${_localTimestamp(record.deliveredAt!)}'
                        : '';
                    if (scheduled.isNotEmpty && delivered.isNotEmpty) {
                      return '$scheduled · $delivered';
                    }
                    if (scheduled.isNotEmpty) return scheduled;
                    if (delivered.isNotEmpty) return delivered;
                    return 'no timestamp';
                  }(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontFamily: 'SourceCodePro',
                  ),
                ),
              ),
            ],
          ),
          if (record.promptFirstLine.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text(
                record.promptFirstLine,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                ),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
              ),
            ),
          if (record.recoveryNote.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 2),
              child: Text(
                'recovery: ${record.recoveryNote.toLowerCase()}',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.yellowWarning,
                ),
              ),
            ),
          if (record.targetSessionId.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(top: 4),
              child: ConversationLink(
                sessionId: record.targetSessionId,
                label: 'view conversation',
                key: ValueKey('automation-record-${record.messageId}-session'),
              ),
            ),
        ],
      ),
    );
  }

  Widget _statusPill(String status) {
    final color = switch (status) {
      // DeliveryStatus wire strings (internal/scheduler/receipts.go).
      'delivered' => CyberpunkColors.greenSuccess,
      'in_flight' => CyberpunkColors.blueInfo,
      'pending' => CyberpunkColors.yellowWarning,
      _ => CyberpunkColors.active.textMuted,
    };
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.2),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        status.isEmpty ? 'unknown' : status,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontFamily: 'SourceCodePro',
        ),
      ),
    );
  }
}

/// First 8 characters of a session id (dsh shows short ids on rows).
String shortSessionId(String id) => id.length <= 8 ? id : id.substring(0, 8);

String _localTimestamp(DateTime dt) =>
    // MM = month, mm = minute (DateFormat tokens).
    DateFormat('yyyy-MM-dd HH:mm').format(dt.toLocal());

/// `view conversation` button: fetch the session by id, set
/// [activeSessionProvider], navigate `/sessions`. There is no per-session
/// deep-link route (verified, 04/03 leaf): the sessions detail pane is
/// state-driven, so this is the linkage mechanism. Unknown or
/// unfetchable ids show a snack bar and never throw.
class ConversationLink extends ConsumerWidget {
  const ConversationLink({
    super.key,
    required this.sessionId,
    this.label = 'view conversation',
  });

  final String sessionId;
  final String label;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return TextButton(
      onPressed: () => _open(context, ref),
      style: TextButton.styleFrom(
        visualDensity: VisualDensity.compact,
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
        minimumSize: Size.zero,
        tapTargetSize: MaterialTapTargetSize.shrinkWrap,
      ),
      child: Text(
        label.toLowerCase(),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.orangePrimary,
          fontFamily: 'SourceCodePro',
        ),
      ),
    );
  }

  Future<void> _open(BuildContext context, WidgetRef ref) async {
    final client = ref.read(sdkClientProvider);
    Session? session;
    try {
      final raw = await client.getSession(sessionId);
      session = Session.fromJson(raw);
    } catch (_) {
      session = null;
    }
    if (!context.mounted) return;
    if (session == null) {
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          key: const ValueKey('automation-session-missing-snack'),
          content: Text('session $sessionId not available'),
          duration: const Duration(seconds: 3),
        ),
      );
      return;
    }
    ref.read(activeSessionProvider.notifier).state = session;
    context.go('/sessions');
  }
}

/// Header action menu — reuses the list notifier's mutation methods
/// (run now / pause / resume / delete). delete confirms first (repo norm,
/// cancel focused) and pops back to the tab on success.
class _DetailActionsMenu extends ConsumerWidget {
  const _DetailActionsMenu({
    required this.job,
    required this.ended,
    required this.onMutated,
  });

  final AutomationJobView job;
  final bool ended;
  final VoidCallback onMutated;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final notifier = ref.read(automationProvider.notifier);
    return PopupMenuButton<AutomationAction>(
      key: ValueKey('automation-${job.id}-detail-actions'),
      tooltip: 'actions',
      color: CyberpunkColors.darkGray,
      itemBuilder: (context) => [
        if (!ended)
          PopupMenuItem(
            key: ValueKey('automation-${job.id}-detail-run'),
            value: AutomationAction.run,
            child: const Text('run now', style: CyberpunkTypography.bodySmall),
          ),
        if (job.enabled && !ended)
          PopupMenuItem(
            key: ValueKey('automation-${job.id}-detail-pause'),
            value: AutomationAction.pause,
            child: const Text('pause', style: CyberpunkTypography.bodySmall),
          ),
        if (!job.enabled && !ended)
          PopupMenuItem(
            key: ValueKey('automation-${job.id}-detail-resume'),
            value: AutomationAction.resume,
            child: const Text('resume', style: CyberpunkTypography.bodySmall),
          ),
        PopupMenuItem(
          key: ValueKey('automation-${job.id}-detail-delete'),
          value: AutomationAction.delete,
          child: Text(
            'delete',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.redAlert,
            ),
          ),
        ),
      ],
      onSelected: (action) async {
        switch (action) {
          case AutomationAction.run:
            await notifier.runNow(job.id);
            onMutated();
          case AutomationAction.pause:
            await notifier.pause(job.id);
            onMutated();
          case AutomationAction.resume:
            await notifier.resume(job.id);
            onMutated();
          case AutomationAction.delete:
            await _confirmDelete(context, ref);
        }
      },
      child: const Padding(
        padding: EdgeInsets.symmetric(horizontal: 12),
        child: Icon(Icons.more_horiz, size: 18),
      ),
    );
  }

  Future<void> _confirmDelete(BuildContext context, WidgetRef ref) async {
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: const Text(
          'delete automation',
          style: CyberpunkTypography.headlineMedium,
        ),
        content: Text(
          'delete ${job.name.isEmpty ? job.id : job.name}? this cannot be '
          'undone.',
          style: CyberpunkTypography.bodyMedium,
        ),
        actions: [
          TextButton(
            autofocus: true,
            key: const ValueKey('automation-delete-cancel'),
            onPressed: () => Navigator.pop(dialogContext, false),
            child: const Text('cancel', style: CyberpunkTypography.bodyMedium),
          ),
          TextButton(
            key: const ValueKey('automation-delete-confirm'),
            onPressed: () => Navigator.pop(dialogContext, true),
            child: Text(
              'delete',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.redAlert,
              ),
            ),
          ),
        ],
      ),
    );
    if (confirmed != true) return;
    await ref.read(automationProvider.notifier).delete(job.id);
    // Back to the list so the operator watches the row disappear (the
    // route was entered with go(), so there is nothing to pop to).
    if (context.mounted) context.go('/automations');
  }
}
