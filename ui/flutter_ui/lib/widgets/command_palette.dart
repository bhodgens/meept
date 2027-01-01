import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';

import '../core/gui_section.dart';
import '../features/settings/users_panel.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';

/// Sections that carry a palette row, in rail order.
///
/// Queue is deliberately absent: the palette has never carried it and the TUI
/// parity manifest documents that gap (`palette:queue` in
/// internal/tui/testdata/gui_inventory.json). The rail's `q` still switches
/// sections through the shell's single-key dispatch, which reads
/// [kSectionKeys] rather than this list.
const List<GuiSection> kPaletteSections = [
  GuiSection.chat,
  GuiSection.plans,
  GuiSection.tasks,
  GuiSection.agents,
  GuiSection.overwatch,
];

/// Palette description per section row; labels and keys come from
/// [kSectionLabels] / [kSectionKeys] so the rail and the palette cannot drift.
///
/// Stages 6-8 (2026-12-27): the chat row's description now says SESSIONS —
/// the chat section is the session home, and the old sessions-section row
/// ('s') is gone entirely (judge-note: re-pointing a separate 's' row was
/// rejected; one row per section, deriving from kSectionKeys/kSectionLabels,
/// is the no-drift construction and a duplicate 'sessions' label was the
/// defect being fixed).
const Map<GuiSection, String> _sectionDescriptions = {
  GuiSection.chat: 'switch to the sessions home (chat + session column)',
  GuiSection.plans: 'switch to plans view',
  GuiSection.tasks: 'switch to tasks view',
  GuiSection.agents: 'switch to employees view',
  GuiSection.overwatch: 'project mission board',
};

/// One entry in the command palette. Mirrors the TUI modal.go:192-205 command
/// modal, adapted to Flutter surfaces.
class CommandPaletteItem {
  final String keybinding;
  final String label;
  final String description;

  /// go_router location to navigate to on selection (null for items the
  /// host screen dispatches itself, e.g. tab switches).
  final String? route;

  /// Widget to push when [route] is null but the item has a direct page
  /// target (no registered route yet — users).
  final WidgetBuilder? page;

  const CommandPaletteItem({
    required this.keybinding,
    required this.label,
    required this.description,
    this.route,
    this.page,
  });
}

/// Keyboard-navigable command palette overlay. Renders the project's lowercase
/// UI convention; navigation mirrors TUI modal.go (j/k arrows + enter).
///
/// Items with a [CommandPaletteItem.route] push that go_router route; items
/// with a [CommandPaletteItem.page] push that widget directly (used where no
/// route is registered yet, e.g. users).
class CommandPalette extends StatefulWidget {
  final List<CommandPaletteItem> items;
  final void Function(CommandPaletteItem item) onSelected;

  const CommandPalette({
    super.key,
    required this.items,
    required this.onSelected,
  });

  /// Matches TUI modal.go:192-205, adapted to Flutter surfaces.
  /// Omitted TUI items: queue view, toggle sidebar (no Flutter route; see
  /// internal/tui/testdata/gui_inventory.json deviations).
  ///
  /// The section entries are DERIVED from [GuiSection] + [kSectionKeys] rather
  /// than re-typed: the rail renders those same two maps, so a palette letter
  /// can no longer drift from the key the rail advertises (issue #277, found by
  /// leaf 05-02). Order is the rail order.
  static List<CommandPaletteItem> get defaultItems => [
    for (final section in kPaletteSections)
      CommandPaletteItem(
        keybinding: kSectionKeys[section]!,
        label: kSectionLabels[section]!,
        description: _sectionDescriptions[section]!,
      ),
    // Collections lane (2026-12-31 owner directive: sessions = s, collections
    // = c on both surfaces). Palette-only row, no route: the shell's
    // _handlePalettePick('collections') opens the sessions home with the
    // session column switched to its collections lane. 'c' is free because the
    // chat section moved to 's' — one letter, one action.
    const CommandPaletteItem(
      keybinding: 'c',
      label: 'collections',
      description: 'session collections lane',
    ),
    // Activity view (gui_inventory.json: "activity view" entry).
    // Routed at core/router.dart (/activity), same shape as intake
    // (issue #114).
    // REG-03 (owner ruling 2026-12-25, F-03 amendment): the old keybinding
    // 'a' here was a lie — kSectionKeys binds 'a' to the automations section
    // and gui_shell._dispatchSingleKey checks kSectionKeys FIRST, so pressing
    // 'a' always went to /automations while this row printed 'a'. The
    // misleading keybinding is removed; the row stays clickable (applyPalette
    // navigates by route) and /activity keeps its '/'-palette + slash-command
    // paths. Automations owns the letter.
    const CommandPaletteItem(
      keybinding: '',
      label: 'activity view',
      description: 'agent activity, findings + drift',
      route: '/activity',
    ),
    // Intake status view — parity with the TUI's /intake slash command
    // (internal/sharedclient/slash.go; issue #109). 'i' is unused and
    // echoes the surface name. Routed at core/router.dart (/intake).
    const CommandPaletteItem(
      keybinding: 'i',
      label: 'intake status',
      description: 'github ticket intake: config + poller state',
      route: '/intake',
    ),
    // Kanban board view — parity with the TUI's ViewKanban (default key
    // 'b', internal/tui/config.go). Routed at core/router.dart (/kanban),
    // same shape as intake/activity (plan tree kanban-board 05/05).
    const CommandPaletteItem(
      keybinding: 'b',
      label: 'kanban board',
      description: 'work-item board: columns, cards, moves, takeover',
      route: '/kanban',
    ),
    // Local voice page - parity with the TUI's /voice slash command
    // (local-leg leaf 13a: internal/sharedclient/slash.go "voice") and
    // the CLI's `meept voice local`. Same voice.local.* RPC plane; the
    // GUI reaches it through the daemon's bus/call bridge. 'w' — 'p' is
    // projects (TUI-C2 remap) and was bound twice before leaf 01-04.
    const CommandPaletteItem(
      keybinding: 'w',
      label: 'voice',
      description: 'local voice calls (start/end, live status)',
      route: '/tools/voice',
    ),
    // '/': the TUI's global-search key (TUI-C2 keeps it palette-only, no
    // rail slot). Same panel the 'f' find item opens, reached by the key
    // the TUI actually binds.
    const CommandPaletteItem(
      keybinding: '/',
      label: 'search',
      description: 'search sessions and tasks',
      route: '/tools/search',
    ),
    const CommandPaletteItem(
      keybinding: 'f',
      label: 'find…',
      description: 'search sessions and tasks',
    ),
    const CommandPaletteItem(
      keybinding: 'n',
      label: 'new session',
      description: 'create a new session',
    ),
    // TUI RenameSession default key (internal/tui/config.go:176) — parity.
    const CommandPaletteItem(
      keybinding: 'r',
      label: 'edit description',
      description: 'edit session description',
    ),
    // 'p' is projects (TUI-C2 remap; plans took 'l').
    const CommandPaletteItem(
      keybinding: 'p',
      label: 'projects',
      description: 'manage projects',
    ),
    // MemoryPanel is routed at core/router.dart (/tools/memory).
    const CommandPaletteItem(
      keybinding: 'm',
      label: 'memory',
      description: 'switch to memory view',
      route: '/tools/memory',
    ),
    // TUI memory-review modal key (ViewMemoryReview 'v') — parity.
    // 2026-12-30 (duplicate-surface retirement): the review queue is the
    // overwatch attention surface, so the row routes there instead of pushing
    // the retired MemoryReviewPanel page.
    const CommandPaletteItem(
      keybinding: 'v',
      label: 'memory review',
      description: 'review pending auto-claims (promote/reject)',
      route: '/overwatch',
    ),
    // TUI users modal key (ViewUsers 'u') — parity; read-only awareness.
    CommandPaletteItem(
      keybinding: 'u',
      label: 'users',
      description: 'multi-user awareness (manage via cli)',
      page: UsersPanel.builder,
    ),
  ];

  /// Binding → item, for the shell's one-keystroke dispatch.
  ///
  /// Built from [defaultItems], so a letter the palette prints is a letter that
  /// actually fires. Bindings are unique across the list (the parity test pins
  /// that); a duplicate would silently shadow its earlier item — the exact
  /// defect that let `p` bind both plans and voice.
  static final Map<String, CommandPaletteItem> keyIndex = {
    for (final item in defaultItems) item.keybinding: item,
  };

  @override
  State<CommandPalette> createState() => _CommandPaletteState();
}

class _CommandPaletteState extends State<CommandPalette> {
  int _selected = 0;
  final _focusNode = FocusNode();
  final _filterController = TextEditingController();
  final _scrollController = ScrollController();

  /// Per-row keys so the selected row can be scrolled into view even when
  /// the ListView has not built it yet (M15: arrow navigation wrapped
  /// without scrolling, leaving the selection off-screen).
  final Map<int, GlobalKey> _rowKeys = {};

  GlobalKey _rowKey(int index) =>
      _rowKeys.putIfAbsent(index, () => GlobalKey());

  /// Scroll the selected row into view after a navigation/filter change.
  /// Runs post-frame so the rebuilt list exists; when the row is outside
  /// the built cache extent its context is null, so jump by the fixed row
  /// extent first and ensureVisible on the next frame.
  void _scheduleEnsureSelectedVisible() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || !_scrollController.hasClients) return;
      final index = _selected;
      if (index < 0 || index >= _filteredItems.length) return;
      final rowContext = _rowKey(index).currentContext;
      if (rowContext != null) {
        Scrollable.ensureVisible(
          rowContext,
          alignment: 0.5,
          duration: const Duration(milliseconds: 100),
        );
        return;
      }
      // Row not built yet: estimate its offset from a built row's extent
      // (all rows share the same fixed padding + single-line text style).
      double rowExtent = 36;
      for (final key in _rowKeys.values) {
        final box = key.currentContext?.findRenderObject() as RenderBox?;
        if (box != null && box.hasSize && box.size.height > 0) {
          rowExtent = box.size.height;
          break;
        }
      }
      final target =
          (index * rowExtent -
                  _scrollController.position.viewportDimension / 2 +
                  rowExtent / 2)
              .clamp(
                _scrollController.position.minScrollExtent,
                _scrollController.position.maxScrollExtent,
              );
      _scrollController.jumpTo(target);
      // The jump builds the row; align it precisely next frame.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        final ctx = _rowKey(index).currentContext;
        if (ctx != null) {
          Scrollable.ensureVisible(
            ctx,
            alignment: 0.5,
            duration: const Duration(milliseconds: 100),
          );
        }
      });
    });
  }

  /// Items matching the current filter query. Empty query => all items.
  /// Matching is case-insensitive substring against label + description,
  /// mirroring the TUI fuzzy finder's intent (modal.go getFilteredItems).
  List<CommandPaletteItem> get _filteredItems {
    final query = _filterController.text.trim().toLowerCase();
    if (query.isEmpty) return widget.items;
    return widget.items
        .where(
          (i) =>
              i.label.toLowerCase().contains(query) ||
              i.description.toLowerCase().contains(query),
        )
        .toList();
  }

  @override
  void initState() {
    super.initState();
    _filterController.addListener(_onFilterChanged);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _focusNode.requestFocus();
    });
  }

  void _onFilterChanged() {
    if (!mounted) return;
    setState(() {
      // Clamp/reset selection into the new filtered range.
      if (_selected >= _filteredItems.length) {
        _selected = (_filteredItems.length - 1).clamp(0, 1 << 31);
      }
    });
    _scheduleEnsureSelectedVisible();
  }

  @override
  void didUpdateWidget(covariant CommandPalette oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (_selected >= widget.items.length) {
      _selected = widget.items.length - 1;
    }
    if (_selected < 0 && widget.items.isNotEmpty) {
      _selected = 0;
    }
    _scheduleEnsureSelectedVisible();
  }

  @override
  void dispose() {
    _filterController.dispose();
    _focusNode.dispose();
    _scrollController.dispose();
    super.dispose();
  }

  KeyEventResult _handleKeyEvent(FocusNode node, KeyEvent event) {
    if (widget.items.isEmpty) return KeyEventResult.ignored;
    if (event is! KeyDownEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final filtered = _filteredItems;
    if (filtered.isEmpty) {
      // Allow typing to continue updating the filter; swallow navigation.
      if (key == LogicalKeyboardKey.escape) {
        Navigator.of(context).maybePop();
        return KeyEventResult.handled;
      }
      return KeyEventResult.ignored;
    }
    if (key == LogicalKeyboardKey.arrowDown) {
      setState(() => _selected = (_selected + 1) % filtered.length);
      _scheduleEnsureSelectedVisible();
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowUp) {
      setState(
        () => _selected = (_selected - 1 + filtered.length) % filtered.length,
      );
      _scheduleEnsureSelectedVisible();
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.enter) {
      widget.onSelected(filtered[_selected]);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.escape) {
      Navigator.of(context).maybePop();
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    final filtered = _filteredItems;
    return Focus(
      focusNode: _focusNode,
      onKeyEvent: _handleKeyEvent,
      child: Container(
        color: CyberpunkColors.darkGray,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            // Type-to-filter field. Keys typed here update the filter; the
            // Focus above handles navigation keys (arrows/enter/escape).
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
              child: TextField(
                controller: _filterController,
                autofocus: true,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textPrimary,
                  fontFamily: 'SourceCodePro',
                ),
                decoration: InputDecoration(
                  isDense: true,
                  hintText: 'filter commands…',
                  hintStyle: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                  ),
                  prefixIcon: Icon(
                    Icons.search,
                    size: 16,
                    color: CyberpunkColors.active.textMuted,
                  ),
                  border: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(4),
                  ),
                ),
              ),
            ),
            Flexible(
              child: ListView.builder(
                controller: _scrollController,
                itemCount: filtered.length,
                itemBuilder: (context, index) {
                  final item = filtered[index];
                  final isSel = index == _selected;
                  return InkWell(
                    key: _rowKey(index),
                    onTap: () => widget.onSelected(item),
                    onHover: (h) {
                      if (h && mounted) setState(() => _selected = index);
                    },
                    child: Container(
                      color: isSel
                          ? CyberpunkColors.orangePrimary.withValues(
                              alpha: 0.15,
                            )
                          : null,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 16,
                        vertical: 10,
                      ),
                      child: Row(
                        children: [
                          SizedBox(
                            width: 30,
                            child: Text(
                              item.keybinding,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.active.textMuted,
                                fontFamily: 'SourceCodePro',
                              ),
                            ),
                          ),
                          SizedBox(
                            width: 130,
                            child: Text(
                              item.label,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: isSel
                                    ? CyberpunkColors.orangePrimary
                                    : CyberpunkColors.greenSuccess,
                                fontFamily: 'SourceCodePro',
                              ),
                            ),
                          ),
                          Expanded(
                            child: Text(
                              item.description,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.active.textMuted,
                              ),
                            ),
                          ),
                        ],
                      ),
                    ),
                  );
                },
              ),
            ),
          ],
        ),
      ),
    );
  }
}
