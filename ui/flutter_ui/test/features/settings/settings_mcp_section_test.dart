// Widget tests for the mcp servers settings section: list render, enable
// toggle, add dialog submit, edit prefill with masked secrets, delete
// confirmation, polling and error display.
//
// The fake extends HermeticSdkClient (never SdkApiClient directly) per the
// sdk_fake_surface_test guard, and overrides only the five MCP methods.

import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_mcp_section.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/command_menu.dart';

import '../../support/hermetic_sdk_client.dart';

Map<String, dynamic> _entry({
  required String name,
  bool enabled = true,
  String type = 'stdio',
  String state = 'active',
  int requests = 0,
  int errors = 0,
  String lastError = '',
  Map<String, dynamic> extraConfig = const <String, dynamic>{},
}) {
  return <String, dynamic>{
    'config': <String, dynamic>{
      'name': name,
      'enabled': enabled,
      'type': type,
      ...extraConfig,
    },
    'stats': <String, dynamic>{
      'state': state,
      'requests': requests,
      'errors': errors,
      'last_error': lastError,
    },
  };
}

class _FakeMcpClient extends HermeticSdkClient {
  _FakeMcpClient() : super(host: 'localhost', port: 8081);

  bool failList = false;
  bool failToggle = false;
  bool failCreate = false;
  bool failUpdate = false;
  bool failDelete = false;
  Completer<void>? toggleGate;

  int listCalls = 0;
  final List<Map<String, dynamic>> toggleCalls = <Map<String, dynamic>>[];
  final List<Map<String, dynamic>> createCalls = <Map<String, dynamic>>[];
  final List<Map<String, dynamic>> updateCalls = <Map<String, dynamic>>[];
  final List<String> deleteCalls = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listMcpServers() async {
    listCalls++;
    if (failList) {
      throw SdkApiException(message: 'daemon unreachable', statusCode: 503);
    }
    return super.listMcpServers();
  }

  @override
  Future<Map<String, dynamic>> setMcpServerEnabled(
    String name,
    bool enabled,
  ) async {
    toggleCalls.add(<String, dynamic>{'name': name, 'enabled': enabled});
    if (toggleGate != null && !toggleGate!.isCompleted) {
      await toggleGate!.future;
    }
    if (failToggle) {
      throw SdkApiException(message: 'daemon said no', statusCode: 500);
    }
    return super.setMcpServerEnabled(name, enabled);
  }

  @override
  Future<Map<String, dynamic>> createMcpServer(
    Map<String, dynamic> config,
  ) async {
    createCalls.add(Map<String, dynamic>.from(config));
    if (failCreate) {
      throw SdkApiException(message: 'server already exists', statusCode: 409);
    }
    return super.createMcpServer(config);
  }

  @override
  Future<Map<String, dynamic>> updateMcpServer(
    String name,
    Map<String, dynamic> config,
  ) async {
    updateCalls.add(<String, dynamic>{
      'name': name,
      'config': Map<String, dynamic>.from(config),
    });
    if (failUpdate) {
      throw SdkApiException(message: 'update rejected', statusCode: 400);
    }
    return super.updateMcpServer(name, config);
  }

  @override
  Future<void> deleteMcpServer(String name) async {
    deleteCalls.add(name);
    if (failDelete) {
      throw SdkApiException(message: 'delete rejected', statusCode: 500);
    }
    return super.deleteMcpServer(name);
  }
}

Future<void> _pumpSection(WidgetTester tester, _FakeMcpClient client) async {
  tester.view.physicalSize = const Size(1400, 1200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: McpServersSection())),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// Unmounts the section so its 5 second poll timer is cancelled before the
/// test framework checks for pending timers.
Future<void> _unmount(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox.shrink());
  await tester.pump();
}

Future<void> _tapKey(WidgetTester tester, String key) async {
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget, reason: 'control "$key" must exist');
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

Future<void> _enterKey(WidgetTester tester, String key, String text) async {
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget, reason: 'field "$key" must exist');
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.enterText(finder, text);
  await tester.pumpAndSettle();
}

String _fieldText(WidgetTester tester, String key) {
  return tester.widget<TextField>(find.byKey(ValueKey(key))).controller?.text ??
      '';
}

void main() {
  testWidgets('lists servers sorted by name with state words and counts', (
    tester,
  ) async {
    final client = _FakeMcpClient();
    client.mcpServers.addAll(<Map<String, dynamic>>[
      _entry(
        name: 'zeta',
        enabled: false,
        state: 'disabled',
        requests: 3,
        errors: 1,
        extraConfig: <String, dynamic>{'description': 'zeta tools'},
      ),
      _entry(
        name: 'alpha',
        state: 'active',
        requests: 10,
        errors: 0,
        extraConfig: <String, dynamic>{'description': 'alpha tools'},
      ),
      _entry(
        name: 'beta',
        state: 'error',
        requests: 5,
        errors: 2,
        lastError: 'boom',
        extraConfig: <String, dynamic>{'description': 'beta tools'},
      ),
    ]);
    await _pumpSection(tester, client);

    expect(find.byKey(const ValueKey('mcp-servers-section')), findsOneWidget);
    expect(find.byKey(const ValueKey('mcp-add-server')), findsOneWidget);

    final alpha = find.byKey(const ValueKey('mcp-server-row-alpha'));
    final beta = find.byKey(const ValueKey('mcp-server-row-beta'));
    final zeta = find.byKey(const ValueKey('mcp-server-row-zeta'));
    expect(alpha, findsOneWidget);
    expect(beta, findsOneWidget);
    expect(zeta, findsOneWidget);

    // Sorted by name: alpha, beta, zeta top to bottom.
    final alphaY = tester.getTopLeft(alpha).dy;
    final betaY = tester.getTopLeft(beta).dy;
    final zetaY = tester.getTopLeft(zeta).dy;
    expect(alphaY, lessThan(betaY));
    expect(betaY, lessThan(zetaY));

    expect(
      find.descendant(of: alpha, matching: find.text('active')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: alpha, matching: find.text('alpha tools')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: alpha, matching: find.text('10 requests, 0 errors')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: beta, matching: find.text('error')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: beta, matching: find.text('last error: boom')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: zeta, matching: find.text('disabled')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: zeta, matching: find.text('3 requests, 1 errors')),
      findsOneWidget,
    );
    // Switch reflects the enabled flag.
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('mcp-server-enabled-alpha')),
          )
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('mcp-server-enabled-zeta')))
          .value,
      isFalse,
    );
    expect(find.byKey(const ValueKey('mcp-server-edit-alpha')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('mcp-server-delete-alpha')),
      findsOneWidget,
    );

    await _unmount(tester);
  });

  testWidgets('toggling a server sends the new enabled flag and updates the '
      'row', (tester) async {
    final client = _FakeMcpClient();
    client.mcpServers.add(_entry(name: 'alpha', state: 'active'));
    await _pumpSection(tester, client);

    await _tapKey(tester, 'mcp-server-enabled-alpha');

    expect(client.toggleCalls, <Map<String, dynamic>>[
      <String, dynamic>{'name': 'alpha', 'enabled': false},
    ]);
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('mcp-server-enabled-alpha')),
          )
          .value,
      isFalse,
    );
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('mcp-server-row-alpha')),
        matching: find.text('disabled'),
      ),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('mcp-error')), findsNothing);

    await _unmount(tester);
  });

  testWidgets('a failed toggle reverts the switch and shows the daemon error', (
    tester,
  ) async {
    final client = _FakeMcpClient()..failToggle = true;
    client.mcpServers.add(_entry(name: 'alpha', state: 'active'));
    await _pumpSection(tester, client);

    await _tapKey(tester, 'mcp-server-enabled-alpha');

    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('mcp-server-enabled-alpha')),
          )
          .value,
      isTrue,
      reason: 'the optimistic toggle reverts on failure',
    );
    final error = find.byKey(const ValueKey('mcp-error'));
    expect(error, findsOneWidget);
    expect(
      find.textContaining('could not change alpha: daemon said no'),
      findsOneWidget,
    );
    expect(find.textContaining('SdkApiException'), findsNothing);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('mcp-server-row-alpha')),
        matching: find.text('active'),
      ),
      findsOneWidget,
    );

    await _unmount(tester);
  });

  testWidgets('add server dialog builds the snake_case config and refreshes '
      'the list', (tester) async {
    final client = _FakeMcpClient();
    await _pumpSection(tester, client);
    expect(
      find.textContaining('no mcp servers configured yet'),
      findsOneWidget,
    );

    await _tapKey(tester, 'mcp-add-server');
    expect(find.text('add server'), findsWidgets);
    expect(find.byKey(const ValueKey('mcp-form-name')), findsOneWidget);
    // stdio is the default transport, so command shows and url is hidden.
    expect(find.byKey(const ValueKey('mcp-form-command')), findsOneWidget);
    expect(find.byKey(const ValueKey('mcp-form-url')), findsNothing);

    await _enterKey(tester, 'mcp-form-name', 'new-srv');
    // Switch type from stdio to http.
    await _tapKey(tester, 'mcp-form-type');
    await tester.tap(find.text('http').last);
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('mcp-form-url')), findsOneWidget);
    expect(find.byKey(const ValueKey('mcp-form-command')), findsNothing);

    await _enterKey(tester, 'mcp-form-url', 'https://example.test/mcp');
    await _enterKey(tester, 'mcp-form-env', 'TOKEN=secret\nOTHER=***');
    await _enterKey(
      tester,
      'mcp-form-headers',
      'Authorization: Bearer abc\nX-Api-Key: ***',
    );
    await _enterKey(tester, 'mcp-form-description', 'new tools');
    await _enterKey(tester, 'mcp-form-category', 'qa');
    await _enterKey(tester, 'mcp-form-allowed-tools', 'read, write');
    await _enterKey(tester, 'mcp-form-denied-tools', 'delete');
    await _enterKey(tester, 'mcp-form-rate-limit-rps', '5');
    await _enterKey(tester, 'mcp-form-rate-limit-burst', '10');
    await _tapKey(tester, 'mcp-form-allow-private');

    await _tapKey(tester, 'mcp-form-save');

    expect(client.createCalls, hasLength(1));
    final config = client.createCalls.single;
    expect(config['name'], 'new-srv');
    expect(config['enabled'], isTrue);
    expect(config['type'], 'http');
    expect(config['url'], 'https://example.test/mcp');
    expect(config.containsKey('command'), isFalse);
    expect(config['env'], <String, dynamic>{'TOKEN': 'secret', 'OTHER': '***'});
    expect(config['headers'], <String, dynamic>{
      'Authorization': 'Bearer abc',
      'X-Api-Key': '***',
    });
    expect(config['description'], 'new tools');
    expect(config['category'], 'qa');
    expect(config['allowed_tools'], <String>['read', 'write']);
    expect(config['denied_tools'], <String>['delete']);
    expect(config['rate_limit_rps'], 5.0);
    expect(config['rate_limit_burst'], 10);
    expect(config['allow_private'], isTrue);

    // Dialog closed and the refreshed list shows the new server row.
    expect(find.byKey(const ValueKey('mcp-form-name')), findsNothing);
    expect(
      find.byKey(const ValueKey('mcp-server-row-new-srv')),
      findsOneWidget,
    );

    await _unmount(tester);
  });

  testWidgets('edit dialog prefills masked secrets and sends them back '
      'unchanged', (tester) async {
    final client = _FakeMcpClient();
    client.mcpServers.add(
      _entry(
        name: 'gh',
        type: 'stdio',
        state: 'active',
        requests: 7,
        errors: 1,
        extraConfig: <String, dynamic>{
          'command': <String>['npx', '-y', 'server-gh'],
          'env': <String, dynamic>{'GITHUB_TOKEN': '***'},
          'headers': <String, dynamic>{'Authorization': '***'},
          'description': 'github tools',
          'category': 'dev',
          'allowed_tools': <String>['a'],
          'denied_tools': <String>['b'],
          'rate_limit_rps': 2.5,
          'rate_limit_burst': 4,
          'allow_private': true,
          'install_hint': 'npm i -g server-gh',
        },
      ),
    );
    await _pumpSection(tester, client);

    await _tapKey(tester, 'mcp-server-edit-gh');
    expect(find.text('edit server'), findsWidgets);

    // Name is immutable in edit mode and prefilled.
    final nameField = tester.widget<TextField>(
      find.byKey(const ValueKey('mcp-form-name')),
    );
    expect(nameField.controller!.text, 'gh');
    expect(nameField.enabled, isFalse);

    expect(_fieldText(tester, 'mcp-form-command'), 'npx -y server-gh');
    expect(_fieldText(tester, 'mcp-form-env'), 'GITHUB_TOKEN=***');
    expect(_fieldText(tester, 'mcp-form-headers'), 'Authorization: ***');
    expect(_fieldText(tester, 'mcp-form-description'), 'github tools');
    expect(_fieldText(tester, 'mcp-form-category'), 'dev');
    expect(_fieldText(tester, 'mcp-form-allowed-tools'), 'a');
    expect(_fieldText(tester, 'mcp-form-denied-tools'), 'b');
    expect(_fieldText(tester, 'mcp-form-rate-limit-rps'), '2.5');
    expect(_fieldText(tester, 'mcp-form-rate-limit-burst'), '4');
    expect(
      tester
          .widget<MeeptSelect<String>>(
            find.byKey(const ValueKey('mcp-form-type')),
          )
          .value,
      'stdio',
    );
    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('mcp-form-allow-private')))
          .value,
      isTrue,
    );

    // Edit only the description; leave the masked env/headers lines alone.
    await _enterKey(tester, 'mcp-form-description', 'updated github tools');
    await _tapKey(tester, 'mcp-form-save');

    expect(client.updateCalls, hasLength(1));
    final call = client.updateCalls.single;
    expect(call['name'], 'gh');
    final config = Map<String, dynamic>.from(call['config'] as Map);
    expect(config['name'], 'gh');
    expect(config['enabled'], isTrue);
    expect(config['type'], 'stdio');
    expect(config['command'], <String>['npx', '-y', 'server-gh']);
    // Masked secrets go back exactly as the daemon sent them.
    expect(config['env'], <String, dynamic>{'GITHUB_TOKEN': '***'});
    expect(config['headers'], <String, dynamic>{'Authorization': '***'});
    expect(config['description'], 'updated github tools');
    expect(config['category'], 'dev');
    expect(config['allowed_tools'], <String>['a']);
    expect(config['denied_tools'], <String>['b']);
    expect(config['rate_limit_rps'], 2.5);
    expect(config['rate_limit_burst'], 4);
    expect(config['allow_private'], isTrue);
    expect(config['install_hint'], 'npm i -g server-gh');

    expect(find.byKey(const ValueKey('mcp-form-name')), findsNothing);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('mcp-server-row-gh')),
        matching: find.text('updated github tools'),
      ),
      findsOneWidget,
    );

    await _unmount(tester);
  });

  testWidgets('delete asks for confirmation and removes the server only on '
      'confirm', (tester) async {
    final client = _FakeMcpClient();
    client.mcpServers.add(_entry(name: 'alpha'));
    await _pumpSection(tester, client);

    await _tapKey(tester, 'mcp-server-delete-alpha');
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(find.text('delete server?'), findsOneWidget);
    expect(find.textContaining('remove alpha'), findsOneWidget);

    await _tapKey(tester, 'mcp-delete-cancel');
    expect(client.deleteCalls, isEmpty);
    expect(find.byKey(const ValueKey('mcp-server-row-alpha')), findsOneWidget);

    await _tapKey(tester, 'mcp-server-delete-alpha');
    await _tapKey(tester, 'mcp-delete-confirm');

    expect(client.deleteCalls, <String>['alpha']);
    expect(find.byKey(const ValueKey('mcp-server-row-alpha')), findsNothing);
    expect(
      find.textContaining('no mcp servers configured yet'),
      findsOneWidget,
    );

    await _unmount(tester);
  });

  testWidgets('list load failure shows the daemon error and retry recovers', (
    tester,
  ) async {
    final client = _FakeMcpClient()..failList = true;
    await _pumpSection(tester, client);

    expect(
      find.textContaining('could not load mcp servers: daemon unreachable'),
      findsOneWidget,
    );

    client.failList = false;
    client.mcpServers.add(_entry(name: 'alpha'));
    await tester.tap(find.widgetWithText(OutlinedButton, 'retry'));
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('mcp-server-row-alpha')), findsOneWidget);
    await _unmount(tester);
  });

  testWidgets('form save failure stays open with the daemon message inline', (
    tester,
  ) async {
    final client = _FakeMcpClient()..failCreate = true;
    await _pumpSection(tester, client);

    await _tapKey(tester, 'mcp-add-server');
    await _enterKey(tester, 'mcp-form-name', 'dup');
    await _tapKey(tester, 'mcp-form-save');

    expect(find.byKey(const ValueKey('mcp-form-name')), findsOneWidget);
    final error = find.byKey(const ValueKey('mcp-form-error'));
    expect(error, findsOneWidget);
    expect(tester.widget<Text>(error).data, 'server already exists');
    expect(tester.widget<Text>(error).data, isNot(contains('SdkApiException')));
    expect(client.mcpServers, isEmpty);

    client.failCreate = false;
    await _tapKey(tester, 'mcp-form-save');
    expect(find.byKey(const ValueKey('mcp-form-name')), findsNothing);
    expect(client.createCalls, hasLength(2));
    expect(find.byKey(const ValueKey('mcp-server-row-dup')), findsOneWidget);

    await _unmount(tester);
  });

  testWidgets('empty name blocks save with an inline error', (tester) async {
    final client = _FakeMcpClient();
    await _pumpSection(tester, client);
    await _tapKey(tester, 'mcp-add-server');
    await _tapKey(tester, 'mcp-form-save');

    expect(client.createCalls, isEmpty);
    expect(find.byKey(const ValueKey('mcp-form-name')), findsOneWidget);
    expect(find.text('enter a server name'), findsOneWidget);

    await _tapKey(tester, 'mcp-form-cancel');
    expect(find.byKey(const ValueKey('mcp-form-name')), findsNothing);
    await _unmount(tester);
  });

  testWidgets('polls every five seconds and skips a poll while a write is in '
      'flight', (tester) async {
    final client = _FakeMcpClient();
    client.mcpServers.add(_entry(name: 'alpha', state: 'active'));
    await _pumpSection(tester, client);
    expect(find.byKey(const ValueKey('mcp-server-row-beta')), findsNothing);

    // A poll picks up a server added on the daemon side.
    client.mcpServers.add(_entry(name: 'beta', state: 'inactive'));
    await tester.pump(const Duration(seconds: 5));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('mcp-server-row-beta')), findsOneWidget);

    // While a toggle write is in flight, the poll is skipped.
    client.toggleGate = Completer<void>();
    final loadsBeforeWrite = client.listCalls;
    await tester.tap(find.byKey(const ValueKey('mcp-server-enabled-alpha')));
    await tester.pump();
    client.mcpServers.add(_entry(name: 'gamma', state: 'inactive'));
    await tester.pump(const Duration(seconds: 5));
    await tester.pump();
    expect(client.listCalls, loadsBeforeWrite);
    expect(find.byKey(const ValueKey('mcp-server-row-gamma')), findsNothing);

    client.toggleGate!.complete();
    await tester.pumpAndSettle();
    // The next poll after the write finishes refreshes the list.
    await tester.pump(const Duration(seconds: 5));
    await tester.pumpAndSettle();
    expect(client.listCalls, greaterThan(loadsBeforeWrite));
    expect(find.byKey(const ValueKey('mcp-server-row-gamma')), findsOneWidget);

    await _unmount(tester);
  });
}
