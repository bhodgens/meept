import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../models/api_models.dart' show SearchScope;
import '../../providers/tool_exit_guard.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../calendar/calendar_panel.dart';
import '../changes/changes_panel.dart';
import '../home/tools_dropdown.dart';
import '../kanban/kanban_tab.dart';
import '../memory/memory_panel.dart';
import '../metrics/metrics_panel.dart';
import '../projects/branches_panel.dart';
import '../prompts/prompt_panel.dart';
import '../reflection/reflection_panel.dart';
import '../search/search_panel.dart';
import '../skills/skill_panel.dart';
import '../voice/voice_page.dart';

/// The existing panel widget for [toolId].
///
/// Mirrors the route builders in `core/router.dart` so the tools hub mounts
/// exactly the panel a direct `/tools/<name>` route would render.
Widget toolPanelFor(String toolId) {
  switch (toolId) {
    case 'memory':
      return const MemoryPanel();
    case 'search':
      return const SearchPanel(initialScope: SearchScope.all);
    case 'reflection':
      return const ReflectionPanel();
    case 'prompts':
      return const PromptPanel();
    case 'calendar':
      return const CalendarPanel();
    case 'changes':
      return const ChangesPanel();
    case 'branches':
      return const BranchesPanel();
    case 'skills':
      return const SkillPanel();
    case 'metrics':
      return const MetricsPanel();
    case 'voice':
      return const VoicePage();
    case 'kanban':
      return const KanbanTab();
  }
  return const MemoryPanel();
}

/// Left grouped tool list (filter field) + right pane header and tool body.
///
/// Matches mockup C2: the rail stays visible around it (this renders inside
/// `GuiShell`'s body slot), the left list groups the 11 tools under
/// recall / work / observe / board, and the right pane shows the selected
/// tool's title, description, refresh control and existing panel widget.
/// Back and esc return to the section the user came from (the route
/// remembered in [toolReturnPathProvider]).
class ToolsHub extends ConsumerStatefulWidget {
  /// Tool shown when the hub opens; defaults to the first directory entry.
  final String? initialToolId;

  const ToolsHub({super.key, this.initialToolId});

  @override
  ConsumerState<ToolsHub> createState() => _ToolsHubState();
}

class _ToolsHubState extends ConsumerState<ToolsHub> {
  late String _selectedId = widget.initialToolId ?? kToolEntries.first.id;

  final TextEditingController _filterController = TextEditingController();
  String _filter = '';
  int _refreshTick = 0;

  @override
  void dispose() {
    _filterController.dispose();
    super.dispose();
  }

  ToolEntry get _selectedEntry =>
      toolEntryFor(_selectedId) ?? kToolEntries.first;

  bool _matchesFilter(ToolEntry entry) {
    final q = _filter.trim().toLowerCase();
    if (q.isEmpty) return true;
    return entry.id.toLowerCase().contains(q) ||
        entry.label.toLowerCase().contains(q) ||
        entry.description.toLowerCase().contains(q) ||
        entry.group.toLowerCase().contains(q);
  }

  Future<void> _selectTool(String id) async {
    if (id == _selectedId) return;
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    setState(() {
      _selectedId = id;
      _refreshTick++;
    });
  }

  Future<void> _leaveHub() async {
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    context.go(toolReturnLocation(ref));
  }

  void _refresh() => setState(() => _refreshTick++);

  @override
  Widget build(BuildContext context) {
    return Focus(
      autofocus: true,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape) {
          _leaveHub();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: Material(
        color: Colors.transparent,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _buildList(),
            Expanded(child: _buildPane()),
          ],
        ),
      ),
    );
  }

  Widget _buildList() {
    return Container(
      width: 272,
      decoration: BoxDecoration(
        border: Border(
          right: BorderSide(color: CyberpunkColors.lightGray, width: 1),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(color: CyberpunkColors.lightGray, width: 1),
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text(
                  'tools',
                  style: CyberpunkTypography.label.copyWith(
                    color: CyberpunkColors.midGray,
                    letterSpacing: 0.8,
                  ),
                ),
                const SizedBox(height: 8),
                TextField(
                  key: const ValueKey('tools-filter'),
                  controller: _filterController,
                  onChanged: (value) => setState(() => _filter = value),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.veryLightGray,
                  ),
                  decoration: InputDecoration(
                    isDense: true,
                    hintText: 'filter tools',
                    hintStyle: CyberpunkTypography.bodySmall.copyWith(
                      color: CyberpunkColors.midGray,
                    ),
                    filled: true,
                    fillColor: CyberpunkColors.darkGray,
                    contentPadding: const EdgeInsets.symmetric(
                      horizontal: 8,
                      vertical: 8,
                    ),
                    enabledBorder: OutlineInputBorder(
                      borderRadius: BorderRadius.circular(6),
                      borderSide: BorderSide(color: CyberpunkColors.lightGray),
                    ),
                    focusedBorder: OutlineInputBorder(
                      borderRadius: BorderRadius.circular(6),
                      borderSide: BorderSide(
                        color: CyberpunkColors.orangePrimary,
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
          Expanded(
            child: ListView(
              padding: const EdgeInsets.symmetric(vertical: 6),
              children: [
                for (final group in kToolGroupOrder) ..._groupChildren(group),
              ],
            ),
          ),
        ],
      ),
    );
  }

  List<Widget> _groupChildren(String group) {
    final entries = kToolEntries
        .where((e) => e.group == group)
        .where(_matchesFilter)
        .toList();
    if (entries.isEmpty) return const [];
    return [
      Padding(
        padding: const EdgeInsets.fromLTRB(14, 10, 8, 4),
        child: Text(
          group,
          key: ValueKey('tools-group-$group'),
          style: CyberpunkTypography.label.copyWith(
            color: CyberpunkColors.midGray,
            letterSpacing: 0.6,
          ),
        ),
      ),
      for (final entry in entries) _buildRow(entry),
    ];
  }

  Widget _buildRow(ToolEntry entry) {
    final selected = entry.id == _selectedId;
    final color = selected
        ? CyberpunkColors.orangePrimary
        : CyberpunkColors.veryLightGray;
    return Tooltip(
      message: entry.description,
      child: InkWell(
        key: ValueKey('tool-row-${entry.id}'),
        onTap: () => _selectTool(entry.id),
        child: Container(
          decoration: selected
              ? BoxDecoration(
                  color: CyberpunkColors.orangeTransparent(0.12),
                  border: Border(
                    left: BorderSide(
                      color: CyberpunkColors.orangePrimary,
                      width: 3,
                    ),
                  ),
                )
              : null,
          padding: const EdgeInsets.symmetric(horizontal: 11, vertical: 9),
          child: Row(
            children: [
              Icon(entry.icon, size: 16, color: color),
              const SizedBox(width: 9),
              Expanded(
                child: Text(
                  entry.label,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(color: color),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildPane() {
    final entry = _selectedEntry;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          padding: const EdgeInsets.fromLTRB(12, 10, 20, 10),
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(color: CyberpunkColors.lightGray, width: 1),
            ),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              IconButton(
                key: const ValueKey('tools-hub-back'),
                icon: const Icon(Icons.arrow_back, size: 18),
                color: CyberpunkColors.orangePrimary,
                tooltip: 'back (esc)',
                onPressed: _leaveHub,
              ),
              const SizedBox(width: 4),
              Icon(entry.icon, size: 18, color: CyberpunkColors.orangePrimary),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      entry.label,
                      key: const ValueKey('tools-hub-title'),
                      style: CyberpunkTypography.headlineSmall.copyWith(
                        color: CyberpunkColors.veryLightGray,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      entry.description,
                      key: const ValueKey('tools-hub-description'),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.midGray,
                      ),
                    ),
                  ],
                ),
              ),
              Tooltip(
                message: 'reload this tool from the daemon',
                child: TextButton.icon(
                  key: const ValueKey('tools-hub-refresh'),
                  onPressed: _refresh,
                  icon: const Icon(Icons.refresh, size: 16),
                  label: const Text('refresh'),
                ),
              ),
            ],
          ),
        ),
        Expanded(
          child: KeyedSubtree(
            key: ValueKey('tool-panel-${entry.id}-$_refreshTick'),
            child: toolPanelFor(entry.id),
          ),
        ),
      ],
    );
  }
}
