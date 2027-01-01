import 'package:material_ui/material_ui.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';

/// Shared settings row (C3): label, info tip, optional hint and a trailing
/// control on the right. [dirty] marks a row that has unsaved edits.
class SettingsRow extends StatelessWidget {
  const SettingsRow({
    super.key,
    required this.label,
    required this.help,
    this.hint,
    required this.trailing,
    this.dirty = false,
  });

  /// Lowercase row label.
  final String label;

  /// Plain-words help text exposed through [InfoTip] and the control tooltip.
  final String help;

  /// Optional one-line hint rendered under the label.
  final String? hint;

  /// The control rendered at the trailing edge (switch, dropdown, text field).
  final Widget trailing;

  /// Whether the row holds unsaved edits.
  final bool dirty;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return LayoutBuilder(
      builder: (context, constraints) {
        // D-06 follow-through: cap the trailing control so a narrow pane
        // leaves the label column its minimum width and the content cannot
        // overflow the row. Wide rows keep the old 360px cap.
        final trailingMax = (constraints.maxWidth - 28 - 14 - 120).clamp(
          80.0,
          360.0,
        );
        return Container(
          padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 11),
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(color: palette.border.withValues(alpha: 0.55)),
            ),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Flexible(
                          child: Text(
                            label,
                            overflow: TextOverflow.ellipsis,
                            style: CyberpunkTypography.bodyMedium.copyWith(
                              color: palette.textPrimary,
                            ),
                          ),
                        ),
                        const SizedBox(width: 6),
                        InfoTip(message: help),
                        if (dirty) ...[
                          const SizedBox(width: 6),
                          Container(
                            width: 6,
                            height: 6,
                            decoration: BoxDecoration(
                              color: palette.primary,
                              shape: BoxShape.circle,
                            ),
                          ),
                        ],
                      ],
                    ),
                    if (hint != null && hint!.isNotEmpty) ...[
                      const SizedBox(height: 2),
                      Text(
                        hint!,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 10.5,
                        ),
                      ),
                    ],
                  ],
                ),
              ),
              const SizedBox(width: 14),
              ConstrainedBox(
                constraints: BoxConstraints(maxWidth: trailingMax),
                child: Tooltip(message: help, child: trailing),
              ),
            ],
          ),
        );
      },
    );
  }
}

/// 16px 'i' badge that shows plain-words help on hover and keyboard focus and
/// exposes the same text to accessibility semantics (C3).
class InfoTip extends StatelessWidget {
  const InfoTip({super.key, required this.message});

  /// Plain-words help text shown in the tooltip and semantics label.
  final String message;

  @override
  Widget build(BuildContext context) => Semantics(
    label: message,
    child: _InfoTipBadge(message: message),
  );
}

class _InfoTipBadge extends StatefulWidget {
  const _InfoTipBadge({required this.message});

  final String message;

  @override
  State<_InfoTipBadge> createState() => _InfoTipBadgeState();
}

class _InfoTipBadgeState extends State<_InfoTipBadge> {
  final GlobalKey<TooltipState> _tooltipKey = GlobalKey<TooltipState>();
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = _focused ? palette.primary : palette.textMuted;
    return Tooltip(
      key: _tooltipKey,
      message: widget.message,
      child: Focus(
        onFocusChange: (focused) {
          if (mounted) setState(() => _focused = focused);
          if (focused) {
            _tooltipKey.currentState?.ensureTooltipVisible();
          }
        },
        child: Container(
          width: 16,
          height: 16,
          alignment: Alignment.center,
          decoration: BoxDecoration(
            shape: BoxShape.circle,
            border: Border.all(
              color: _focused ? palette.primary : palette.border,
            ),
          ),
          child: Text(
            'i',
            style: TextStyle(
              fontFamily: CyberpunkTypography.primaryFont,
              fontSize: 10,
              height: 1,
              color: foreground,
            ),
          ),
        ),
      ),
    );
  }
}
