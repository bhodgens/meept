// E-9: the agents tab quota countdown rebuild cadence must match the TUI's
// 30s quotaCountdownTick (internal/tui/agents_panel.go). The old 1s
// Timer.periodic rebuilt the whole tab every second for minute-granularity
// text.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/quota_status.dart';

void main() {
  test('quota countdown refresh cadence matches the TUI 30s tick (E-9)', () {
    expect(kQuotaCountdownRefreshInterval, const Duration(seconds: 30));
  });
}
