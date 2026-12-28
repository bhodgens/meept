// bughunt 2026-12-27 E-12: the PlanRow state-filter predicates must be
// case-insensitive like their sibling `doneLike`. Daemon plan states are
// lowercase today (internal/plan/plan.go), so this is latent — but a
// capitalised state used to vanish from `needs gate` / `in flight only`
// while `hide completed` still matched it.

import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';

Plan _plan(String state) => Plan(
  id: 'p1',
  title: 'fixture',
  projectID: 'proj-a',
  state: state,
  createdAt: DateTime.utc(2026, 12, 2),
  updatedAt: DateTime.utc(2026, 12, 18),
);

void main() {
  group('E-12: state-filter predicates are case-insensitive', () {
    test('needsGate matches a capitalised pending_approval', () {
      final row = PlanRow(plan: _plan('PENDING_APPROVAL'));
      expect(row.needsGate, isTrue);
      expect(row.matchesFilter(PlansStateFilter.needsGate), isTrue);
    });

    test('inFlight matches capitalised approved / executing', () {
      expect(PlanRow(plan: _plan('APPROVED')).inFlight, isTrue);
      expect(PlanRow(plan: _plan('Executing')).inFlight, isTrue);
      expect(PlanRow(plan: _plan('approved')).inFlight, isTrue);
    });

    test('a non-matching state is still rejected (no blanket true)', () {
      expect(PlanRow(plan: _plan('COMPLETED')).inFlight, isFalse);
      expect(PlanRow(plan: _plan('COMPLETED')).needsGate, isFalse);
      expect(
        PlanRow(
          plan: _plan('executing'),
        ).matchesFilter(PlansStateFilter.needsGate),
        isFalse,
      );
    });
  });
}
