import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../widgets/tool_panel_shell.dart';
import 'settings_hub.dart';
import 'settings_model.dart';

/// Shell-embedded settings host (leaf 01).
///
/// Rendered inside the rail shell's centre pane so the rail, top bar and
/// footer stay mounted while `/settings` is open. The shared [ToolPanelShell]
/// supplies the back control (esc) that returns to the previous route through
/// the open panel's exit guard, which [SettingsHub] registers while it holds
/// unsaved edits.
///
/// [sections] and the value binder are wired by later leaves once the client
/// and daemon catalogues exist.
class SettingsPage extends ConsumerStatefulWidget {
  const SettingsPage({super.key, this.sections = const <SettingsSection>[]});

  /// Sections handed to [SettingsHub].
  final List<SettingsSection> sections;

  @override
  ConsumerState<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends ConsumerState<SettingsPage> {
  @override
  Widget build(BuildContext context) {
    return ToolPanelShell(
      title: 'settings',
      icon: Icons.settings_outlined,
      child: SettingsHub(sections: widget.sections),
    );
  }
}
