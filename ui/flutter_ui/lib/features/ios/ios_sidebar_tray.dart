// C5: iOS slide-in sidebar tray pieces mounted by `IosShell`.
//
// The tray overlays the conversation: a scrim covers the body and a 280pt
// session column (capped at 80% of the screen width) docks to the body's left
// edge. The strip is a 26pt layout column the shell places before chat so it
// pushes content right instead of overlaying it.
import 'dart:math' as math;

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/widgets/session_column.dart';
import 'ios_shell_state.dart';

/// Tray overlay shown in [IosSidebarMode.trayOpen]: scrim + 280pt column.
///
/// Mount inside a full-body `Positioned.fill` above the conversation so the
/// chat stays in place underneath.
class IosSidebarTray extends ConsumerWidget {
  const IosSidebarTray({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final screenWidth = MediaQuery.sizeOf(context).width;
    final trayWidth = math.min(kIosTrayWidth, screenWidth * 0.8);
    return Stack(
      children: [
        Positioned.fill(
          child: GestureDetector(
            key: const ValueKey('ios-sidebar-scrim'),
            behavior: HitTestBehavior.opaque,
            onTap: () => ref.read(iosSidebarProvider.notifier).state =
                IosSidebarMode.trayClosed,
            child: ColoredBox(
              color: palette.background.withValues(alpha: 0.55),
            ),
          ),
        ),
        Positioned(
          left: 0,
          top: 0,
          bottom: 0,
          width: trayWidth,
          child: Material(
            key: const ValueKey('ios-sidebar-tray'),
            color: palette.surface,
            elevation: 8,
            child: DecoratedBox(
              decoration: BoxDecoration(
                border: Border(right: BorderSide(color: palette.border)),
              ),
              child: const SessionColumn(),
            ),
          ),
        ),
      ],
    );
  }
}

/// 22x56 edge handle shown in [IosSidebarMode.trayClosed]; tapping it opens
/// the tray.
class IosSidebarHandle extends StatelessWidget {
  const IosSidebarHandle({super.key, required this.onTap});

  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    const radius = BorderRadius.horizontal(right: Radius.circular(8));
    return Semantics(
      button: true,
      label: 'open sessions sidebar',
      child: Material(
        color: palette.surface,
        shape: RoundedRectangleBorder(
          side: BorderSide(color: palette.border),
          borderRadius: radius,
        ),
        child: InkWell(
          key: const ValueKey('ios-sidebar-handle'),
          onTap: onTap,
          borderRadius: radius,
          child: SizedBox(
            width: 22,
            height: 56,
            child: Center(
              child: Icon(
                Icons.chevron_right,
                size: 14,
                color: palette.primary,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// 26pt strip column shown in [IosSidebarMode.strip]. In landscape only the
/// chevron shows (no text label); tapping it returns to [IosSidebarMode.docked].
class IosSidebarStrip extends StatelessWidget {
  const IosSidebarStrip({
    super.key,
    required this.onTap,
    this.showLabel = false,
  });

  final VoidCallback onTap;
  final bool showLabel;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return SizedBox(
      key: const ValueKey('ios-sidebar-strip'),
      width: 26,
      child: Semantics(
        button: true,
        label: 'show sessions sidebar',
        child: Material(
          color: palette.surface,
          child: InkWell(
            onTap: onTap,
            child: DecoratedBox(
              decoration: BoxDecoration(
                border: Border(right: BorderSide(color: palette.border)),
              ),
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  Icon(Icons.chevron_right, size: 16, color: palette.primary),
                  if (showLabel) ...[
                    const SizedBox(height: 6),
                    Text(
                      'sessions',
                      maxLines: 1,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 8,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }
}
