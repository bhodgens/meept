// Automations surface — rebuilt on the shared surface kit
// (`.scratch/sketches/queue-automations-tools/02-automations`, approved).
//
//   topbar (`RAIL › AUTOMATIONS`, `automations`, enabled / paused / next-run
//   pills, `+ new automation`)
//   → shared filter strip (all / enabled / paused / ended + search over name,
//     target and schedule + refresh)
//   → rows on the left, rule detail on the right, using the tasks width rule
//     (`maxWidth < 760 ? 46% : 470`).

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import 'automations_detail_pane.dart';
import 'automations_list.dart';

/// dsh-parity state filters (chip order follows the mockup: all first).
///
/// v1 `ended` rule (orchestrator ruling R8, client-side): one-shot fired,
/// one-shot failed, or a disabled `at` one-shot. Server-side status field
/// deferred to a follow-up if the rule proves wrong.
enum AutomationFilter { all, enabled, paused, ended }

/// Current state filter.
final automationFilterProvider = StateProvider<AutomationFilter>(
  (ref) => AutomationFilter.all,
);

/// Search text over the rule's name, target and schedule (the mockup's set,
/// matching `AUTO.filter(...)` in the approved sketch).
final automationSearchProvider = StateProvider<String>((ref) => '');

/// The rule whose detail the right-hand pane shows.
final activeAutomationProvider = StateProvider<AutomationJobView?>(
  (ref) => null,
);

/// Rows after filter + search — pure helper so the list stays a renderer
/// (mirrors queue_tab.dart's `filterQueueJobs`).
List<AutomationJobView> applyAutomationFilters(
  List<AutomationJobView> jobs,
  AutomationFilter filter,
  String query,
) {
  final needle = query.trim().toLowerCase();
  return [
    for (final job in jobs)
      if (_inBucket(job, filter) &&
          (needle.isEmpty ||
              job.name.toLowerCase().contains(needle) ||
              job.targetLabel.toLowerCase().contains(needle) ||
              job.scheduleLabel.toLowerCase().contains(needle) ||
              job.schedule.toLowerCase().contains(needle)))
        job,
  ];
}

bool _inBucket(AutomationJobView job, AutomationFilter filter) {
  switch (filter) {
    case AutomationFilter.enabled:
      // dsh 'enabled' bucket (leaf 04/02 contract): on, not ended, and either
      // has a scheduled next run or is recurring.
      return job.enabled &&
          !job.isEnded &&
          (job.nextRun != null || job.isRecurring);
    case AutomationFilter.paused:
      return !job.enabled && !job.isEnded;
    case AutomationFilter.ended:
      return job.isEnded;
    case AutomationFilter.all:
      return true;
  }
}

/// Automations tab — topbar, shared filter strip, master/detail panes.
class AutomationsTab extends ConsumerStatefulWidget {
  const AutomationsTab({super.key});

  @override
  ConsumerState<AutomationsTab> createState() => _AutomationsTabState();
}

class _AutomationsTabState extends ConsumerState<AutomationsTab> {
  /// Strip-owned search text; the "show all" escape clears it too.
  final TextEditingController _search = TextEditingController();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(automationProvider.notifier).refresh();
    });
  }

  @override
  void dispose() {
    _search.dispose();
    super.dispose();
  }

  /// The empty state's escape hatch (mockup "show all"): drop the chip filter
  /// AND the search text, so the escape actually brings rows back.
  void _showAll() {
    _search.clear();
    ref.read(automationSearchProvider.notifier).state = '';
    ref.read(automationFilterProvider.notifier).state = AutomationFilter.all;
  }

  void _select(AutomationJobView job) {
    ref.read(activeAutomationProvider.notifier).state = job;
  }

  Future<void> _newAutomation() async {
    // The dialog's controller refreshes the list on success.
    await showDialog<bool>(
      context: context,
      builder: (_) => const _NewAutomationDialog(),
    );
  }

  @override
  Widget build(BuildContext context) {
    final state = ref.watch(automationProvider);
    final filter = ref.watch(automationFilterProvider);
    final query = ref.watch(automationSearchProvider);
    final jobs = applyAutomationFilters(state.jobs, filter, query);
    final active = ref.watch(activeAutomationProvider);

    // The selection only follows rows that are still visible: a filter change
    // that hides the selected rule falls back to the "select an automation"
    // pane.
    final selected = active == null
        ? null
        : jobs.where((job) => job.id == active.id).firstOrNull;

    return Container(
      color: CyberpunkColors.blackTransparent(0.0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SurfaceTopbar(
            eyebrow: 'RAIL › AUTOMATIONS',
            title: 'automations',
            pills: _pills(state.jobs),
            primaryAction: SurfaceTopbarAction(
              label: '+ new automation',
              onPressed: _newAutomation,
            ),
          ),
          SurfaceFilterStrip(
            chips: [
              for (final filter in AutomationFilter.values)
                SurfaceFilterChip(filter.name, filter.name),
            ],
            active: filter.name,
            onPick: (id) {
              ref.read(automationFilterProvider.notifier).state =
                  AutomationFilter.values.firstWhere((f) => f.name == id);
            },
            searchHint: 'filter by name, target, schedule…',
            searchController: _search,
            onSearch: (value) =>
                ref.read(automationSearchProvider.notifier).state = value,
            trailing: [
              IconButton(
                tooltip: 'refresh',
                icon: const Icon(Icons.refresh, size: 16),
                padding: EdgeInsets.zero,
                // C4: 44pt touch floor on iOS, compact 28pt on desktop.
                constraints: BoxConstraints(
                  minWidth: isIosPlatform ? kIosTouchTarget : 28,
                  minHeight: isIosPlatform ? kIosTouchTarget : 28,
                ),
                color: CyberpunkColors.active.textMuted,
                onPressed: state.isLoading
                    ? null
                    : () => ref.read(automationProvider.notifier).refresh(),
              ),
            ],
          ),
          if (state.error != null)
            Container(
              key: const ValueKey('automation-error'),
              width: double.infinity,
              padding: const EdgeInsets.fromLTRB(14, 6, 14, 6),
              color: CyberpunkColors.active.error.withValues(alpha: 0.08),
              child: Text(
                'error: ${surfaceErrorLine(state.error!)}',
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: CyberpunkColors.active.error,
                ),
              ),
            ),
          Expanded(
            child: LayoutBuilder(
              builder: (context, constraints) {
                // C2: below 760pt content width (phones) the master/detail
                // split collapses to list-first: the detail pane is absent
                // until a row is selected, then takes the full body with a
                // 44pt `ios-panel-back` affordance. Desktop keeps the 470pt
                // side-by-side split.
                final narrow = constraints.maxWidth < 760;
                final list = AutomationsList(
                  jobs: jobs,
                  onShowAll: _showAll,
                  onOpenDetail: _select,
                );
                if (narrow) {
                  if (selected == null) return list;
                  return _AutomationCollapsedDetail(job: selected);
                }
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    Expanded(child: list),
                    Container(
                      key: const ValueKey('automation-detail-pane'),
                      width: 470.0,
                      decoration: BoxDecoration(
                        border: Border(
                          left: BorderSide(
                            color: CyberpunkColors.active.border,
                          ),
                        ),
                      ),
                      child: AutomationDetailPane(selected: selected),
                    ),
                  ],
                );
              },
            ),
          ),
        ],
      ),
    );
  }

  /// Topbar counts (mockup: enabled / paused / next run).
  ///
  /// `enabled` and `paused` count the LIVE rules only — an ended one-shot is
  /// neither (the `ended` chip is where it shows up). `next run` is the
  /// soonest scheduled fire across the live rules, humanised (`in 4m`); `-`
  /// when nothing is scheduled.
  List<SurfacePill> _pills(List<AutomationJobView> jobs) {
    final live = jobs.where((job) => !job.isEnded).toList(growable: false);
    final enabled = live.where((job) => job.enabled).length;
    final paused = live.where((job) => !job.enabled).length;
    final scheduled = [
      for (final job in live)
        if (job.enabled && job.nextRun != null) job.nextRun!,
    ]..sort();
    return [
      SurfacePill('enabled', '$enabled', tone: SurfaceTone.ok),
      SurfacePill('paused', '$paused', tone: SurfaceTone.warn),
      SurfacePill(
        'next run',
        scheduled.isEmpty ? '-' : formatAutomationAge(scheduled.first),
      ),
    ];
  }
}

/// C2 (below 760pt): full-width rule detail page with a 44pt back affordance
/// keyed `ios-panel-back`. Back clears the selection and returns to the list.
class _AutomationCollapsedDetail extends ConsumerWidget {
  const _AutomationCollapsedDetail({required this.job});

  final AutomationJobView job;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('automation-detail-pane'),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            decoration: BoxDecoration(
              color: palette.surfaceAlt,
              border: Border(bottom: BorderSide(color: palette.border)),
            ),
            child: Row(
              children: [
                IconButton(
                  key: const ValueKey('ios-panel-back'),
                  tooltip: 'back to automations',
                  padding: EdgeInsets.zero,
                  constraints: const BoxConstraints.tightFor(
                    width: kIosTouchTarget,
                    height: kIosTouchTarget,
                  ),
                  icon: Icon(
                    Icons.arrow_back,
                    size: 18,
                    color: palette.textMuted,
                  ),
                  onPressed: () =>
                      ref.read(activeAutomationProvider.notifier).state = null,
                ),
                Expanded(
                  child: Text(
                    (job.name.isEmpty ? job.id : job.name).toLowerCase(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                      fontFamily: 'monospace',
                    ),
                  ),
                ),
                const SizedBox(width: 8),
              ],
            ),
          ),
          Expanded(child: AutomationDetailPane(selected: job)),
        ],
      ),
    );
  }
}

/// `+ new automation` — the daemon's create path (`POST /api/v1/scheduler/jobs`,
/// `AddJobRequest: {name, schedule, type, agent_config.prompt, enabled}`).
/// Only agent jobs are offered: that is the only branch the surface can fill
/// in honestly (a shell job needs command/args, which this form does not ask
/// for).
class _NewAutomationDialog extends ConsumerStatefulWidget {
  const _NewAutomationDialog();

  @override
  ConsumerState<_NewAutomationDialog> createState() =>
      _NewAutomationDialogState();
}

class _NewAutomationDialogState extends ConsumerState<_NewAutomationDialog> {
  final TextEditingController _name = TextEditingController();
  final TextEditingController _schedule = TextEditingController();
  final TextEditingController _prompt = TextEditingController();
  String? _error;
  bool _busy = false;

  @override
  void dispose() {
    _name.dispose();
    _schedule.dispose();
    _prompt.dispose();
    super.dispose();
  }

  Future<void> _submit() async {
    final name = _name.text.trim();
    final schedule = _schedule.text.trim();
    final prompt = _prompt.text.trim();
    if (name.isEmpty || schedule.isEmpty || prompt.isEmpty) {
      setState(() => _error = 'name, schedule and prompt are all required');
      return;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await ref
          .read(automationProvider.notifier)
          .create(name: name, schedule: schedule, prompt: prompt);
      if (!mounted) return;
      Navigator.of(context).pop(true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = surfaceErrorLine(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return AlertDialog(
      key: const ValueKey('automation-new-dialog'),
      backgroundColor: palette.surface,
      title: Text(
        'new automation',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
        ),
      ),
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _field(
              key: const ValueKey('automation-new-name'),
              controller: _name,
              hint: 'name (e.g. nightly sweep)',
              autofocus: true,
            ),
            const SizedBox(height: 8),
            _field(
              key: const ValueKey('automation-new-schedule'),
              controller: _schedule,
              hint: 'schedule (cron, e.g. 0 9 * * * or @every 15m)',
            ),
            const SizedBox(height: 8),
            _field(
              key: const ValueKey('automation-new-prompt'),
              controller: _prompt,
              hint: 'prompt the agent runs',
              lines: 3,
            ),
            if (_error != null) ...[
              const SizedBox(height: 8),
              Text(
                _error!,
                key: const ValueKey('automation-new-error'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 11,
                  color: palette.error,
                ),
              ),
            ],
          ],
        ),
      ),
      actions: [
        TextButton(
          key: const ValueKey('automation-new-cancel'),
          onPressed: _busy ? null : () => Navigator.of(context).pop(false),
          child: const Text('cancel'),
        ),
        TextButton(
          key: const ValueKey('automation-new-submit'),
          onPressed: _busy ? null : _submit,
          child: const Text('create'),
        ),
      ],
    );
  }

  Widget _field({
    required Key key,
    required TextEditingController controller,
    required String hint,
    bool autofocus = false,
    int lines = 1,
  }) {
    final palette = CyberpunkColors.active;
    return TextField(
      key: key,
      controller: controller,
      autofocus: autofocus,
      maxLines: lines,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 12,
        color: palette.textPrimary,
      ),
      cursorColor: palette.accent,
      decoration: InputDecoration(
        isDense: true,
        filled: true,
        fillColor: palette.background,
        hintText: hint,
        hintStyle: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: palette.textMuted,
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 8, vertical: 7),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.accent),
        ),
      ),
    );
  }
}
