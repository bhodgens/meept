// F8 (00T): search panel control types (leaf 07).
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F8 (search_panel_test.dart):
//   - the scope selector is a DropdownButton<SearchScope> with the 6 values
//     (no FilterChip chips),
//   - the semantic mode control is a Switch (no FilterChip),
//   - choosing a scope still runs the search with that scope,
//   - toggling the switch searches in keyword mode instead of semantic.
//
// RED today: scope + mode render as FilterChips.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/search/search_panel.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

class _StubSearchClient extends SdkApiClient {
  _StubSearchClient() : super(host: 'localhost', port: 8081);

  final List<({String query, SearchScope scope})> semanticCalls = [];
  final List<({String query, SearchScope scope})> keywordCalls = [];

  @override
  Future<SemanticSearchResults> searchSemantic({
    required String query,
    SearchScope scope = SearchScope.all,
    int limit = 20,
  }) async {
    semanticCalls.add((query: query, scope: scope));
    return const SemanticSearchResults(results: [], mode: 'semantic', err: '');
  }

  @override
  Future<SearchResults> searchWithScope({
    required String query,
    SearchScope scope = SearchScope.all,
  }) async {
    keywordCalls.add((query: query, scope: scope));
    return const SearchResults(results: []);
  }
}

Future<void> _pumpSearch(WidgetTester tester, _StubSearchClient client) async {
  tester.view.physicalSize = const Size(1200, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(home: Scaffold(body: SearchPanel())),
    ),
  );
  await tester.pump(const Duration(milliseconds: 50));
}

void main() {
  testWidgets('scope is one dropdown with the six SearchScope values', (
    tester,
  ) async {
    final client = _StubSearchClient();
    await _pumpSearch(tester, client);

    final dropdown = find.byType(DropdownButton<SearchScope>);
    expect(
      dropdown,
      findsOneWidget,
      reason: 'the search scope must be a DropdownButton<SearchScope>',
    );
    final widget = tester.widget<DropdownButton<SearchScope>>(dropdown);
    expect(widget.items, hasLength(SearchScope.values.length));
    expect(SearchScope.values, hasLength(6));

    // The old chips are gone.
    expect(find.byType(FilterChip), findsNothing);
  });

  testWidgets('semantic mode is a Switch', (tester) async {
    final client = _StubSearchClient();
    await _pumpSearch(tester, client);

    final switches = find.byType(Switch);
    expect(
      switches,
      findsOneWidget,
      reason: 'the semantic mode toggle must be a Switch',
    );
    expect(tester.widget<Switch>(switches).value, isTrue);
    // No semantic/keyword chip remains.
    expect(find.byType(FilterChip), findsNothing);
  });

  testWidgets('choosing a scope triggers the search with that scope', (
    tester,
  ) async {
    final client = _StubSearchClient();
    await _pumpSearch(tester, client);

    await tester.enterText(find.byType(TextField).first, 'hello');
    await tester.pump(const Duration(milliseconds: 350));
    await tester.pump(const Duration(milliseconds: 50));
    expect(client.semanticCalls, isNotEmpty);

    await tester.tap(find.byType(DropdownButton<SearchScope>));
    await tester.pumpAndSettle();
    await tester.tap(find.text('sessions').last);
    await tester.pumpAndSettle();

    expect(
      client.semanticCalls.last.scope,
      SearchScope.sessions,
      reason: 'picking sessions must search with scope sessions',
    );
    expect(client.semanticCalls.last.query, 'hello');
    final dropdown = tester.widget<DropdownButton<SearchScope>>(
      find.byType(DropdownButton<SearchScope>),
    );
    expect(dropdown.value, SearchScope.sessions);
  });

  testWidgets('toggling the semantic switch searches in keyword mode', (
    tester,
  ) async {
    final client = _StubSearchClient();
    await _pumpSearch(tester, client);

    await tester.tap(find.byType(Switch));
    await tester.pump();
    expect(tester.widget<Switch>(find.byType(Switch)).value, isFalse);

    await tester.enterText(find.byType(TextField).first, 'hello');
    await tester.pump(const Duration(milliseconds: 350));
    await tester.pump(const Duration(milliseconds: 50));

    expect(
      client.keywordCalls,
      isNotEmpty,
      reason: 'semantic off must run the keyword search path',
    );
    expect(client.keywordCalls.last.query, 'hello');
    expect(client.semanticCalls, isEmpty);
  });
}
