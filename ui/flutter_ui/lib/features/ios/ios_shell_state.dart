// iOS shell state + geometry contracts (master C5/C7).
//
// Geometry lives here so every iOS widget (shell, sidebar tray, context
// sheet, session column) sizes against the same constants instead of
// repeating bare numbers.
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// C7: compact navigation rail width (the desktop rail is 68 expanded).
const double kIosRailWidth = 50;

/// C7: landscape split session column width.
const double kIosSessionColumnWidth = 280;

/// C7: slide-in tray width, capped at 80% of the screen width by the tray.
const double kIosTrayWidth = 280;

/// C7: minimum iOS touch target.
const double kIosTouchTarget = 44;

/// C5: session sidebar presentation on iOS.
///
/// * [docked] - the session column sits in the layout.
/// * [strip] - a 26pt layout column that pushes content right (no overlap).
/// * [trayClosed] - the column hides behind the edge handle.
/// * [trayOpen] - the 280pt overlay tray is open with a scrim.
enum IosSidebarMode { docked, strip, trayClosed, trayOpen }

/// C5: active iOS sidebar mode. Defaults to [IosSidebarMode.docked].
final iosSidebarProvider = StateProvider<IosSidebarMode>(
  (ref) => IosSidebarMode.docked,
);
