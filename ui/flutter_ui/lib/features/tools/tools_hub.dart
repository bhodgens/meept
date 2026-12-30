import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../models/api_models.dart' show SearchScope;
import '../../providers/tool_exit_guard.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/tool_panel_shell.dart';
import '../calendar/calendar_panel.dart';
import '../changes/changes_panel.dart';
import '../home/tools_dropdown.dart';
import '../kanban/kanban_tab.dart';
import '../memory/memory_panel.dart';
import '../memory/memory_review_panel.dart';
import '../metrics/metrics_panel.dart';
import '../projects/branches_panel.dart';
import '../prompts/prompt_panel.dart';
import '../reflection/reflection_panel.dart';
import '../search/search_panel.dart';
import '../settings/users_panel.dart';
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
    case 'memory-review':
      return const MemoryReviewPanel();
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
    // Issue #498 (FQ-5): users awareness is a tool panel too - the same
    // shared chrome the /tools/users route mounts (router.dart
    // _UsersToolPanel), so the hub and the direct route render identically.
    case 'users':
      return const ToolPanelShell(
        title: 'users',
        icon: Icons.people_alt_outlined,
        child: SingleChildScrollView(child: UsersPanel()),
      );
    case 'kanban':
      // ignore: prefer_const_constructors
      return KanbanTab();
  }
  // #353: an unknown tool id must be visible as unavailable instead of
  // silently rendering a different tool's panel (the old MemoryPanel
  // fallback hid directory/route drift).
  return ToolUnavailablePanel(toolId: toolId);
}

/// Explicit placeholder for a tool id with no registered panel (#353).
///
/// Defensive state for directory/route drift: says which id is unavailable
/// instead of mounting the wrong panel.
class ToolUnavailablePanel extends StatelessWidget {
  const ToolUnavailablePanel({super.key, required this.toolId});

  final String toolId;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Center(
      key: const ValueKey('tool-unavailable'),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(Icons.error_outline, size: 28, color: palette.warning),
            const SizedBox(height: 8),
            Text(
              'tool unavailable: ${toolId.toLowerCase()}',
              key: const ValueKey('tool-unavailable-message'),
              textAlign: TextAlign.center,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 12,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Left grouped tool list (filter field) + right pane header and tool body.
///
/// Matches the settings command hub: the same 272px section-list column on the
/// left (palette roles, primary-tinted active entry with a left rule) and an
/// opaque `palette.surface` card on the right that holds the panel body. The
/// panel's own [ToolPanelShell] is told it is embedded via
/// [ToolPanelEmbedded] so only one back control and title row exist.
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

  /// Focus anchor for the hub's esc handler.
  ///
  /// The app shell's `AppShortcuts` Focus also requests autofocus when the hub
  /// route is embedded inside it, and autofocus order gives that ancestor the
  /// focus — leaving this node outside the focus chain so esc did nothing.
  /// Requesting focus explicitly after the first frame makes esc work.
  final FocusNode _hubFocusNode = FocusNode(debugLabel: 'tools-hub');

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _hubFocusNode.requestFocus();
    });
  }

  @override
  void dispose() {
    _hubFocusNode.dispose();
    _filterController.dispose();
    super.dispose();
  }

  ToolEntry? get _selectedEntry => toolEntryFor(_selectedId);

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
      focusNode: _hubFocusNode,
      autofocus: true,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape) {
          _leaveHub();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildList(),
          Expanded(child: _buildPane(context)),
        ],
      ),
    );
  }

  Widget _buildList() {
    final palette = CyberpunkColors.active;
    return SizedBox(
      width: 272,
      child: DecoratedBox(
        decoration: BoxDecoration(
          border: Border(right: BorderSide(color: palette.border)),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Container(
              padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: palette.border)),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  Text(
                    'tools',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      letterSpacing: 0.8,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                  const SizedBox(height: 8),
                  TextField(
                    key: const ValueKey('tools-filter'),
                    controller: _filterController,
                    onChanged: (value) => setState(() => _filter = value),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                    decoration: InputDecoration(
                      isDense: true,
                      hintText: 'filter tools',
                      hintStyle: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 11,
                      ),
                      filled: true,
                      fillColor: palette.surface,
                      contentPadding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 8,
                      ),
                      enabledBorder: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(6),
                        borderSide: BorderSide(color: palette.border),
                      ),
                      focusedBorder: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(6),
                        borderSide: BorderSide(color: palette.primary),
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
      ),
    );
  }

  List<Widget> _groupChildren(String group) {
    final palette = CyberpunkColors.active;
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
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 10,
            letterSpacing: 0.6,
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
      for (final entry in entries) _buildRow(entry),
    ];
  }

  Widget _buildRow(ToolEntry entry) {
    final palette = CyberpunkColors.active;
    final selected = entry.id == _selectedId;
    return Semantics(
      button: true,
      selected: selected,
      label: entry.label,
      child: Tooltip(
        message: entry.description,
        child: InkWell(
          key: ValueKey('tool-row-${entry.id}'),
          onTap: () => _selectTool(entry.id),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 8),
            decoration: BoxDecoration(
              color: selected
                  ? palette.primary.withValues(alpha: 0.12)
                  : palette.background.withValues(alpha: 0.0),
              border: Border(
                left: BorderSide(
                  color: selected
                      ? palette.primary
                      : palette.border.withValues(alpha: 0.0),
                  width: 3,
                ),
              ),
            ),
            child: Row(
              children: [
                Icon(
                  entry.icon,
                  size: 16,
                  color: selected ? palette.primary : palette.textMuted,
                ),
                const SizedBox(width: 9),
                Expanded(
                  child: Text(
                    entry.label,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodyMedium.copyWith(
                      color: selected ? palette.primary : palette.textPrimary,
                      fontSize: 12,
                    ),
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildPane(BuildContext context) {
    final palette = CyberpunkColors.active;
    final entry = _selectedEntry;
    final title = entry?.label ?? _selectedId.toLowerCase();
    final description = entry?.description ?? 'not in the tools directory';
    final icon = entry?.icon ?? Icons.help_outline;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          padding: const EdgeInsets.fromLTRB(8, 10, 20, 10),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              IconButton(
                key: const ValueKey('tools-hub-back'),
                icon: const Icon(Icons.arrow_back, size: 18),
                color: palette.primary,
                tooltip: 'back (esc)',
                onPressed: _leaveHub,
              ),
              const SizedBox(width: 4),
              Icon(icon, size: 18, color: palette.primary),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      key: const ValueKey('tools-hub-title'),
                      style: CyberpunkTypography.headlineSmall.copyWith(
                        color: palette.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      description,
                      key: const ValueKey('tools-hub-description'),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 11.5,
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
                  style: TextButton.styleFrom(
                    foregroundColor: palette.textMuted,
                  ),
                  icon: const Icon(Icons.refresh, size: 16),
                  label: const Text('refresh'),
                ),
              ),
            ],
          ),
        ),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 16),
            child: Container(
              key: const ValueKey('tools-hub-card'),
              decoration: BoxDecoration(
                color: palette.surface,
                border: Border.all(color: palette.border),
                borderRadius: BorderRadius.circular(6),
              ),
              clipBehavior: Clip.antiAlias,
              child: ToolPanelEmbedded(
                embedded: true,
                child: KeyedSubtree(
                  key: ValueKey(
                    'tool-panel-${entry?.id ?? _selectedId}-$_refreshTick',
                  ),
                  child: toolPanelFor(entry?.id ?? _selectedId),
                ),
              ),
            ),
          ),
        ),
      ],
    );
  }
}
