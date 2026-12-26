import 'package:flutter/material.dart';

import 'board_view.dart';
import '../../theme/colors.dart';

/// Kanban tab — GUI twin of the TUI's kanban panel (ViewKanban, key 'b',
/// internal/tui/kanban_view.go). Structure mirrors features/intake/
/// intake_tab.dart: a bordered container around the view widget.
class KanbanTab extends StatelessWidget {
  const KanbanTab({super.key});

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
      child: const KanbanBoardView(),
    );
  }
}
