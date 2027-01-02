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
import '../home/section_content.dart';
import '../home/widgets/gui_topbar.dart' show kTopBarHeight;
import '../home/widgets/session_column.dart';
import 'ios_context_sheet.dart';
import 'ios_shell_state.dart';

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
  const IosShell({super.key, required this.section});

  /// Section this shell instance is showing.
  final GuiSection section;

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

class _IosShellState extends ConsumerState<IosShell> {
  void _goSection(GuiSection section) {
    GoRouter.maybeOf(context)?.go(kSectionRoutes[section]!);
  }

  void _goTools() {
    GoRouter.maybeOf(context)?.go('/tools');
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
                _IosTopBar(section: widget.section),
                Expanded(child: _buildBody(session, landscape)),
              ],
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildBody(Session? session, bool landscape) {
    if (widget.section != GuiSection.chat) {
      return SectionContent(section: widget.section, activeSession: session);
    }
    if (!landscape) {
      // Portrait: the session list fills the body until a session is pushed.
      if (session == null) return const SessionColumn();
      return ChatView(sessionId: session.id);
    }
    // Landscape: a 280pt session column beside the conversation.
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const SizedBox(width: kIosSessionColumnWidth, child: SessionColumn()),
        Expanded(
          child: session == null
              ? const SectionContent(section: GuiSection.chat)
              : ChatView(sessionId: session.id),
        ),
      ],
    );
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

  final GuiSection section;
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
class _IosTopBar extends StatelessWidget {
  const _IosTopBar({required this.section});

  final GuiSection section;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('ios-topbar'),
      height: kTopBarHeight,
      padding: const EdgeInsets.only(left: 12, right: 4),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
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
          Expanded(
            child: Text(
              kSectionLabels[section]!,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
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
