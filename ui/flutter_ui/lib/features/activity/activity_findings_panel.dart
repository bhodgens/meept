import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../widgets/error_banner.dart' show ErrorText;
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'activity_models.dart';

/// Findings panel - lists audit findings with severity/resolved status
class ActivityFindingsPanel extends ConsumerStatefulWidget {
  const ActivityFindingsPanel({super.key});

  @override
  ConsumerState<ActivityFindingsPanel> createState() =>
      _ActivityFindingsPanelState();
}

class _ActivityFindingsPanelState extends ConsumerState<ActivityFindingsPanel> {
  List<AuditFinding> _findings = [];
  String? _error;

  @override
  void initState() {
    super.initState();
    _fetchFindings();
  }

  Future<void> _fetchFindings() async {
    if (!mounted) return;
    try {
      final client = ref.read(sdkClientProvider);
      final raw = await client.getActivityFindings(limit: 10);
      final result = ActivityFindingsResult.fromJson(raw);
      if (!mounted) return;
      setState(() {
        _findings = result.findings;
        _error = null;
      });
    } catch (e) {
      debugPrint('activity findings fetch failed: $e');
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
            'findings',
            style: TextStyle(
              color: CyberpunkColors.orangePrimary,
              fontSize: 14,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 8),
          if (_error != null)
            ErrorText(message: _error!)
          else if (_findings.isEmpty)
            Text(
              'no findings',
              style: TextStyle(
                color: CyberpunkColors.active.textMuted,
                fontSize: 12,
              ),
            )
          else
            ..._findings.map((finding) {
              final severityColor = finding.severity == 'critical'
                  ? CyberpunkColors.redAlert
                  : finding.severity == 'warning'
                  ? CyberpunkColors.orangePrimary
                  : CyberpunkColors.greenSuccess;
              return Padding(
                padding: const EdgeInsets.only(bottom: 4),
                child: Row(
                  children: [
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 6,
                        vertical: 2,
                      ),
                      decoration: BoxDecoration(
                        color: severityColor.withValues(alpha: 0.2),
                        borderRadius: BorderRadius.circular(3),
                      ),
                      child: Text(
                        finding.severity,
                        style: TextStyle(
                          color: severityColor,
                          fontSize: 10,
                          fontFamily: 'SourceCodePro',
                        ),
                      ),
                    ),
                    const SizedBox(width: 8),
                    Expanded(
                      child: Text(
                        finding.summary.toLowerCase(),
                        style: TextStyle(
                          color: CyberpunkColors.active.textPrimary.withValues(
                            alpha: 0.7,
                          ),
                          fontSize: 12,
                        ),
                      ),
                    ),
                    Text(
                      finding.resolved ? 'resolved' : 'open',
                      style: TextStyle(
                        color: CyberpunkColors.active.textMuted,
                        fontSize: 10,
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
