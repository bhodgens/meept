import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../widgets/error_banner.dart' show ErrorText;
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'activity_models.dart';

/// Drift panel - shows per-employee drift scores
class ActivityDriftPanel extends ConsumerStatefulWidget {
  const ActivityDriftPanel({super.key});

  @override
  ConsumerState<ActivityDriftPanel> createState() => _ActivityDriftPanelState();
}

class _ActivityDriftPanelState extends ConsumerState<ActivityDriftPanel> {
  List<AgentOverview> _agents = [];
  String? _error;

  @override
  void initState() {
    super.initState();
    _fetchOverview();
  }

  Future<void> _fetchOverview() async {
    if (!mounted) return;
    try {
      final client = ref.read(sdkClientProvider);
      final raw = await client.getActivityOverview();
      final result = ActivityOverviewResult.fromJson(raw);
      if (!mounted) return;
      setState(() {
        _agents = result.byAgent;
        _error = null;
      });
    } catch (e) {
      debugPrint('activity overview fetch failed: $e');
      if (!mounted) return;
      setState(() {
        _error = surfaceErrorLine(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'drift scores',
            style: TextStyle(
              color: CyberpunkColors.orangePrimary,
              fontSize: 14,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 8),
          if (_error != null)
            ErrorText(message: _error!)
          else if (_agents.isEmpty)
            Text(
              'no agent data',
              style: TextStyle(
                color: CyberpunkColors.active.textMuted,
                fontSize: 12,
              ),
            )
          else
            ..._agents.map((agent) {
              final drift = agent.driftScore ?? 0.0;
              final driftColor = drift > 0.5
                  ? CyberpunkColors.redAlert
                  : drift > 0.2
                  ? CyberpunkColors.orangePrimary
                  : CyberpunkColors.greenSuccess;
              return Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Row(
                  children: [
                    Expanded(
                      child: Text(
                        agent.agentId,
                        style: TextStyle(
                          color: CyberpunkColors.active.textPrimary.withValues(
                            alpha: 0.7,
                          ),
                          fontSize: 12,
                        ),
                      ),
                    ),
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 6,
                        vertical: 2,
                      ),
                      decoration: BoxDecoration(
                        color: driftColor.withValues(alpha: 0.2),
                        borderRadius: BorderRadius.circular(3),
                      ),
                      child: Text(
                        drift.toStringAsFixed(2),
                        style: TextStyle(
                          color: driftColor,
                          fontSize: 10,
                          fontFamily: 'SourceCodePro',
                        ),
                      ),
                    ),
                  ],
                ),
              );
            }),
        ],
      ),
    );
  }
}
