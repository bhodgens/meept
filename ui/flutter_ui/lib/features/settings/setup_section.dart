import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart' show sdkClientProvider;
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'settings_surface_state.dart';

/// Guided setup section (C4): status, model source + size, providers,
/// write-only credential entry, exposure (including the hosted.meept.dev
/// cloud option), plan preview, apply progress, verify result and device
/// pairing.
///
/// Every visible string is lowercase. Secrets never leave the text
/// controller: the key is read once, the controller is cleared before the
/// request settles, and only `present`/`last4` from the response are kept.
class SetupSection extends ConsumerStatefulWidget {
  const SetupSection({super.key});

  @override
  ConsumerState<SetupSection> createState() => _SetupSectionState();
}

class _SetupSectionState extends ConsumerState<SetupSection> {
  final TextEditingController _keyController = TextEditingController();
  final TextEditingController _baseUrlController = TextEditingController();
  final TextEditingController _modelIdController = TextEditingController();

  Map<String, dynamic>? _status;
  Map<String, dynamic>? _catalog;
  bool _loading = true;
  String? _error;

  String? _selectedSourceId;
  String? _selectedModelId;
  String _selectedProvider = '';

  /// Instance role seeded from status; preserved on plan/apply so a GUI apply
  /// never downgrades a server/client instance to local.
  String _role = 'local';

  /// 'loopback' | 'lan' | 'cloud'
  String _exposureChoice = 'loopback';

  /// Manual endpoint api transport: 'openai' (default) | 'anthropic'.
  String _manualApi = 'openai';

  /// Cloud join URL restored from status (empty falls back to the catalog).
  String _cloudUrl = '';

  bool _savingKey = false;
  String? _credentialNote;

  bool _planBusy = false;
  Map<String, dynamic>? _plan;
  bool _applyBusy = false;
  String? _applyStatus;
  List<Map<String, dynamic>> _applyResults = const <Map<String, dynamic>>[];
  // Long-running apply polling: bounded so the screen never spins forever.
  static const Duration _applyPollInterval = Duration(milliseconds: 500);
  static const int _applyPollMaxAttempts = 60;

  bool _verifyBusy = false;
  Map<String, dynamic>? _verify;

  bool _pairBusy = false;
  String? _pairCode;
  String? _pairExpiry;
  bool _devicesBusy = false;
  bool _devicesLoaded = false;
  bool _devicesFailed = false;
  bool _revocationSupported = false;
  String _devicesNote = '';
  List<Map<String, dynamic>> _devices = const <Map<String, dynamic>>[];

  @override
  void initState() {
    super.initState();
    _load();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _loadDevices();
    });
  }

  @override
  void dispose() {
    _keyController.dispose();
    _baseUrlController.dispose();
    _modelIdController.dispose();
    super.dispose();
  }

  // ---- data loading --------------------------------------------------------

  Future<void> _load() async {
    final client = ref.read(sdkClientProvider);
    try {
      final results = await Future.wait<Map<String, dynamic>>(
        <Future<Map<String, dynamic>>>[
          client.setupStatus(),
          client.setupCatalog(),
        ],
      );
      if (!mounted) return;
      setState(() {
        _status = results[0];
        _catalog = results[1];
        _loading = false;
        _error = null;
        _applyDefaultsFromCatalog();
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _refreshStatus() async {
    try {
      final status = await ref.read(sdkClientProvider).setupStatus();
      if (!mounted) return;
      setState(() => _status = status);
    } catch (_) {
      // Status refresh is best-effort; the last snapshot stays on screen.
    }
  }

  void _applyDefaultsFromCatalog() {
    final catalog = _catalog;
    if (catalog == null) return;
    final sources = _maps(catalog['model_sources']);
    if (_selectedSourceId == null && sources.isNotEmpty) {
      Map<String, dynamic>? chosen;
      for (final source in sources) {
        for (final model in _maps(source['models'])) {
          if (model['recommended'] == true) {
            chosen = source;
            break;
          }
        }
        if (chosen != null) break;
      }
      chosen ??= sources.first;
      _selectedSourceId = _sourceId(chosen);
      final models = _maps(chosen['models']);
      if (models.isNotEmpty) {
        var modelId = (models.first['id'] ?? models.first['name'] ?? '')
            .toString();
        for (final model in models) {
          if (model['recommended'] == true) {
            modelId = (model['id'] ?? model['name'] ?? modelId).toString();
            break;
          }
        }
        _selectedModelId = modelId;
      }
    }
    final selected = _selectedSource();
    final sourceProvider = (selected?['provider_id'] ?? '').toString().trim();
    if (sourceProvider.isNotEmpty) {
      _selectedProvider = sourceProvider;
    } else if (_selectedProvider.isEmpty) {
      final providers = _maps(catalog['providers']);
      if (providers.isNotEmpty) {
        _selectedProvider = (providers.first['id'] ?? '').toString();
      }
    }
    final status = _status;
    if (status != null) {
      final role = (status['role'] ?? '').toString();
      if (role == 'local' || role == 'server' || role == 'client') {
        _role = role;
      }
      final cloud = status['cloud'];
      if (cloud is Map && cloud['join'] == true) {
        _exposureChoice = 'cloud';
        final url = (cloud['url'] ?? '').toString().trim();
        if (url.isNotEmpty) _cloudUrl = url;
      } else {
        final exposure = (status['exposure'] ?? '').toString();
        if (exposure == 'loopback' || exposure == 'lan') {
          _exposureChoice = exposure;
        }
      }
    }
  }

  // ---- actions -------------------------------------------------------------

  Map<String, dynamic>? _selectedSource() {
    final sources = _maps(_catalog?['model_sources']);
    for (final candidate in sources) {
      if (_sourceId(candidate) == _selectedSourceId) return candidate;
    }
    return null;
  }

  static String _sourceKind(Map<String, dynamic>? source) {
    if (source == null) return '';
    return (source['source'] ?? _sourceId(source)).toString();
  }

  /// Whether a catalog source is the manual endpoint source: a user-supplied
  /// openai-compatible base URL + model id, with an optional api key.
  static bool _isManualSource(Map<String, dynamic>? source) {
    if (source == null) return false;
    return (source['source'] ?? _sourceId(source)).toString() == 'manual' ||
        (source['provider_id'] ?? '').toString() == 'manual';
  }

  bool get _manualSelected =>
      _isManualSource(_selectedSource()) || _selectedSourceId == 'manual';

  void _selectManualSource(Map<String, dynamic> source) {
    final providerId = (source['provider_id'] ?? '').toString().trim();
    setState(() {
      _selectedSourceId = _sourceId(source);
      _selectedModelId = null;
      _selectedProvider = providerId.isNotEmpty ? providerId : 'manual';
    });
  }

  String _effectiveProvider() {
    final source = _selectedSource();
    final sourceProvider = (source?['provider_id'] ?? '').toString().trim();
    if (sourceProvider.isNotEmpty) return sourceProvider;
    if (_manualSelected) return 'manual';
    if (_selectedProvider.isNotEmpty) return _selectedProvider;
    final providers = _maps(_catalog?['providers']);
    if (providers.isNotEmpty) {
      return (providers.first['id'] ?? '').toString();
    }
    return 'openai';
  }

  /// Provider rows only override the provider when a cloud source is selected:
  /// for local/manual sources the provider is a property of the source, so a
  /// tap re-aligns (or ignores) instead of decoupling provider from source.
  void _selectProvider(String id) {
    final source = _selectedSource();
    if (_sourceKind(source) != 'cloud') return;
    Map<String, dynamic>? match;
    for (final candidate in _maps(_catalog?['model_sources'])) {
      if (_sourceKind(candidate) == 'cloud' &&
          (candidate['provider_id'] ?? '').toString() == id) {
        match = candidate;
        break;
      }
    }
    if (match == null) return;
    final matched = match;
    setState(() {
      _selectedProvider = id;
      _selectedSourceId = _sourceId(matched);
      final models = _maps(matched['models']);
      if (models.isNotEmpty) {
        _selectedModelId = (models.first['id'] ?? models.first['name'] ?? '')
            .toString();
      }
    });
  }

  Future<void> _saveCredential() async {
    final key = _keyController.text;
    if (key.trim().isEmpty || _savingKey) return;
    final provider = _effectiveProvider();
    // Clear the controller before awaiting the write: the submitted secret
    // must never linger in the widget tree after submit.
    _keyController.clear();
    setState(() {
      _savingKey = true;
      _credentialNote = null;
      _error = null;
    });
    try {
      final result = await ref
          .read(sdkClientProvider)
          .setupCredentialPut(provider, key);
      if (!mounted) return;
      // Only the presence flag and last4 are kept; never the secret or the
      // whole response.
      final present = result['present'] == true;
      final last4 = (result['last4'] ?? '').toString();
      setState(() {
        _savingKey = false;
        _credentialNote = present
            ? 'credential saved for $provider (present: true, last4: $last4)'
            : 'credential not stored for $provider';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _savingKey = false;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _previewPlan() async {
    if (_planBusy || _status == null) return;
    final options = _buildOptions();
    setState(() {
      _planBusy = true;
      _applyStatus = null;
      _applyResults = const <Map<String, dynamic>>[];
      _error = null;
    });
    try {
      final plan = await ref.read(sdkClientProvider).setupPlan(options);
      if (!mounted) return;
      setState(() {
        _planBusy = false;
        _plan = plan;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _planBusy = false;
        _error = friendlySettingsError(e);
      });
    }
  }

  Map<String, dynamic> _buildOptions() {
    final catalog = _catalog;
    final sources = _maps(catalog?['model_sources']);
    Map<String, dynamic>? source;
    for (final candidate in sources) {
      if (_sourceId(candidate) == _selectedSourceId) {
        source = candidate;
        break;
      }
    }
    source ??= sources.isNotEmpty ? sources.first : null;
    final sourceKind = (source?['source'] ?? _sourceId(source) ?? 'local-llama')
        .toString();
    final manual = _isManualSource(source) || _selectedSourceId == 'manual';
    final models = _maps(source?['models']);
    var modelId = manual
        ? _modelIdController.text.trim()
        : (_selectedModelId ?? '');
    if (!manual && modelId.isEmpty && models.isNotEmpty) {
      modelId = (models.first['id'] ?? models.first['name'] ?? '').toString();
    }
    final providerId = manual ? 'manual' : _effectiveProvider();
    final cloud = _exposureChoice == 'cloud';
    final exposure = cloud ? 'loopback' : _exposureChoice;
    final hostedUrl = _cloudUrl.isNotEmpty ? _cloudUrl : _hostedUrl();
    return <String, dynamic>{
      'role': _role,
      'model_source': sourceKind,
      'model_id': modelId,
      'provider_id': providerId,
      if (manual) 'base_url': _baseUrlController.text.trim(),
      if (manual) 'api': _manualApi,
      'exposure': exposure,
      'service': <String, dynamic>{'install': false},
      'install_runtime': false,
      'pull_models': false,
      'cloud': <String, dynamic>{
        'join': cloud,
        if (cloud && hostedUrl.isNotEmpty) 'url': hostedUrl,
      },
    };
  }

  Future<void> _applyPlan() async {
    final plan = _plan;
    if (plan == null || _applyBusy || _status == null) return;
    final planId = (plan['id'] ?? '').toString();
    if (planId.isEmpty) return;
    setState(() {
      _applyBusy = true;
      _applyStatus = 'applying plan...';
      _applyResults = const <Map<String, dynamic>>[];
      _error = null;
    });
    try {
      final client = ref.read(sdkClientProvider);
      var result = await client.setupApply(planId);
      var results = _maps(result['results']);
      final runId = (result['run_id'] ?? '').toString();
      if (results.isEmpty && runId.isNotEmpty) {
        // Long-running apply: poll the run snapshot until it reaches a
        // terminal state (bounded retries), so the step results render.
        var run = await client.setupRun(runId);
        var attempts = 1;
        while (!_isTerminalRun(run) && attempts < _applyPollMaxAttempts) {
          await Future<void>.delayed(_applyPollInterval);
          if (!mounted) return;
          run = await client.setupRun(runId);
          attempts++;
        }
        result = <String, dynamic>{...result, ...run};
        results = _maps(run['results']);
      }
      if (!mounted) return;
      final verify = result['verify'];
      final terminal = results.isNotEmpty || _isTerminalRun(result);
      setState(() {
        _applyBusy = false;
        _applyStatus = !terminal
            ? 'apply still running...'
            : (result['ok'] == false
                  ? 'apply reported a failure'
                  : 'apply finished');
        _applyResults = results;
        if (verify is Map) {
          _verify = <String, dynamic>{
            for (final entry in verify.entries)
              entry.key.toString(): entry.value,
          };
        }
      });
      await _refreshStatus();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _applyBusy = false;
        _applyStatus = null;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _runVerify() async {
    if (_verifyBusy) return;
    setState(() {
      _verifyBusy = true;
      _error = null;
    });
    try {
      final result = await ref.read(sdkClientProvider).setupVerify();
      if (!mounted) return;
      setState(() {
        _verifyBusy = false;
        _verify = result;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _verifyBusy = false;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _generatePairCode() async {
    if (_pairBusy) return;
    setState(() {
      _pairBusy = true;
      _error = null;
    });
    try {
      final result = await ref.read(sdkClientProvider).setupPairCode();
      if (!mounted) return;
      setState(() {
        _pairBusy = false;
        _pairCode = (result['code'] ?? '').toString();
        _pairExpiry = (result['expires_at'] ?? '').toString();
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _pairBusy = false;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _loadDevices() async {
    if (_devicesBusy) return;
    setState(() {
      _devicesBusy = true;
      _error = null;
    });
    try {
      final result = await ref.read(sdkClientProvider).setupDevices();
      if (!mounted) return;
      setState(() {
        _devicesBusy = false;
        _devicesLoaded = true;
        _devicesFailed = false;
        _devices = _maps(result['devices']);
        _revocationSupported = result['revocation_supported'] == true;
        _devicesNote = (result['note'] ?? '').toString();
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _devicesBusy = false;
        _devicesLoaded = true;
        _devicesFailed = true;
        _error = friendlySettingsError(e);
      });
    }
  }

  Future<void> _revokeDevice(String id) async {
    if (id.isEmpty) return;
    try {
      await ref.read(sdkClientProvider).setupRevokeDevice(id);
      if (!mounted) return;
      await _loadDevices();
    } catch (e) {
      if (!mounted) return;
      setState(() => _error = friendlySettingsError(e));
    }
  }

  // ---- helpers -------------------------------------------------------------

  /// Whether a setup run snapshot is terminal: it carries an explicit `ok`
  /// verdict or a terminal status string.
  static bool _isTerminalRun(Map<String, dynamic> run) {
    if (run.containsKey('ok')) return true;
    final status = (run['status'] ?? '').toString().toLowerCase();
    return status == 'done' ||
        status == 'completed' ||
        status == 'complete' ||
        status == 'failed' ||
        status == 'error';
  }

  static List<Map<String, dynamic>> _maps(dynamic raw) {
    if (raw is! List) return const <Map<String, dynamic>>[];
    final out = <Map<String, dynamic>>[];
    for (final item in raw) {
      if (item is Map) {
        out.add(<String, dynamic>{
          for (final entry in item.entries) entry.key.toString(): entry.value,
        });
      }
    }
    return out;
  }

  static String _sourceId(Map<String, dynamic>? source) {
    if (source == null) return '';
    return (source['id'] ?? source['source'] ?? '').toString();
  }

  static String _formatSize(Map<String, dynamic> model) {
    final bytes = model['size_bytes'];
    if (bytes is num && bytes > 0) {
      const double gib = 1024 * 1024 * 1024;
      if (bytes >= gib) return '${(bytes / gib).toStringAsFixed(1)} gib';
      const double mib = 1024 * 1024;
      if (bytes >= mib) return '${(bytes / mib).toStringAsFixed(0)} mib';
      return '${bytes.toInt()} b';
    }
    final size = (model['size'] ?? '').toString().trim();
    return size.isEmpty ? 'size unknown' : size;
  }

  String _hostedUrl() {
    final hosted = _catalog?['hosted'];
    if (hosted is Map) {
      final url = (hosted['url'] ?? '').toString().trim();
      if (url.isNotEmpty) return url;
    }
    return 'https://hosted.meept.dev';
  }

  String _hostedHost() {
    final uri = Uri.tryParse(_hostedUrl());
    if (uri != null && uri.host.isNotEmpty) return uri.host;
    return 'hosted.meept.dev';
  }

  bool _hostedAvailable() {
    final hosted = _catalog?['hosted'];
    if (hosted is Map) return hosted['available'] == true;
    return false;
  }

  TextStyle _body(AppPalette palette) => CyberpunkTypography.bodyMedium
      .copyWith(color: palette.textPrimary, fontSize: 12);

  TextStyle _muted(AppPalette palette) => CyberpunkTypography.bodySmall
      .copyWith(color: palette.textMuted, fontSize: 11);

  TextStyle _code(AppPalette palette) => CyberpunkTypography.code.copyWith(
    color: palette.textPrimary,
    fontSize: 11,
  );

  Widget _card(String title, List<Widget> children, AppPalette palette) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        borderRadius: BorderRadius.circular(8),
        border: Border.all(color: palette.border.withValues(alpha: 0.6)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: <Widget>[
          Text(
            title,
            style: CyberpunkTypography.label.copyWith(color: palette.primary),
          ),
          const SizedBox(height: 8),
          ...children,
        ],
      ),
    );
  }

  Widget _choiceRow(
    AppPalette palette, {
    Key? key,
    required bool selected,
    required String label,
    required String help,
    required VoidCallback onTap,
  }) {
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: InkWell(
        key: key,
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: BoxDecoration(
            color: selected
                ? palette.primary.withValues(alpha: 0.12)
                : palette.surface.withValues(alpha: 0.4),
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: selected
                  ? palette.primary
                  : palette.border.withValues(alpha: 0.4),
            ),
          ),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: <Widget>[
              Icon(
                selected
                    ? Icons.radio_button_checked
                    : Icons.radio_button_unchecked,
                size: 14,
                color: selected ? palette.primary : palette.textMuted,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: <Widget>[
                    Text(label, style: _body(palette)),
                    if (help.isNotEmpty) Text(help, style: _muted(palette)),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  // ---- build ---------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return SingleChildScrollView(
      padding: const EdgeInsets.all(16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: <Widget>[
          _buildStatusCard(palette),
          const SizedBox(height: 12),
          _buildModelSourceCard(palette),
          const SizedBox(height: 12),
          _buildProviderCard(palette),
          const SizedBox(height: 12),
          _buildCredentialCard(palette),
          const SizedBox(height: 12),
          _buildExposureCard(palette),
          const SizedBox(height: 12),
          _buildPlanCard(palette),
          const SizedBox(height: 12),
          _buildVerifyCard(palette),
          const SizedBox(height: 12),
          _buildPairingCard(palette),
          if (_error != null) ...<Widget>[
            const SizedBox(height: 12),
            Text(
              'setup error: $_error',
              style: _body(palette).copyWith(color: palette.error),
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildStatusCard(AppPalette palette) {
    final status = _status;
    final complete = status?['complete'] == true;
    final String label;
    if (status == null) {
      label = _loading ? 'loading setup status...' : 'setup status unavailable';
    } else {
      label = complete ? 'setup status: complete' : 'setup status: incomplete';
    }
    final checks = _maps(status?['checks']);
    return _card('setup', <Widget>[
      Text(
        label,
        style: _body(palette).copyWith(
          color: status == null
              ? palette.textMuted
              : (complete ? palette.success : palette.warning),
        ),
      ),
      if (status != null) ...<Widget>[
        const SizedBox(height: 4),
        Text(
          'role: ${status['role'] ?? 'local'} · '
          'exposure: ${status['exposure'] ?? 'loopback'} · '
          'daemon running: ${status['daemon_running'] == true}',
          style: _muted(palette),
        ),
        for (final check in checks)
          Text(
            '${check['name'] ?? ''}: '
            '${check['ok'] == true ? 'ok' : (check['warn'] == true ? 'warn' : 'failed')}',
            style: _muted(palette),
          ),
      ],
    ], palette);
  }

  Widget _buildModelSourceCard(AppPalette palette) {
    final catalog = _catalog;
    final sources = _maps(catalog?['model_sources']);
    return _card('model source', <Widget>[
      Text(
        'pick the default model source and model. sizes come from the catalog.',
        style: _muted(palette),
      ),
      if (sources.isEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            catalog == null
                ? 'loading model catalog...'
                : 'no model sources available',
            style: _muted(palette),
          ),
        )
      else
        for (final source in sources) ...<Widget>[
          Padding(
            padding: const EdgeInsets.only(top: 8),
            child: Text(
              '${source['source'] ?? _sourceId(source)}'
              '${(source['provider_id'] ?? '').toString().isNotEmpty ? ' · provider ${source['provider_id']}' : ''}',
              style: _body(palette).copyWith(fontWeight: FontWeight.w600),
            ),
          ),
          if (_isManualSource(source)) _buildManualSourceRow(palette, source),
          for (final model in _maps(source['models']))
            _buildModelRow(palette, source, model),
        ],
      if (_manualSelected) ..._manualEndpointFields(palette),
    ], palette);
  }

  Widget _buildManualSourceRow(
    AppPalette palette,
    Map<String, dynamic> source,
  ) {
    final sourceId = _sourceId(source);
    final selected = _selectedSourceId == sourceId && _selectedModelId == null;
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: InkWell(
        key: ValueKey('setup-source-$sourceId'),
        onTap: () => _selectManualSource(source),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: BoxDecoration(
            color: selected
                ? palette.primary.withValues(alpha: 0.12)
                : palette.surface.withValues(alpha: 0.4),
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: selected
                  ? palette.primary
                  : palette.border.withValues(alpha: 0.4),
            ),
          ),
          child: Row(
            children: <Widget>[
              Icon(
                selected
                    ? Icons.radio_button_checked
                    : Icons.radio_button_unchecked,
                size: 14,
                color: selected ? palette.primary : palette.textMuted,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  'manual endpoint · openai-compatible',
                  style: _body(palette),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  List<Widget> _manualEndpointFields(AppPalette palette) {
    return <Widget>[
      const SizedBox(height: 8),
      Text(
        'point at any openai-compatible or anthropic-compatible endpoint. '
        'the api key below is optional; leave it empty for endpoints without '
        'auth.',
        style: _muted(palette),
      ),
      const SizedBox(height: 8),
      Text(
        'api transport',
        style: _body(palette).copyWith(fontWeight: FontWeight.w600),
      ),
      _choiceRow(
        palette,
        key: const ValueKey('setup-manual-api-openai'),
        selected: _manualApi == 'openai',
        label: 'openai-compatible',
        help: 'openai chat completions api (default)',
        onTap: () => setState(() => _manualApi = 'openai'),
      ),
      _choiceRow(
        palette,
        key: const ValueKey('setup-manual-api-anthropic'),
        selected: _manualApi == 'anthropic',
        label: 'anthropic-compatible',
        help: 'anthropic messages api',
        onTap: () => setState(() => _manualApi = 'anthropic'),
      ),
      const SizedBox(height: 8),
      TextField(
        key: const ValueKey('setup-manual-base-url'),
        controller: _baseUrlController,
        style: _body(palette),
        decoration: InputDecoration(
          isDense: true,
          labelText: 'endpoint url',
          hintText: 'http://127.0.0.1:8080/v1',
          labelStyle: _muted(palette),
          hintStyle: _muted(palette),
        ),
      ),
      const SizedBox(height: 8),
      TextField(
        key: const ValueKey('setup-manual-model-id'),
        controller: _modelIdController,
        style: _body(palette),
        decoration: InputDecoration(
          isDense: true,
          labelText: 'model id',
          hintText: 'model id or provider/model',
          labelStyle: _muted(palette),
          hintStyle: _muted(palette),
        ),
      ),
    ];
  }

  Widget _buildModelRow(
    AppPalette palette,
    Map<String, dynamic> source,
    Map<String, dynamic> model,
  ) {
    final sourceId = _sourceId(source);
    final modelId = (model['id'] ?? model['name'] ?? '').toString();
    final modelName = (model['name'] ?? modelId).toString();
    final size = _formatSize(model);
    final selected =
        _selectedSourceId == sourceId && _selectedModelId == modelId;
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: InkWell(
        key: ValueKey('setup-model-$modelId'),
        onTap: () => setState(() {
          _selectedSourceId = sourceId;
          _selectedModelId = modelId;
          final providerId = (source['provider_id'] ?? '').toString().trim();
          if (providerId.isNotEmpty) _selectedProvider = providerId;
        }),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: BoxDecoration(
            color: selected
                ? palette.primary.withValues(alpha: 0.12)
                : palette.surface.withValues(alpha: 0.4),
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: selected
                  ? palette.primary
                  : palette.border.withValues(alpha: 0.4),
            ),
          ),
          child: Row(
            children: <Widget>[
              Icon(
                selected
                    ? Icons.radio_button_checked
                    : Icons.radio_button_unchecked,
                size: 14,
                color: selected ? palette.primary : palette.textMuted,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  '$modelName · $size'
                  '${model['recommended'] == true ? ' · recommended' : ''}',
                  style: _body(palette),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildProviderCard(AppPalette palette) {
    final catalog = _catalog;
    final providers = _maps(catalog?['providers']);
    final effective = _effectiveProvider();
    return _card('providers', <Widget>[
      Text(
        'providers known to the setup engine. pick where the api key is stored.',
        style: _muted(palette),
      ),
      if (providers.isEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            catalog == null ? 'loading providers...' : 'no providers available',
            style: _muted(palette),
          ),
        )
      else
        for (final provider in providers)
          _buildProviderRow(palette, provider, effective),
    ], palette);
  }

  Widget _buildProviderRow(
    AppPalette palette,
    Map<String, dynamic> provider,
    String effective,
  ) {
    final id = (provider['id'] ?? '').toString();
    final auth = (provider['auth'] ?? '').toString();
    final envVar = (provider['env_var'] ?? '').toString();
    final selected = id == effective;
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: InkWell(
        key: ValueKey('setup-provider-$id'),
        onTap: () => _selectProvider(id),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 6),
          decoration: BoxDecoration(
            color: selected
                ? palette.primary.withValues(alpha: 0.12)
                : palette.surface.withValues(alpha: 0.4),
            borderRadius: BorderRadius.circular(6),
            border: Border.all(
              color: selected
                  ? palette.primary
                  : palette.border.withValues(alpha: 0.4),
            ),
          ),
          child: Row(
            children: <Widget>[
              Icon(
                selected
                    ? Icons.radio_button_checked
                    : Icons.radio_button_unchecked,
                size: 14,
                color: selected ? palette.primary : palette.textMuted,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Text(
                  '$id · $auth${envVar.isNotEmpty ? ' · $envVar' : ''}',
                  style: _body(palette),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildCredentialCard(AppPalette palette) {
    final provider = _effectiveProvider();
    final manual = _manualSelected;
    return _card('provider credential', <Widget>[
      Text(
        'the key is sent once through the setup api and never shown again. '
        'only whether it is present (and its last 4 characters) is kept.'
        '${manual ? ' optional for manual endpoints (empty = no auth).' : ''}',
        style: _muted(palette),
      ),
      const SizedBox(height: 8),
      Row(
        children: <Widget>[
          Expanded(
            child: TextField(
              key: const ValueKey('setup-api-key-field'),
              controller: _keyController,
              obscureText: true,
              enabled: !_savingKey,
              style: _body(palette),
              decoration: InputDecoration(
                isDense: true,
                labelText: 'api key',
                hintText: manual
                    ? 'api key for $provider (optional)'
                    : 'api key for $provider',
                labelStyle: _muted(palette),
                hintStyle: _muted(palette),
              ),
              onSubmitted: (_) => _saveCredential(),
            ),
          ),
          const SizedBox(width: 8),
          OutlinedButton(
            key: const ValueKey('setup-save-key'),
            onPressed: _savingKey ? null : _saveCredential,
            child: const Text('save key'),
          ),
        ],
      ),
      if (_credentialNote != null)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(_credentialNote!, style: _muted(palette)),
        ),
    ], palette);
  }

  Widget _buildExposureCard(AppPalette palette) {
    final host = _hostedHost();
    final cloudAvailable = _hostedAvailable();
    return _card('exposure', <Widget>[
      Text(
        'how this daemon is reachable. loopback is safest for a single machine.',
        style: _muted(palette),
      ),
      _choiceRow(
        palette,
        selected: _exposureChoice == 'loopback',
        label: 'loopback',
        help: 'this machine only (recommended)',
        onTap: () => setState(() => _exposureChoice = 'loopback'),
      ),
      _choiceRow(
        palette,
        selected: _exposureChoice == 'lan',
        label: 'lan',
        help: 'reachable from your network',
        onTap: () => setState(() => _exposureChoice = 'lan'),
      ),
      _choiceRow(
        palette,
        selected: _exposureChoice == 'cloud',
        label: 'connect to a cloud instance at $host',
        help: cloudAvailable
            ? 'join the hosted meept cloud instance'
            : 'hosted cloud is not available yet',
        onTap: () => setState(() => _exposureChoice = 'cloud'),
      ),
    ], palette);
  }

  /// Reload status + catalog after a failed initial load (R2-08): preview and
  /// apply stay disabled until the status snapshot exists so the defaults
  /// (role local / cloud.join false) can never be posted over a server/cloud
  /// instance.
  void _retrySetupLoad() {
    if (_loading) return;
    setState(() {
      _loading = true;
      _error = null;
    });
    _load();
  }

  Widget _buildPlanCard(AppPalette palette) {
    final plan = _plan;
    final statusReady = _status != null;
    return _card('plan', <Widget>[
      Text(
        'preview the exact changes before applying them. secret values are '
        'always redacted.',
        style: _muted(palette),
      ),
      const SizedBox(height: 8),
      Wrap(
        spacing: 8,
        runSpacing: 8,
        children: <Widget>[
          OutlinedButton(
            key: const ValueKey('setup-preview-plan'),
            onPressed: (_planBusy || !statusReady) ? null : _previewPlan,
            child: const Text('preview plan'),
          ),
          OutlinedButton(
            key: const ValueKey('setup-apply-plan'),
            onPressed: (plan == null || _applyBusy || !statusReady)
                ? null
                : _applyPlan,
            child: const Text('apply plan'),
          ),
        ],
      ),
      if (!statusReady && !_loading)
        Padding(
          key: const ValueKey('setup-status-unavailable'),
          padding: const EdgeInsets.only(top: 8),
          child: Row(
            children: <Widget>[
              Expanded(
                child: Text(
                  'setup status unavailable'
                  '${_error != null ? ': $_error' : ''} - preview and apply '
                  'are disabled until the status loads',
                  style: _muted(palette).copyWith(color: palette.error),
                ),
              ),
              const SizedBox(width: 8),
              TextButton(
                key: const ValueKey('setup-status-retry'),
                onPressed: _retrySetupLoad,
                child: const Text('retry'),
              ),
            ],
          ),
        ),
      if (_planBusy)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text('building plan preview...', style: _muted(palette)),
        ),
      if (plan != null) ..._planDetails(palette, plan),
      if (_applyStatus != null)
        Padding(
          padding: const EdgeInsets.only(top: 8),
          child: Text(_applyStatus!, style: _body(palette)),
        ),
      for (final result in _applyResults)
        Text(
          '${result['id'] ?? ''}: ${result['status'] ?? ''}'
          '${(result['message'] ?? '').toString().isNotEmpty ? ' · ${result['message']}' : ''}',
          style: _muted(palette),
        ),
    ], palette);
  }

  List<Widget> _planDetails(AppPalette palette, Map<String, dynamic> plan) {
    final out = <Widget>[];
    final id = (plan['id'] ?? '').toString();
    if (id.isNotEmpty) {
      out.add(
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text('plan: $id', style: _muted(palette)),
        ),
      );
    }
    final warnings = plan['warnings'];
    if (warnings is List) {
      for (final warning in warnings) {
        if (warning == null) continue;
        out.add(
          Text(
            'warning: $warning',
            style: _muted(palette).copyWith(color: palette.warning),
          ),
        );
      }
    }
    final steps = _maps(plan['steps']);
    if (steps.isEmpty) {
      out.add(
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text('the plan has no steps.', style: _muted(palette)),
        ),
      );
    }
    for (final step in steps) {
      final title = (step['title'] ?? step['id'] ?? '').toString();
      final kind = (step['kind'] ?? '').toString();
      final action = (step['action'] ?? '').toString();
      out.add(
        Padding(
          padding: const EdgeInsets.only(top: 8),
          child: Text('$action $kind: $title', style: _body(palette)),
        ),
      );
      for (final change in _maps(step['changes'])) {
        final path = (change['path'] ?? '').toString();
        final secret = change['secret'] == true;
        final oldRaw = (change['old'] ?? '').toString();
        final newRaw = (change['new'] ?? '').toString();
        final oldValue = secret
            ? (oldRaw.trim().isEmpty ? '(none)' : '***')
            : (oldRaw.trim().isEmpty ? '(none)' : oldRaw);
        final newValue = secret
            ? '***'
            : (newRaw.trim().isEmpty ? '(none)' : newRaw);
        out.add(Text('$path: $oldValue -> $newValue', style: _code(palette)));
      }
    }
    return out;
  }

  Widget _buildVerifyCard(AppPalette palette) {
    final verify = _verify;
    final checks = _maps(verify?['checks']);
    final probe = verify?['model_probe'];
    return _card('verify', <Widget>[
      const SizedBox(height: 0),
      OutlinedButton(
        key: const ValueKey('setup-run-verify'),
        onPressed: _verifyBusy ? null : _runVerify,
        child: const Text('run verify'),
      ),
      if (_verifyBusy)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text('running verify checks...', style: _muted(palette)),
        ),
      if (verify != null) ...<Widget>[
        const SizedBox(height: 6),
        if (checks.isEmpty)
          Text('no verify checks reported', style: _muted(palette)),
        for (final check in checks) _verifyCheckRow(palette, check),
        if (probe is Map)
          _probeRow(palette, <String, dynamic>{
            for (final entry in probe.entries)
              entry.key.toString(): entry.value,
          }),
      ],
    ], palette);
  }

  Widget _verifyCheckRow(AppPalette palette, Map<String, dynamic> check) {
    final name = (check['name'] ?? '').toString();
    final ok = check['ok'] == true;
    final warn = check['warn'] == true;
    final status = ok ? 'ok' : (warn ? 'warn' : 'failed');
    final detail = (check['detail'] ?? '').toString();
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Text(
        '$name: $status${detail.isNotEmpty ? ' · $detail' : ''}',
        style: _body(palette).copyWith(
          color: ok
              ? palette.success
              : (warn ? palette.warning : palette.error),
        ),
      ),
    );
  }

  Widget _probeRow(AppPalette palette, Map<String, dynamic> probe) {
    final ok = probe['ok'] == true;
    final model = (probe['model'] ?? '').toString();
    final latency = probe['latency_ms'];
    final detail = (probe['detail'] ?? '').toString();
    final parts = <String>[
      'model probe: ${ok ? 'ok' : 'failed'}',
      if (model.isNotEmpty) model,
      if (latency != null) '${latency}ms',
      if (detail.isNotEmpty) detail,
    ];
    return Padding(
      padding: const EdgeInsets.only(top: 4),
      child: Text(
        parts.join(' · '),
        style: _muted(
          palette,
        ).copyWith(color: ok ? palette.success : palette.error),
      ),
    );
  }

  Widget _buildPairingCard(AppPalette palette) {
    return _card('device pairing', <Widget>[
      Text(
        'pair another device with a one-time code, or revoke a paired device.',
        style: _muted(palette),
      ),
      const SizedBox(height: 8),
      Wrap(
        spacing: 8,
        runSpacing: 8,
        children: <Widget>[
          OutlinedButton(
            key: const ValueKey('setup-pair-code'),
            onPressed: _pairBusy ? null : _generatePairCode,
            child: const Text('generate pair code'),
          ),
          OutlinedButton(
            key: const ValueKey('setup-refresh-devices'),
            onPressed: _devicesBusy ? null : _loadDevices,
            child: const Text('refresh devices'),
          ),
        ],
      ),
      if (_pairCode != null && _pairCode!.isNotEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            'pairing code: $_pairCode'
            '${(_pairExpiry ?? '').isNotEmpty ? ' (expires $_pairExpiry)' : ''}',
            style: _body(palette),
          ),
        ),
      if (!_devicesLoaded)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            'loading devices...',
            key: const ValueKey('setup-devices-loading'),
            style: _muted(palette),
          ),
        )
      else if (_devicesFailed)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            'devices unavailable',
            key: const ValueKey('setup-devices-error'),
            style: _muted(palette),
          ),
        )
      else if (_devices.isEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            'no paired devices',
            key: const ValueKey('setup-devices-empty'),
            style: _muted(palette),
          ),
        )
      else
        for (final device in _devices)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Row(
              children: <Widget>[
                Expanded(
                  child: Text(
                    (device['name'] ??
                            device['id'] ??
                            device['device_id'] ??
                            '')
                        .toString(),
                    style: _body(palette),
                  ),
                ),
                if (_revocationSupported)
                  TextButton(
                    key: ValueKey(
                      'setup-revoke-${device['id'] ?? device['device_id'] ?? ''}',
                    ),
                    onPressed: () => _revokeDevice(
                      (device['id'] ?? device['device_id'] ?? '').toString(),
                    ),
                    child: const Text('revoke'),
                  ),
              ],
            ),
          ),
      if (_devicesNote.isNotEmpty)
        Padding(
          padding: const EdgeInsets.only(top: 6),
          child: Text(
            _devicesNote,
            key: const ValueKey('setup-devices-note'),
            style: _muted(palette),
          ),
        ),
    ], palette);
  }
}
