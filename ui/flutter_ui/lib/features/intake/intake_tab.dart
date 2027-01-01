import 'package:material_ui/material_ui.dart';

import 'intake_status_view.dart';
import '../../theme/colors.dart';

/// Intake tab - GUI twin of the TUI's /intake report (issue #109 parity
/// for the github-intake [intake] surface; structure mirrors
/// features/activity/activity_tab.dart). Read-only over the
/// GET /api/v1/intake/status bridge.
class IntakeTab extends StatelessWidget {
  const IntakeTab({super.key});

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        border: Border(
          left: BorderSide(
            color: CyberpunkColors.lightGray.withValues(alpha: 0.26),
            width: 1,
          ),
        ),
      ),
      child: const IntakeStatusView(),
    );
  }
}
