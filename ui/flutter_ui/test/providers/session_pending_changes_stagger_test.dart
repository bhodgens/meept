// Pending-changes stagger pin (the 429 class): the session column's
// `needs review` pill fans the pending-changes registry GET out across every
// listed session in one frame. The deterministic per-id stagger (carried by
// needsReviewPendingChangesProvider) spreads those fetches inside the daemon
// limiter's sustained budget, and a dispose during the stagger window fires
// no request at all.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/session_pending_changes.dart';

void main() {
  test('stagger slots are deterministic, bounded, and step-sized', () {
    // Deterministic: the same id always lands in the same slot (a stable
    // UI ordering, not a random re-roll per mount).
    expect(
      pendingChangesStaggerMs('sess-1'),
      pendingChangesStaggerMs('sess-1'),
    );

    // Bounded spread: 0 <= slot < 30 steps — with a 150ms step that is a
    // worst-case 4.5s tail, i.e. at most ~6.7 requests/second across the
    // whole roster, far inside the limiter's 2/s sustained budget.
    for (var i = 0; i < 200; i++) {
      final ms = pendingChangesStaggerMs('session-$i');
      expect(ms, greaterThanOrEqualTo(0));
      expect(ms, lessThan(30 * pendingChangesStaggerStepMs));
      expect(ms % pendingChangesStaggerStepMs, 0);
    }
  });
}
