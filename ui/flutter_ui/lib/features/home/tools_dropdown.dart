import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import '../../providers/tool_exit_guard.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';

/// Full-screen route for every tool that the hamburger menu can open.
///
/// The menu, [HomeScreen] and [SidebarHomeScreen] all resolve a tool
/// name through [toolRouteFor]. Routing every menu pick is what makes
/// the shared tool-panel back control (and esc) always return to chat:
/// the panel replaces `/`, so `exitToolPanel` can go straight back.
const Map<String, String> toolRoutePaths = {
  'search': '/tools/search',
  'branches': '/tools/branches',
  'skills': '/tools/skills',
  'memory': '/tools/memory',
  'reflection': '/tools/reflection',
  'changes': '/tools/changes',
  'prompts': '/tools/prompts',
  'settings': '/settings',
  'calendar': '/tools/calendar',
  'metrics': '/tools/metrics',
  'voice': '/tools/voice',
  // Kanban is a distinct /kanban route, not a /tools/* panel. It is offered
  // by the menu through _routeOnlyTools and routed by openToolFromMenu.
  'kanban': '/kanban',
};

/// Route path for [toolName], or null when the tool has no route and
/// must fall back to the embedded chat-tab tool slot.
String? toolRouteFor(String toolName) => toolRoutePaths[toolName];

/// What a hamburger-menu pick did.
enum ToolMenuOutcome {
  /// The tool opened as its full-screen route.
  routed,

  /// The open panel's exit guard refused the pick, so nothing at all was
  /// replaced: the panel and its unsaved state are still there.
  refused,

  /// The tool has no route; the caller falls back to the embedded chat-tab
  /// tool slot.
  noRoute,
}

/// Open [toolName] as a full-screen route.
///
/// Returns [ToolMenuOutcome.noRoute] when the tool has no route, so the caller
/// can fall back to the embedded chat-tab tool slot. Both home layouts (the
/// top-tabs [HomeScreen] and [SidebarHomeScreen]) route their menu picks
/// through this one helper, which is what keeps the exit behaviour identical.
///
/// The guard of the panel that is currently open is asked first: a menu pick
/// replaces a tool panel exactly like the shared back control does, so a pick
/// that would drop unsaved edits has to warn first. Asking before the route
/// lookup also covers [ToolMenuOutcome.noRoute], where the caller would
/// otherwise swap the embedded panel and lose the edits anyway.
Future<ToolMenuOutcome> openToolFromMenu(
  BuildContext context,
  WidgetRef ref,
  String toolName,
) async {
  if (!await ref.read(toolExitGuardProvider).requestExit()) {
    return ToolMenuOutcome.refused;
  }
  if (!context.mounted) return ToolMenuOutcome.refused;
  final path = toolRouteFor(toolName);
  if (path == null) return ToolMenuOutcome.noRoute;
  context.go(path);
  return ToolMenuOutcome.routed;
}

/// Hamburger menu button for the top-left toolbar.
/// Shows known tools only (no skills section at bottom).
/// Uses custom menu overlay for instant animation (no fade/slide).
class HamburgerMenu extends StatefulWidget {
  final ValueChanged<String>? onToolSelected;

  const HamburgerMenu({super.key, this.onToolSelected});

  // Hardcoded tool panels that have implementations
  static const _knownTools = {
    'memory': Icons.memory,
    'changes': Icons.compare_arrows,
    'calendar': Icons.calendar_today,
    'metrics': Icons.insights,
    'prompts': Icons.edit_note,
    'voice': Icons.graphic_eq,
    'settings': Icons.settings,
  };

  /// Tool names offered by the menu, in display order.
  ///
  /// Pins exactly the tool panels that render the shared back control. Entries
  /// that are full-screen routes (rather than tool panels) belong in
  /// [_routeOnlyTools] so this contract stays unchanged.
  static List<String> get knownToolNames => _knownTools.keys.toList();

  /// Menu entries that are distinct routes, not /tools/* panels.
  ///
  /// Kanban is a standalone /kanban board (TUI parity: key `b`) and does not
  /// render the shared tool-panel chrome, so it must not be counted as a
  /// known tool. It still opens through the same [onToolSelected] callback
  /// and [openToolFromMenu] resolver as every other entry.
  static const _routeOnlyTools = {'kanban': Icons.view_kanban};

  /// Route-only menu entry names, in display order (for tests and callers).
  static List<String> get routeOnlyToolNames => _routeOnlyTools.keys.toList();

  @override
  State<HamburgerMenu> createState() => _HamburgerMenuState();
}

class _HamburgerMenuState extends State<HamburgerMenu> {
  OverlayEntry? _overlayEntry;
  bool _isOpen = false;

  @override
  Widget build(BuildContext context) {
    // AX-2 (qa-theme-ux-findings.md): the trigger must be a real button —
    // Semantics for the screen reader ('tools menu'), InkWell for the focus
    // ring and Enter/Space activation. Visuals are unchanged: same padding,
    // border, and icon inside the ink response.
    return Semantics(
      button: true,
      label: 'tools menu',
      child: InkWell(
        onTap: _toggleMenu,
        child: Container(
          padding: const EdgeInsets.all(8),
          decoration: BoxDecoration(
            color: CyberpunkColors.blackTransparent(0.3),
            border: Border.all(color: CyberpunkColors.midGray, width: 1),
            borderRadius: BorderRadius.circular(4),
          ),
          child: Icon(
            Icons.menu,
            size: 20,
            color: CyberpunkColors.orangePrimary,
          ),
        ),
      ),
    );
  }

  @override
  void dispose() {
    _overlayEntry?.remove();
    super.dispose();
  }

  void _toggleMenu() {
    if (_isOpen) {
      _closeMenu();
    } else {
      _openMenu();
    }
  }

  void _openMenu() {
    setState(() => _isOpen = true);
    final overlay = Overlay.of(context);
    final renderBox = context.findRenderObject() as RenderBox;
    final size = renderBox.size;
    final offset = renderBox.localToGlobal(Offset.zero);

    // Build menu items
    final entries = <Widget>[
      Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        child: Text(
          'tools',
          style: TextStyle(
            color: CyberpunkColors.orangePrimary,
            fontWeight: FontWeight.bold,
            fontSize: 12,
          ),
        ),
      ),
      Divider(height: 1, color: CyberpunkColors.midGray),
    ];

    // Shared row builder for both sections: every pick closes the menu and
    // reports its name through the same callback, so route-only entries (e.g.
    // kanban) behave identically to the tool panels in openToolFromMenu.
    Widget menuItem(String name, IconData icon) => InkWell(
      onTap: () {
        _closeMenu();
        widget.onToolSelected?.call(name);
      },
      child: Container(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
        child: Row(
          children: [
            Icon(icon, size: 16, color: CyberpunkColors.orangeBright),
            const SizedBox(width: 8),
            Text(name, style: CyberpunkTypography.bodySmall),
          ],
        ),
      ),
    );

    for (final entry in HamburgerMenu._knownTools.entries) {
      entries.add(menuItem(entry.key, entry.value));
    }

    // Route-only entries are distinct full-screen destinations, not /tools/*
    // panels: keep them out of knownToolNames but still reachable from the
    // same menu, separated by a divider.
    if (HamburgerMenu._routeOnlyTools.isNotEmpty) {
      entries.add(Divider(height: 1, color: CyberpunkColors.midGray));
      for (final entry in HamburgerMenu._routeOnlyTools.entries) {
        entries.add(menuItem(entry.key, entry.value));
      }
    }

    // Calculate menu position (below the button, aligned to left edge of button)
    final menuTop = offset.dy + size.height;
    const menuWidth = 180.0;

    final menuLeft = offset.dx;

    _overlayEntry = OverlayEntry(
      builder: (context) => Stack(
        children: [
          // Transparent overlay to close menu on tap outside
          Positioned.fill(
            child: GestureDetector(
              behavior: HitTestBehavior.translucent,
              onTap: _closeMenu,
              child: Container(color: Colors.transparent),
            ),
          ),
          // Menu
          Positioned(
            top: menuTop,
            left: menuLeft,
            width: menuWidth,
            child: Material(
              elevation: 8,
              color: CyberpunkColors.darkGray,
              borderRadius: BorderRadius.circular(4),
              child: ClipRRect(
                borderRadius: BorderRadius.circular(4),
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  mainAxisSize: MainAxisSize.min,
                  children: entries,
                ),
              ),
            ),
          ),
        ],
      ),
    );

    overlay.insert(_overlayEntry!);
  }

  void _closeMenu() {
    setState(() => _isOpen = false);
    _overlayEntry?.remove();
    _overlayEntry = null;
  }
}
