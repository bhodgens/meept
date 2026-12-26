import 'dart:async';
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Transient status message shown by the StatusBar. Auto-clears after
/// 2.5 seconds. Null = no message (status bar renders normal content).
final statusMessageProvider = StateProvider<String?>((ref) => null);

/// Anything that can READ [statusMessageProvider]: a [WidgetRef] from a live
/// widget, or a raw [ProviderContainer] wrapper (the new-session modal pops
/// before its create resolves, so its auto-clear Timer must survive the
/// widget's disposal — see `new_session_modal.dart` `_ContainerRef`).
abstract class StatusMessageReader {
  T read<T>(ProviderListenable<T> provider);
}

/// [WidgetRef] already exposes `read`, so it conforms implicitly.
class _WidgetRefReader implements StatusMessageReader {
  _WidgetRefReader(this._ref);
  final WidgetRef _ref;
  @override
  T read<T>(ProviderListenable<T> provider) => _ref.read(provider);
}

/// Show a transient message. Auto-clears after 2.5 seconds.
void showStatusMessage(Object readerOrRef, String message) {
  final reader = readerOrRef is WidgetRef
      ? _WidgetRefReader(readerOrRef)
      : readerOrRef as StatusMessageReader;
  reader.read(statusMessageProvider.notifier).state = message;
  Timer(const Duration(milliseconds: 2500), () {
    // Only clear if the same message is still showing (don't clobber a
    // newer message).
    if (reader.read(statusMessageProvider) == message) {
      reader.read(statusMessageProvider.notifier).state = null;
    }
  });
}
