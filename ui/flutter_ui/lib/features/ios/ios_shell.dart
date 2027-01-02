import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:material_ui/material_ui.dart';

import '../../core/gui_section.dart';
import '../../models/api_models.dart' show Session;
import '../../providers/providers.dart' show activeSessionProvider;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../chat/chat_view.dart';
import '../home/gui_shell.dart' show guiColumnOpenProvider;
import '../home/section_content.dart';
import '../home/tools_dropdown.dart' show toolReturnPathProvider;
import '../home/widgets/gui_topbar.dart' show kTopBarHeight;
import '../home/widgets/session_column.dart';
import 'ios_context_sheet.dart';
import 'ios_shell_state.dart';
import 'ios_sidebar_tray.dart';

/// C4: compact-rail shell used on iOS instead of the desktop `GuiShell`.
///
/// The layout follows `sketches/ios-app/variant-b-panels`:
/// * a 50pt navigation rail is always present on the left edge;
/// * portrait (`height >= width`): the body shows [SessionColumn] until a
///   session is active, then the conversation pushes over the body;
/// * landscape (`width > height`): a 280pt [SessionColumn] sits beside the
///   conversation.
///
/// The shell renders its own top bar (with the context-sheet button) and
/// reuses the shared providers and content widgets rather than forking chat
/// or session-list logic.
class IosShell extends ConsumerStatefulWidget {
  const IosShell({super.key, required GuiSection this.section})
    : panelTitle = null,
      panelChild = null,
      onPanelBack = null;

  /// C3: panel chrome mode for non-rail desktop routes mounted inside the iOS
  /// shell. The rail stays visible, the top bar carries a back affordance
  /// keyed `ios-panel-back` (>=44pt) next to an ellipsizing [panelTitle], and
  /// the body hosts [panelChild].
  const IosShell.panel({
    super.key,
    required String this.panelTitle,
    required Widget this.panelChild,
    required VoidCallback this.onPanelBack,
  }) : section = null;

  /// Section this shell instance is showing (null in panel mode).
  final GuiSection? section;

  /// Panel mode: lowercase title shown in the top bar (ellipsized).
  final String? panelTitle;

  /// Panel mode: body widget rendered in place of section content.
  final Widget? panelChild;

  /// Panel mode: invoked by the `ios-panel-back` affordance.
  final VoidCallback? onPanelBack;

  @override
  ConsumerState<IosShell> createState() => _IosShellState();
}

/// Mockup `.rail button` height (`sketches/ios-app/shared/ios.css`).
const double _kIosRailEntryHeight = 46;

/// Icon per section; mirrors the desktop rail icon table.
const Map<GuiSection, IconData> _iosSectionIcons = {
  GuiSection.chat: Icons.forum_outlined,
  GuiSection.plans: Icons.account_tree_outlined,
  GuiSection.tasks: Icons.task_alt,
  GuiSection.agents: Icons.smart_toy_outlined,
  GuiSection.overwatch: Icons.visibility_outlined,
  GuiSection.queue: Icons.queue_outlined,
  GuiSection.automations: Icons.schedule_outlined,
};

/// Edge-swipe thresholds (master C5, mockup `shared/core.js`): the open
/// gesture must begin within 28pt of the body's left edge and travel >= 34pt
/// right; a leftward drag of >= 40pt closes an open tray.
const double _kEdgeSwipeZone = 28;
const double _kEdgeOpenDistance = 34;
const double _kEdgeCloseDistance = 40;

class _IosShellState extends ConsumerState<IosShell> {
  double _swipeDx = 0;
  bool _swipeEligible = false;

  void _setSidebarMode(IosSidebarMode mode) {
    ref.read(iosSidebarProvider.notifier).state = mode;
  }

  void _onDragStart(DragStartDetails details) {
    final mode = ref.read(iosSidebarProvider);
    _swipeDx = 0;
    switch (mode) {
      case IosSidebarMode.trayOpen:
        _swipeEligible = true;
      case IosSidebarMode.trayClosed:
        _swipeEligible = details.localPosition.dx <= _kEdgeSwipeZone;
      case IosSidebarMode.docked:
      case IosSidebarMode.strip:
        _swipeEligible = false;
    }
  }

  void _onDragUpdate(DragUpdateDetails details) {
    if (!_swipeEligible) return;
    _swipeDx += details.delta.dx;
    final mode = ref.read(iosSidebarProvider);
    if (mode == IosSidebarMode.trayClosed && _swipeDx >= _kEdgeOpenDistance) {
      _swipeEligible = false;
      _setSidebarMode(IosSidebarMode.trayOpen);
    } else if (mode == IosSidebarMode.trayOpen &&
        _swipeDx <= -_kEdgeCloseDistance) {
      _swipeEligible = false;
      _setSidebarMode(IosSidebarMode.trayClosed);
    }
  }

  void _onDragEnd(DragEndDetails details) {
    _swipeEligible = false;
    _swipeDx = 0;
  }

  void _goSection(GuiSection section) {
    GoRouter.maybeOf(context)?.go(kSectionRoutes[section]!);
  }

  void _goTools() {
    final router = GoRouter.maybeOf(context);
    if (router == null) return;
    final here = router.state.uri.path;
    if (kSectionRoutes.values.contains(here)) {
      ref.read(toolReturnPathProvider.notifier).state = here;
    }
    router.go('/tools');
  }

  void _goSettings() {
    final router = GoRouter.maybeOf(context);
    if (router == null) return;
    unawaited(router.push<void>('/settings'));
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final session = ref.watch(activeSessionProvider);
    final size = MediaQuery.sizeOf(context);
    final landscape = size.width > size.height;

    // `<<` in SessionColumn writes guiColumnOpenProvider: from docked it
    // collapses to the pushing strip, from the open tray it closes the tray.
    ref.listen<bool>(guiColumnOpenProvider, (previous, next) {
      if (next) return;
      final mode = ref.read(iosSidebarProvider);
      if (mode == IosSidebarMode.docked) {
        _setSidebarMode(IosSidebarMode.strip);
      } else if (mode == IosSidebarMode.trayOpen) {
        _setSidebarMode(IosSidebarMode.trayClosed);
      }
    });
    // Keep the desktop column-open flag in sync while the iOS column is
    // visible so `<<` can fire again; restore it when returning to docked or
    // opening the tray.
    ref.listen<IosSidebarMode>(iosSidebarProvider, (previous, next) {
      if (next == IosSidebarMode.docked || next == IosSidebarMode.trayOpen) {
        if (!ref.read(guiColumnOpenProvider)) {
          ref.read(guiColumnOpenProvider.notifier).state = true;
        }
      }
    });
    // Picking a session from the open tray closes the tray.
    ref.listen<Session?>(activeSessionProvider, (previous, next) {
      if (previous?.id == next?.id) return;
      if (ref.read(iosSidebarProvider) == IosSidebarMode.trayOpen) {
        _setSidebarMode(IosSidebarMode.trayClosed);
      }
    });

    return Material(
      color: palette.background,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _IosRail(
            section: widget.section,
            onSection: _goSection,
            onTools: _goTools,
            onSettings: _goSettings,
          ),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                _IosTopBar(
                  section: widget.section,
                  panelTitle: widget.panelTitle,
                  onBack: widget.onPanelBack,
                ),
                Expanded(child: _buildBody(session, landscape)),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildBody(Session? session, bool landscape) {
    final panelChild = widget.panelChild;
    if (panelChild != null) return panelChild;
    final section = widget.section;
    if (section == null) return const SizedBox.shrink();
    if (section != GuiSection.chat) {
      return SectionContent(section: section, activeSession: session);
    }
    final mode = ref.watch(iosSidebarProvider);
    return GestureDetector(
      behavior: HitTestBehavior.translucent,
      onHorizontalDragStart: _onDragStart,
      onHorizontalDragUpdate: _onDragUpdate,
      onHorizontalDragEnd: _onDragEnd,
      child: _buildChatBody(session, landscape, mode),
    );
  }

  /// Chat surface for the current sidebar mode: portrait shows the session
  /// list until a session is pushed; landscape shows the column beside chat.
  Widget _chatContent(Session? session, bool landscape) {
    if (!landscape && session == null) return const SessionColumn();
    if (session == null) {
      return const SectionContent(section: GuiSection.chat);
    }
    return ChatView(sessionId: session.id);
  }

  Widget _buildChatBody(Session? session, bool landscape, IosSidebarMode mode) {
    switch (mode) {
      case IosSidebarMode.docked:
        if (!landscape) return _chatContent(session, landscape);
        return Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const SizedBox(
              width: kIosSessionColumnWidth,
              child: SessionColumn(),
            ),
            Expanded(child: _chatContent(session, landscape)),
          ],
        );
      case IosSidebarMode.strip:
        return Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            IosSidebarStrip(
              showLabel: !landscape,
              onTap: () => _setSidebarMode(IosSidebarMode.docked),
            ),
            Expanded(child: _chatContent(session, landscape)),
          ],
        );
      case IosSidebarMode.trayClosed:
        return Stack(
          children: [
            Positioned.fill(child: _chatContent(session, landscape)),
            // 3px visual cue at the body's left edge while the tray is hidden.
            Positioned(
              left: 0,
              top: 0,
              bottom: 0,
              width: 3,
              child: IgnorePointer(
                child: ColoredBox(
                  color: CyberpunkColors.active.primary.withValues(alpha: 0.35),
                ),
              ),
            ),
            Positioned(
              left: 0,
              top: 10,
              child: IosSidebarHandle(
                onTap: () => _setSidebarMode(IosSidebarMode.trayOpen),
              ),
            ),
          ],
        );
      case IosSidebarMode.trayOpen:
        return Stack(
          children: [
            Positioned.fill(child: _chatContent(session, landscape)),
            const Positioned.fill(child: IosSidebarTray()),
          ],
        );
    }
  }
}

/// Compact 50pt navigation rail: sections from [GuiSection.values], then
/// tools and settings pinned above the bottom edge.
class _IosRail extends StatelessWidget {
  const _IosRail({
    required this.section,
    required this.onSection,
    required this.onTools,
    required this.onSettings,
  });

  final GuiSection? section;
  final ValueChanged<GuiSection> onSection;
  final VoidCallback onTools;
  final VoidCallback onSettings;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('ios-rail'),
      width: kIosRailWidth,
      padding: const EdgeInsets.symmetric(vertical: 6),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border(right: BorderSide(color: palette.border)),
      ),
      child: Column(
        children: [
          Expanded(
            child: ListView(
              padding: EdgeInsets.zero,
              children: [
                for (final value in GuiSection.values)
                  Center(
                    child: _IosRailEntry(
                      key: ValueKey('rail-${value.name}'),
                      icon: _iosSectionIcons[value]!,
                      label: kSectionLabels[value]!,
                      active: value == section,
                      onTap: () => onSection(value),
                    ),
                  ),
              ],
            ),
          ),
          Center(
            child: _IosRailEntry(
              key: const ValueKey('rail-tools'),
              icon: Icons.handyman_outlined,
              label: 'tools',
              active: false,
              onTap: onTools,
            ),
          ),
          Center(
            child: _IosRailEntry(
              key: const ValueKey('rail-settings'),
              icon: Icons.settings_outlined,
              label: 'settings',
              active: false,
              onTap: onSettings,
            ),
          ),
        ],
      ),
    );
  }
}

/// One compact rail entry: 44pt-wide icon over a lowercase label. The full
/// label stays in the tooltip and semantics tree.
class _IosRailEntry extends StatelessWidget {
  const _IosRailEntry({
    super.key,
    required this.icon,
    required this.label,
    required this.active,
    required this.onTap,
  });

  final IconData icon;
  final String label;
  final bool active;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = active ? palette.primary : palette.textMuted;
    return Semantics(
      button: true,
      selected: active,
      label: label,
      child: Tooltip(
        message: label,
        excludeFromSemantics: true,
        waitDuration: const Duration(milliseconds: 500),
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            onTap: onTap,
            borderRadius: BorderRadius.circular(6),
            child: Container(
              width: kIosTouchTarget,
              height: _kIosRailEntryHeight,
              decoration: BoxDecoration(
                color: active ? palette.primary.withValues(alpha: 0.12) : null,
                borderRadius: BorderRadius.circular(6),
              ),
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(icon, size: 15, color: foreground),
                  const SizedBox(height: 3),
                  SizedBox(
                    width: 40,
                    child: FittedBox(
                      fit: BoxFit.scaleDown,
                      child: Text(
                        label,
                        maxLines: 1,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: foreground,
                          fontSize: 8.5,
                          height: 1.1,
                          letterSpacing: 0,
                        ),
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
}

/// iOS top bar: brand, section title and the context-sheet button.
///
/// In panel mode ([panelTitle] set) the brand is replaced by the
/// `ios-panel-back` affordance and the title is the panel's own.
class _IosTopBar extends StatelessWidget {
  const _IosTopBar({this.section, this.panelTitle, this.onBack});

  final GuiSection? section;
  final String? panelTitle;
  final VoidCallback? onBack;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final title = panelTitle ?? kSectionLabels[section]!;
    final panel = panelTitle != null;
    return Container(
      key: const ValueKey('ios-topbar'),
      height: kTopBarHeight,
      padding: EdgeInsets.only(left: panel ? 4 : 12, right: 4),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
          if (panel) ...[
            Semantics(
              button: true,
              label: 'back',
              child: Tooltip(
                message: 'back',
                excludeFromSemantics: true,
                waitDuration: const Duration(milliseconds: 500),
                child: IconButton(
                  key: const ValueKey('ios-panel-back'),
                  onPressed: onBack,
                  icon: Icon(
                    Icons.arrow_back,
                    size: 19,
                    color: palette.primary,
                  ),
                  padding: EdgeInsets.zero,
                  constraints: const BoxConstraints.tightFor(
                    width: kIosTouchTarget,
                    height: kIosTouchTarget,
                  ),
                ),
              ),
            ),
          ] else ...[
            Text(
              'meept',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: palette.primary,
                fontSize: 13,
                fontWeight: FontWeight.w600,
                letterSpacing: 0.5,
              ),
            ),
            const SizedBox(width: 10),
          ],
          Expanded(
            child: Text(
              title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: panel ? 12 : 11,
              ),
            ),
          ),
          Semantics(
            button: true,
            label: 'context',
            child: Tooltip(
              message: 'context',
              excludeFromSemantics: true,
              waitDuration: const Duration(milliseconds: 500),
              child: IconButton(
                key: const ValueKey('ios-context-button'),
                onPressed: () => unawaited(showIosContextSheet(context)),
                icon: Icon(
                  Icons.vertical_split_outlined,
                  size: 17,
                  color: palette.textMuted,
                ),
                padding: EdgeInsets.zero,
                constraints: const BoxConstraints.tightFor(
                  width: kIosTouchTarget,
                  height: kIosTouchTarget,
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}
