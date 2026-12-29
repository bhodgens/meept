// SEC-3 (#512) pins: providers that capture the API key at construction must
// watch the storage identity revision so a key rotation or clear rebuilds
// them instead of keeping the stale bearer token.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/agents_list_tab.dart';
import 'package:meept_ui/features/kanban/kanban_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/storage_service.dart';

/// Minimal StorageService stand-in driving identityRevision + listeners.
class _FakeStorage implements StorageService {
  _FakeStorage({this.key = 'key-one'});

  String? key;
  int _revision = 0;
  final List<void Function()> _listeners = [];

  @override
  String? getApiKey() => key;

  @override
  String? getApiHost() => 'localhost';

  @override
  int? getApiPort() => 8081;

  @override
  int get identityRevision => _revision;

  @override
  void addIdentityListener(void Function() listener) =>
      _listeners.add(listener);

  @override
  void removeIdentityListener(void Function() listener) =>
      _listeners.remove(listener);

  void rotate(String? next) {
    key = next;
    _revision++;
    for (final listener in List<void Function()>.of(_listeners)) {
      listener();
    }
  }

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

void main() {
  test('SEC-3: kanbanServiceProvider rebuilds on key rotation and clear', () {
    final storage = _FakeStorage(key: 'kanban-key-one');
    final container = ProviderContainer(
      overrides: [storageProvider.overrideWithValue(storage)],
    );
    addTearDown(container.dispose);

    final first = container.read(kanbanServiceProvider);

    storage.rotate('kanban-key-two');
    final second = container.read(kanbanServiceProvider);
    expect(
      identical(first, second),
      isFalse,
      reason: 'rotating the API key must rebuild the kanban bridge',
    );

    storage.rotate(null);
    final third = container.read(kanbanServiceProvider);
    expect(
      identical(second, third),
      isFalse,
      reason: 'clearing the API key must rebuild the kanban bridge',
    );
  });

  test('SEC-3: voiceServiceProvider rebuilds on key rotation and clear', () {
    final storage = _FakeStorage(key: 'voice-key-one');
    final container = ProviderContainer(
      overrides: [storageProvider.overrideWithValue(storage)],
    );
    addTearDown(container.dispose);

    final first = container.read(voiceServiceProvider);

    storage.rotate('voice-key-two');
    final second = container.read(voiceServiceProvider);
    expect(
      identical(first, second),
      isFalse,
      reason: 'rotating the API key must rebuild the voice client',
    );

    storage.rotate(null);
    final third = container.read(voiceServiceProvider);
    expect(
      identical(second, third),
      isFalse,
      reason: 'clearing the API key must rebuild the voice client',
    );
  });
}
