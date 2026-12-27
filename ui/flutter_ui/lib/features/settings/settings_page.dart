import 'dart:math' show max, min;

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/client_config_provider.dart';
import '../../theme/colors.dart';
import '../../widgets/tool_panel_shell.dart';
import 'settings_client_sections.dart';
import 'settings_daemon_sections.dart';
import 'settings_hub.dart';
import 'settings_model.dart';

/// Shell-embedded settings host (leaf 01/02).
///
/// Rendered as a modal surface over the current screen: the route above it
/// is transparent and draws a dimmed barrier, so the app behind stays
/// visible but greyed out. The shared [ToolPanelShell] supplies the back
/// control (esc) that exits settings through the open panel's exit guard,
/// which [SettingsHub] registers while it holds unsaved edits.
///
/// Defaults to the client config sections (C2-backed through the hub's
/// default binding) followed by the daemon sections (orchestrator, config
/// files, users), and triggers one `clientConfigProvider.load()` on mount.
class SettingsPage extends ConsumerStatefulWidget {
  const SettingsPage({super.key, this.sections});

  /// Sections handed to [SettingsHub]; defaults to
  /// `[...clientSettingsSections(), ...daemonSettingsSections()]`.
  final List<SettingsSection>? sections;

  @override
  ConsumerState<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends ConsumerState<SettingsPage> {
  @override
  void initState() {
    super.initState();
    // One load on mount so the hub shows stored values. The hub itself never
    // fires network on build.
    Future<void>.microtask(() {
      if (!mounted) return;
      ref.read(clientConfigProvider.notifier).load();
    });
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return LayoutBuilder(
      builder: (context, constraints) {
        final width = min(1080.0, max(0.0, constraints.maxWidth - 48));
        final height = min(900.0, max(0.0, constraints.maxHeight - 48));
        return Center(
          child: Material(
            key: const ValueKey('settings-modal-surface'),
            color: palette.surface,
            elevation: 16,
            borderRadius: BorderRadius.circular(10),
            clipBehavior: Clip.antiAlias,
            child: SizedBox(
              width: width,
              height: max(320.0, height),
              child: ToolPanelShell(
                title: 'settings',
                icon: Icons.settings_outlined,
                child: SettingsHub(
                  sections:
                      widget.sections ??
                      <SettingsSection>[
                        ...clientSettingsSections(),
                        ...daemonSettingsSections(),
                      ],
                ),
              ),
            ),
          ),
        );
      },
    );
  }
}
