import 'package:flutter/material.dart';
import 'package:flutter_form_builder/flutter_form_builder.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../services/sdk_client.dart';
import '../../services/storage_service.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/palette_provider.dart';
import '../../theme/theme_default.dart';
import '../../theme/typography.dart';
import '../../core/constants.dart';
import '../../providers/providers.dart';
import '../../providers/tool_exit_guard.dart';
import 'settings_inputs.dart';
import 'orchestrator_config_editor.dart';
import 'client_prefs_editor.dart';
import 'main_config_editor.dart';
import 'discard_edits_dialog.dart';
import 'users_panel.dart';
import '../../widgets/error_banner.dart';
import '../../widgets/tool_panel_shell.dart';

/// Widget key for the generic (client/models/menubar) config text field,
/// exposed so tests can target it without leaning on hint text or widget
/// order. Mirrors main_config_editor.dart's key constants.
const Key settingsConfigTextKey = ValueKey('settings-config-text');

/// Form field names used throughout the settings panel.
class SettingsFields {
  static const String daemonHost = 'daemon_host';
  static const String daemonPort = 'daemon_port';
  static const String theme = 'theme';
  static const String apiKey = 'api_key';
  static const String sttEnabled = 'stt_enabled';
  static const String sttEngine = 'stt_engine';
  static const String sttLanguage = 'stt_language';
  static const String sttAutoSend = 'stt_auto_send';
  static const String modifierKey = 'modifier_key';
}

/// Settings panel - edit configuration files and connection settings.
///
/// Uses [FormBuilder] with [formz] validators for structured form state.
/// The panel is divided into four sections:
///   1. Connection (daemon host, port, theme)
///   2. API token (keychain-backed)
///   3. Speech-to-text (engine, language, auto-send)
///   4. Config file editor (client/models/menubar JSON5)
class SettingsPanel extends ConsumerStatefulWidget {
  const SettingsPanel({super.key});

  @override
  ConsumerState<SettingsPanel> createState() => _SettingsPanelState();
}

class _SettingsPanelState extends ConsumerState<SettingsPanel> {
  final _formKey = GlobalKey<FormBuilderState>();

  String _selectedConfig = 'client';
  String _configContent = '';
  bool _isLoading = true;
  bool _isSaving = false;
  bool _isSavingConnection = false;
  String? _error;
  bool _hasChanges = false;
  bool _programmaticUpdate = false;

  /// Unsaved meept.json5 edits, reported by [MainConfigEditor] through its
  /// `onDirtyChanged` callback. The panel's own [_hasChanges] only tracks
  /// the generic (client/models/menubar) editor, so the chip guard must
  /// consult this too.
  bool _mainConfigDirty = false;

  /// Unsaved orchestrator-block edits, reported by [OrchestratorConfigEditor]
  /// through its `onDirtyChanged` callback. That block is written to the same
  /// meept.json5 this panel guards, so a dirty orchestrator editor is a config
  /// edit like any other and the exit guard must ask about it too.
  bool _orchestratorDirty = false;

  /// The connection form's field values as of the last load/save.
  ///
  /// The form's dirty state is derived by comparing the live form values
  /// against this baseline rather than by latching `FormBuilder.onChanged`:
  /// that callback also fires while the fields register and while the stored
  /// api token is pre-filled, which are not user edits.
  Map<String, dynamic>? _savedConnectionValues;

  bool _apiKeyObscured = true;
  String? _apiKeyStatus;
  bool _isUsingDefaultKey = false;

  late final SdkApiClient _client;
  late final TextEditingController _configController;

  /// The one closure this panel hands out as its exit veto.
  ///
  /// Stored once so the registration can prove it still owns the shared
  /// registration when it is released: [ToolExitGuardRegistry.release] only
  /// clears the guard it was given.
  late final ToolExitGuard _exitGuard = _guardExit;

  /// Where this panel registered. Held here so dispose can release without
  /// touching `ref` once the element is gone.
  late final ToolExitGuardRegistry _exitGuardRegistry = ref.read(
    toolExitGuardProvider,
  );

  final Map<String, String> _configLabels = {
    'client': 'client.json5',
    'models': 'models.json5',
    'menubar': 'menubar.json5',
    // The daemon's main config. Editable via GET/POST /api/v1/config/main
    // when the GUI runs on the same host as the daemon (loopback writes).
    'main': 'meept.json5',
  };

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _configController = TextEditingController(text: _configContent);
    // Publish the guard for every path that can leave this panel: the
    // hamburger menu's tool switch and a home tab switch consult the shared
    // registry, the way the shared back control and esc consult it through
    // ToolPanelShell.
    _exitGuardRegistry.register(_exitGuard);
    _loadApiKey();
    _loadConfig();
    // The connection form's fields come straight from storage, so its loaded
    // state is only observable once the first frame has built it: capture the
    // baseline there, and it is the 'save connection' button (not the form
    // wiring) that moves it from then on.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _captureConnectionBaseline();
    });
  }

  @override
  void dispose() {
    // Only this panel's own registration is dropped, so a guard a newer
    // panel registered stays in place.
    _exitGuardRegistry.release(_exitGuard);
    _configController.dispose();
    super.dispose();
  }

  // ---------------------------------------------------------------------------
  // Data loading
  // ---------------------------------------------------------------------------

  Future<void> _loadApiKey() async {
    final apiKey = await StorageService.instance.getApiKeyAsync();
    if (mounted) {
      setState(() {
        _apiKeyStatus = apiKey != null && apiKey.isNotEmpty
            ? 'token configured'
            : 'no token configured';
        // Surface a warning when the resolved key is the well-known dev
        // default -- operators should generate their own via
        // `meept token generate --save` to avoid silent auth with a known key.
        _isUsingDefaultKey =
            apiKey != null &&
            apiKey.isNotEmpty &&
            AppConstants.defaultApiKey.isNotEmpty &&
            apiKey == AppConstants.defaultApiKey;
      });
      // Pre-fill the form field once the form is built.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _formKey.currentState?.fields != null) {
          _formKey.currentState?.patchValue({
            SettingsFields.apiKey: apiKey ?? '',
          });
        }
      });
    }
  }

  Future<void> _loadConfig() async {
    // The main config editor owns its own fetch: GET /api/v1/config/main
    // returns the file path and writable flag alongside the text, and a
    // save must surface the daemon's json5/loopback error verbatim.
    if (_selectedConfig == 'main') return;
    setState(() {
      _isLoading = true;
      _error = null;
    });
    try {
      String content;
      switch (_selectedConfig) {
        case 'client':
          content = await _client.getClientConfig();
        case 'models':
          content = await _client.getModelsConfig();
        case 'menubar':
          content = await _client.getMenubarConfig();
        default:
          content = '';
      }
      if (mounted) {
        _programmaticUpdate = true;
        setState(() {
          _configContent = content;
          _configController.text = content;
          _isLoading = false;
          _hasChanges = false;
        });
        _programmaticUpdate = false;
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = e.toString();
          _isLoading = false;
        });
      }
    }
  }

  // ---------------------------------------------------------------------------
  // Persistence
  // ---------------------------------------------------------------------------

  Future<void> _saveConnectionSettings() async {
    if (!_formKey.currentState!.saveAndValidate()) return;

    setState(() => _isSavingConnection = true);
    try {
      final storage = StorageService.instance;
      final host =
          _formKey.currentState!.value[SettingsFields.daemonHost] as String?;
      // The field's valueTransformer converts back to int (8081 fallback).
      final port =
          _formKey.currentState!.value[SettingsFields.daemonPort] as int?;
      final theme =
          _formKey.currentState!.value[SettingsFields.theme] as String?;
      final modifierKey =
          _formKey.currentState!.value[SettingsFields.modifierKey] as String?;

      if (host != null && host.isNotEmpty) await storage.setApiHost(host);
      if (port != null) await storage.setApiPort(port);
      // Persist the ui variant under its own 'ui_theme' key. The legacy
      // setTheme call is kept so initStoredTheme()'s fallback (which only
      // honors legacy values naming a known variant) keeps resolving for
      // older builds that never wrote ui_theme.
      if (theme != null) await storage.setUiTheme(theme);
      if (theme != null && AppPalette.palettes.containsKey(theme)) {
        await storage.setTheme(theme);
      }
      if (modifierKey != null) await storage.setModifierKey(modifierKey);

      // What was just persisted is the new baseline: the connection form is
      // no longer holding unsaved edits.
      _captureConnectionBaseline();

      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('connection settings saved'),
            backgroundColor: CyberpunkColors.greenSuccess,
            duration: const Duration(seconds: 2),
          ),
        );
      }
    } catch (e) {
      if (mounted) {
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: Text('failed to save: $e'),
            backgroundColor: CyberpunkColors.redAlert,
            duration: const Duration(seconds: 3),
          ),
        );
      }
    } finally {
      if (mounted) setState(() => _isSavingConnection = false);
    }
  }

  /// Live-swap the app palette as soon as a new theme is selected (before
  /// save). Updates both the Riverpod state (rebuilds MaterialApp via
  /// appThemeProvider) and the static CyberpunkColors forwarding layer so
  /// direct color call-sites follow immediately.
  void _onThemeChanged(String value) {
    applyTheme(ref, value);
  }

  Future<void> _saveApiKey() async {
    final apiKey =
        (_formKey.currentState?.value[SettingsFields.apiKey] as String?) ?? '';
    final trimmed = apiKey.trim();
    await StorageService.instance.setApiKey(trimmed);
    if (mounted) {
      setState(() {
        _apiKeyStatus = trimmed.isNotEmpty
            ? 'token configured'
            : 'no token configured';
        _isUsingDefaultKey =
            trimmed.isNotEmpty &&
            AppConstants.defaultApiKey.isNotEmpty &&
            trimmed == AppConstants.defaultApiKey;
      });
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: const Text('api token saved to keychain'),
          backgroundColor: CyberpunkColors.greenSuccess,
          duration: const Duration(seconds: 2),
        ),
      );
    }
  }

  Future<void> _saveConfig() async {
    setState(() => _isSaving = true);
    try {
      switch (_selectedConfig) {
        case 'client':
          await _client.saveClientConfig(_configContent);
        case 'models':
          await _client.saveModelsConfig(_configContent);
        case 'menubar':
          await _client.saveMenubarConfig(_configContent);
      }
      if (mounted) {
        setState(() {
          _isSaving = false;
          _hasChanges = false;
          _error = null;
        });
        _showSaveSuccess();
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _isSaving = false;
          _error = e.toString();
        });
      }
    }
  }

  void _showSaveSuccess() {
    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: const Text('config saved successfully'),
        backgroundColor: CyberpunkColors.greenSuccess,
        duration: const Duration(seconds: 2),
      ),
    );
  }

  // ---------------------------------------------------------------------------
  // Build
  // ---------------------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final storage = StorageService.instance;
    // Material wrapper: the dropdown's ListTiles need a Material ancestor for
    // ink splashes; a bare colored Container triggers framework assertions.
    return Material(
      color: CyberpunkColors.darkGray,
      child: ToolPanelShell(
        title: 'settings',
        icon: Icons.settings,
        // The shared back control and esc both ask this before leaving (the
        // shell asks the same closure the registry holds), so unsaved
        // meept.json5 edits - from either of its two editors here - the
        // client/models/menubar editor and the connection form are never
        // dropped silently.
        exitGuard: _exitGuard,
        actions: [
          if (_isSaving)
            SizedBox(
              width: 16,
              height: 16,
              child: CircularProgressIndicator(
                strokeWidth: 2,
                valueColor: AlwaysStoppedAnimation<Color>(
                  CyberpunkColors.orangePrimary,
                ),
              ),
            ),
        ],
        header: _buildConfigBar(),
        child: ListView(
          padding: EdgeInsets.zero,
          children: [
            _buildConnectionSection(storage),
            const ClientPrefsEditor(),
            OrchestratorConfigEditor(
              onDirtyChanged: _onOrchestratorDirtyChanged,
            ),
            const UsersPanel(),
            if (_error != null)
              ErrorBanner(message: _error!, onDismiss: _loadConfig),
            _buildEditor(),
          ],
        ),
      ),
    );
  }

  /// Config-category chips plus the save control. Rendered by
  /// [ToolPanelShell] under the shared header row.
  Widget _buildConfigBar() {
    return Row(
      children: [
        ..._configLabels.entries.map((entry) {
          final isSelected = _selectedConfig == entry.key;
          return Padding(
            padding: const EdgeInsets.only(right: 4),
            child: ChoiceChip(
              label: Text(
                entry.value.toLowerCase(),
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontFamily: 'SourceCodePro',
                  fontSize: 10,
                ),
              ),
              selected: isSelected,
              selectedColor: CyberpunkColors.orangeDark,
              backgroundColor: CyberpunkColors.midGray.withValues(alpha: 0.2),
              labelStyle: TextStyle(
                color: isSelected
                    ? CyberpunkColors.orangeBright
                    : CyberpunkColors.lightGray,
              ),
              onSelected: (selected) {
                if (selected && _selectedConfig != entry.key) {
                  _switchConfig(entry.key);
                }
              },
            ),
          );
        }),
        const Spacer(),
        if (_hasChanges)
          ElevatedButton.icon(
            onPressed: _saveConfig,
            icon: const Icon(Icons.save, size: 16),
            label: const Text('save'),
            style: ElevatedButton.styleFrom(
              backgroundColor: CyberpunkColors.greenSuccess,
              foregroundColor: CyberpunkColors.black,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
            ),
          ),
      ],
    );
  }

  // ---------------------------------------------------------------------------
  // FormBuilder sections
  // ---------------------------------------------------------------------------

  Widget _buildConnectionSection(StorageService storage) {
    return FormBuilder(
      key: _formKey,
      initialValue: {
        SettingsFields.daemonHost: storage.getApiHost() ?? 'localhost',
        SettingsFields.daemonPort: (storage.getApiPort() ?? 8081).toString(),
        SettingsFields.theme:
            storage.getUiTheme() ??
            (AppPalette.palettes.containsKey(storage.getTheme() ?? '')
                ? storage.getTheme()!
                : kDefaultPaletteName),
        SettingsFields.apiKey: '',
        SettingsFields.sttEnabled: false,
        SettingsFields.sttEngine: 'native',
        SettingsFields.sttLanguage: 'en',
        SettingsFields.sttAutoSend: false,
        SettingsFields.modifierKey: storage.getModifierKey(),
      },
      child: _FormSections(
        apiKeyObscured: _apiKeyObscured,
        apiKeyStatus: _apiKeyStatus,
        isUsingDefaultKey: _isUsingDefaultKey,
        onToggleApiKeyObscure: () {
          setState(() => _apiKeyObscured = !_apiKeyObscured);
        },
        onSaveApiKey: _saveApiKey,
        onSaveConnection: _saveConnectionSettings,
        onThemeChanged: _onThemeChanged,
        isSavingConnection: _isSavingConnection,
      ),
    );
  }

  /// Mirror the main-config editor's dirty state so [_buildConfigBar] can
  /// warn before a chip switch discards unsaved meept.json5 edits.
  void _onMainConfigDirtyChanged(bool dirty) {
    if (!mounted || dirty == _mainConfigDirty) return;
    setState(() => _mainConfigDirty = dirty);
  }

  /// Mirror the orchestrator editor's dirty state the same way.
  void _onOrchestratorDirtyChanged(bool dirty) {
    if (!mounted || dirty == _orchestratorDirty) return;
    setState(() => _orchestratorDirty = dirty);
  }

  /// The connection fields the 'save connection' button persists.
  ///
  /// The speech-to-text section and the api-token field keep their own save
  /// controls (and the token is stored independently of the config files), so
  /// only these are part of the connection form's dirty state.
  static const List<String> _connectionFieldNames = [
    SettingsFields.daemonHost,
    SettingsFields.daemonPort,
    SettingsFields.theme,
    SettingsFields.modifierKey,
  ];

  /// Remember the connection form's current values as the saved baseline.
  ///
  /// Called once the form exists (its `initialValue` comes straight from
  /// storage) and again after every successful 'save connection'.
  void _captureConnectionBaseline() {
    final form = _formKey.currentState;
    if (form == null) return;
    _savedConnectionValues = {
      for (final name in _connectionFieldNames) name: form.instantValue[name],
    };
  }

  /// True while the connection form holds values that differ from the ones
  /// last loaded or saved.
  bool get _connectionDirty {
    final form = _formKey.currentState;
    final saved = _savedConnectionValues;
    if (form == null || saved == null) return false;
    for (final name in _connectionFieldNames) {
      if (form.instantValue[name] != saved[name]) return true;
    }
    return false;
  }

  /// True while the visible config file holds edits a chip switch would
  /// discard.
  ///
  /// Only the editors keyed to the selected chip are dropped by a switch: the
  /// orchestrator block and the connection form live in the same panel and
  /// stay mounted, so switching files cannot lose them.
  bool get _hasUnsavedFileEdits => _hasChanges || _mainConfigDirty;

  /// True while the panel holds edits that leaving it would drop.
  ///
  /// Every edit source counts: the generic file editor through [_hasChanges],
  /// meept.json5 through its whole-file editor, the orchestrator block in the
  /// same file, and the connection form. One predicate covers all of them so
  /// the exit guard cannot drift from what the panel actually holds.
  bool get _hasUnsavedConfigEdits =>
      _hasUnsavedFileEdits || _orchestratorDirty || _connectionDirty;

  /// What the exit warning names, so the user can tell which of the panel's
  /// four edit sources is about to be lost (meept.json5 has two independent
  /// editors here).
  String get _unsavedEditsLabel {
    final labels = <String>[
      if (_hasChanges) _configLabels[_selectedConfig]!,
      if (_mainConfigDirty) _configLabels['main']!,
      if (_orchestratorDirty) 'the orchestrator block in meept.json5',
      if (_connectionDirty) 'the connection form',
    ];
    return labels.isEmpty
        ? _configLabels[_selectedConfig]!
        : labels.join(' and ');
  }

  /// Switch the visible config file, warning first when the editors keyed to
  /// the current chip hold unsaved edits.
  Future<void> _switchConfig(String newConfig) async {
    if (_hasUnsavedFileEdits) {
      final discard = await showDiscardEditsDialog(
        context,
        message:
            'you have unsaved changes in ${_configLabels[_selectedConfig]}. '
            'discard?',
      );
      // Cancel (or any other dismissal) keeps the current file and its
      // edits exactly as they are.
      if (!discard || !mounted) return;
      // Reset both dirty sources: the discarded edits are gone, and the
      // editor that held them is about to be switched away from.
      setState(() {
        _selectedConfig = newConfig;
        _hasChanges = false;
        _mainConfigDirty = false;
      });
      await _loadConfig();
      return;
    }
    setState(() => _selectedConfig = newConfig);
    await _loadConfig();
  }

  /// Exit guard handed to [ToolPanelShell] (and registered in
  /// [toolExitGuardProvider]), which every exit path asks before it leaves
  /// the panel.
  ///
  /// Nothing pending exits immediately - one future tick, no dialog. With
  /// unsaved edits the user must confirm the loss; cancelling returns false,
  /// so the shell leaves the panel (and the editor state behind it) mounted.
  Future<bool> _guardExit() async {
    if (!_hasUnsavedConfigEdits) return true;
    return showDiscardEditsDialog(
      context,
      message:
          'you have unsaved changes in $_unsavedEditsLabel. '
          'leaving the panel discards them.',
      confirmLabel: 'discard and exit',
    );
  }

  Widget _buildEditor() {
    if (_selectedConfig == 'main') {
      // Whole-file JSON5 editor for meept.json5 — read + write via
      // GET/POST /api/v1/config/main, with dirty tracking, revert and a
      // reload that warns before discarding unsaved edits. It reports its
      // dirty state up so the chip guard can see it.
      return MainConfigEditor(onDirtyChanged: _onMainConfigDirtyChanged);
    }
    if (_isLoading) {
      return Center(
        child: SizedBox(
          width: 24,
          height: 24,
          child: CircularProgressIndicator(
            strokeWidth: 2,
            valueColor: AlwaysStoppedAnimation<Color>(
              CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      );
    }

    return Container(
      padding: const EdgeInsets.all(12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            '// ${_configLabels[_selectedConfig]}',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.midGray,
              fontFamily: 'SourceCodePro',
            ),
          ),
          const SizedBox(height: 8),
          SizedBox(
            height: 300,
            child: Container(
              decoration: BoxDecoration(
                color: CyberpunkColors.black,
                borderRadius: BorderRadius.circular(8),
                border: Border.all(color: CyberpunkColors.midGray),
              ),
              child: TextField(
                key: settingsConfigTextKey,
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontFamily: 'SourceCodePro',
                  height: 1.4,
                ),
                maxLines: null,
                expands: true,
                textAlignVertical: TextAlignVertical.top,
                onChanged: (value) {
                  if (_programmaticUpdate) return;
                  setState(() {
                    _configContent = value;
                    if (!_hasChanges) _hasChanges = true;
                  });
                },
                controller: _configController,
                decoration: InputDecoration(
                  hintText: '// edit configuration...',
                  hintStyle: TextStyle(
                    color: CyberpunkColors.midGray,
                    fontFamily: 'SourceCodePro',
                  ),
                  border: InputBorder.none,
                  contentPadding: const EdgeInsets.all(12),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

// =============================================================================
// _FormSections — the actual FormBuilder children extracted into a widget
// so that ConsumerState can still manage the non-form state (apiKeyObscured,
// apiKeyStatus, etc.).
// =============================================================================

class _FormSections extends StatelessWidget {
  final bool apiKeyObscured;
  final String? apiKeyStatus;
  final bool isUsingDefaultKey;
  final VoidCallback onToggleApiKeyObscure;
  final VoidCallback onSaveApiKey;
  final VoidCallback onSaveConnection;
  final ValueChanged<String> onThemeChanged;
  final bool isSavingConnection;

  const _FormSections({
    required this.apiKeyObscured,
    required this.apiKeyStatus,
    required this.isUsingDefaultKey,
    required this.onToggleApiKeyObscure,
    required this.onSaveApiKey,
    required this.onSaveConnection,
    required this.onThemeChanged,
    required this.isSavingConnection,
  });

  @override
  Widget build(BuildContext context) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _buildConnectionSection(context),
        _buildApiKeySection(context),
        _buildSttSection(context),
      ],
    );
  }

  // ---------------------------------------------------------------------------
  // Section: connection (daemon host, port, theme)
  // ---------------------------------------------------------------------------

  Widget _buildConnectionSection(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: CyberpunkColors.midGray)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // Section header
          Row(
            children: [
              Icon(Icons.cloud, color: CyberpunkColors.blueInfo, size: 16),
              const SizedBox(width: 8),
              Text(
                'connection',
                style: CyberpunkTypography.label.copyWith(
                  color: CyberpunkColors.blueInfo,
                ),
              ),
              const Spacer(),
              ElevatedButton(
                onPressed: isSavingConnection ? null : onSaveConnection,
                style: ElevatedButton.styleFrom(
                  backgroundColor: CyberpunkColors.orangePrimary,
                  foregroundColor: CyberpunkColors.black,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 16,
                    vertical: 8,
                  ),
                ),
                child: isSavingConnection
                    ? SizedBox(
                        width: 14,
                        height: 14,
                        child: CircularProgressIndicator(
                          strokeWidth: 2,
                          valueColor: AlwaysStoppedAnimation<Color>(
                            CyberpunkColors.black,
                          ),
                        ),
                      )
                    : const Text('save connection'),
              ),
            ],
          ),
          const SizedBox(height: 12),
          // Daemon host
          FormBuilderTextField(
            name: SettingsFields.daemonHost,
            decoration: InputDecoration(
              labelText: 'daemon host',
              labelStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              hintText: 'localhost or 192.168.1.10',
              prefixIcon: Icon(
                Icons.dns,
                color: CyberpunkColors.orangePrimary,
                size: 18,
              ),
              isDense: true,
              filled: true,
              fillColor: CyberpunkColors.black,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(
                  color: CyberpunkColors.orangePrimary,
                  width: 1.5,
                ),
              ),
              errorStyle: TextStyle(
                color: CyberpunkColors.redAlert,
                fontSize: 10,
              ),
            ),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
            ),
            validator: (value) => DaemonHostInput.dirty(value ?? '').error,
          ),
          const SizedBox(height: 10),
          // Daemon port
          FormBuilderTextField(
            name: SettingsFields.daemonPort,
            decoration: InputDecoration(
              labelText: 'daemon port',
              labelStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              hintText: '8081',
              prefixIcon: Icon(
                Icons.numbers,
                color: CyberpunkColors.orangePrimary,
                size: 18,
              ),
              isDense: true,
              filled: true,
              fillColor: CyberpunkColors.black,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(
                  color: CyberpunkColors.orangePrimary,
                  width: 1.5,
                ),
              ),
              errorStyle: TextStyle(
                color: CyberpunkColors.redAlert,
                fontSize: 10,
              ),
            ),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
            ),
            keyboardType: TextInputType.number,
            validator: (value) {
              final parsed = int.tryParse(value ?? '');
              if (parsed == null) return 'port must be a number';
              return DaemonPortInput.dirty(parsed).error;
            },
            valueTransformer: (value) => int.tryParse(value ?? '') ?? 8081,
          ),
          const SizedBox(height: 10),
          // Theme selection
          FormBuilderDropdown<String>(
            name: SettingsFields.theme,
            decoration: InputDecoration(
              labelText: 'theme',
              labelStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              prefixIcon: Icon(
                Icons.palette,
                color: CyberpunkColors.orangePrimary,
                size: 18,
              ),
              isDense: true,
              filled: true,
              fillColor: CyberpunkColors.black,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(
                  color: CyberpunkColors.orangePrimary,
                  width: 1.5,
                ),
              ),
            ),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
              color: CyberpunkColors.lightGray,
            ),
            dropdownColor: CyberpunkColors.darkGray,
            // Registry-driven (C4): one item per variant in the merged
            // palette registry, in tokens-file order — replacing the old
            // hard-coded 3-item list. Labels are lowercase variant names.
            items: [
              for (final name in paletteVariantNames)
                DropdownMenuItem(value: name, child: Text(name)),
            ],
            // Live swap: apply the palette immediately on selection, not
            // only when the section is saved. Persistence still happens in
            // _saveConnectionSettings via StorageService.setUiTheme.
            onChanged: (value) {
              if (value != null) onThemeChanged(value);
            },
          ),
          const SizedBox(height: 10),
          // Modifier key preference (LEGACY: shortcuts are ctrl-only now —
          // this field is kept for stored-pref compatibility and is ignored
          // by the shortcut layer; do not advertise cmd here.)
          FormBuilderDropdown<String>(
            name: SettingsFields.modifierKey,
            decoration: InputDecoration(
              labelText: 'modifier key for shortcuts (legacy, ctrl only)',
              labelStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              helperText: 'shortcuts use ctrl on all platforms (tui parity)',
              helperStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.midGray,
                fontSize: 9,
              ),
              prefixIcon: Icon(
                Icons.keyboard,
                color: CyberpunkColors.orangePrimary,
                size: 18,
              ),
              isDense: true,
              filled: true,
              fillColor: CyberpunkColors.black,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(
                  color: CyberpunkColors.orangePrimary,
                  width: 1.5,
                ),
              ),
            ),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
              color: CyberpunkColors.lightGray,
            ),
            dropdownColor: CyberpunkColors.darkGray,
            items: const [
              DropdownMenuItem(
                value: 'ctrl',
                child: Text('ctrl (all platforms)'),
              ),
              DropdownMenuItem(value: 'cmd', child: Text('cmd (macOS only)')),
            ],
          ),
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------------
  // Section: API token
  // ---------------------------------------------------------------------------

  Widget _buildApiKeySection(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: CyberpunkColors.midGray)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // Section header
          Row(
            children: [
              Icon(
                Icons.lock_outline,
                color: CyberpunkColors.greenSuccess,
                size: 16,
              ),
              const SizedBox(width: 8),
              Text(
                'api token (stored in macos keychain)',
                style: CyberpunkTypography.label.copyWith(
                  color: CyberpunkColors.greenSuccess,
                ),
              ),
              const Spacer(),
              if (apiKeyStatus != null)
                Text(
                  apiKeyStatus!,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.lightGray,
                    fontSize: 9,
                  ),
                ),
            ],
          ),
          const SizedBox(height: 8),
          FormBuilderTextField(
            name: SettingsFields.apiKey,
            obscureText: apiKeyObscured,
            decoration: InputDecoration(
              labelText: 'api token',
              labelStyle: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
              hintText: 'enter API token...',
              prefixIcon: Icon(
                Icons.key,
                color: CyberpunkColors.greenSuccess,
                size: 18,
              ),
              suffixIcon: IconButton(
                icon: Icon(
                  apiKeyObscured ? Icons.visibility : Icons.visibility_off,
                  color: CyberpunkColors.orangePrimary,
                  size: 18,
                ),
                onPressed: onToggleApiKeyObscure,
                tooltip: apiKeyObscured ? 'show token' : 'hide token',
              ),
              isDense: true,
              filled: true,
              fillColor: CyberpunkColors.black,
              border: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              enabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: CyberpunkColors.midGray),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(
                  color: CyberpunkColors.greenSuccess,
                  width: 1.5,
                ),
              ),
              errorStyle: TextStyle(
                color: CyberpunkColors.redAlert,
                fontSize: 10,
              ),
            ),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
            ),
            validator: (value) => ApiTokenInput.dirty(value ?? '').error,
          ),
          if (isUsingDefaultKey)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Container(
                padding: const EdgeInsets.symmetric(
                  horizontal: 10,
                  vertical: 6,
                ),
                decoration: BoxDecoration(
                  color: CyberpunkColors.redAlert.withValues(alpha: 0.12),
                  border: Border.all(
                    color: CyberpunkColors.redAlert.withValues(alpha: 0.5),
                  ),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Icon(
                      Icons.warning_amber,
                      size: 14,
                      color: CyberpunkColors.redAlert,
                    ),
                    const SizedBox(width: 6),
                    Expanded(
                      child: Text(
                        'using the default dev API key — '
                        'run `meept token generate --save` to set a unique key',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.redAlert,
                          fontSize: 10,
                        ),
                      ),
                    ),
                  ],
                ),
              ),
            ),
          const SizedBox(height: 8),
          Row(
            children: [
              ElevatedButton(
                onPressed: onSaveApiKey,
                style: ElevatedButton.styleFrom(
                  backgroundColor: CyberpunkColors.orangePrimary,
                  foregroundColor: CyberpunkColors.black,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 16,
                    vertical: 8,
                  ),
                ),
                child: const Text('save token'),
              ),
              const SizedBox(width: 12),
              Text(
                'run `meept token generate --save` in terminal to create a token',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.midGray,
                  fontSize: 9,
                ),
              ),
            ],
          ),
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------------
  // Section: speech-to-text
  // ---------------------------------------------------------------------------

  Widget _buildSttSection(BuildContext context) {
    // NOTE: this outer FormBuilderField and the inner FormBuilderSwitch both
    // register the name 'stt_enabled'. flutter_form_builder 9.x tolerates
    // registration (with a warning) but asserts on dispose. The switch is
    // renamed to a private key so only the outer field owns 'stt_enabled';
    // the switch writes through FormBuilder.of(context).fields[...]
    // instead of registering its own name.
    return FormBuilderField<bool>(
      name: SettingsFields.sttEnabled,
      builder: (FormFieldState<bool?> field) {
        final enabled = field.value ?? false;
        return InputDecorator(
          decoration: const InputDecoration(
            border: InputBorder.none,
            isDense: true,
            contentPadding: EdgeInsets.zero,
          ),
          child: Container(
            padding: const EdgeInsets.all(12),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(color: CyberpunkColors.midGray),
              ),
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                // Section header with switch
                Row(
                  children: [
                    Icon(
                      Icons.mic,
                      color: CyberpunkColors.orangePrimary,
                      size: 16,
                    ),
                    const SizedBox(width: 8),
                    Text(
                      'speech-to-text',
                      style: CyberpunkTypography.label.copyWith(
                        color: CyberpunkColors.orangePrimary,
                      ),
                    ),
                    const Spacer(),
                    // Wrapped in SizedBox: FormBuilderSwitch's InputDecorator
                    // is unbounded-width and throws inside a bare Row in the
                    // widget-test layout pass.
                    SizedBox(
                      width: 80,
                      child: FormBuilderSwitch(
                        name: '__stt_enabled_switch',
                        initialValue: enabled,
                        title: const SizedBox.shrink(),
                        activeColor: CyberpunkColors.orangePrimary,
                        inactiveTrackColor: CyberpunkColors.midGray,
                        controlAffinity: ListTileControlAffinity.leading,
                        decoration: const InputDecoration(
                          border: InputBorder.none,
                        ),
                        onChanged: (value) {
                          // Rebuild to show/hide sub-fields.
                          // FormBuilder handles state internally.
                        },
                      ),
                    ),
                  ],
                ),
                if (enabled) ...[
                  const SizedBox(height: 8),
                  // Engine selector
                  FormBuilderDropdown<String>(
                    name: SettingsFields.sttEngine,
                    decoration: InputDecoration(
                      labelText: 'engine',
                      labelStyle: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.lightGray,
                      ),
                      isDense: true,
                      filled: true,
                      fillColor: CyberpunkColors.black,
                      border: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(6),
                        borderSide: BorderSide(color: CyberpunkColors.midGray),
                      ),
                      enabledBorder: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(6),
                        borderSide: BorderSide(color: CyberpunkColors.midGray),
                      ),
                      focusedBorder: OutlineInputBorder(
                        borderRadius: BorderRadius.circular(6),
                        borderSide: BorderSide(
                          color: CyberpunkColors.orangePrimary,
                          width: 1.5,
                        ),
                      ),
                    ),
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontFamily: 'SourceCodePro',
                      color: CyberpunkColors.lightGray,
                    ),
                    dropdownColor: CyberpunkColors.darkGray,
                    items: ['native', 'whisper', 'parakeet']
                        .map(
                          (engine) => DropdownMenuItem(
                            value: engine,
                            child: Text(
                              engine.toLowerCase(),
                              style: CyberpunkTypography.bodySmall.copyWith(
                                fontFamily: 'SourceCodePro',
                              ),
                            ),
                          ),
                        )
                        .toList(),
                  ),
                  const SizedBox(height: 10),
                  // Language + auto-send row
                  Row(
                    children: [
                      Expanded(
                        child: FormBuilderTextField(
                          name: SettingsFields.sttLanguage,
                          decoration: InputDecoration(
                            labelText: 'language',
                            labelStyle: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.lightGray,
                            ),
                            hintText: 'en',
                            isDense: true,
                            filled: true,
                            fillColor: CyberpunkColors.black,
                            border: OutlineInputBorder(
                              borderRadius: BorderRadius.circular(6),
                              borderSide: BorderSide(
                                color: CyberpunkColors.midGray,
                              ),
                            ),
                            enabledBorder: OutlineInputBorder(
                              borderRadius: BorderRadius.circular(6),
                              borderSide: BorderSide(
                                color: CyberpunkColors.midGray,
                              ),
                            ),
                            focusedBorder: OutlineInputBorder(
                              borderRadius: BorderRadius.circular(6),
                              borderSide: BorderSide(
                                color: CyberpunkColors.orangePrimary,
                                width: 1.5,
                              ),
                            ),
                            errorStyle: TextStyle(
                              color: CyberpunkColors.redAlert,
                              fontSize: 10,
                            ),
                          ),
                          style: CyberpunkTypography.bodySmall.copyWith(
                            fontFamily: 'SourceCodePro',
                          ),
                          validator: (value) =>
                              SttLanguageInput.dirty(value ?? 'en').error,
                        ),
                      ),
                      const SizedBox(width: 16),
                      // Auto-send toggle
                      FormBuilderSwitch(
                        name: SettingsFields.sttAutoSend,
                        title: Text(
                          'auto-send',
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: CyberpunkColors.lightGray,
                          ),
                        ),
                        activeColor: CyberpunkColors.orangePrimary,
                        inactiveTrackColor: CyberpunkColors.midGray,
                        controlAffinity: ListTileControlAffinity.leading,
                        decoration: const InputDecoration(
                          border: InputBorder.none,
                        ),
                      ),
                    ],
                  ),
                ],
              ],
            ),
          ),
        );
      },
    );
  }
}
