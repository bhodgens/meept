// Combined attention queue — merge/order + source-loading pins.
//
// Two groups:
//  * `mergeAttentionRows` (pure): one ordered list over feed items, memory
//    claims and reflection proposals — newest first by the timestamp each
//    source carries, timestamp-less rows last, read-only feed rows below
//    actionable ones.
//  * `combinedAttentionProvider` / `attentionSourcesProvider`: the merged
//    provider still answers when a side source is empty/failing, and the
//    loader parses both queues through the verbs their features own.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/memory/memory_claim.dart';
import 'package:meept_ui/features/overwatch/attention_combined_provider.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/reflection/reflection_models.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;

import '../../support/hermetic_sdk_client.dart';

final DateTime _now = DateTime.utc(2026, 12, 30, 12);

AttentionItem _feed(
  String id, {
  String kind = 'task_approval',
  int ageSecs = 600,
  bool live = true,
}) {
  return AttentionItem(
    id: id,
    kind: kind,
    projectId: 'alpha',
    goalId: 'g-$id',
    planId: 'p-$id',
    taskId: 't-$id',
    stepId: '',
    question: 'question for $id?',
    why: 'why line for $id',
    options: live
        ? const [
            AttentionOption(key: 'A', label: 'approve'),
            AttentionOption(key: 'B', label: 'reject'),
          ]
        : const [AttentionOption(key: 'A', label: 'acknowledge')],
    recommendation: null,
    evidence: const [],
    createdAt: '',
    ageSecs: ageSecs,
    resolve: live
        ? const AttentionResolve(rpc: 'task.approve', params: {})
        : const AttentionResolve(rpc: '', params: {}),
  );
}

MemoryClaim _claim(String id, {DateTime? at}) => MemoryClaim(
  id: id,
  content: 'claim $id content',
  category: 'testing',
  confidence: 0.8,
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
  target: '.meept/skills/$id/SKILL.md',
  change: '# $id',
  justification: 'why $id',
  confidence: 0.7,
  source: 'turn:s1',
  status: status,
  createdAt: at,
);

void main() {
  group('mergeAttentionRows (order + origin)', () {
    test('one list, newest first, across all three origins', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', ageSecs: 600)], // 10m old
        claims: [_claim('c1', at: _now.subtract(const Duration(minutes: 1)))],
        proposals: [
          _proposal('r1', at: _now.subtract(const Duration(minutes: 4))),
        ],
        now: _now,
      );
      expect(rows.map((r) => r.id).toList(), [
        'memory:c1', // 1m — newest
        'reflection:r1', // 4m
        'a', // 10m
      ]);
      expect(rows.map((r) => r.origin).toList(), [
        AttentionOrigin.memory,
        AttentionOrigin.reflection,
        AttentionOrigin.attention,
      ]);
    });

    test('a source without a timestamp sorts last and reports none', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', ageSecs: 60)],
        claims: [
          _claim('c1'),
          _claim('c2', at: DateTime.utc(2026)),
        ],
        proposals: const [],
        now: _now,
      );
      expect(rows.last.id, 'memory:c1');
      expect(rows.last.at, isNull);
      expect(rows.last.ageSecs, isNull, reason: 'no invented age');
      // The timestamped claim keeps its age computed from `now`.
      final timed = rows.firstWhere((r) => r.id == 'memory:c2');
      expect(timed.ageSecs, isNotNull);
    });

    test('read-only feed rows sink below actionable rows', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', kind: 'blocked', ageSecs: 5, live: false)],
        claims: [_claim('c1', at: _now.subtract(const Duration(hours: 3)))],
        proposals: const [],
        now: _now,
      );
      // Freshest row overall, but nothing on it can be pressed.
      expect(rows.first.id, 'memory:c1');
      expect(rows.last.id, 'a');
      expect(rows.last.readOnly, isTrue);
    });

    test('each origin keeps its own id space and verb pair', () {
      final rows = mergeAttentionRows(
        feed: [_feed('att:task_approval:a')],
        claims: [_claim('c1', at: _now)],
        proposals: [_proposal('r1', at: _now)],
        now: _now,
      );
      final byId = {for (final r in rows) r.id: r};
      expect(
        byId.keys,
        containsAll(['att:task_approval:a', 'memory:c1', 'reflection:r1']),
      );
      expect(byId['memory:c1']!.verbs.map((v) => v.label), [
        'promote',
        'reject',
      ]);
      expect(byId['memory:c1']!.verbs.first.kind, AttentionVerdict.accept);
      expect(byId['reflection:r1']!.verbs.map((v) => v.label), [
        'apply',
        'skip',
      ]);
      expect(byId['reflection:r1']!.verbs.last.kind, AttentionVerdict.reject);
      // Feed rows carry no verb pair: their options carry resolve envelopes.
      expect(byId['att:task_approval:a']!.verbs, isEmpty);
      expect(byId['att:task_approval:a']!.sourceId, 'att:task_approval:a');
      expect(byId['memory:c1']!.sourceId, 'c1');
      expect(byId['reflection:r1']!.sourceId, 'r1');
    });

    test(
      'applied/skipped proposals and the legacy kinds stay out of scope',
      () {
        final rows = mergeAttentionRows(
          feed: const [],
          claims: const [],
          proposals: [_proposal('r1', at: _now, status: 'applied')],
          now: _now,
        );
        expect(rows, isEmpty, reason: 'only pending proposals are asks');
      },
    );

    test('feed kind + ref line mirror the feed payload', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a')],
        claims: const [],
        proposals: const [],
        now: _now,
      );
      expect(rows.single.kindLabel, 'task approval');
      expect(rows.single.ref, 'ref g-a · t-a');
      expect(rows.single.ageSecs, 600, reason: "feed keeps the server's age");
    });
  });

  group('combinedAttentionProvider / attentionSourcesProvider', () {
    test('merges feed + loaded claims + loaded proposals', () async {
      final client = _SourceStub(
        claims: [
          {
            'id': 'c1',
            'content': 'claim one',
            'category': 'testing',
            'metadata': {'status': 'auto', 'confidence': 0.9},
            'created_at': _now.toIso8601String(),
          },
        ],
        proposals: [
          {
            'id': 'r1',
            'type': 'skill_create',
            'target': '.meept/skills/x/SKILL.md',
            'justification': 'recurring',
            'status': 'pending',
            'created_at': _now.toIso8601String(),
          },
          // Already verdict-ed: not an ask.
          {
            'id': 'r2',
            'type': 'skill_create',
            'target': '.meept/skills/y/SKILL.md',
            'justification': '',
            'status': 'applied',
            'created_at': _now.toIso8601String(),
          },
        ],
      );
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => client),
          attentionProvider.overrideWithValue([_feed('a')]),
        ],
      );
      addTearDown(container.dispose);

      await container.read(attentionSourcesProvider.notifier).load();
      final combined = container.read(combinedAttentionProvider);

      expect(combined.total, 3);
      expect(combined.countOf(AttentionOrigin.attention), 1);
      expect(combined.countOf(AttentionOrigin.memory), 1);
      expect(combined.countOf(AttentionOrigin.reflection), 1);
      expect(combined.memoryError, isNull);
      expect(combined.reflectionError, isNull);
      final memory = combined.rows.firstWhere(
        (r) => r.origin == AttentionOrigin.memory,
      );
      expect(memory.title, 'claim one');
      expect(memory.why, contains('confidence 0.90'));
      expect(client.queueCalls, 1);
    });

    test(
      'a failing side source is named, never thrown, and keeps the feed',
      () async {
        final client = _SourceStub(failQueue: true, failProposals: true);
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWith((_) => client),
            attentionProvider.overrideWithValue([_feed('a')]),
          ],
        );
        addTearDown(container.dispose);

        await container.read(attentionSourcesProvider.notifier).load();
        final combined = container.read(combinedAttentionProvider);

        expect(combined.memoryError, isNotNull);
        expect(combined.reflectionError, isNotNull);
        expect(combined.total, 1, reason: 'the feed still renders');
        expect(combined.rows.single.origin, AttentionOrigin.attention);
      },
    );

    test('concurrent loads join one in-flight request', () async {
      final client = _SourceStub();
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
      );
      addTearDown(container.dispose);

      final notifier = container.read(attentionSourcesProvider.notifier);
      await Future.wait([notifier.load(), notifier.load(), notifier.load()]);
      expect(client.queueCalls, 1);
      expect(client.proposalCalls, 1);
    });
  });
}

/// Stub with the two side-source reads; everything else is the hermetic base.
class _SourceStub extends HermeticSdkClient {
  _SourceStub({
    this.claims = const [],
    this.proposals = const [],
    this.failQueue = false,
    this.failProposals = false,
  });

  final List<Map<String, dynamic>> claims;
  final List<Map<String, dynamic>> proposals;
  final bool failQueue;
  final bool failProposals;

  int queueCalls = 0;
  int proposalCalls = 0;

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async {
    queueCalls++;
    if (failQueue) throw StateError('memory.reviewQueue unavailable');
    return {'auto_claims': claims, 'total': claims.length};
  }

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async {
    proposalCalls++;
    if (failProposals) throw StateError('reflection unavailable');
    return proposals;
  }
}
