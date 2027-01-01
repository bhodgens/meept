import 'dart:math' show max, min;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/client_config_provider.dart';
import '../../theme/colors.dart';
import '../../widgets/tool_panel_shell.dart';
import 'settings_client_sections.dart';
import 'settings_daemon_sections.dart';
import 'settings_hub.dart';
import 'settings_model.dart';
import 'settings_surface_state.dart';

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
  const SettingsPage({super.key, this.sections, this.initialSectionId});

  /// Sections handed to [SettingsHub]; defaults to
  /// `[...clientSettingsSections(), ...daemonSettingsSections()]`.
  final List<SettingsSection>? sections;

  /// Optional section id to open at (first-run routing opens 'setup'). When
  /// null, a pending [initialSettingsSectionProvider] value is consumed.
  final String? initialSectionId;

  @override
  ConsumerState<SettingsPage> createState() => _SettingsPageState();
}

class _SettingsPageState extends ConsumerState<SettingsPage> {
  String? _initialSectionId;

  /// Hub state handed to [SettingsHub] so it survives palette-live remounts
  /// (D-01). Reset only when the settings route itself unmounts: a palette
  /// change disposes and re-inflates this State in the same frame, so the
  /// live-instance count never drops to zero for that case. R2-15: the count
  /// lives on the container-scoped [SettingsHubPersistedState], not a static.
  SettingsHubPersistedState? _hubState;

  @override
  void initState() {
    super.initState();
    final hubState = ref.read(settingsHubPersistedStateProvider);
    _hubState = hubState;
    hubState.pageMounted();
    final pending =
        widget.initialSectionId ?? ref.read(initialSettingsSectionProvider);
    _initialSectionId = pending;
    if (widget.initialSectionId == null && pending != null) {
      // One-shot: a later manual open of settings lands on the normal first
      // section.
      Future<void>.microtask(() {
        if (!mounted) return;
        ref.read(initialSettingsSectionProvider.notifier).state = null;
      });
    }
    // One load on mount so the hub shows stored values. The hub itself never
    // fires network on build.
    Future<void>.microtask(() {
      if (!mounted) return;
      ref.read(clientConfigProvider.notifier).load();
    });
  }

  @override
  void dispose() {
    final state = _hubState;
    if (state != null && state.pageUnmounted()) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        state.resetIfNoLivePages();
      });
    }
    super.dispose();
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
                  initialSectionId: _initialSectionId,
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
