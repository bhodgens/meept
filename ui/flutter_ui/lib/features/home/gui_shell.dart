import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/gui_section.dart';
import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'tools_dropdown.dart' show HamburgerMenu, openToolFromMenu;
import 'widgets/gui_footer.dart';
import 'widgets/gui_rail.dart';
import 'widgets/gui_topbar.dart';

/// The section model lives in `core/` because branch leaf 02 and the router
/// need it without dragging the shell in, but a shell consumer should never
/// need a second import to route a section — so it is re-exported here too.
export '../../core/gui_section.dart';

/// GUI-C2: context column width (min 240 / max 380 in the resize contract that
/// lands with the column itself).
const double kContextColumnWidth = 288;

/// GUI-C2: context drawer width; 0 when closed.
const double kContextDrawerWidth = 340;

/// R10: below this window height the rail collapses to its compact density.
const double kGuiCompactHeight = 720;

/// Width below which the rail, column and drawer no longer fit alongside a
/// usable chat column (rail + column + drawer + 720px of centre).
const double kCompetingPanelsWidth = 1200;

/// Single application shell: `rail | context column | centre pane | drawer`.
///
/// The shell owns the chrome and the two panel booleans; each section supplies
/// its body through the route table (branch leaf 02). Until that mapping lands
/// the body slot renders the section name, which keeps the grid testable
/// without inventing per-section wiring here.
class GuiShell extends ConsumerStatefulWidget {
  const GuiShell({
    super.key,
    required this.section,
    this.body,
    this.column,
    this.drawer,
    this.onSearch,
    this.onFind,
    this.onConnectionTap,
  });

  /// Section this shell instance is showing.
  final GuiSection section;

  /// Centre-pane body. Null renders the section-name stand-in.
  final Widget? body;

  /// Context column content (session list). Null reserves the width with an
  /// empty chrome pane so the grid already matches GUI-C2.
  final Widget? column;

  /// Context drawer content (plan / tools / changes). Null reserves the width.
  final Widget? drawer;

  final VoidCallback? onSearch;
  final VoidCallback? onFind;
  final VoidCallback? onConnectionTap;

  @override
  ConsumerState<GuiShell> createState() => _GuiShellState();
}

class _GuiShellState extends ConsumerState<GuiShell> {
  bool _drawerOpen = true;
  bool _columnOpen = true;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    // Read once: the top bar and footer describe the same session, and one
    // watch keeps them from disagreeing mid-rebuild.
    final session = ref.watch(activeSessionProvider);
    // R10: short windows collapse the rail rather than scrolling it.
    final compact = MediaQuery.sizeOf(context).height < kGuiCompactHeight;

    return Material(
      color: palette.background,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          GuiRail(
            section: widget.section,
            compact: compact,
            onSection: _selectSection,
            onTools: _openToolsMenu,
            onSettings: _openSettings,
          ),
          if (_columnOpen)
            SizedBox(
              width: kContextColumnWidth,
              child:
                  widget.column ??
                  _ChromePane(
                    edge: BorderSide(color: palette.border),
                    child: const SizedBox.expand(),
                  ),
            ),
          Expanded(
            child: KeyedSubtree(
              key: const ValueKey('gui-centre-pane'),
              child: Column(
                children: [
                  GuiTopBar(
                    section: widget.section,
                    session: session,
                    drawerOpen: _drawerOpen,
                    onToggleDrawer: _toggleDrawer,
                    onSearch: widget.onSearch,
                    onFind: widget.onFind,
                    onConnectionTap: widget.onConnectionTap,
                  ),
                  Expanded(child: widget.body ?? _sectionStandIn()),
                  GuiFooter(section: widget.section, session: session),
                ],
              ),
            ),
          ),
          if (_drawerOpen)
            SizedBox(
              width: kContextDrawerWidth,
              child:
                  widget.drawer ??
                  _ChromePane(
                    edge: BorderSide(color: palette.border),
                    child: const SizedBox.expand(),
                  ),
            ),
        ],
      ),
    );
  }

  /// Exhaustive switch: adding a section to [GuiSection] must fail to compile
  /// here rather than fall through to a `default:` body.
  Widget _sectionStandIn() {
    final label = switch (widget.section) {
      GuiSection.chat => kSectionLabels[GuiSection.chat]!,
      GuiSection.sessions => kSectionLabels[GuiSection.sessions]!,
      GuiSection.plans => kSectionLabels[GuiSection.plans]!,
      GuiSection.tasks => kSectionLabels[GuiSection.tasks]!,
      GuiSection.agents => kSectionLabels[GuiSection.agents]!,
      GuiSection.overwatch => kSectionLabels[GuiSection.overwatch]!,
      GuiSection.queue => kSectionLabels[GuiSection.queue]!,
    };
    return Center(
      key: const ValueKey('gui-section-body'),
      child: Text(
        label,
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.active.textMuted,
        ),
      ),
    );
  }

  void _selectSection(GuiSection section) {
    context.go(kSectionRoutes[section]!);
  }

  void _openSettings() {
    context.go('/settings');
  }

  void _toggleDrawer() {
    setState(() {
      _drawerOpen = !_drawerOpen;
      // Under this width the two side panels compete for the same space;
      // opening one yields the other instead of squeezing the centre pane
      // below the conversation-column contract. Wide windows keep both, which
      // is the default layout at 1440 and above.
      if (MediaQuery.sizeOf(context).width < kCompetingPanelsWidth) {
        _columnOpen = !_drawerOpen;
      }
    });
  }

  /// Rail tools entry: opening a tool is a chat-pane action, so the rail asks
  /// for `chat` first and then opens the same menu the hamburger does.
  Future<void> _openToolsMenu() async {
    _selectSection(GuiSection.chat);
    final palette = CyberpunkColors.active;
    final names = [
      ...HamburgerMenu.knownToolNames,
      ...HamburgerMenu.routeOnlyToolNames,
    ];
    final picked = await showMenu<String>(
      context: context,
      color: palette.surface,
      position: RelativeRect.fromLTRB(
        kRailWidthExpanded,
        MediaQuery.sizeOf(context).height - kFooterHeight - 320,
        kRailWidthExpanded,
        kFooterHeight,
      ),
      items: [
        for (final name in names)
          PopupMenuItem<String>(
            value: name,
            height: 32,
            child: Text(
              name,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 12,
              ),
            ),
          ),
      ],
    );
    if (picked == null || !mounted) return;
    // The shipped resolver owns the exit guard + route lookup, so the rail
    // cannot drift from the menu's behaviour.
    await openToolFromMenu(context, ref, picked);
  }
}

/// Empty chrome pane used while a panel component is not wired yet.
///
/// It carries the border and the surface fill the real panel will have, so the
/// grid is already correct and there is no stand-in copy on screen.
class _ChromePane extends StatelessWidget {
  const _ChromePane({required this.edge, required this.child});

  final BorderSide edge;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    return DecoratedBox(
      decoration: BoxDecoration(
        color: CyberpunkColors.active.surface,
        border: Border(right: edge),
      ),
      child: child,
    );
  }
}
