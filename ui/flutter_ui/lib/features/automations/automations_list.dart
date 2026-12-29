import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'automations_tab.dart';

/// Human-readable schedule text for one raw scheduler job map (the C5 list
/// item, incl. its `timing` sub-object). Exported for leaf 04/03's detail
/// page to reuse.
///
/// Timing-kind labels (internal/scheduler/timing.go wire kinds):
/// `daily at HH:mm`, `weekly ...`, `every n minutes`, `at <datetime>`,
/// `after` one-shots; when no TimingSpec exists the raw cron `schedule`
/// string is shown as `cron: <expr> (<tz>)` (tz omitted when absent).
String friendlyScheduleLabel(Map<String, dynamic> json) {
  final timingRaw = json['timing'] ?? _mapField(json['config'])['timing'];
  final timing = _mapField(timingRaw);
  final kind = timing['kind'] as String? ?? '';
  final schedule = json['schedule'] as String? ?? '';

  switch (kind) {
    case 'daily':
      final time = _hhmm(timing['time'] as String? ?? '');
      return 'daily at $time';
    case 'weekly':
      const names = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
      final days = (timing['weekdays'] as List? ?? const [])
          .whereType<num>()
          .map((d) => d.toInt())
          .where((d) => d >= 1 && d <= 7)
          .map((d) => names[d - 1])
          .join(', ');
      final time = _hhmm(timing['time'] as String? ?? '');
      return days.isEmpty ? 'weekly at $time' : 'weekly $days at $time';
    case 'every':
      return _everyLabel(timing['every'] as String? ?? '');
    case 'at':
      final at = timing['at'] as String? ?? '';
      final parsed = DateTime.tryParse(at);
      return 'at ${parsed == null ? at : _localTimestamp(parsed)}';
    case 'after':
      return 'once, after ${_durationWords(timing['after_seconds'] as num? ?? 0)}';
    case 'rrule':
      final rule = timing['rrule'] as String? ?? '';
      return 'repeat: $rule';
    default:
      if (schedule.isNotEmpty) {
        final tz = timing['time_zone'] as String? ?? '';
        return tz.isEmpty ? 'cron: $schedule' : 'cron: $schedule ($tz)';
      }
      return schedule;
  }
}

Map<String, dynamic> _mapField(Object? raw) =>
    raw is Map ? Map<String, dynamic>.from(raw) : const {};

/// `HH:mm:ss` -> `HH:mm` (display never needs seconds).
String _hhmm(String time) {
  final parts = time.split(':');
  if (parts.length >= 2) return '${parts[0]}:${parts[1]}';
  return time;
}

/// Go's `time.Duration.String()` (e.g. `1h0m0s`, `30m0s`) -> `every n ...`.
String _everyLabel(String every) {
  if (every.isEmpty) return 'every';
  final match = RegExp(r'(\d+)\s*([a-zµ]+)').firstMatch(every);
  if (match == null) return 'every $every';
  final n = int.tryParse(match.group(1) ?? '') ?? 0;
  final unit = switch (match.group(2)) {
    'ns' || '' => 'nanoseconds',
    'us' || 'µs' => 'microseconds',
    'ms' => 'milliseconds',
    's' => n == 1 ? 'second' : 'seconds',
    'm' => n == 1 ? 'minute' : 'minutes',
    'h' => n == 1 ? 'hour' : 'hours',
    _ => match.group(2)!,
  };
  return 'every $n $unit';
}

String _durationWords(num seconds) {
  final s = seconds.toInt();
  if (s % 3600 == 0 && s >= 3600) {
    final h = s ~/ 3600;
    return '$h hour${h == 1 ? '' : 's'}';
  }
  if (s % 60 == 0 && s >= 60) {
    final m = s ~/ 60;
    return '$m minute${m == 1 ? '' : 's'}';
  }
  return '$s second${s == 1 ? '' : 's'}';
}

String _localTimestamp(DateTime dt) =>
    // MM = month, mm = minute (DateFormat tokens).
    DateFormat('yyyy-MM-dd HH:mm').format(dt.toLocal());

/// One row action, dispatched through the notifier.
enum AutomationAction { pause, resume, run, delete }

/// Automations list — one row per scheduler job: name, friendly schedule
/// label, `next run: ...`, status pill, and a row menu (run now / pause /
/// resume / delete). dsh's sidebar "Automation tasks" list is the parity
/// target; filter + search state live in [AutomationsTab] (same split as
/// queue_tab.dart / queue_list.dart).
class AutomationsList extends ConsumerStatefulWidget {
  const AutomationsList({super.key, required this.onOpenDetail});

  /// Row-tap hook. Leaf 04/03 wires this to automation_detail; 04/02
  /// passes a no-op placeholder so the tab ships testable without the
  /// detail page (stub-first rule, 04/02 leaf doc).
  final void Function(AutomationJobView job) onOpenDetail;

  @override
  ConsumerState<AutomationsList> createState() => _AutomationsListState();
}

class _AutomationsListState extends ConsumerState<AutomationsList> {
  final FocusNode _focusNode = FocusNode(debugLabel: 'automations-list');
  int _cursor = -1;

  /// GlobalKey per row's PopupMenuButton so the `a` key can open the same
  /// actions menu the pointer opens (footer hint: `a actions`).
  final Map<String, GlobalKey<PopupMenuButtonState<AutomationAction>>>
  _menuKeys = {};

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _focusNode.requestFocus();
    });
  }

  @override
  void dispose() {
    _focusNode.dispose();
    super.dispose();
  }

  GlobalKey<PopupMenuButtonState<AutomationAction>> _menuKeyFor(String id) {
    return _menuKeys.putIfAbsent(
      id,
      () => GlobalKey<PopupMenuButtonState<AutomationAction>>(
        debugLabel: 'automations-menu-$id',
      ),
    );
  }

  List<AutomationJobView> _visibleJobs() {
    final state = ref.read(automationProvider);
    final filter = ref.read(automationFilterProvider);
    final query = ref.read(automationSearchProvider);
    return applyAutomationFilters(state.jobs, filter, query);
  }

  /// Footer hint parity (`j/k navigate · enter open · a actions`): j/k and
  /// the arrow keys move the row cursor, enter opens the detail, and `a`
  /// opens the selected row's actions menu.
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final visible = _visibleJobs();
    if (visible.isEmpty) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final down =
        key == LogicalKeyboardKey.arrowDown || key == LogicalKeyboardKey.keyJ;
    final up =
        key == LogicalKeyboardKey.arrowUp || key == LogicalKeyboardKey.keyK;
    final enter =
        key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter;
    final actions = key == LogicalKeyboardKey.keyA;
    if (!down && !up && !enter && !actions) {
      return KeyEventResult.ignored;
    }

    final clamped = _cursor.clamp(0, visible.length - 1);
    final current = _cursor < 0 ? -1 : clamped;

    if (down) {
      final next = current < 0 ? 0 : (current + 1).clamp(0, visible.length - 1);
      setState(() => _cursor = next);
      return KeyEventResult.handled;
    }
    if (up) {
      final next = current < 0 ? 0 : (current - 1).clamp(0, visible.length - 1);
      setState(() => _cursor = next);
      return KeyEventResult.handled;
    }

    // enter / a act on the selected row; with no cursor yet, select the first.
    final target = current < 0 ? 0 : current;
    if (_cursor != target) setState(() => _cursor = target);
    final job = visible[target];
    if (enter) {
      if (!job.isEnded) widget.onOpenDetail(job);
      return KeyEventResult.handled;
    }
    if (!job.isRunning) {
      _menuKeyFor(job.id).currentState?.showButtonMenu();
    }
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(automationProvider);
    final filter = ref.watch(automationFilterProvider);
    final query = ref.watch(automationSearchProvider);
    final visible = applyAutomationFilters(state.jobs, filter, query);

    Widget body;
    if (state.isLoading && visible.isEmpty) {
      body = const Center(child: CircularProgressIndicator());
    } else if (state.error != null && visible.isEmpty) {
      body = Center(
        child: Text(
          'error: ${state.error}',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.redAlert,
          ),
          textAlign: TextAlign.center,
        ),
      );
    } else if (visible.isEmpty) {
      body = Center(
        child: Text(
          state.jobs.isEmpty
              ? 'no automations yet - create one via the scheduler'
              : 'nothing matches this filter',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: CyberpunkColors.midGray,
          ),
        ),
      );
    } else {
      final selected = _cursor >= visible.length ? -1 : _cursor;
      body = ListView.builder(
        itemCount: visible.length,
        itemBuilder: (context, index) {
          final job = visible[index];
          return _AutomationRow(
            job: job,
            selected: index == selected,
            menuKey: _menuKeyFor(job.id),
            onOpenDetail: widget.onOpenDetail,
          );
        },
      );
    }

    return Expanded(
      child: Focus(focusNode: _focusNode, onKeyEvent: _handleKey, child: body),
    );
  }
}

class _AutomationRow extends ConsumerWidget {
  const _AutomationRow({
    required this.job,
    required this.selected,
    required this.menuKey,
    required this.onOpenDetail,
  });

  final AutomationJobView job;
  final bool selected;
  final GlobalKey<PopupMenuButtonState<AutomationAction>> menuKey;
  final void Function(AutomationJobView job) onOpenDetail;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final ended = job.isEnded;
    final statusColor = _statusColor(ended, job.enabled);
    // The stored C5 item round-trips through the view; friendlyScheduleLabel
    // is pinned against the raw map shape (timing + schedule keys), so the
    // view carries both fields.
    final rawItem = <String, dynamic>{
      'schedule': job.schedule,
      'timing': job.timing,
      'config': const <String, dynamic>{},
    };

    return Semantics(
      selected: selected,
      child: InkWell(
        key: ValueKey('automation-${job.id}'),
        onTap: ended ? null : () => onOpenDetail(job),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          decoration: BoxDecoration(
            color: selected
                ? CyberpunkColors.orangeDark.withValues(alpha: 0.25)
                : null,
            border: Border(
              left: BorderSide(
                color: selected ? CyberpunkColors.orangeDark : statusColor,
                width: selected ? 3 : 2,
              ),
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
                  Expanded(
                    child: Text(
                      job.name.isEmpty ? job.id : job.name,
                      style: CyberpunkTypography.bodyMedium.copyWith(
                        color: CyberpunkColors.greenSuccess,
                        fontFamily: 'SourceCodePro',
                      ),
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                  if (ended)
                    _pill('ended', CyberpunkColors.midGray)
                  else
                    _pill(job.statusLabel, statusColor),
                  const SizedBox(width: 4),
                  _ActionsMenu(job: job, menuKey: menuKey),
                ],
              ),
              const SizedBox(height: 4),
              Text(
                friendlyScheduleLabel(rawItem),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.midGray,
                  fontFamily: 'SourceCodePro',
                ),
                overflow: TextOverflow.ellipsis,
              ),
              if (job.nextRun != null && !ended)
                Text(
                  'next run: ${_localTimestamp(job.nextRun!)}',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    fontFamily: 'SourceCodePro',
                  ),
                ),
              if (job.lastActionError.isNotEmpty)
                Text(
                  job.lastActionError.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.redAlert,
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }

  Color _statusColor(bool ended, bool enabled) {
    if (ended) return CyberpunkColors.midGray;
    return enabled
        ? CyberpunkColors.greenSuccess
        : CyberpunkColors.yellowWarning;
  }

  Widget _pill(String text, Color color) {
    return Container(
      key: ValueKey('automation-${job.id}-status'),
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

/// Row menu: the ONLY mutation surface for a job (leaf 04/02 review rule).
/// delete confirms first with focus on cancel (repo norm + dsh parity).
class _ActionsMenu extends ConsumerWidget {
  const _ActionsMenu({required this.job, required this.menuKey});

  final AutomationJobView job;
  final GlobalKey<PopupMenuButtonState<AutomationAction>> menuKey;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final notifier = ref.read(automationProvider.notifier);
    final ended = job.isEnded;

    return KeyedSubtree(
      key: ValueKey('automation-${job.id}-actions'),
      child: PopupMenuButton<AutomationAction>(
        key: menuKey,
        tooltip: 'actions',
        enabled: !job.isRunning,
        color: CyberpunkColors.darkGray,
        padding: EdgeInsets.zero,
        itemBuilder: (context) => [
          if (!ended)
            PopupMenuItem(
              key: ValueKey('automation-${job.id}-run'),
              value: AutomationAction.run,
              child: const Text(
                'run now',
                style: CyberpunkTypography.bodySmall,
              ),
            ),
          if (job.enabled && !ended)
            PopupMenuItem(
              key: ValueKey('automation-${job.id}-pause'),
              value: AutomationAction.pause,
              child: const Text('pause', style: CyberpunkTypography.bodySmall),
            ),
          if (!job.enabled && !ended)
            PopupMenuItem(
              key: ValueKey('automation-${job.id}-resume'),
              value: AutomationAction.resume,
              child: const Text('resume', style: CyberpunkTypography.bodySmall),
            ),
          PopupMenuItem(
            key: ValueKey('automation-${job.id}-delete'),
            value: AutomationAction.delete,
            child: Text(
              'delete',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
            ),
          ),
        ],
        onSelected: (action) {
          switch (action) {
            case AutomationAction.run:
              notifier.runNow(job.id);
            case AutomationAction.pause:
              notifier.pause(job.id);
            case AutomationAction.resume:
              notifier.resume(job.id);
            case AutomationAction.delete:
              _confirmDelete(context, ref);
          }
        },
        child: const Padding(
          padding: EdgeInsets.symmetric(horizontal: 4),
          child: Icon(Icons.more_horiz, size: 18),
        ),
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
            // Focus starts on cancel: delete is destructive and the
            // confirm step must be an intentional move (repo norm).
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
    if (confirmed == true) {
      await ref.read(automationProvider.notifier).delete(job.id);
    }
  }
}
