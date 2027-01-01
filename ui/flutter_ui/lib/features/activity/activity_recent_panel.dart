import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/poll_guard.dart';
import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import 'activity_models.dart';

/// Live recent events panel - polls activity/recent on a timer
class ActivityRecentPanel extends ConsumerStatefulWidget {
  const ActivityRecentPanel({super.key});

  @override
  ConsumerState<ActivityRecentPanel> createState() =>
      ActivityRecentPanelState();
}

/// Public so the poll-load pins can read the ticker's audit trail: a tick
/// DROPPED by the single-flight guard issues no request, so the armed
/// intervals are the only observable a tick-driven pin can key on.
class ActivityRecentPanelState extends ConsumerState<ActivityRecentPanel> {
  static const Duration _pollInterval = Duration(seconds: 2);

  /// Jittered 2s cadence (rl-polls): +/-15% per interval.
  late final PollJitterTicker _ticker = PollJitterTicker(
    interval: _pollInterval,
    onTick: () => unawaited(_fetchRecent()),
  );

  /// The jittered intervals armed so far, oldest first (the ticker's own
  /// audit trail). Test seam: pumping `last` fires exactly the tick already
  /// armed, so a count pin never depends on how many ticks a fixed window
  /// happens to carry.
  @visibleForTesting
  List<Duration> get debugPollIntervals => _ticker.scheduledIntervals;

  List<ActivityRecord> _records = [];
  int _dropped = 0;
  String? _error;

  /// Visibility gate (rl-polls): the panel never polls while its surface is
  /// hidden — the same `Visibility.of` contract as agents_list_tab /
  /// voice_page. A bare-mounted panel (widget tests) reads true.
  bool _pollingActive = false;

  /// Single-flight guard (POL-04): a poll slower than the 2s cadence must
  /// never stack overlapping GETs racing on the same state fields. A tick
  /// that fires mid-request is dropped, never queued.
  final PollGuard _guard = PollGuard();

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _syncPolling();
  }

  void _syncPolling() {
    if (!mounted) return;
    final visible = Visibility.of(context);
    if (visible == _pollingActive) return;
    _pollingActive = visible;
    _ticker.pause();
    if (!visible) return;

    // Fetch immediately so the panel does not show a misleading "no recent
    // events" for the first poll interval.
    _fetchRecent();
    _ticker.start();
  }

  Future<void> _fetchRecent() async {
    if (!mounted || !_pollingActive) return;
    await _guard.run(() async {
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
          _error = surfaceErrorLine(e);
        });
      }
    });
  }

  @override
  void dispose() {
    _ticker.dispose();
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
          // Stale marker (D-8): after one successful poll `_records` stays
          // populated, so the empty-error branch below can never fire again
          // and a later failure would otherwise render old events as if they
          // were current. The feed keeps its last-good rows and says so.
          if (_error != null && _records.isNotEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: 4),
              child: Text(
                'stale - last refresh failed: $_error',
                style: TextStyle(color: CyberpunkColors.redAlert, fontSize: 10),
              ),
            ),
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
              style: TextStyle(
                color: CyberpunkColors.active.textMuted,
                fontSize: 12,
              ),
            )
          else
            ..._records.map((record) {
              return Text(
                '${record.kind}: ${record.summary.toLowerCase()}',
                style: TextStyle(
                  color: CyberpunkColors.active.textPrimary.withValues(
                    alpha: 0.7,
                  ),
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
