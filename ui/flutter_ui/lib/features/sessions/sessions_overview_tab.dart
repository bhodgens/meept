import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../widgets/background_image.dart';
import '../../widgets/loading.dart' show LoadBar;
import 'sessions_list.dart';
import 'sessions_detail.dart';

/// Sessions overview tab - master-detail view with list and detail panes.
///
/// Loading contract (owner ask 2026-12-25): the tab body is wrapped in a
/// Stack so a list refresh-in-place paints a thin top load bar over the
/// panes instead of either pane freezing or blanking.
class SessionsOverviewTab extends StatelessWidget {
  const SessionsOverviewTab({super.key});

  @override
  Widget build(BuildContext context) {
    return Consumer(
      builder: (context, ref, _) {
        final activeSession = ref.watch(activeSessionProvider);
        final sessionState = ref.watch(sessionProvider);
        return Stack(
          children: [
            Row(
              children: [
                const SizedBox(width: 280, child: SessionsList()),
                const VerticalDivider(width: 1),
                Expanded(
                  child: BackgroundImage(
                    child: activeSession != null
                        ? SessionsDetailPane(session: activeSession)
                        : Center(
                            child: Text(
                              'select a session',
                              style: TextStyle(
                                color: CyberpunkColors.orangePrimary,
                              ),
                            ),
                          ),
                  ),
                ),
              ],
            ),
            // Refresh-in-place marker: the panes keep their content while
            // a list load is in flight (never a blanking tab).
            if (sessionState.isLoading)
              const Positioned(top: 0, left: 0, right: 0, child: LoadBar()),
          ],
        );
      },
    );
  }
}
