import 'package:material_ui/material_ui.dart';

import '../../../core/gui_section.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// GUI-C2 rail geometry. Frozen: every consumer sizes against these, so they
/// live here rather than being repeated as bare numbers in the shell.
const double kRailWidthExpanded = 68;
const double kRailWidthCompact = 44;
const double kRailItemWidthExpanded = 60;
const double kRailItemHeightExpanded = 52;
const double kRailItemSizeCompact = 44;
const double kRailItemRadius = 4;

/// Icon per section. Order-independent: the rail walks [GuiSection.values] and
/// looks the icon up, so a section with no icon is a compile-time gap, not a
/// silently missing entry.
const Map<GuiSection, IconData> _sectionIcons = {
  GuiSection.chat: Icons.forum_outlined,
  GuiSection.plans: Icons.account_tree_outlined,
  GuiSection.tasks: Icons.task_alt,
  GuiSection.agents: Icons.smart_toy_outlined,
  GuiSection.overwatch: Icons.visibility_outlined,
  GuiSection.queue: Icons.queue_outlined,
  GuiSection.automations: Icons.schedule_outlined,
};

/// Rail container handle.
///
/// The e2e gate derives every rail handle through `railKey(name)`, which
/// prefixes `rail-`, and asks for the container as `railKey('rail')` — i.e.
/// `rail-rail`. Entries answer to `rail-<section name>`, `rail-tools` and
/// `rail-settings`; the container handle has to be the *mount point*, not a
/// descendant of [GuiRail], so the entry sweep (`startsWith('rail-')`
/// beneath [GuiRail]) counts exactly the ten entries. The shell therefore
/// passes this key when it mounts the rail:
///
/// ```dart
/// GuiRail(key: kRailContainerKey, section: ..., ...)
/// ```
const ValueKey<String> kRailContainerKey = ValueKey('rail-rail');

/// The left navigation rail: 7 sections from [GuiSection.values], then tools,
/// then settings directly beneath tools (R5).
///
/// Two densities (R10 / GUI-C2):
/// * expanded (default) — 68 wide rail, 60x52 items, 15px icon over a 9.5px
///   lowercase label.
/// * compact — 44 wide rail, 44x44 icon-only items. The label moves into the
///   tooltip AND stays in the semantics tree: an icon with no discoverable name
///   is the defect this shell exists to fix, so the name never disappears.
///
/// The shell picks [compact] automatically for short windows; the flag stays
/// public so a user preference can override the automatic choice later.
class GuiRail extends StatelessWidget {
  const GuiRail({
    super.key,
    required this.section,
    required this.onSection,
    this.onTools,
    this.onSettings,
    this.compact = false,
    this.sectionActive = true,
    this.toolsActive = false,
    this.settingsActive = false,
    this.reopenInsetRight = 0,
  });

  /// Currently active section — its entry is the only one drawn with the
  /// primary accent.
  final GuiSection section;

  /// Section picks. The shell routes this through the frozen [kSectionRoutes]
  /// path; the rail never navigates on its own.
  final ValueChanged<GuiSection> onSection;

  /// Tool menu pick. Null renders the entry inert (no menu to open yet).
  final VoidCallback? onTools;

  /// Settings pick. The shell maps it to `/settings`.
  final VoidCallback? onSettings;

  /// Icon-only density for short windows.
  final bool compact;

  /// Whether a [GuiSection] entry is highlighted. False on shell-embedded
  /// non-section routes (such as `/settings` and the tools hub) so no section
  /// row is active.
  final bool sectionActive;

  /// Whether the tools entry is highlighted (shell-embedded `/tools` hub).
  final bool toolsActive;

  /// Whether the settings entry is highlighted (shell-embedded `/settings`).
  final bool settingsActive;

  /// Right-hand inset reserved for the closed-column reopen strip painted
  /// over the rail's right edge (A-06/R4-04). Padding the entries column by
  /// this keeps every entry's tap rect ending at or before the strip's left
  /// edge instead of letting the overlay steal the right side of the first
  /// entries. Zero when the sessions column is open (full-width entries).
  final double reopenInsetRight;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return SizedBox(
      width: compact ? kRailWidthCompact : kRailWidthExpanded,
      child: DecoratedBox(
        // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
        // rail is transparent chrome over the shell-level BackgroundImage,
        // never an opaque surface.
        decoration: BoxDecoration(
          border: Border(right: BorderSide(color: palette.border, width: 1)),
        ),
        child: Padding(
          padding: EdgeInsets.only(right: reopenInsetRight),
          child: Column(
            children: [
              for (final value in GuiSection.values)
                _RailEntry(
                  key: ValueKey('rail-${value.name}'),
                  icon: _sectionIcons[value]!,
                  label: kSectionLabels[value]!,
                  // F-03 (2026-12-25): automations is the only section whose
                  // kSectionKeys entry ('a') has no TUI binding (TUI-C2 is
                  // c s l t e o q), so the rail must not advertise it. The key
                  // still dispatches GUI-side; the hint is simply omitted.
                  keyHint: value == GuiSection.automations
                      ? null
                      : kSectionKeys[value],
                  active: sectionActive && value == section,
                  compact: compact,
                  onTap: () => onSection(value),
                ),
              const Spacer(),
              _RailEntry(
                key: const ValueKey('rail-tools'),
                icon: Icons.handyman_outlined,
                label: 'tools',
                // D-04 (bughunt 2026-12-27): this advertised '^k', but
                // Ctrl+K is bound to FOCUS THE CHAT INPUT (shortcuts.dart
                // CallbackShortcuts), and onTools is pointer-only. The railing
                // hint is the path, like settings' '/settings' beneath it —
                // never a chord that does something else.
                keyHint: '/tools',
                active: toolsActive,
                compact: compact,
                onTap: onTools,
              ),
              _RailEntry(
                key: const ValueKey('rail-settings'),
                icon: Icons.settings_outlined,
                label: 'settings',
                keyHint: '/settings',
                active: settingsActive,
                compact: compact,
                onTap: onSettings,
              ),
              SizedBox(height: compact ? 4 : 8),
            ],
          ),
        ),
      ),
    );
  }
}

/// One rail entry, both densities.
///
/// Expanded: icon + lowercase label stacked, active entry tinted with a 12%
/// primary wash and a 3px left rule. Compact: icon only, and the label appears
/// as an overlay chip on hover (the tooltip covers the keyboard path).
class _RailEntry extends StatefulWidget {
  const _RailEntry({
    super.key,
    required this.icon,
    required this.label,
    required this.keyHint,
    required this.active,
    required this.compact,
    required this.onTap,
  });

  final IconData icon;
  final String label;

  /// Keyboard hint shown in the tooltip. Null renders no hint at all — used
  /// for sections whose [kSectionKeys] letter is GUI-only (no TUI binding),
  /// so the rail never advertises a key the other client lacks (TUI-C2).
  final String? keyHint;
  final bool active;
  final bool compact;
  final VoidCallback? onTap;

  @override
  State<_RailEntry> createState() => _RailEntryState();
}

class _RailEntryState extends State<_RailEntry> {
  bool _hovered = false;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = widget.active ? palette.primary : palette.textMuted;
    // The key letter rides in the tooltip, never as a digit: the TUI binds
    // c/l/t/e/o/q and the rail must not contradict it. A GUI-only key
    // (automations 'a', no TUI binding — F-03) shows no letter at all.
    final tooltip = widget.keyHint == null
        ? widget.label
        : '${widget.label} · ${widget.keyHint}';

    final content = Column(
      mainAxisAlignment: MainAxisAlignment.center,
      mainAxisSize: MainAxisSize.max,
      children: [
        Icon(widget.icon, size: 15, color: foreground),
        if (!widget.compact) ...[
          const SizedBox(height: 2),
          Text(
            widget.label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: foreground,
              fontSize: 9.5,
              height: 1.1,
              letterSpacing: 0,
            ),
          ),
        ],
      ],
    );

    return SizedBox(
      width: widget.compact ? kRailItemSizeCompact : kRailItemWidthExpanded,
      height: widget.compact ? kRailItemSizeCompact : kRailItemHeightExpanded,
      child: Semantics(
        container: true,
        button: true,
        selected: widget.active,
        label: widget.label,
        // The label node is authoritative: drop the child text so a screen
        // reader hears the name once, and so compact mode (no text child at
        // all) exposes the same name.
        excludeSemantics: true,
        child: Tooltip(
          message: tooltip,
          excludeFromSemantics: true,
          waitDuration: const Duration(milliseconds: 400),
          child: MouseRegion(
            onEnter: (_) => setState(() => _hovered = true),
            onExit: (_) => setState(() => _hovered = false),
            child: Material(
              type: MaterialType.transparency,
              child: InkWell(
                onTap: widget.onTap,
                borderRadius: BorderRadius.circular(kRailItemRadius),
                child: Stack(
                  clipBehavior: Clip.none,
                  alignment: Alignment.center,
                  children: [
                    if (widget.active)
                      Positioned.fill(
                        child: DecoratedBox(
                          decoration: BoxDecoration(
                            color: palette.primary.withValues(alpha: 0.12),
                            borderRadius: BorderRadius.circular(
                              kRailItemRadius,
                            ),
                          ),
                        ),
                      ),
                    if (widget.active)
                      Positioned(
                        left: 0,
                        top: 0,
                        bottom: 0,
                        child: SizedBox(
                          width: 3,
                          child: DecoratedBox(
                            decoration: BoxDecoration(
                              color: palette.primary,
                              borderRadius: const BorderRadius.horizontal(
                                right: Radius.circular(2),
                              ),
                            ),
                          ),
                        ),
                      ),
                    content,
                    if (widget.compact && _hovered)
                      Positioned(
                        left: kRailItemSizeCompact,
                        child: IgnorePointer(
                          child: Container(
                            padding: const EdgeInsets.symmetric(
                              horizontal: 6,
                              vertical: 3,
                            ),
                            decoration: BoxDecoration(
                              color: palette.surface,
                              border: Border.all(color: palette.border),
                              borderRadius: BorderRadius.circular(
                                kRailItemRadius,
                              ),
                            ),
                            child: Text(
                              widget.label,
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: palette.textPrimary,
                                fontSize: 10,
                              ),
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
      ),
    );
  }
}
