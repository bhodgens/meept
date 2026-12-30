// Attention pane over the COMBINED queue: a pending memory claim and a
// pending reflection proposal render beside feed items — each with its own
// origin/kind chips — and each resolves through the verb its own feature
// already calls (promoteClaim/rejectClaim, applyReflectionProposal/
// skipReflectionProposal). No side row ever goes through resolveAttention.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/memory/memory_claim.dart';
import 'package:meept_ui/features/overwatch/attention_combined_provider.dart';
import 'package:meept_ui/features/overwatch/attention_pane.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/reflection/reflection_models.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;

import '../../support/hermetic_sdk_client.dart';

/// Records the four side-source verdicts; everything else is hermetic.
class _VerdictStub extends HermeticSdkClient {
  _VerdictStub({this.fail = false});

  final bool fail;

  final List<String> promoted = [];
  final List<String> rejected = [];
  final List<String> applied = [];
  final List<String> skipped = [];

  @override
  Future<Map<String, dynamic>> promoteClaim({
    required String id,
    bool confirmed = false,
    String reason = '',
  }) async {
    if (fail) throw StateError('promote refused');
    promoted.add(id);
    return const <String, dynamic>{};
  }

  @override
  Future<Map<String, dynamic>> rejectClaim({
    required String id,
    bool confirmed = false,
  }) async {
    if (fail) throw StateError('reject refused');
    rejected.add(id);
    return const <String, dynamic>{};
  }

  @override
  Future<Map<String, dynamic>> applyReflectionProposal(String id) async {
    if (fail) throw StateError('apply refused');
    applied.add(id);
    return const <String, dynamic>{};
  }

  @override
  Future<Map<String, dynamic>> skipReflectionProposal(String id) async {
    if (fail) throw StateError('skip refused');
    skipped.add(id);
    return const <String, dynamic>{};
  }
}

/// Already-loaded side sources (the pane's poll kick is a no-op here).
class _SeededSources extends AttentionSourcesNotifier {
  _SeededSources(super.client, AttentionSources initial) {
    state = initial;
  }

  int loads = 0;

  @override
  Future<void> load() async {
    loads++;
  }
}

AttentionItem _feed(
  String id, {
  int ageSecs = 600,
  String kind = 'task_approval',
}) {
  return AttentionItem(
    id: id,
    kind: kind,
    projectId: 'alpha',
    goalId: 'g-$id',
    planId: '',
    taskId: 't-$id',
    stepId: '',
    question: 'question for $id?',
    why: 'why line for $id',
    options: const [
      AttentionOption(key: 'A', label: 'approve'),
      AttentionOption(key: 'B', label: 'reject'),
    ],
    recommendation: null,
    evidence: const [],
    createdAt: '',
    ageSecs: ageSecs,
    resolve: const AttentionResolve(rpc: 'task.approve', params: {}),
  );
}

Future<ProviderContainer> _pumpPane(
  WidgetTester tester, {
  required _VerdictStub stub,
  List<AttentionItem> feed = const [],
  List<MemoryClaim> claims = const [],
  List<ReflectionProposal> proposals = const [],
}) async {
  tester.view.physicalSize = const Size(900, 1600);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((_) => stub),
      attentionProvider.overrideWithValue(feed),
      attentionSourcesProvider.overrideWith(
        (ref) => _SeededSources(
          stub,
          AttentionSources(claims: claims, proposals: proposals),
        ),
      ),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: AttentionPane())),
    ),
  );
  await tester.pump();
  return container;
}

MemoryClaim _claim(String id, {DateTime? at}) => MemoryClaim(
  id: id,
  content: 'user prefers table tests over mocks',
  category: 'testing',
  confidence: 0.82,
  status: 'auto',
  createdAt: at,
);

ReflectionProposal _proposal(
  String id, {
  DateTime? at,
  String status = 'pending',
}) => ReflectionProposal(
  id: id,
  type: 'skill_create',
  target: '.meept/skills/retry-ladder/SKILL.md',
  change: '# retry ladder',
  justification: 'the same retry bug recurred three times',
  confidence: 0.7,
  source: 'turn:s1',
  status: status,
  createdAt: at,
);

void main() {
  final now = DateTime.now();

  testWidgets('claim + proposal render beside the feed with origin chips', (
    tester,
  ) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      feed: [_feed('a', ageSecs: 600)],
      claims: [_claim('mc1', at: now.subtract(const Duration(minutes: 2)))],
      proposals: [
        _proposal('rp1', at: now.subtract(const Duration(minutes: 5))),
      ],
    );

    expect(
      find.byKey(const ValueKey('overwatch-attention-card-memory:mc1')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('overwatch-attention-card-reflection:rp1')),
      findsOneWidget,
    );
    expect(
      tester
          .widget<Text>(
            find.byKey(const ValueKey('overwatch-attention-origin-memory:mc1')),
          )
          .data,
      'memory',
    );
    expect(
      tester
          .widget<Text>(
            find.byKey(const ValueKey('overwatch-attention-kind-memory:mc1')),
          )
          .data,
      'memory claim',
    );
    expect(
      tester
          .widget<Text>(
            find.byKey(
              const ValueKey('overwatch-attention-origin-reflection:rp1'),
            ),
          )
          .data,
      'reflection',
    );
    expect(
      tester
          .widget<Text>(
            find.byKey(
              const ValueKey('overwatch-attention-kind-reflection:rp1'),
            ),
          )
          .data,
      'reflection skill create',
    );
    // Newest first: claim (2m) -> proposal (5m) -> feed (10m).
    final cards = tester
        .widgetList<Container>(
          find.byWidgetPredicate(
            (w) =>
                w is Container &&
                (w.key as ValueKey<String>?)?.value.startsWith(
                      'overwatch-attention-card-',
                    ) ==
                    true,
          ),
        )
        .map((w) => (w.key as ValueKey<String>).value)
        .toList();
    expect(cards, [
      'overwatch-attention-card-memory:mc1',
      'overwatch-attention-card-reflection:rp1',
      'overwatch-attention-card-a',
    ]);
    // Header split by origin.
    expect(
      find.text('3 open · 0 journaled · 1 memory · 1 reflection'),
      findsOneWidget,
    );
    // The source's own verb pair, nothing invented.
    expect(
      find.byKey(const ValueKey('overwatch-option-memory:mc1-promote')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('overwatch-option-memory:mc1-reject')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('overwatch-option-reflection:rp1-apply')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('overwatch-option-reflection:rp1-skip')),
      findsOneWidget,
    );
  });

  testWidgets('promote resolves through promoteClaim and journals the row', (
    tester,
  ) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      claims: [_claim('mc1', at: now.subtract(const Duration(minutes: 2)))],
    );

    await tester.tap(
      find.byKey(const ValueKey('overwatch-option-memory:mc1-promote')),
    );
    await tester.pumpAndSettle();

    expect(stub.promoted, ['mc1']);
    expect(stub.rejected, isEmpty);
    expect(stub.applied, isEmpty);
    expect(
      find.byKey(const ValueKey('overwatch-journaled-memory:mc1')),
      findsOneWidget,
    );
    expect(find.textContaining('journaled: option promote'), findsOneWidget);
  });

  testWidgets('reject resolves through rejectClaim', (tester) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      claims: [_claim('mc1', at: now.subtract(const Duration(minutes: 2)))],
    );

    await tester.tap(
      find.byKey(const ValueKey('overwatch-option-memory:mc1-reject')),
    );
    await tester.pumpAndSettle();

    expect(stub.rejected, ['mc1']);
    expect(stub.promoted, isEmpty);
  });

  testWidgets('a proposal applies through applyReflectionProposal', (
    tester,
  ) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      proposals: [
        _proposal('rp1', at: now.subtract(const Duration(minutes: 5))),
      ],
    );

    await tester.tap(
      find.byKey(const ValueKey('overwatch-option-reflection:rp1-apply')),
    );
    await tester.pumpAndSettle();

    expect(stub.applied, ['rp1']);
    expect(stub.skipped, isEmpty);
    expect(
      find.byKey(const ValueKey('overwatch-journaled-reflection:rp1')),
      findsOneWidget,
    );
  });

  testWidgets('a failed verdict keeps the card and names the failure', (
    tester,
  ) async {
    final stub = _VerdictStub(fail: true);
    await _pumpPane(
      tester,
      stub: stub,
      claims: [_claim('mc1', at: now.subtract(const Duration(minutes: 2)))],
    );

    await tester.tap(
      find.byKey(const ValueKey('overwatch-option-memory:mc1-promote')),
    );
    await tester.pumpAndSettle();

    expect(
      find.byKey(const ValueKey('overwatch-attention-card-memory:mc1')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('overwatch-resolve-error-memory:mc1')),
      findsOneWidget,
    );
    expect(find.textContaining('resolve failed'), findsOneWidget);
  });

  testWidgets('a row with no timestamp says so instead of inventing an age', (
    tester,
  ) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      feed: [_feed('a', ageSecs: 60)],
      claims: [_claim('mc1')],
    );

    expect(
      tester
          .widget<Text>(
            find.byKey(const ValueKey('overwatch-attention-age-memory:mc1')),
          )
          .data,
      'no timestamp',
    );
    // It sorts last: the timestamped feed row is on top.
    final cards = tester
        .widgetList<Container>(
          find.byWidgetPredicate(
            (w) =>
                w is Container &&
                (w.key as ValueKey<String>?)?.value.startsWith(
                      'overwatch-attention-card-',
                    ) ==
                    true,
          ),
        )
        .map((w) => (w.key as ValueKey<String>).value)
        .toList();
    expect(cards, [
      'overwatch-attention-card-a',
      'overwatch-attention-card-memory:mc1',
    ]);
  });

  testWidgets('propose-only targets are called out before applying', (
    tester,
  ) async {
    final stub = _VerdictStub();
    await _pumpPane(
      tester,
      stub: stub,
      proposals: [
        ReflectionProposal(
          id: 'rp2',
          type: 'project_instruction',
          target: 'CLAUDE.md',
          change: '# rule',
          justification: 'repeat miss',
          confidence: 0.6,
          source: 'turn:s2',
          status: 'pending',
          createdAt: now.subtract(const Duration(minutes: 1)),
        ),
      ],
    );

    expect(
      find.byKey(const ValueKey('overwatch-propose-only-reflection:rp2')),
      findsOneWidget,
    );
  });
}
