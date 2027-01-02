import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../models/api_models.dart' show SearchScope;
import '../../providers/tool_exit_guard.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/tool_panel_shell.dart';
import '../calendar/calendar_panel.dart';
import '../home/surface_kit.dart';
import '../home/tools_dropdown.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import '../kanban/kanban_tab.dart';
import '../memory/memory_panel.dart';
import '../metrics/metrics_panel.dart';
import '../prompts/prompt_panel.dart';
import '../reflection/reflection_panel.dart';
import '../search/search_panel.dart';
import '../settings/users_panel.dart';
import '../skills/skill_panel.dart';
import '../voice/voice_page.dart';
import 'tools_availability.dart';

/// The existing panel widget for [toolId].
///
/// Mirrors the route builders in `core/router.dart` so the tools hub mounts
/// exactly the panel a direct `/tools/<name>` route would render.
///
/// 2026-12-30: `branches`, `changes` and `memory-review` are deliberately
/// absent. Their panels duplicated the sessions drawer's branches tab, the
/// drawer's changes review body and the overwatch attention queue, so the
/// directory no longer mounts them; the legacy `/tools/*` routes redirect to
/// those surfaces (core/router.dart). The panel files and their own tests
/// stay in the tree.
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
      // Embedded mode: the hub owns the topbar and panel header; the nested
      // `RAIL › KANBAN` topbar + filter strip stay out of the panel host.
      return const KanbanTab(embedded: true);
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

/// The tone a tool's availability paints with. State is always carried by the
/// WORD beside the dot too (design principle 4), so `unknown` may share the
/// muted tone with `off` without either being ambiguous.
SurfaceTone surfaceToneForAvailability(ToolAvailability availability) {
  switch (availability) {
    case ToolAvailability.ready:
      return SurfaceTone.ok;
    case ToolAvailability.needsConfig:
      return SurfaceTone.warn;
    case ToolAvailability.off:
      return SurfaceTone.neutral;
    case ToolAvailability.unknown:
      // Muted, not green and not warning-red: nobody checked, so the surface
      // must not claim health OR a config problem.
      return SurfaceTone.neutral;
  }
}

/// C2 collapse breakpoint: below this hub body width the 3-pane split is
/// replaced by a top category strip + full-width tool list, and selecting a
/// tool pushes the panel page. Desktop widths keep the 3-pane layout.
const double _toolsCollapseWidth = 760;

/// Three-column tools surface: category nav, tool rows, persistent panel host.
///
/// Structure (mockup `.scratch/sketches/queue-automations-tools/03-tools`, on
/// the shared surface kit):
///
///   1. [SurfaceTopbar] — `RAIL › TOOLS`, title `tools`, the honest
///      ready / needs config / off counts.
///   2. [SurfaceFilterStrip] — one search over tool NAME and PURPOSE.
///   3. left: the category nav (all + the five [ToolEntry.category] values)
///      with per-category counts, active state on the accent rule.
///   4. middle: tool rows — availability dot, name, one-line purpose, the
///      state word.
///   5. right: the panel host, so selecting a tool swaps the panel WITHOUT
///      replacing the list (master/detail, like tasks and plans).
///
/// Availability is derived in [tools_availability.dart] from the daemon's
/// `/api/v1/capabilities` answer (with the older-daemon local probes kept as
/// a fallback); a tool the daemon reports no probe for reads `unknown` with the
/// daemon's `unknown: no capability probe` reason.
class ToolsHub extends ConsumerStatefulWidget {
  /// Tool shown when the hub opens; defaults to the first directory entry.
  final String? initialToolId;

  const ToolsHub({super.key, this.initialToolId});

  @override
  ConsumerState<ToolsHub> createState() => _ToolsHubState();
}

class _ToolsHubState extends ConsumerState<ToolsHub> {
  late String _selectedId = widget.initialToolId ?? kToolEntries.first.id;

  /// Active category nav id (`all` or a [ToolEntry.category]).
  String _category = 'all';

  /// The strip-owned search controller, so `clear filters` empties the field
  /// AND the query the rows read.
  final TextEditingController _search = TextEditingController();
  String _query = '';

  int _refreshTick = 0;

  /// C2: below [_toolsCollapseWidth] the hub collapses to list-first — the
  /// 3-pane split (category nav | list | panel host) cannot fit, so selecting
  /// a row pushes the panel page (with an `ios-panel-back` affordance) and
  /// back returns to the full-width list.
  bool _detailOpen = false;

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
      if (!mounted) return;
      _hubFocusNode.requestFocus();
      // Availability is the daemon's answer (GET /api/v1/capabilities, with
      // the pre-endpoint local probes kept only as an older-daemon fallback);
      // ask once the first frame is on screen.
      ref.read(toolsAvailabilityProvider.notifier).probe();
    });
  }

  @override
  void dispose() {
    _hubFocusNode.dispose();
    _search.dispose();
    super.dispose();
  }

  ToolEntry? get _selectedEntry => toolEntryFor(_selectedId);

  /// Search matches the tool's NAME and its PURPOSE (and its id, which is the
  /// name in slug form) — never the category, which has its own nav.
  bool _matchesQuery(ToolEntry entry) {
    final q = _query.trim().toLowerCase();
    if (q.isEmpty) return true;
    return entry.label.toLowerCase().contains(q) ||
        entry.id.toLowerCase().contains(q) ||
        entry.description.toLowerCase().contains(q);
  }

  List<ToolEntry> get _visibleTools => [
    for (final entry in kToolEntries)
      if ((_category == 'all' || entry.category == _category) &&
          _matchesQuery(entry))
        entry,
  ];

  Future<void> _selectTool(String id, {bool openDetail = false}) async {
    if (id == _selectedId) {
      if (openDetail && mounted) {
        setState(() => _detailOpen = true);
      }
      return;
    }
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    setState(() {
      _selectedId = id;
      _refreshTick++;
      if (openDetail) _detailOpen = true;
    });
  }

  Future<void> _leaveHub() async {
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    context.go(toolReturnLocation(ref));
  }

  void _refresh() {
    setState(() => _refreshTick++);
    ref.read(toolsAvailabilityProvider.notifier).probe();
  }

  /// The empty state's escape hatch: reset the CATEGORY and the SEARCH, so the
  /// escape actually brings rows back.
  void _clearFilters() {
    _search.clear();
    setState(() {
      _category = 'all';
      _query = '';
    });
  }

  @override
  Widget build(BuildContext context) {
    final availability = ref.watch(toolsAvailabilityProvider);
    final tools = _visibleTools;
    return Focus(
      focusNode: _hubFocusNode,
      autofocus: true,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape) {
          // Typing in the search field (or an embedded panel field) owns
          // Escape: blur the field instead of leaving the hub and discarding
          // the filter state.
          final primary = FocusManager.instance.primaryFocus;
          final focusContext = primary?.context;
          // R2-16: the primary focus sits on the Focus widget inside a real
          // EditableText, never on the EditableText itself, so only the
          // ancestor check is reachable.
          final inTextInput =
              focusContext != null &&
              focusContext.findAncestorWidgetOfExactType<EditableText>() !=
                  null;
          if (inTextInput) {
            FocusScope.of(context).unfocus();
            return KeyEventResult.handled;
          }
          _leaveHub();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _buildTopbar(availability),
          SurfaceFilterStrip(
            chips: const <SurfaceFilterChip>[],
            active: '',
            onPick: (_) {},
            searchHint: 'search tools by name or purpose…',
            searchController: _search,
            onSearch: (value) => setState(() => _query = value),
            trailing: [
              IconButton(
                key: const ValueKey('tools-hub-refresh'),
                tooltip: 'reload this tool from the daemon',
                icon: const Icon(Icons.refresh, size: 16),
                padding: EdgeInsets.zero,
                constraints: BoxConstraints(
                  minWidth: isIosPlatform ? kIosTouchTarget : 28,
                  minHeight: isIosPlatform ? kIosTouchTarget : 28,
                ),
                color: CyberpunkColors.active.textMuted,
                onPressed: _refresh,
              ),
            ],
          ),
          Expanded(
            child: LayoutBuilder(
              builder: (context, constraints) {
                // C2: below 760pt the 3-pane Row overflows; collapse to a top
                // category strip + full-width list, with the panel pushed as
                // a detail page on selection.
                if (constraints.maxWidth < _toolsCollapseWidth) {
                  return Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      _buildCategoryStrip(),
                      Expanded(
                        child: _detailOpen
                            ? _buildNarrowDetail(availability)
                            : _buildToolList(tools, availability, narrow: true),
                      ),
                    ],
                  );
                }
                final narrow = constraints.maxWidth < 900;
                final navWidth = narrow ? 148.0 : 172.0;
                return Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    SizedBox(width: navWidth, child: _buildCategoryNav()),
                    Expanded(
                      flex: 100,
                      child: _buildToolList(tools, availability),
                    ),
                    Expanded(flex: 115, child: _buildPanelHost(availability)),
                  ],
                );
              },
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildTopbar(ToolsAvailabilityState availability) {
    return SurfaceTopbar(
      eyebrow: 'tools',
      title: 'tools',
      pills: [
        SurfacePill(
          'ready',
          '${availability.count(ToolAvailability.ready)}',
          tone: SurfaceTone.ok,
        ),
        SurfacePill(
          'needs config',
          '${availability.count(ToolAvailability.needsConfig)}',
          tone: SurfaceTone.warn,
        ),
        SurfacePill('off', '${availability.count(ToolAvailability.off)}'),
        // `unknown` is shown, not hidden: a tool nobody could check is one
        // the operator must not read as ready.
        SurfacePill(
          'unknown',
          '${availability.count(ToolAvailability.unknown)}',
        ),
        // The capabilities endpoint failed: the rows above are last-known (or
        // unknown), so say so rather than implying they are current.
        if (availability.failure != null)
          const SurfacePill('stale', 'endpoint failed', tone: SurfaceTone.warn),
      ],
    );
  }

  Widget _buildCategoryNav() {
    final palette = CyberpunkColors.active;
    return DecoratedBox(
      key: const ValueKey('tools-category-nav'),
      decoration: BoxDecoration(
        border: Border(right: BorderSide(color: palette.border)),
      ),
      child: SingleChildScrollView(
        padding: const EdgeInsets.symmetric(vertical: 6),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final category in kToolCategoryOrder)
              _categoryItem(category, palette),
          ],
        ),
      ),
    );
  }

  /// C2 narrow: the category nav becomes a horizontally scrolling top strip.
  Widget _buildCategoryStrip() {
    final palette = CyberpunkColors.active;
    return DecoratedBox(
      key: const ValueKey('tools-category-nav'),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: SingleChildScrollView(
        scrollDirection: Axis.horizontal,
        padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
        child: Row(
          children: [
            for (final category in kToolCategoryOrder)
              _categoryItem(category, palette, strip: true),
          ],
        ),
      ),
    );
  }

  Widget _categoryItem(
    String category,
    AppPalette palette, {
    bool strip = false,
  }) {
    final active = category == _category;
    final count = category == 'all'
        ? kToolEntries.length
        : kToolEntries.where((entry) => entry.category == category).length;
    final touch = strip && isIosPlatform;
    final label = Text(
      category,
      key: ValueKey('tools-category-label-$category'),
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: active ? palette.textPrimary : palette.textMuted,
      ),
    );
    final countText = Text(
      '$count',
      key: ValueKey('tools-category-count-$category'),
      style: CyberpunkTypography.bodySmall.copyWith(
        fontSize: 11,
        color: palette.textMuted,
      ),
    );
    return Semantics(
      button: true,
      selected: active,
      label: 'category $category',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          key: ValueKey('tools-category-$category'),
          onTap: () => setState(() => _category = category),
          child: ConstrainedBox(
            constraints: strip
                ? BoxConstraints(
                    minHeight: touch ? kIosTouchTarget : 32,
                    minWidth: touch ? kIosTouchTarget : 0,
                  )
                : const BoxConstraints(),
            child: Container(
              padding: strip
                  ? const EdgeInsets.symmetric(horizontal: 10, vertical: 6)
                  : const EdgeInsets.fromLTRB(14, 6, 10, 6),
              decoration: BoxDecoration(
                color: active
                    ? palette.accent.withValues(alpha: 0.10)
                    : CyberpunkColors.blackTransparent(0.0),
                border: strip
                    ? Border(
                        bottom: BorderSide(
                          color: active
                              ? palette.accent
                              : CyberpunkColors.blackTransparent(0.0),
                          width: 2,
                        ),
                      )
                    : Border(
                        left: BorderSide(
                          color: active
                              ? palette.accent
                              : CyberpunkColors.blackTransparent(0.0),
                          width: 2,
                        ),
                      ),
              ),
              child: strip
                  ? Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [label, const SizedBox(width: 6), countText],
                    )
                  : Row(
                      children: [
                        Expanded(child: label),
                        countText,
                      ],
                    ),
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildToolList(
    List<ToolEntry> tools,
    ToolsAvailabilityState availability, {
    bool narrow = false,
  }) {
    final palette = CyberpunkColors.active;
    final filtered = _category != 'all' || _query.trim().isNotEmpty;
    return DecoratedBox(
      decoration: BoxDecoration(
        border: narrow
            ? null
            : Border(right: BorderSide(color: palette.border)),
      ),
      child: tools.isEmpty
          ? Padding(
              padding: const EdgeInsets.fromLTRB(14, 24, 14, 0),
              child: Align(
                alignment: Alignment.topLeft,
                child: SurfaceEmptyState(
                  message: 'no tools match this filter',
                  escapeLabel: filtered ? 'clear filters' : null,
                  onEscape: filtered ? _clearFilters : null,
                ),
              ),
            )
          // A Column inside a scroll view (not a lazy builder): the whole
          // directory is 10 rows, and every row must exist in the tree even
          // when the viewport is short — finders, keyboard order and the
          // "list stays mounted" contract all depend on it.
          : SingleChildScrollView(
              key: const ValueKey('tools-rows'),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final entry in tools)
                    _toolRow(entry, availability, narrow: narrow),
                ],
              ),
            ),
    );
  }

  Widget _toolRow(
    ToolEntry entry,
    ToolsAvailabilityState availability, {
    bool narrow = false,
  }) {
    final palette = CyberpunkColors.active;
    final state = availability.forTool(entry.id);
    final tone = surfaceToneForAvailability(state);
    final selected = entry.id == _selectedId;
    return Semantics(
      button: true,
      selected: selected,
      label: entry.label,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          key: ValueKey('tool-row-${entry.id}'),
          onTap: () => _selectTool(entry.id, openDetail: narrow),
          child: ConstrainedBox(
            constraints: BoxConstraints(
              minHeight: isIosPlatform ? kIosTouchTarget : 0,
            ),
            child: Container(
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
              decoration: BoxDecoration(
                color: selected ? palette.accent.withValues(alpha: 0.12) : null,
                border: Border(
                  left: BorderSide(
                    color: selected
                        ? palette.accent
                        : CyberpunkColors.blackTransparent(0.0),
                    width: 2,
                  ),
                  bottom: BorderSide(
                    color: palette.border.withValues(alpha: 0.5),
                  ),
                ),
              ),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.only(top: 5),
                    child: SurfaceStateDot(
                      key: ValueKey('tool-row-dot-${entry.id}'),
                      tone: tone,
                    ),
                  ),
                  const SizedBox(width: 10),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          entry.label,
                          key: ValueKey('tool-row-name-${entry.id}'),
                          maxLines: narrow ? 2 : 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodyMedium.copyWith(
                            fontSize: 12,
                            color: palette.textPrimary,
                          ),
                        ),
                        const SizedBox(height: 2),
                        Text(
                          entry.description,
                          key: ValueKey('tool-row-purpose-${entry.id}'),
                          maxLines: narrow ? 2 : 1,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            fontSize: 11,
                            color: palette.textMuted,
                          ),
                        ),
                      ],
                    ),
                  ),
                  const SizedBox(width: 8),
                  // The state WORD, never a colour-only dot (principle 4).
                  // Bounded so a long state word ellipsizes instead of
                  // overflowing the row at narrow widths.
                  ConstrainedBox(
                    constraints: BoxConstraints(maxWidth: narrow ? 84 : 96),
                    child: Text(
                      state.label,
                      key: ValueKey('tool-row-state-${entry.id}'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.right,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        fontSize: 10,
                        color: tone == SurfaceTone.neutral
                            ? palette.textMuted
                            : tone.color,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  /// C2 narrow detail: the selected tool's panel pushed full-width with an
  /// `ios-panel-back` (>=44pt) affordance returning to the tool list.
  Widget _buildNarrowDetail(ToolsAvailabilityState availability) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          key: const ValueKey('tools-hub-detail-bar'),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: Row(
            children: [
              SizedBox(
                width: isIosPlatform ? kIosTouchTarget : 40,
                height: isIosPlatform ? kIosTouchTarget : 40,
                child: IconButton(
                  key: const ValueKey('ios-panel-back'),
                  tooltip: 'back to tools',
                  padding: EdgeInsets.zero,
                  icon: Icon(Icons.arrow_back, size: 18, color: palette.accent),
                  onPressed: () => setState(() => _detailOpen = false),
                ),
              ),
              Expanded(
                child: Text(
                  'tools',
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                    letterSpacing: 0.8,
                  ),
                ),
              ),
            ],
          ),
        ),
        Expanded(child: _buildPanelHost(availability, showBack: false)),
      ],
    );
  }

  Widget _buildPanelHost(
    ToolsAvailabilityState availability, {
    bool showBack = true,
  }) {
    final palette = CyberpunkColors.active;
    final entry = _selectedEntry;
    final id = entry?.id ?? _selectedId;
    final title = entry?.label ?? id.toLowerCase();
    final description = entry?.description ?? 'not in the tools directory';
    final icon = entry?.icon ?? Icons.help_outline;
    final state = availability.forTool(id);
    final tone = surfaceToneForAvailability(state);
    final note = availability.noteFor(id);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          key: const ValueKey('tools-hub-header'),
          padding: const EdgeInsets.fromLTRB(8, 8, 14, 8),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              if (showBack) ...[
                IconButton(
                  key: const ValueKey('tools-hub-back'),
                  icon: const Icon(Icons.arrow_back, size: 18),
                  color: palette.accent,
                  tooltip: 'back (esc)',
                  onPressed: _leaveHub,
                ),
                const SizedBox(width: 2),
              ],
              Icon(icon, size: 16, color: palette.textMuted),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      key: const ValueKey('tools-hub-title'),
                      style: CyberpunkTypography.bodyMedium.copyWith(
                        fontSize: 14,
                        color: palette.textPrimary,
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      description,
                      key: const ValueKey('tools-hub-description'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 11,
                      ),
                    ),
                    // The reason a tool is not ready, in the daemon's own
                    // words — the row's word alone would not say WHY.
                    if (note != null)
                      Padding(
                        padding: const EdgeInsets.only(top: 3),
                        child: Text(
                          note,
                          key: const ValueKey('tools-hub-state-note'),
                          maxLines: 2,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            fontSize: 10,
                            color: tone.color,
                          ),
                        ),
                      ),
                  ],
                ),
              ),
              const SizedBox(width: 8),
              Text(
                state.label,
                key: const ValueKey('tools-hub-state'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 10,
                  color: tone == SurfaceTone.neutral
                      ? palette.textMuted
                      : tone.color,
                ),
              ),
            ],
          ),
        ),
        Expanded(
          child: Padding(
            padding: const EdgeInsets.fromLTRB(12, 10, 12, 12),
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
                  key: ValueKey('tool-panel-$id-$_refreshTick'),
                  child: toolPanelFor(id),
                ),
              ),
            ),
          ),
        ),
      ],
    );
  }
}
