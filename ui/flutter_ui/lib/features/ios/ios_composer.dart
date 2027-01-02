import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../theme/colors.dart';
import '../chat/chat_input.dart';

/// C6 composer presentation modes.
///
/// docked: the full composer (icon rail + entry + mic + send).
/// tray:   collapsed to a 32pt bar (28pt landscape); tap restores docked.
/// peek:   hidden behind a 38pt floating pill; tap restores docked.
enum IosComposerMode { docked, tray, peek }

/// C6 composer mode state, default docked.
final iosComposerProvider = StateProvider<IosComposerMode>(
  (ref) => IosComposerMode.docked,
);

/// iOS composer (C6): wraps [ChatInput] with the docked / tray / peek modes
/// and a collapse chevron. Geometry (compact rail, filled entry, send/mic
/// sizing) is applied by [ChatInput] under `isIosPlatform`.
class IosComposer extends ConsumerStatefulWidget {
  const IosComposer({super.key, required this.sessionId});

  final String sessionId;

  @override
  ConsumerState<IosComposer> createState() => _IosComposerState();
}

class _IosComposerState extends ConsumerState<IosComposer> {
  void _setMode(IosComposerMode mode) {
    ref.read(iosComposerProvider.notifier).state = mode;
  }

  @override
  Widget build(BuildContext context) {
    final mode = ref.watch(iosComposerProvider);
    final landscape =
        MediaQuery.orientationOf(context) == Orientation.landscape;
    switch (mode) {
      case IosComposerMode.docked:
        return _buildDocked();
      case IosComposerMode.tray:
        return _buildTray(landscape);
      case IosComposerMode.peek:
        return _buildPeekPill();
    }
  }

  Widget _buildDocked() {
    final roles = CyberpunkColors.active;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerRight,
          child: Semantics(
            button: true,
            label: 'collapse composer',
            child: InkWell(
              key: const ValueKey('ios-composer-collapse'),
              onTap: () => _setMode(IosComposerMode.tray),
              onLongPress: () => _setMode(IosComposerMode.peek),
              borderRadius: BorderRadius.circular(4),
              child: SizedBox(
                width: 44,
                height: 30,
                child: Icon(
                  Icons.keyboard_arrow_down,
                  size: 16,
                  color: roles.textMuted,
                ),
              ),
            ),
          ),
        ),
        ChatInput(sessionId: widget.sessionId),
      ],
    );
  }

  Widget _buildTray(bool landscape) {
    final roles = CyberpunkColors.active;
    final barHeight = landscape ? 28.0 : 32.0;
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
      child: Semantics(
        button: true,
        label: 'open composer',
        child: GestureDetector(
          behavior: HitTestBehavior.opaque,
          onTap: () => _setMode(IosComposerMode.docked),
          child: Container(
            key: const ValueKey('ios-composer-tray'),
            height: barHeight,
            width: double.infinity,
            padding: const EdgeInsets.symmetric(horizontal: 10),
            decoration: BoxDecoration(
              color: roles.surface,
              borderRadius: BorderRadius.circular(6),
              border: Border.all(color: roles.border),
            ),
            child: Row(
              children: [
                Icon(Icons.edit_outlined, size: 13, color: roles.primary),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'composer',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontFamily: 'SourceCodePro',
                      fontSize: 11,
                      color: roles.textMuted,
                    ),
                  ),
                ),
                Icon(Icons.keyboard_arrow_up, size: 12, color: roles.textMuted),
              ],
            ),
          ),
        ),
      ),
    );
  }

  Widget _buildPeekPill() {
    final roles = CyberpunkColors.active;
    return Padding(
      padding: const EdgeInsets.only(right: 12, bottom: 14),
      child: Row(
        mainAxisAlignment: MainAxisAlignment.end,
        children: [
          Semantics(
            button: true,
            label: 'open composer',
            child: GestureDetector(
              behavior: HitTestBehavior.opaque,
              onTap: () => _setMode(IosComposerMode.docked),
              child: Container(
                key: const ValueKey('ios-composer-peek-pill'),
                height: 38,
                padding: const EdgeInsets.symmetric(horizontal: 14),
                decoration: BoxDecoration(
                  color: roles.primary,
                  borderRadius: BorderRadius.circular(99),
                  boxShadow: [
                    BoxShadow(
                      color: roles.background.withValues(alpha: 0.55),
                      blurRadius: 22,
                      offset: const Offset(0, 8),
                    ),
                  ],
                ),
                child: Row(
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Icon(Icons.edit, size: 14, color: roles.background),
                    const SizedBox(width: 6),
                    Text(
                      'compose',
                      style: TextStyle(
                        fontFamily: 'SourceCodePro',
                        fontSize: 11,
                        fontWeight: FontWeight.w700,
                        color: roles.background,
                      ),
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}
