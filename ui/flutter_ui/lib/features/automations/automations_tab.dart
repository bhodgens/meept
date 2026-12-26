import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../core/router.dart' show AppRouterExtension;
import '../../models/api_models.dart';
import '../../providers/automation_provider.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/background_image.dart';
import 'automations_list.dart';

/// dsh-parity state filters for the automation list.
///
/// v1 `ended` rule (orchestrator ruling R8, client-side): one-shot fired,
/// one-shot failed, or a disabled `at` one-shot. Server-side status field
/// deferred to a follow-up if the rule proves wrong.
enum AutomationFilter { enabled, paused, ended, all }

/// Current state filter — chip labels render as `f.name` (lowercase rule).
final automationFilterProvider = StateProvider<AutomationFilter>(
  (ref) => AutomationFilter.enabled,
);

/// Search text (lowercase substring over name + tags + prompt, mirroring
/// dsh's automation page which filters client-side).
final automationSearchProvider = StateProvider<String>((ref) => '');

/// Rows after filter + search — pure helper so the list stays a renderer
/// (mirrors queue_list.dart's `_applyFilter`, plus the dsh search rule:
/// lowercase substring over name, prompt, and tags).
List<AutomationJobView> applyAutomationFilters(
  List<AutomationJobView> jobs,
  AutomationFilter filter,
  String query,
) {
  final needle = query.trim().toLowerCase();
  return jobs
      .where((job) {
        final inBucket = switch (filter) {
          // dsh 'enabled' bucket (leaf 04/02 contract): on, not ended, and
          // either has a scheduled next run or is recurring.
          AutomationFilter.enabled =>
            job.enabled &&
                !job.isEnded &&
                (job.nextRun != null || job.isRecurring),
          AutomationFilter.paused => !job.enabled && !job.isEnded,
          AutomationFilter.ended => job.isEnded,
          AutomationFilter.all => true,
        };
        if (!inBucket) return false;
        if (needle.isEmpty) return true;
        return job.name.toLowerCase().contains(needle) ||
            job.prompt.toLowerCase().contains(needle) ||
            job.tags.any((tag) => tag.toLowerCase().contains(needle));
      })
      .toList(growable: false);
}

/// Automations tab — header, `enabled | paused | ended | all` filter chips,
/// a `search automations` field, and the job rows (AutomationsList).
/// Parity target: dsh's sidebar "Automation tasks" page.
class AutomationsTab extends ConsumerStatefulWidget {
  const AutomationsTab({super.key});

  @override
  ConsumerState<AutomationsTab> createState() => _AutomationsTabState();
}

class _AutomationsTabState extends ConsumerState<AutomationsTab> {
  final TextEditingController _searchController = TextEditingController();

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(automationProvider.notifier).refresh();
    });
  }

  @override
  void dispose() {
    _searchController.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final filter = ref.watch(automationFilterProvider);

    return BackgroundImage(
      child: Container(
        color: CyberpunkColors.blackTransparent(0.0),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
              child: Row(
                children: [
                  Text(
                    'automations',
                    style: CyberpunkTypography.headlineMedium.copyWith(
                      color: CyberpunkColors.orangePrimary,
                    ),
                  ),
                  const Spacer(),
                  IconButton(
                    tooltip: 'refresh',
                    icon: const Icon(Icons.refresh, size: 18),
                    color: CyberpunkColors.orangePrimary,
                    onPressed: () =>
                        ref.read(automationProvider.notifier).refresh(),
                  ),
                ],
              ),
            ),
            // Filter chips (lowercase labels, verbatim: enabled/paused/
            // ended/all — dsh page parity).
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 16),
              child: Wrap(
                spacing: 6,
                children: AutomationFilter.values
                    .map(
                      (f) => ChoiceChip(
                        key: ValueKey('automation-filter-${f.name}'),
                        label: Text(
                          f.name,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            fontFamily: 'SourceCodePro',
                          ),
                        ),
                        selected: filter == f,
                        selectedColor: CyberpunkColors.orangePrimary.withValues(
                          alpha: 0.3,
                        ),
                        onSelected: (_) =>
                            ref.read(automationFilterProvider.notifier).state =
                                f,
                      ),
                    )
                    .toList(),
              ),
            ),
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
              child: TextField(
                key: const ValueKey('automation-search'),
                controller: _searchController,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontFamily: 'SourceCodePro',
                ),
                decoration: InputDecoration(
                  hintText: 'search automations',
                  hintStyle: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.midGray,
                  ),
                  isDense: true,
                  prefixIcon: const Icon(Icons.search, size: 16),
                  prefixIconColor: CyberpunkColors.midGray,
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(4),
                  ),
                ),
                onChanged: (value) =>
                    ref.read(automationSearchProvider.notifier).state = value,
              ),
            ),
            Divider(height: 1, color: CyberpunkColors.midGray),
            AutomationsList(
              // 04/03 wiring: row tap opens the detail page (rules +
              // records tabs) as a full-screen route via the job view.
              onOpenDetail: (job) => context.goAutomationDetail(job),
            ),
          ],
        ),
      ),
    );
  }
}
