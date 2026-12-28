import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'agents_list_tab.dart';
import 'agents_tab.dart';

/// Agents section shell: two top tabs, `activity` (the existing agents grid
/// + goals surface) and `list` (roster + employee dashboard). `list` is the
/// default tab per the approved mockup (final-d-agents-tabs.html).
class AgentsSurface extends ConsumerStatefulWidget {
  const AgentsSurface({super.key});

  @override
  ConsumerState<AgentsSurface> createState() => _AgentsSurfaceState();
}

class _AgentsSurfaceState extends ConsumerState<AgentsSurface> {
  String _tab = 'list';

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final agents = ref.watch(agentProvider).agents;
    var employees = 0;
    var roleAgents = 0;
    var bots = 0;
    for (final a in agents) {
      switch (a.type.trim().toLowerCase()) {
        case 'employee':
          employees++;
          break;
        case 'bot':
          bots++;
          break;
        case 'agent':
          roleAgents++;
          break;
      }
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 0),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Text(
                    'agents',
                    style: CyberpunkTypography.headlineMedium.copyWith(
                      color: palette.primary,
                    ),
                  ),
                  const Spacer(),
                  Text(
                    'employees $employees · agents $roleAgents · bots $bots',
                    style: TextStyle(fontSize: 10, color: palette.textMuted),
                  ),
                ],
              ),
              const SizedBox(height: 8),
              _TopTabs(
                palette: palette,
                active: _tab,
                onChanged: (tab) => setState(() => _tab = tab),
              ),
            ],
          ),
        ),
        Expanded(
          child: _tab == 'activity'
              ? const AgentsTab(showHeader: false)
              : const AgentsListTab(),
        ),
      ],
    );
  }
}

class _TopTabs extends StatelessWidget {
  const _TopTabs({
    required this.palette,
    required this.active,
    required this.onChanged,
  });

  final AppPalette palette;
  final String active;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) {
    const tabs = ['activity', 'list'];
    return Container(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
          for (final tab in tabs)
            InkWell(
              key: ValueKey('agents-top-tab-$tab'),
              onTap: () => onChanged(tab),
              child: Container(
                padding: const EdgeInsets.symmetric(
                  horizontal: 12,
                  vertical: 7,
                ),
                decoration: BoxDecoration(
                  border: Border(
                    bottom: BorderSide(
                      color: active == tab
                          ? palette.primary
                          : palette.background.withValues(alpha: 0),
                      width: 2,
                    ),
                  ),
                ),
                child: Text(
                  tab,
                  style: TextStyle(
                    fontSize: 11,
                    color: active == tab ? palette.primary : palette.textMuted,
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}
