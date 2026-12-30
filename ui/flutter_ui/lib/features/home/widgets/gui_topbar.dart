import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/gui_section.dart';
import '../../../models/api_models.dart' show Session;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../overwatch/overwatch_provider.dart'
    show overwatchAllProjectsViewProvider;
import 'project_picker.dart';

/// GUI-C2: frozen top bar height.
const double kTopBarHeight = 48;

/// F-04 (2026-12-25): brand cell for the rail column's head, mockup
/// grid-area `brand` (02-variant-a-rail-split.html: centred in the 68px
/// rail track, same 48px row as the top bar). The brand moved OUT of the
/// top bar — the mockup's topbar holds only crumbs/search/find/drawer/
/// connection.
class GuiBrandCell extends StatelessWidget {
  const GuiBrandCell({super.key});

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('gui-brand-cell'),
      height: kTopBarHeight,
      decoration: BoxDecoration(
        // Whole-app gui-bg.png ruling 2026-12-25: transparent over the
        // shell-level BackgroundImage; the border separates it from the
        // top bar track exactly like the rail's own right border.
        border: Border(
          right: BorderSide(color: palette.border),
          bottom: BorderSide(color: palette.border),
        ),
      ),
      alignment: Alignment.center,
      // R6: brand spelled out, lowercase. Never the `mp` monogram.
      child: Text(
        'meept',
        key: const ValueKey('topbar-brand'),
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.primary,
          fontSize: 13,
          fontWeight: FontWeight.w600,
          letterSpacing: 0.5,
        ),
      ),
    );
  }
}

/// GUI-C2: the session part of the breadcrumb ellipsises at this many
/// characters so a long session title can never push the right-hand controls
/// off the bar.
const int kBreadcrumbSessionMaxChars = 38;

/// Centre-pane top bar: brand, breadcrumb, search, find, drawer toggle and the
/// connection chip.
///
/// R3: this is the replacement for the old orange band — the bar reads
/// `surface` with a 1px `border` underline and paints no accent fill. Accents
/// appear only in the brand mark and in the connection LED.
class GuiTopBar extends ConsumerWidget {
  const GuiTopBar({
    super.key,
    required this.section,
    this.session,
    this.breadcrumbLabel,
    this.drawerOpen = true,
    this.onToggleDrawer,
    this.onSearch,
    this.onFind,
    this.onConnectionTap,
  });

  /// Section the breadcrumb starts from.
  final GuiSection section;

  /// Active session, or null for a bare section breadcrumb.
  final Session? session;

  /// Overrides the section label (and drops the session suffix) for
  /// shell-embedded routes that belong to no [GuiSection], such as the tools
  /// hub, activity, intake and kanban surfaces.
  final String? breadcrumbLabel;

  /// Drawer toggle state, drawn with `selected:`.
  final bool drawerOpen;

  final VoidCallback? onToggleDrawer;
  final VoidCallback? onSearch;
  final VoidCallback? onFind;

  /// Connection chip pick. The shell wires this to the connection-details
  /// dialog; until that dialog is extracted the shell passes its own opener.
  final VoidCallback? onConnectionTap;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final connected = ref.watch(connectionStateProvider);
    final connecting = ref.watch(isConnectingProvider);

    return Container(
      key: const ValueKey('gui-topbar'),
      height: kTopBarHeight,
      decoration: BoxDecoration(
        // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
        // top bar is transparent over the shell-level BackgroundImage.
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      padding: const EdgeInsets.symmetric(horizontal: 10),
      child: Row(
        children: [
          // F-04 (2026-12-25): the brand moved to the rail column's head
          // (mockup grid-area `brand`, `GuiBrandCell` in gui_shell's row 1).
          // The top bar starts at the breadcrumb, exactly like the mockup's
          // `.topbar`.
          Expanded(
            // The breadcrumb is the section label plus the app-wide project
            // selector: `section / [project dropdown]`. The session title
            // stays in ChatView's own header; the top bar owns the shared
            // project context.
            child: Container(
              key: const ValueKey('topbar-breadcrumb'),
              child: Row(
                children: [
                  Text(
                    _sectionLabel(),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                  Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 4),
                    child: Text(
                      '/',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 11,
                      ),
                    ),
                  ),
                  const Flexible(child: ProjectPicker()),
                  const SizedBox(width: 6),
                  // Flexible + scale-down so the toggle never overflows the
                  // breadcrumb on narrow windows (it keeps its 44px hit area
                  // whenever the bar has room).
                  const Flexible(
                    child: FittedBox(
                      fit: BoxFit.scaleDown,
                      alignment: Alignment.centerLeft,
                      child: _ProjectScopeToggle(),
                    ),
                  ),
                ],
              ),
            ),
          ),
          _SearchAffordance(onTap: onSearch),
          const SizedBox(width: 6),
          _BarIcon(
            icon: Icons.find_in_page_outlined,
            tooltip: 'find',
            onTap: onFind,
          ),
          const SizedBox(width: 2),
          // Owner ruling 2026-12-28 (session-citizens): the context drawer is
          // session-specific, so the toggle only renders on shells that pass
          // a handler (the sessions/chat section). Null = no drawer here.
          if (onToggleDrawer != null) ...[
            _BarIcon(
              icon: Icons.vertical_split_outlined,
              selectedIcon: Icons.vertical_split,
              tooltip: 'context drawer',
              selected: drawerOpen,
              onTap: onToggleDrawer,
            ),
            const SizedBox(width: 6),
          ],
          _ConnectionChip(
            connected: connected,
            connecting: connecting,
            onTap: onConnectionTap,
          ),
        ],
      ),
    );
  }

  /// The section label (or the shell-embedded route override).
  String _sectionLabel() {
    final override = breadcrumbLabel;
    if (override != null && override.isNotEmpty) return override;
    return kSectionLabels[section]!;
  }
}

/// Compact `project | global` scope toggle beside the project picker.
///
/// `project` scopes every surface to the picked project; `global` means
/// "all projects". Both sides are 44px tall hit targets and the active side
/// paints primary. Switching back to `project` keeps the existing
/// [activeProjectProvider] selection untouched.
class _ProjectScopeToggle extends ConsumerWidget {
  const _ProjectScopeToggle();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final scope = ref.watch(projectScopeProvider);

    Widget side(String key, String label, ProjectScope value) {
      final active = scope == value;
      return Semantics(
        button: true,
        selected: active,
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            key: ValueKey(key),
            borderRadius: BorderRadius.circular(4),
            onTap: () {
              ref.read(projectScopeProvider.notifier).state = value;
              // Keep overwatch's ALL bucket coherent with the app-wide scope.
              ref.read(overwatchAllProjectsViewProvider.notifier).state =
                  value == ProjectScope.global;
            },
            child: Container(
              height: 44,
              alignment: Alignment.center,
              padding: const EdgeInsets.symmetric(horizontal: 8),
              decoration: BoxDecoration(
                color: active
                    ? palette.primary.withValues(alpha: 0.12)
                    : Colors.transparent,
                border: Border.all(
                  color: active ? palette.primary : palette.border,
                ),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Text(
                label,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: active ? palette.primary : palette.textMuted,
                  fontSize: 11,
                  fontWeight: active ? FontWeight.w600 : FontWeight.w400,
                ),
              ),
            ),
          ),
        ),
      );
    }

    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        side('project-scope-project', 'project', ProjectScope.project),
        const SizedBox(width: 4),
        side('project-scope-global', 'global', ProjectScope.global),
      ],
    );
  }
}

/// The search field drawn as a button: hint text plus the `cmd k` chord.
///
/// It is a button, not a TextField — typing happens in the command palette it
/// opens, so there is no second input to keep in sync with the composer.
class _SearchAffordance extends StatelessWidget {
  const _SearchAffordance({this.onTap});

  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return ConstrainedBox(
      constraints: const BoxConstraints(maxWidth: 300),
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(4),
          child: Container(
            height: 28,
            padding: const EdgeInsets.symmetric(horizontal: 8),
            decoration: BoxDecoration(
              border: Border.all(color: palette.border),
              borderRadius: BorderRadius.circular(4),
            ),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                Icon(Icons.search, size: 13, color: palette.textMuted),
                const SizedBox(width: 6),
                Flexible(
                  child: Text(
                    'search sessions, plans, tasks…',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                // ignore: prefer_const_constructors
                _KbdChip(text: 'cmd k'),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// Small key-cap chip used by the search affordance.
class _KbdChip extends StatelessWidget {
  const _KbdChip({required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        text,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 9,
          height: 1.1,
        ),
      ),
    );
  }
}

/// Square icon control in the top bar. `selected` is the drawer toggle state.
class _BarIcon extends StatelessWidget {
  const _BarIcon({
    required this.icon,
    required this.tooltip,
    this.selectedIcon,
    this.selected = false,
    this.onTap,
  });

  final IconData icon;
  final IconData? selectedIcon;
  final String tooltip;
  final bool selected;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      button: true,
      selected: selected,
      label: tooltip,
      child: Tooltip(
        message: tooltip,
        excludeFromSemantics: true,
        waitDuration: const Duration(milliseconds: 500),
        child: IconButton(
          onPressed: onTap,
          isSelected: selected,
          icon: Icon(icon, size: 17, color: palette.textMuted),
          selectedIcon: Icon(
            selectedIcon ?? icon,
            size: 17,
            color: palette.textPrimary,
          ),
          visualDensity: VisualDensity.standard,
          padding: EdgeInsets.zero,
          // #349: 44x44 hit target (visual icon stays 17). Standard density
          // keeps the box from collapsing the compact density adjustment.
          constraints: const BoxConstraints.tightFor(width: 44, height: 44),
        ),
      ),
    );
  }
}

/// Connection state chip: a 4px-radius pill with an 8px LED and the words
/// `connected` / `disconnected` (GUI-C3: `secondary` is the positive role;
/// the banned `info` role is never used).
class _ConnectionChip extends StatelessWidget {
  const _ConnectionChip({
    required this.connected,
    required this.connecting,
    this.onTap,
  });

  final bool connected;
  final bool connecting;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final label = connected
        ? 'connected'
        : (connecting ? 'connecting' : 'disconnected');
    // Positive state is `secondary`; in-flight is `warning`; a broken link is
    // `error`. No `info` role anywhere in the new shell (GUI-C3).
    final ledColor = connecting
        ? palette.warning
        : (connected ? palette.secondary : palette.error);

    return Semantics(
      button: true,
      label: label,
      child: Tooltip(
        message: 'connection details',
        excludeFromSemantics: true,
        waitDuration: const Duration(milliseconds: 500),
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            onTap: onTap,
            borderRadius: BorderRadius.circular(4),
            child: Container(
              height: 24,
              padding: const EdgeInsets.symmetric(horizontal: 8),
              decoration: BoxDecoration(
                border: Border.all(color: palette.border),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Container(
                    width: 8,
                    height: 8,
                    decoration: BoxDecoration(
                      color: ledColor,
                      shape: BoxShape.circle,
                    ),
                  ),
                  const SizedBox(width: 6),
                  Text(
                    label,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 10,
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
