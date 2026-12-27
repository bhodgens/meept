import 'dart:async';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../theme/colors.dart';
import 'activity_models.dart';

/// Live recent events panel - polls activity/recent on a timer
class ActivityRecentPanel extends ConsumerStatefulWidget {
  const ActivityRecentPanel({super.key});

  @override
  ConsumerState<ActivityRecentPanel> createState() =>
      _ActivityRecentPanelState();
}

class _ActivityRecentPanelState extends ConsumerState<ActivityRecentPanel> {
  Timer? _timer;
  List<ActivityRecord> _records = [];
  int _dropped = 0;
  String? _error;

  /// Single-flight guard (POL-04): a poll slower than the 2s cadence must
  /// never stack overlapping GETs racing on the same state fields.
  bool _fetchInFlight = false;

  @override
  void initState() {
    super.initState();
    _startPolling();
    // Fetch immediately so the panel does not show a misleading "no recent
    // events" for the first 2s poll tick.
    _fetchRecent();
  }

  void _startPolling() {
    _timer?.cancel();
    _timer = Timer.periodic(const Duration(seconds: 2), (timer) {
      _fetchRecent();
    });
  }

  Future<void> _fetchRecent() async {
    if (_fetchInFlight || !mounted) return;
    _fetchInFlight = true;
    try {
      final client = ref.read(sdkClientProvider);
      final raw = await client.getActivityRecent(limit: 20);
      final result = ActivityRecentResult.fromJson(raw);
      if (!mounted) return;
      setState(() {
        _records = result.records;
        _dropped = result.dropped;
        _error = null;
      });
    } catch (e) {
      debugPrint('activity recent poll failed: $e');
      if (!mounted) return;
      setState(() {
        _error = e.toString();
      });
    } finally {
      _fetchInFlight = false;
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'recent activity',
            style: TextStyle(
              color: CyberpunkColors.orangePrimary,
              fontSize: 14,
              fontWeight: FontWeight.bold,
            ),
          ),
          const SizedBox(height: 8),
          if (_error != null && _records.isEmpty)
            // ERR-03: a failing poll must not look like a quiet feed — the
            // empty list only renders 'no recent events' when the last
            // poll actually succeeded.
            Text(
              'activity unavailable: $_error',
              style: TextStyle(color: CyberpunkColors.redAlert, fontSize: 12),
            )
          else if (_records.isEmpty)
            Text(
              'no recent events',
              style: TextStyle(color: CyberpunkColors.midGray, fontSize: 12),
            )
          else
            ..._records.map((record) {
              return Text(
                '${record.kind}: ${record.summary.toLowerCase()}',
                style: TextStyle(
                  color: CyberpunkColors.veryLightGray.withValues(alpha: 0.7),
                  fontSize: 12,
                ),
              );
            }),
          if (_dropped > 0)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                'dropped: $_dropped',
                style: TextStyle(
                  color: CyberpunkColors.orangePrimary,
                  fontSize: 10,
                ),
              ),
            ),
        ],
      ),
    );
  }
}
