// Automations master list — one row per scheduler rule on the [SurfaceRow]
// anatomy, plus the display vocabulary (schedule labels, target line, outcome
// word, next-run label, row-menu actions) the detail pane reuses.
//
// Row, left to right (mockup `.row` grid
// `44px minmax(0,1fr) 132px 118px 70px 34px`):
//
//   toggle · name + target · schedule · last outcome · next run · kebab
//
// State is never colour-only: the toggle is a CONTROL (its position is the
// state), and the next-run column spells the word (`paused`, `ended`,
// `running`, `in 4m`), exactly as the mockup does. The last-outcome column
// carries its own word (`ok` / `failed` / `running` / `never`) beside the
// duration.
//
// Below 620px the row folds onto two lines — toggle, name, next-run and kebab
// stay on line one, target/schedule/outcome move to line two — instead of
// dropping a word (same rule as queue_list.dart).

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../widgets/command_menu.dart';

import 'package:intl/intl.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'automations_tab.dart';

// ---------------------------------------------------------------------------
// Schedule / target / outcome vocabulary
// ---------------------------------------------------------------------------

/// Human-readable schedule text for one raw scheduler job map (the C5 list
/// item, incl. its `timing` sub-object). The detail pane's RULE block reuses
/// it for the trigger line.
///
/// Timing-kind labels (internal/scheduler/timing.go wire kinds):
///   * `daily at 09:00`
///   * `mon 08:00` (one weekday) / `mon,wed 08:00` (several)
///   * `every 15m`, `every 1h30m` (Go duration, zero parts dropped)
///   * `one-shot at 2026-12-20 15:00`, `one-shot, after 30m`
///   * `repeat: <rrule>`
///   * no TimingSpec -> `cron: <expr>` (tz appended when the timing carries one)
String friendlyScheduleLabel(Map<String, dynamic> json) {
  final timingRaw = json['timing'] ?? _mapField(json['config'])['timing'];
  final timing = _mapField(timingRaw);
  final kind = timing['kind'] as String? ?? '';
  final schedule = json['schedule'] as String? ?? '';

  switch (kind) {
    case 'daily':
      return 'daily at ${_hhmm(timing['time'] as String? ?? '')}';
    case 'weekly':
      const names = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
      final days = (timing['weekdays'] as List? ?? const [])
          .whereType<num>()
          .map((d) => d.toInt())
          .where((d) => d >= 1 && d <= 7)
          .map((d) => names[d - 1])
          .join(',');
      final time = _hhmm(timing['time'] as String? ?? '');
      return days.isEmpty ? 'weekly at $time' : '$days $time';
    case 'every':
      return _everyLabel(timing['every'] as String? ?? '');
    case 'at':
      final at = timing['at'] as String? ?? '';
      final parsed = DateTime.tryParse(at);
      return 'one-shot at ${parsed == null ? at : _localTimestamp(parsed)}';
    case 'after':
      return 'one-shot, after '
          '${_compactSeconds((timing['after_seconds'] as num?) ?? 0)}';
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

/// Go's `time.Duration.String()` (`30m0s`, `1h30m0s`, `1h0m0s`) -> the compact
/// `every 30m` / `every 1h30m` / `every 1h` form (zero parts dropped, so the
/// label never prints `0s`).
String _everyLabel(String every) {
  if (every.isEmpty) return 'every';
  final matches = RegExp(r'(\d+(?:\.\d+)?)(ns|us|µs|ms|s|m|h)')
      .allMatches(every)
      .toList();
  if (matches.isEmpty) return 'every $every';
  final buffer = StringBuffer();
  for (final match in matches) {
    final value = match.group(1)!;
    if ((double.tryParse(value) ?? 0) == 0) continue;
    final unit = match.group(2) == 'µs' ? 'us' : match.group(2)!;
    buffer.write('$value$unit');
  }
  return 'every ${buffer.isEmpty ? '0s' : buffer.toString()}';
}

/// Seconds -> the compact `30s` / `5m` / `2h` / `1h30m` form.
String _compactSeconds(num seconds) {
  final total = seconds.toInt();
  if (total <= 0) return '0s';
  final h = total ~/ 3600;
  final m = (total % 3600) ~/ 60;
  final s = total % 60;
  final buffer = StringBuffer();
  if (h > 0) buffer.write('${h}h');
  if (m > 0) buffer.write('${m}m');
  if (s > 0 && h == 0) buffer.write('${s}s');
  return buffer.toString();
}

String _localTimestamp(DateTime dt) =>
    // MM = month, mm = minute (DateFormat tokens).
    DateFormat('yyyy-MM-dd HH:mm').format(dt.toLocal());

/// Compact relative time for the next-run column and the detail records
/// (`42s ago`, `3m ago`, `2h ago`, `5d ago`; future times read `in 2m`).
///
/// Twin of queue_tab.dart's `formatQueueAge` — the kit deliberately carries no
/// time primitive, and the two surfaces must not import each other.
String formatAutomationAge(DateTime? time, {DateTime? now}) {
  if (time == null) return '-';
  final delta = (now ?? DateTime.now()).difference(time);
  final future = delta.isNegative;
  final d = future ? -delta : delta;
  final text = d.inSeconds < 60
      ? '${d.inSeconds}s'
      : d.inMinutes < 60
      ? '${d.inMinutes}m'
      : d.inHours < 24
      ? '${d.inHours}h'
      : '${d.inDays}d';
  return future ? 'in $text' : '$text ago';
}

/// Display vocabulary over one scheduler rule. Pure getters, so the row, the
/// detail pane and the topbar pills all read the same words.
extension AutomationDisplay on AutomationJobView {
  /// The full schedule sentence (`daily at 09:00`, `every 15m`, `mon 08:00`).
  String get scheduleLabel =>
      friendlyScheduleLabel({'schedule': schedule, 'timing': timing});

  /// The row's schedule column: the full label, except a one-shot's timestamp
  /// is trimmed to the bare `one-shot` word (the date lives in the detail's
  /// trigger line, where there is room for it).
  String get scheduleShort {
    final full = scheduleLabel;
    if (full.startsWith('one-shot at ')) return 'one-shot';
    return full;
  }

  /// What the rule acts on, from the wire only (`target.kind` + session id,
  /// else the agent id, else the job type). Never invented: `-` when the job
  /// carries none of them.
  String get targetLabel {
    if (targetKind.isNotEmpty) {
      return targetSessionId.isEmpty
          ? targetKind
          : '$targetKind $targetSessionId';
    }
    if (agentId.isNotEmpty) return 'agent $agentId';
    if (jobType.isNotEmpty) return jobType;
    return '-';
  }

  /// Last outcome word — the row's and the detail's one state word. Derived
  /// from the fields the list wire actually carries (there is no `outcome`
  /// key): a live run is `running`, a recorded error or a failed one-shot is
  /// `failed`, a rule that has run is `ok`, one that never has is `never`.
  String get outcomeWord {
    if (isRunning) return 'running';
    if (lastError.isNotEmpty || oneShotFailed) return 'failed';
    if (runCount > 0 || lastRun != null) return 'ok';
    return 'never';
  }

  /// Run duration of the LAST run. The scheduler list wire carries no duration
  /// (nor any start/end pair for the last run), so this is `-` rather than an
  /// invented number; the detail's records derive their own latency from the
  /// receipt clock and say so.
  String get lastDurationLabel => '-';

  /// The next-run column: the state word for a rule that will not fire
  /// (`ended` / `paused`), the live word while running, otherwise how long
  /// until the next fire (`in 4m`) — '-' when the wire carries no next run.
  String get nextLabel {
    if (isEnded) return 'ended';
    if (!enabled) return 'paused';
    if (isRunning) return 'running';
    if (nextRun == null) return '-';
    return formatAutomationAge(nextRun);
  }
}

/// The outcome word's tone (ok / failed / running / never).
SurfaceTone automationOutcomeTone(String word) {
  switch (word) {
    case 'ok':
      return SurfaceTone.ok;
    case 'failed':
      return SurfaceTone.bad;
    case 'running':
      return SurfaceTone.warn;
    default:
      return SurfaceTone.neutral;
  }
}

/// The rule's state tone (enabled / paused / ended).
SurfaceTone automationStateTone(AutomationJobView job) {
  final word = job.nextLabel;
  if (word == 'ended') return SurfaceTone.neutral;
  if (word == 'paused') return SurfaceTone.warn;
  if (job.outcomeWord == 'failed') return SurfaceTone.bad;
  return SurfaceTone.ok;
}

// ---------------------------------------------------------------------------
// Row menu
// ---------------------------------------------------------------------------

/// One row action. Kept as the shared vocabulary for the full-screen detail
/// route (`automation_detail.dart`); the collection rows dispatch through the
/// string ids of [automationMenuItems] instead, because the shared
/// [SurfaceKebab] is typed on `String`.
enum AutomationAction { pause, resume, run, delete }

/// The actions a rule offers. Run-now and pause/resume are reversible and fire
/// straight from the menu; delete is destructive and confirms first
/// (principle 6).
List<SurfaceMenuItem> automationMenuItems(AutomationJobView job) => [
  if (!job.isEnded && !job.isRunning) const SurfaceMenuItem('run', 'run now'),
  if (!job.isEnded && job.enabled)
    const SurfaceMenuItem('pause', 'pause')
  else if (!job.isEnded)
    const SurfaceMenuItem('resume', 'resume'),
  const SurfaceMenuItem('delete', 'delete', destructive: true),
];

/// Dispatch one row-menu action through the notifier. Delete asks first.
Future<void> onAutomationMenu(
  BuildContext context,
  WidgetRef ref,
  AutomationJobView job,
  String action,
) async {
  final notifier = ref.read(automationProvider.notifier);
  switch (action) {
    case 'run':
      await notifier.runNow(job.id);
      break;
    case 'pause':
      await notifier.pause(job.id);
      break;
    case 'resume':
      await notifier.resume(job.id);
      break;
    case 'delete':
      final confirmed = await confirmAutomationDelete(context, job);
      if (confirmed != true || !context.mounted) return;
      await notifier.delete(job.id);
      break;
  }
}

/// Confirm dialog for the destructive delete. Focus starts on cancel: delete
/// destroys the rule and the confirm step must be an intentional move.
Future<bool?> confirmAutomationDelete(
  BuildContext context,
  AutomationJobView job,
) {
  final palette = CyberpunkColors.active;
  return showDialog<bool>(
    context: context,
    builder: (dialogContext) => AlertDialog(
      backgroundColor: palette.surface,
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
              color: palette.error,
            ),
          ),
        ),
      ],
    ),
  );
}

// ---------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------

/// The automation rules list (mockup `.list` column).
///
/// Filter + search state live in [AutomationsTab] (same split as
/// queue_tab.dart / queue_list.dart); this widget only renders the rows it is
/// handed and owns the j/k/enter/a keyboard grammar (footer hint parity).
class AutomationsList extends ConsumerStatefulWidget {
  const AutomationsList({
    super.key,
    required this.onOpenDetail,
    this.jobs,
    this.onShowAll,
  });

  /// Row-tap / enter hook — the tab points the detail pane at the row.
  final void Function(AutomationJobView job) onOpenDetail;

  /// Rows to render (already filtered by the tab). Null means "read the tab's
  /// providers directly" (standalone mounts and the keyboard-binding tests);
  /// the tab passes the filtered list so the list and the detail agree.
  final List<AutomationJobView>? jobs;

  /// The empty state's escape hatch (clears chip AND search). The tab owns it
  /// because the tab owns the search controller.
  final VoidCallback? onShowAll;

  @override
  ConsumerState<AutomationsList> createState() => _AutomationsListState();
}

class _AutomationsListState extends ConsumerState<AutomationsList> {
  final FocusNode _focusNode = FocusNode(debugLabel: 'automations-list');
  int _cursor = -1;

  /// One menu state per row so `a` opens the SAME menu the pointer opens.
  final Map<String, GlobalKey<MeeptMenuButtonState<String>>> _menuKeys = {};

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

  GlobalKey<MeeptMenuButtonState<String>> _menuKeyFor(String id) =>
      _menuKeys.putIfAbsent(
        id,
        () => GlobalKey<MeeptMenuButtonState<String>>(
          debugLabel: 'automations-menu-$id',
        ),
      );

  /// j/k (or arrows) move the selection, enter opens the detail, `a` opens the
  /// selected row's actions menu.
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final visible = _visibleRows();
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

    var current = _cursor;
    if (current < 0 || current >= visible.length) {
      final active = ref.read(activeAutomationProvider);
      current = active == null
          ? -1
          : visible.indexWhere((job) => job.id == active.id);
    }

    final int next;
    if (down) {
      next = (current + 1).clamp(0, visible.length - 1);
    } else if (up) {
      next = (current < 0 ? visible.length - 1 : current - 1).clamp(
        0,
        visible.length - 1,
      );
    } else {
      next = current < 0 ? 0 : current;
    }
    setState(() => _cursor = next);
    final job = visible[next];
    ref.read(activeAutomationProvider.notifier).state = job;
    if (enter) widget.onOpenDetail(job);
    if (actions) _menuKeyFor(job.id).currentState?.openMenu();
    return KeyEventResult.handled;
  }

  /// The rows this widget renders: the tab's filtered list when it was handed
  /// down, otherwise the tab's own providers read directly.
  List<AutomationJobView> _visibleRows() {
    final handed = widget.jobs;
    if (handed != null) return handed;
    return applyAutomationFilters(
      ref.read(automationProvider).jobs,
      ref.read(automationFilterProvider),
      ref.read(automationSearchProvider),
    );
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(automationProvider);
    final filter = ref.watch(automationFilterProvider);
    final query = ref.watch(automationSearchProvider);
    final activeId = ref.watch(activeAutomationProvider)?.id;
    final visible =
        widget.jobs ?? applyAutomationFilters(state.jobs, filter, query);

    // The tab hands rows down and wraps this widget in its own `Expanded`;
    // a null `jobs` mount is embedded straight in a Column (the keyboard
    // bindings test and any legacy host), so it expands to fill the column
    // itself — the contract the pre-rebuild list had.
    final body = Focus(
      focusNode: _focusNode,
      onKeyEvent: _handleKey,
      child: _body(state, filter, query, visible, activeId),
    );
    return widget.jobs == null ? Expanded(child: body) : body;
  }

  Widget _body(
    AutomationState state,
    AutomationFilter filter,
    String query,
    List<AutomationJobView> visible,
    String? activeId,
  ) {
    if (state.isLoading && visible.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }

    if (visible.isEmpty) {
      // A failed load already prints its reason on the surface's error line —
      // an empty state under it would read as "there are no automations".
      if (state.error != null) return const SizedBox.shrink();
      final filtered =
          filter != AutomationFilter.all || query.trim().isNotEmpty;
      return Padding(
        padding: const EdgeInsets.fromLTRB(14, 24, 14, 0),
        child: Align(
          alignment: Alignment.topLeft,
          child: SurfaceEmptyState(
            message: filtered
                ? 'no automations match this filter'
                : 'no automations yet - use + new automation',
            escapeLabel: filtered ? 'show all' : null,
            onEscape: filtered ? widget.onShowAll : null,
          ),
        ),
      );
    }

    return LayoutBuilder(
      builder: (context, constraints) {
        // One degradation step: two lines below 620px, nothing dropped.
        final compact = constraints.maxWidth < 620;
        return ListView.builder(
          key: const ValueKey('automation-rows'),
          itemCount: visible.length,
          itemBuilder: (context, index) {
            final job = visible[index];
            return _AutomationRow(
              key: ValueKey('automation-row-${job.id}'),
              job: job,
              selected: job.id == activeId,
              compact: compact,
              menuStateKey: _menuKeyFor(job.id),
              onOpenDetail: widget.onOpenDetail,
            );
          },
        );
      },
    );
  }
}

/// The visible rows, handed down from the tab so the keyboard grammar and the
/// renderer agree (set during build — the tab is the one owner of the filter).
class _AutomationRow extends ConsumerWidget {
  const _AutomationRow({
    super.key,
    required this.job,
    required this.selected,
    required this.compact,
    required this.menuStateKey,
    required this.onOpenDetail,
  });

  final AutomationJobView job;
  final bool selected;
  final bool compact;
  final GlobalKey<MeeptMenuButtonState<String>> menuStateKey;
  final void Function(AutomationJobView job) onOpenDetail;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final outcome = job.outcomeWord;
    final outcomeTone = automationOutcomeTone(outcome);

    final toggle = _AutomationToggle(job: job);
    final name = Text(
      job.name.isEmpty ? job.id : job.name,
      key: ValueKey('automation-${job.id}-name'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 12,
        color: job.enabled && !job.isEnded
            ? palette.textPrimary
            : palette.textMuted,
      ),
    );
    final target = Text(
      job.targetLabel,
      key: ValueKey('automation-${job.id}-target'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textMuted,
      ),
    );
    final schedule = Text(
      job.scheduleShort,
      key: ValueKey('automation-${job.id}-schedule'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textMuted,
      ),
    );
    // `last: <word> · <duration>` — the word always rides along, so the state
    // is never colour-only. Bounded: the word takes the flexible slot and
    // ellipsises rather than overflowing its column.
    final last = Row(
      key: ValueKey('automation-${job.id}-last'),
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'last: ',
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 11,
            color: palette.textMuted,
          ),
        ),
        Flexible(
          child: Text(
            outcome,
            key: ValueKey('automation-${job.id}-outcome'),
            maxLines: 1,
            softWrap: false,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: outcomeTone == SurfaceTone.neutral
                  ? palette.textMuted
                  : outcomeTone.color,
            ),
          ),
        ),
        Text(
          ' · ${job.lastDurationLabel}',
          maxLines: 1,
          softWrap: false,
          overflow: TextOverflow.fade,
          style: CyberpunkTypography.bodySmall.copyWith(
            fontSize: 11,
            color: palette.textMuted,
          ),
        ),
      ],
    );
    final nextText = job.nextLabel;
    final next = Text(
      nextText,
      key: ValueKey('automation-${job.id}-next'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      textAlign: TextAlign.right,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: nextText == 'running'
            ? SurfaceTone.warn.color
            : nextText == 'failed'
            ? SurfaceTone.bad.color
            : palette.textMuted,
      ),
    );
    final kebab = SizedBox(
      width: 28,
      child: SurfaceKebab(
        key: ValueKey('automation-${job.id}-actions'),
        tooltip: 'actions for ${job.name.isEmpty ? job.id : job.name}',
        menuStateKey: menuStateKey,
        items: automationMenuItems(job),
        onSelected: (action) => onAutomationMenu(context, ref, job, action),
      ),
    );

    final Widget line;
    if (compact) {
      line = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              toggle,
              const SizedBox(width: 8),
              Expanded(child: name),
              const SizedBox(width: 8),
              SizedBox(width: 74, child: next),
              kebab,
            ],
          ),
          const SizedBox(height: 3),
          Padding(
            padding: const EdgeInsets.only(left: 40),
            child: Row(
              children: [
                Expanded(child: target),
                const SizedBox(width: 8),
                SizedBox(width: 108, child: schedule),
              ],
            ),
          ),
          const SizedBox(height: 2),
          Padding(
            // Own line so the outcome word never fights the schedule column
            // for width at 340pt phone widths.
            padding: const EdgeInsets.only(left: 40),
            child: last,
          ),
          if (job.lastActionError.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(left: 40, top: 3),
              child: Text(
                job.lastActionError,
                key: ValueKey('automation-${job.id}-error'),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: SurfaceTone.bad.color,
                ),
              ),
            ),
        ],
      );
    } else {
      line = Row(
        children: [
          toggle,
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              mainAxisSize: MainAxisSize.min,
              children: [
                name,
                const SizedBox(height: 2),
                target,
                // The run-now / floor refusal text pinned by
                // AutomationNotifier rides the row (leaf 04/02 contract): a
                // refused run must say why, not silently no-op.
                if (job.lastActionError.isNotEmpty) ...[
                  const SizedBox(height: 2),
                  Text(
                    job.lastActionError,
                    key: ValueKey('automation-${job.id}-error'),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: SurfaceTone.bad.color,
                    ),
                  ),
                ],
              ],
            ),
          ),
          const SizedBox(width: 10),
          SizedBox(width: 132, child: schedule),
          const SizedBox(width: 10),
          SizedBox(width: 150, child: last),
          const SizedBox(width: 10),
          SizedBox(width: 74, child: next),
          const SizedBox(width: 4),
          kebab,
        ],
      );
    }

    return Material(
      type: MaterialType.transparency,
      child: InkWell(
        key: ValueKey('automation-${job.id}'),
        onTap: () {
          // Belt and braces: the row writes the selection AND tells the tab
          // (which writes it too) — a bare AutomationsList mount with a
          // no-op hook still retargets the pane.
          ref.read(activeAutomationProvider.notifier).state = job;
          onOpenDetail(job);
        },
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

/// The inline enable/disable switch (mockup `.sw`): a 32×16 track with a knob.
/// Its POSITION is the state, and its semantics label says what the click does,
/// so the control is never a colour-only signal.
class _AutomationToggle extends ConsumerWidget {
  const _AutomationToggle({required this.job});

  final AutomationJobView job;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final on = job.enabled && !job.isEnded;
    return Semantics(
      button: true,
      toggled: on,
      label:
          '${on ? 'pause' : 'resume'} ${job.name.isEmpty ? job.id : job.name}',
      child: SizedBox(
        // C4: 44pt touch floor on iOS around the 32x16 visual switch;
        // desktop keeps the compact 40x28 slot.
        width: isIosPlatform ? kIosTouchTarget : 40,
        height: isIosPlatform ? kIosTouchTarget : 28,
        child: Center(
          child: Material(
            type: MaterialType.transparency,
            child: InkWell(
              key: ValueKey('automation-${job.id}-toggle'),
              borderRadius: BorderRadius.circular(10),
              onTap: job.isEnded
                  ? null
                  : () {
                      final notifier = ref.read(automationProvider.notifier);
                      if (on) {
                        notifier.pause(job.id);
                      } else {
                        notifier.resume(job.id);
                      }
                    },
              child: Container(
                width: 32,
                height: 16,
                decoration: BoxDecoration(
                  color: on
                      ? palette.accent.withValues(alpha: 0.12)
                      : palette.background,
                  border: Border.all(
                    color: on ? palette.accent : palette.border,
                  ),
                  borderRadius: BorderRadius.circular(10),
                ),
                child: AnimatedAlign(
                  duration: const Duration(milliseconds: 120),
                  alignment: on ? Alignment.centerRight : Alignment.centerLeft,
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 1),
                    child: Container(
                      width: 12,
                      height: 12,
                      decoration: BoxDecoration(
                        color: on ? palette.accent : palette.textMuted,
                        shape: BoxShape.circle,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
