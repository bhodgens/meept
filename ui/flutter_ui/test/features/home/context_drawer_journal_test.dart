// The drawer changes tab's `pending | journal` switch and the accepted-diff
// journal (with per-entry revert) that lives there.
//
// WHY THIS FILE EXISTS: the 2026-12-30 retirement of the duplicate
// `changes` tools entry deleted `features/changes/changes_panel.dart`, which
// had been the ONLY home of the accepted-change journal and its per-entry
// revert. The drawer tab only reviewed PENDING changes, so the whole journal
// surface became unreachable. This pins the migration: the journal (and the
// revert that restores a pre-image) is now the drawer's second half, behind a
// two-way switch that DEFAULTS to `pending` and leaves every pending-review
// key and behaviour untouched.
//
// Pins:
//   * the switch defaults to `pending`, and the journal read is armed on the
//     SAME one-second activation timer as the pending reads (never at mount);
//   * one row per accepted entry: path, status word, accepted-at, and the
//     session only when the wire carries one;
//   * revert is CONFIRM-GATED and dispatched exactly once; the row leaves the
//     list on success and a one-line result reports what came back;
//   * an entry the wire marks terminal (reverted / expired / superseded)
//     offers NO revert action;
//   * the 503 `change journal not enabled` answer is a state (an honest line,
//     no retry loop), and empty / error / loading each render their own line;
//   * switching to the journal and back keeps the selected pending row.
import 'package:dio/dio.dart' show CancelToken;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/models/api_models.dart' show Session;
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../support/hermetic_sdk_client.dart';

/// Hermetic client for the journal half: scripted entries, scripted failures,
/// and call counters (the exactly-once pins read them).
class _JournalClient extends HermeticSdkClient {
  _JournalClient({List<Map<String, dynamic>>? entries, this.journalError})
    : entries = entries ?? const [],
      super(host: 'localhost', port: 8081);

  List<Map<String, dynamic>> entries;

  /// Thrown by the journal read when set (a 503 or a transport failure).
  SdkApiException? journalError;

  /// Scripted diff-bytes read (`GET /api/v1/changes/pending`).
  SdkApiException? pendingError;
  List<Map<String, dynamic>> pendingEntries = const [];
  int pendingReads = 0;

  int journalReads = 0;
  int? lastLimit;
  String? lastSessionId;
  final List<String> reverted = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    CancelToken? cancelToken,
  }) async {
    pendingReads++;
    final err = pendingError;
    if (err != null) throw err;
    return [
      for (final entry in pendingEntries) Map<String, dynamic>.from(entry),
    ];
  }

  @override
  Future<List<Map<String, dynamic>>> listChangesJournal({
    String? sessionId,
    int? limit,
  }) async {
    journalReads++;
    lastSessionId = sessionId;
    lastLimit = limit;
    final err = journalError;
    if (err != null) throw err;
    return [for (final entry in entries) Map<String, dynamic>.from(entry)];
  }

  @override
  Future<Map<String, dynamic>> revertJournalEntry(String id) async {
    reverted.add(id);
    final row = entries.where((e) => e['id'] == id).toList();
    return {'restored_path': row.isEmpty ? 'unknown' : row.single['file_path']};
  }
}

/// The drawer's changes tab reads the overwatch feed at activation; that
/// notifier talks to dio directly, so a hermetic client would leave a dio
/// timeout timer pending. This double answers the refresh locally (the tab's
/// journal read is what this suite is about).
class _QuietOverwatch extends OverwatchNotifier {
  _QuietOverwatch(super.client);

  int refreshes = 0;

  @override
  Future<bool?> refresh() async {
    refreshes++;
    return true;
  }
}

Session _session(String id) => Session(
  id: id,
  title: 'journal probe',
  createdAt: DateTime.utc(2026, 12, 30, 8),
);

/// One staged file as the attention feed names it
/// (`att:changes:<session>:<change id>`).
///
/// The question embeds the path in the lowercase form the real feed writes
/// (`internal/rpc/attention.go` changesAttentionItems), which is what lets the
/// drawer render a path before the registry bytes land.
ChangeCardModel _card(String sessionId, String changeId, String path) =>
    ChangeCardModel(
      id: 'att:changes:$sessionId:$changeId',
      question: 'accept the staged change to $path?',
      why: '1 added, 0 removed lines.',
      options: const [
        ChangeOption(key: 'A', label: 'accept change'),
        ChangeOption(key: 'B', label: 'reject change'),
      ],
    );

/// One accepted-entry row in the wire's own shape (journalListItem,
/// internal/comm/http/changes_handlers.go).
Map<String, dynamic> _entry({
  String id = 'j-1',
  String sessionId = 'sess-1',
  String path = 'ui/flutter_ui/lib/theme/a.dart',
  String appliedAt = '2026-12-30T15:12:00Z',
  List<String> changeIds = const ['chg-1'],
  int preImageSize = 512,
  Map<String, dynamic> extra = const {},
}) => {
  'id': id,
  'session_id': sessionId,
  'file_path': path,
  'post_sha': 'abcdef1234567890',
  'applied_at': appliedAt,
  'change_ids': changeIds,
  'pre_image_size': preImageSize,
  ...extra,
};

Future<ProviderContainer> _pump(
  WidgetTester tester, {
  required _JournalClient client,
  String? sessionId = 'sess-1',
  List<ChangeCardModel> cards = const [],
  bool activate = true,
  String? feedError,
}) async {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      overwatchProvider.overrideWith((ref) {
        final notifier = _QuietOverwatch(ref.watch(sdkClientProvider));
        if (feedError != null) {
          notifier.state = OverwatchState(
            attention: const [],
            isLoading: false,
            error: feedError,
          );
        }
        return notifier;
      }),
      changeCardsProvider.overrideWith((ref) => cards),
      if (sessionId != null)
        activeSessionProvider.overrideWith((ref) => _session(sessionId)),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(
            width: 340,
            child: ContextDrawer(
              tab: ContextTab.changes,
              onTab: (_) {},
              onClose: () {},
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
  if (activate) {
    // Fire the one-shot 1s activation timer (POL-05) and let the reads land.
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
  }
  return container;
}

/// Re-mount the drawer's changes tab on the SAME provider graph — exactly what
/// a tab switch does to the body (the container, and therefore the drawer
/// session's memory, survives; the body State does not).
Future<void> _remount(
  WidgetTester tester,
  ProviderContainer container, {
  bool activate = true,
}) async {
  await tester.pumpWidget(const SizedBox());
  await tester.pump();
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(
            width: 340,
            child: ContextDrawer(
              tab: ContextTab.changes,
              onTab: (_) {},
              onClose: () {},
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pump();
  if (activate) {
    await tester.pump(const Duration(seconds: 1));
    await tester.pump();
  }
}

/// Tap a `pending | journal` pill.
Future<void> _switchTo(WidgetTester tester, String mode) async {
  await tester.tap(find.byKey(ValueKey('drawer-changes-mode-$mode')));
  await tester.pump();
}

/// The drawer with a mutable TAB — the same contract the shell owns
/// (`guiDrawerTabProvider` + `onTab`), so a test can drive a real tab round
/// trip and watch what the changes body does with its own state.
class _TabHost extends StatefulWidget {
  const _TabHost();

  @override
  State<_TabHost> createState() => _TabHostState();
}

class _TabHostState extends State<_TabHost> {
  ContextTab tab = ContextTab.changes;

  @override
  Widget build(BuildContext context) => Scaffold(
    body: SizedBox(
      width: 340,
      child: ContextDrawer(
        tab: tab,
        onTab: (picked) => setState(() => tab = picked),
        onClose: () {},
      ),
    ),
  );
}

/// Tap a header pill (scrolling the horizontal strip to it first).
Future<void> _tapPill(WidgetTester tester, ContextTab tab) async {
  final pill = find.byKey(contextTabKey(tab));
  await tester.ensureVisible(pill);
  await tester.pump();
  await tester.tap(pill);
  await tester.pump();
}

/// Mount [_TabHost] against [client] and fire the one-shot activation timer.
Future<ProviderContainer> _pumpHost(
  WidgetTester tester, {
  required _JournalClient client,
  List<ChangeCardModel> cards = const [],
}) async {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      overwatchProvider.overrideWith(
        (ref) => _QuietOverwatch(ref.watch(sdkClientProvider)),
      ),
      changeCardsProvider.overrideWith((ref) => cards),
      activeSessionProvider.overrideWith((ref) => _session('sess-1')),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: _TabHost()),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(seconds: 1));
  await tester.pump();
  return container;
}

String _text(WidgetTester tester, String key) =>
    tester.widget<Text>(find.byKey(ValueKey(key))).data ?? '';

/// The switch pill's selected flag, read off the Semantics it publishes.
bool _selected(WidgetTester tester, String mode) {
  final semantics = tester.widget<Semantics>(
    find
        .ancestor(
          of: find.byKey(ValueKey('drawer-changes-mode-$mode')),
          matching: find.byType(Semantics),
        )
        .first,
  );
  return semantics.properties.selected ?? false;
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('drawer changes switch', () {
    testWidgets('defaults to pending; the journal read rides the 1s timer', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry()]);
      await _pump(tester, client: client, activate: false);

      // Mount frame: the pending half is showing and NOTHING has been read —
      // the activation contract forbids a mount-time HTTP call.
      expect(_selected(tester, 'pending'), isTrue);
      expect(_selected(tester, 'journal'), isFalse);
      expect(
        find.byKey(const ValueKey('drawer-changes-count')),
        findsOneWidget,
        reason: 'the pending half is the default view',
      );
      expect(client.journalReads, 0);

      // The 1s activation tick is where the journal read is armed.
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(client.journalReads, 1);
      expect(
        client.lastLimit,
        isNotNull,
        reason: 'the journal read must carry a bounded limit',
      );
      expect(client.lastSessionId, 'sess-1');
      expect(_selected(tester, 'pending'), isTrue);
    });

    testWidgets('switching back to pending keeps the selected pending row', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry()]);
      await _pump(
        tester,
        client: client,
        cards: [
          _card('sess-1', 'chg-1', 'lib/a.dart'),
          _card('sess-1', 'chg-2', 'lib/b.dart'),
        ],
      );

      // The first row is the implicit selection.
      expect(_text(tester, 'drawer-changes-detail-path'), 'lib/a.dart');

      await tester.tap(find.byKey(const ValueKey('drawer-change-row-chg-2')));
      await tester.pump();
      expect(_text(tester, 'drawer-changes-detail-path'), 'lib/b.dart');

      await _switchTo(tester, 'journal');
      expect(_selected(tester, 'journal'), isTrue);
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-changes-detail-path')),
        findsNothing,
        reason: 'the journal half must not render the pending detail pane',
      );

      await _switchTo(tester, 'pending');
      expect(_selected(tester, 'pending'), isTrue);
      expect(
        _text(tester, 'drawer-changes-detail-path'),
        'lib/b.dart',
        reason: 'the pending selection survives a round trip through journal',
      );
    });
  });

  group('drawer journal view', () {
    testWidgets('one row per accepted entry, with status, time and session', (
      tester,
    ) async {
      final client = _JournalClient(
        entries: [
          _entry(id: 'j-1', path: 'lib/a.dart'),
          _entry(
            id: 'j-2',
            path: 'lib/b.dart',
            appliedAt: '2026-12-29T09:05:00Z',
          ),
        ],
      );
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-2')),
        findsOneWidget,
      );
      expect(_text(tester, 'drawer-journal-path-j-1'), 'lib/a.dart');
      expect(_text(tester, 'drawer-journal-status-j-1'), 'accepted');
      expect(
        _text(tester, 'drawer-journal-meta-j-1'),
        contains('accepted 2026-12-30'),
      );
      expect(
        _text(tester, 'drawer-journal-meta-j-1'),
        contains('session sess-1'),
        reason: 'the session renders when the wire carries it',
      );
      expect(_text(tester, 'drawer-journal-count'), '2 accepted changes');
    });

    testWidgets('the session is omitted when the wire carries none', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry(sessionId: '')]);
      await _pump(tester, client: client, sessionId: null);
      await _switchTo(tester, 'journal');

      expect(
        _text(tester, 'drawer-journal-meta-j-1'),
        isNot(contains('session')),
      );
    });

    testWidgets('revert is confirm-gated and dispatched exactly once', (
      tester,
    ) async {
      final client = _JournalClient(
        entries: [
          _entry(id: 'j-1', path: 'lib/a.dart'),
          _entry(id: 'j-2', path: 'lib/b.dart'),
        ],
      );
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      // First tap only ARMS the confirm: nothing is dispatched.
      await tester.tap(find.byKey(const ValueKey('drawer-journal-revert-j-1')));
      await tester.pump();
      expect(client.reverted, isEmpty);
      expect(
        find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
      );

      // Confirming dispatches once.
      await tester.tap(
        find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
      );
      await tester.pump();
      await tester.pump();
      expect(client.reverted, ['j-1']);

      // The row STAYS — the daemon keeps the journal entry, so hiding it here
      // would hide the fact that the entry is still in the log. It now reads
      // `reverted` and offers no action; the sibling is untouched and the
      // one-line result says what the daemon restored.
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsOneWidget,
        reason: 'a reverted entry stays in the accepted log, marked reverted',
      );
      expect(_text(tester, 'drawer-journal-status-j-1'), 'reverted');
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
        reason: 'a reverted entry must not offer the revert again',
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-2')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-2')),
        findsOneWidget,
        reason: 'the sibling is still revertable',
      );
      expect(_text(tester, 'drawer-journal-result'), 'reverted: lib/a.dart');
      expect(_text(tester, 'drawer-journal-count'), '2 accepted changes');
    });

    testWidgets('a reverted entry stays reverted across a re-read: the wire '
        'has no status, so the drawer remembers', (tester) async {
      // The daemon's journal row is unchanged by a revert (`Journal.Revert`
      // restores the file; the row keeps reporting `accepted`), so a re-read
      // hands the entry back looking revertable. Without the drawer-session
      // memory the surface re-offered `revert` and the retry failed 409
      // (`changed since apply`).
      final client = _JournalClient(entries: [_entry(id: 'j-1')]);
      final container = await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      await tester.tap(find.byKey(const ValueKey('drawer-journal-revert-j-1')));
      await tester.pump();
      await tester.tap(
        find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
      );
      await tester.pump();
      await tester.pump();
      expect(client.reverted, ['j-1']);

      // Leave the tab and come back: the body is re-mounted (a fresh State,
      // the same provider graph), which is exactly what a tab switch does, and
      // it re-reads the journal — the wire hands the entry back as `accepted`.
      await _remount(tester, container);
      await _switchTo(tester, 'journal');
      expect(
        client.journalReads,
        greaterThanOrEqualTo(2),
        reason: 'the remounted tab re-reads the journal',
      );

      // The wire still says `accepted`; the row must still read `reverted`
      // with no action, and the retry that would 409 is not on offer.
      expect(_text(tester, 'drawer-journal-status-j-1'), 'reverted');
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
        reason: 'a locally reverted entry must never be offered again',
      );
      expect(
        _text(tester, 'drawer-journal-meta-j-1'),
        contains('reverted in this drawer session'),
        reason:
            'the row says WHO says it is reverted (the drawer, not the wire)',
      );
      expect(
        container.read(drawerChangesViewProvider).revertedIds,
        contains('j-1'),
      );
    });

    testWidgets('switching the active session drops the previous session\'s '
        'rows and re-reads for the new one', (tester) async {
      final client = _JournalClient(
        entries: [_entry(id: 'j-1', sessionId: 'sess-1')],
      );
      final container = await _pump(tester, client: client);
      await _switchTo(tester, 'journal');
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsOneWidget,
      );

      // The operator switches sessions: the old rows must go, and the read
      // must be re-issued for the new session — never left standing with a
      // live revert button under another session's header.
      client.entries = [_entry(id: 'j-9', sessionId: 'sess-2')];
      container.read(activeSessionProvider.notifier).state = _session('sess-2');
      await tester.pump();
      await tester.pump();

      // Nothing from session 1 is on screen, and the surface starts the new
      // session on its default half rather than inheriting the old view.
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsNothing,
        reason: 'session 1\'s accepted entry cannot survive the switch',
      );
      expect(client.lastSessionId, 'sess-2');
      expect(_selected(tester, 'pending'), isTrue);

      // Opening the journal for the NEW session reads it for that session.
      await _switchTo(tester, 'journal');
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-9')),
        findsOneWidget,
        reason: 'the new session\'s journal is what the surface shows',
      );
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsNothing,
      );
    });

    testWidgets('the session change also clears the locally-reverted memory', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry(id: 'j-1')]);
      final container = await _pump(tester, client: client);
      await _switchTo(tester, 'journal');
      await tester.tap(find.byKey(const ValueKey('drawer-journal-revert-j-1')));
      await tester.pump();
      await tester.tap(
        find.byKey(const ValueKey('drawer-journal-confirm-j-1')),
      );
      await tester.pump();
      await tester.pump();
      expect(
        container.read(drawerChangesViewProvider).revertedIds,
        contains('j-1'),
      );

      // Another session's journal entry with the SAME id is a different entry:
      // the mark belongs to the session that performed the revert.
      container.read(activeSessionProvider.notifier).state = _session('sess-2');
      await tester.pump();
      await tester.pump();
      expect(
        container.read(drawerChangesViewProvider).revertedIds,
        isEmpty,
        reason: 'a session switch recreates the drawer-session view',
      );
    });

    testWidgets('cancel disarms the confirm without dispatch', (tester) async {
      final client = _JournalClient(entries: [_entry(id: 'j-1')]);
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      await tester.tap(find.byKey(const ValueKey('drawer-journal-revert-j-1')));
      await tester.pump();
      await tester.tap(find.byKey(const ValueKey('drawer-journal-cancel-j-1')));
      await tester.pump();

      expect(client.reverted, isEmpty);
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsOneWidget,
      );
    });

    testWidgets('a terminal entry offers no revert action', (tester) async {
      final client = _JournalClient(
        entries: [
          _entry(id: 'j-1', extra: {'reverted': true}),
          _entry(id: 'j-2', extra: {'status': 'superseded'}),
          _entry(id: 'j-3'),
        ],
      );
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-1')),
        findsNothing,
        reason: 'the wire marked j-1 reverted; revert cannot be offered',
      );
      expect(_text(tester, 'drawer-journal-status-j-1'), 'reverted');
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-2')),
        findsNothing,
        reason: 'a superseded entry is terminal',
      );
      expect(_text(tester, 'drawer-journal-status-j-2'), 'superseded');
      expect(
        find.byKey(const ValueKey('drawer-journal-revert-j-3')),
        findsOneWidget,
        reason: 'a plain accepted entry stays revertable',
      );
    });

    testWidgets('empty journal says nothing accepted yet', (tester) async {
      final client = _JournalClient(entries: const []);
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      expect(_text(tester, 'drawer-journal-empty'), 'nothing accepted yet');
    });

    testWidgets('the 503 registry-off answer is an honest state, not a retry '
        'loop', (tester) async {
      final client = _JournalClient(
        journalError: SdkApiException(
          message: 'change journal not enabled',
          statusCode: 503,
        ),
      );
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      expect(
        _text(tester, 'drawer-journal-disabled'),
        'change journal not enabled',
      );
      expect(client.journalReads, 1);
      // Leaving and re-entering the journal half must NOT retry: one honest
      // read, no loop.
      await _switchTo(tester, 'pending');
      await _switchTo(tester, 'journal');
      expect(client.journalReads, 1);
      expect(
        _text(tester, 'drawer-journal-disabled'),
        'change journal not enabled',
      );
    });

    testWidgets('a failed read renders one bounded error line', (tester) async {
      final client = _JournalClient(
        journalError: SdkApiException(
          message:
              'journal list exploded\n'
              'a second line that must never reach the drawer',
          statusCode: 500,
        ),
      );
      await _pump(tester, client: client);
      await _switchTo(tester, 'journal');

      final line = _text(tester, 'drawer-journal-error');
      expect(line, startsWith('journal unavailable: journal list exploded'));
      expect(line, isNot(contains('second line')));
    });
  });

  // -------------------------------------------------------------------
  // the view survives the drawer re-mounting the body on a TAB switch
  // -------------------------------------------------------------------
  group('drawer changes view across tabs', () {
    testWidgets('changes -> branches -> changes keeps the selected row', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry()]);
      await _pumpHost(
        tester,
        client: client,
        cards: [
          _card('sess-1', 'chg-1', 'lib/a.dart'),
          _card('sess-1', 'chg-2', 'lib/b.dart'),
        ],
      );

      // The detail pane opens on the first row; pick the second.
      expect(_text(tester, 'drawer-changes-detail-path'), 'lib/a.dart');
      await tester.tap(find.byKey(const ValueKey('drawer-change-row-chg-2')));
      await tester.pump();
      expect(_text(tester, 'drawer-changes-detail-path'), 'lib/b.dart');

      // A tab round trip unmounts the changes body (`KeyedSubtree` per tab).
      // The selection lives in the drawer-session provider, so it comes back
      // instead of silently resetting to `pending` + the first row.
      await _tapPill(tester, ContextTab.branches);
      expect(find.byKey(contextTabBodyKey(ContextTab.changes)), findsNothing);
      await _tapPill(tester, ContextTab.changes);

      expect(
        _text(tester, 'drawer-changes-detail-path'),
        'lib/b.dart',
        reason: 'the row selected before the tab switch is still selected',
      );
      expect(_selected(tester, 'pending'), isTrue);
    });

    testWidgets('changes -> branches -> changes keeps the journal half', (
      tester,
    ) async {
      final client = _JournalClient(entries: [_entry(id: 'j-1')]);
      await _pumpHost(
        tester,
        client: client,
        cards: [_card('sess-1', 'chg-1', 'lib/a.dart')],
      );

      await _switchTo(tester, 'journal');
      expect(_selected(tester, 'journal'), isTrue);

      await _tapPill(tester, ContextTab.branches);
      await _tapPill(tester, ContextTab.changes);
      // The re-mounted body re-reads the journal on its own activation tick;
      // the HALF is the part that must survive, and it does (provider state).
      expect(
        _selected(tester, 'journal'),
        isTrue,
        reason:
            'the drawer must not fall back to `pending` after a tab '
            'round trip',
      );
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('drawer-journal-row-j-1')),
        findsOneWidget,
        reason: 'the surviving half renders its own rows once re-read',
      );
      expect(_text(tester, 'drawer-journal-status-j-1'), 'accepted');
    });

    testWidgets('pending half waits for activation before claiming nothing '
        'is pending (C-10)', (tester) async {
      final client = _JournalClient();
      await _pump(tester, client: client, activate: false);

      // Mount frame: the 1s activation read has not run yet.
      expect(find.byKey(const ValueKey('changes-empty')), findsNothing);
      expect(find.text('nothing pending for this session.'), findsNothing);
      expect(find.text('loading changes'), findsOneWidget);

      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(find.text('nothing pending for this session.'), findsOneWidget);
    });

    testWidgets('no active session reads no session selected, not nothing '
        'pending (C-10)', (tester) async {
      final client = _JournalClient();
      await _pump(tester, client: client, sessionId: null);

      expect(find.byKey(const ValueKey('changes-empty')), findsOneWidget);
      expect(find.text('no session selected.'), findsOneWidget);
      expect(find.text('nothing pending for this session.'), findsNothing);
    });

    testWidgets('a diff-bytes read failure is shown with a retry and not '
        'memoized (C-06)', (tester) async {
      final client = _JournalClient()
        ..pendingError = SdkApiException(
          message: 'changes store offline',
          statusCode: 500,
        );
      await _pump(
        tester,
        client: client,
        cards: [_card('sess-1', 'chg-1', 'lib/a.dart')],
      );

      expect(client.pendingReads, greaterThanOrEqualTo(1));
      expect(
        find.byKey(const ValueKey('drawer-changes-diff-error')),
        findsOneWidget,
      );
      expect(
        find.textContaining('diff unavailable: changes store offline'),
        findsOneWidget,
      );
      expect(find.text('no diff bytes for this file yet'), findsNothing);
      expect(
        find.byKey(const ValueKey('drawer-changes-diff-retry')),
        findsOneWidget,
      );

      // The registry recovers; the retry re-reads and renders the diff.
      client.pendingError = null;
      client.pendingEntries = [
        {
          'id': 'chg-1',
          'file_path': 'lib/a.dart',
          'diff': '@@ -1 +1 @@\n+added line',
        },
      ];
      await tester.tap(find.byKey(const ValueKey('drawer-changes-diff-retry')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('drawer-changes-diff-error')),
        findsNothing,
      );
      final body = tester.widget<SelectableText>(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-diff')),
          matching: find.byType(SelectableText),
        ),
      );
      expect(body.data, contains('+added line'));
    });

    testWidgets('a failed re-read keeps cached diff visible with the error '
        'and retry (R1-10/R2-09)', (tester) async {
      final client = _JournalClient()
        ..pendingEntries = [
          {
            'id': 'chg-1',
            'file_path': 'lib/a.dart',
            'diff': '@@ -1 +1 @@\n+added line',
          },
        ];
      await _pump(
        tester,
        client: client,
        cards: [_card('sess-1', 'chg-1', 'lib/a.dart')],
      );

      expect(
        find.byKey(const ValueKey('drawer-changes-diff-error')),
        findsNothing,
      );
      final body = tester.widget<SelectableText>(
        find.descendant(
          of: find.byKey(const ValueKey('drawer-changes-diff')),
          matching: find.byType(SelectableText),
        ),
      );
      expect(body.data, contains('+added line'));

      // A later re-read (triggered by accept) fails: the cached diff stays
      // visible AND the error + retry are surfaced above it.
      client.pendingError = SdkApiException(
        message: 'changes store offline',
        statusCode: 500,
      );
      await tester.tap(find.byKey(const ValueKey('drawer-change-accept')));
      await tester.pumpAndSettle();

      expect(
        find.byKey(const ValueKey('drawer-changes-diff-error')),
        findsOneWidget,
        reason: 'a stale failure must stay visible over cached diffs',
      );
      expect(
        find.byKey(const ValueKey('drawer-changes-diff-retry')),
        findsOneWidget,
      );
      final texts = tester
          .widgetList<SelectableText>(
            find.descendant(
              of: find.byKey(const ValueKey('drawer-changes-diff')),
              matching: find.byType(SelectableText),
            ),
          )
          .map((w) => w.data ?? '')
          .toList();
      expect(
        texts.any((t) => t.contains('+added line')),
        isTrue,
        reason: 'the error banner must not mask the cached diff',
      );
    });

    testWidgets('a failed feed poll with rows loaded is marked stale (C-05)', (
      tester,
    ) async {
      final client = _JournalClient();
      await _pump(
        tester,
        client: client,
        cards: [_card('sess-1', 'chg-1', 'lib/a.dart')],
        feedError: 'feed down',
      );

      expect(
        find.byKey(const ValueKey('drawer-change-row-chg-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('drawer-changes-stale')),
        findsOneWidget,
      );
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('drawer-changes-stale')))
            .data,
        'stale - last refresh failed: feed down',
      );
    });
  });
}
