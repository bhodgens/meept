import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/loading.dart';
import 'settings_row.dart';

/// Strips the SDK exception wrapper so error copy shows the daemon message.
String _friendlyError(Object error) {
  if (error is SdkApiException) return error.message;
  return error.toString().replaceFirst('SdkApiException: ', '');
}

Map<String, dynamic> _copyMap(Map<dynamic, dynamic> source) {
  final out = <String, dynamic>{};
  source.forEach((key, value) {
    out['$key'] = value is Map
        ? _copyMap(value)
        : value is List
        ? value.map((item) => item is Map ? _copyMap(item) : item).toList()
        : value;
  });
  return out;
}

/// MCP server management section: lists the configured mcp client servers
/// with their runtime state and owns add, edit, enable switch and delete
/// through the `/api/v1/mcp/servers` routes.
///
/// The list is loaded on mount and polled every 5 seconds while mounted; a
/// poll is skipped while a write is in flight. Secret values arrive from the
/// daemon masked as `***` and the form sends untouched lines back verbatim so
/// the daemon restores the stored secret.
class McpServersSection extends ConsumerStatefulWidget {
  const McpServersSection({super.key});

  @override
  ConsumerState<McpServersSection> createState() => _McpServersSectionState();
}

class _McpServersSectionState extends ConsumerState<McpServersSection> {
  late final SdkApiClient _client;
  Timer? _pollTimer;

  List<Map<String, dynamic>> _servers = <Map<String, dynamic>>[];
  bool _loading = true;
  bool _refreshing = false;
  int _writeDepth = 0;
  bool _dialogOpen = false;
  String? _loadError;
  String? _error;

  bool get _writing => _writeDepth > 0;

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _load();
    _pollTimer = Timer.periodic(const Duration(seconds: 5), (_) => _poll());
  }

  @override
  void dispose() {
    _pollTimer?.cancel();
    _pollTimer = null;
    super.dispose();
  }

  static Map<String, dynamic> _configOf(Map<String, dynamic> entry) {
    final raw = entry['config'];
    if (raw is Map) return Map<String, dynamic>.from(raw);
    return <String, dynamic>{};
  }

  static Map<String, dynamic> _statsOf(Map<String, dynamic> entry) {
    final raw = entry['stats'];
    if (raw is Map) return Map<String, dynamic>.from(raw);
    return <String, dynamic>{};
  }

  static String _serverName(Map<String, dynamic> entry) =>
      '${_configOf(entry)['name'] ?? ''}';

  static bool _serverEnabled(Map<String, dynamic> entry) =>
      _configOf(entry)['enabled'] != false;

  static int _intOf(dynamic value) {
    if (value is int) return value;
    if (value is num) return value.toInt();
    return int.tryParse('${value ?? ''}') ?? 0;
  }

  static String _transportOf(Map<String, dynamic> config) {
    final raw = '${config['type'] ?? ''}'.trim();
    if (raw.isNotEmpty) return raw;
    final url = '${config['url'] ?? ''}'.trim();
    return url.isNotEmpty ? 'http' : 'stdio';
  }

  /// The state word always rendered for a server: active, inactive, error or
  /// disabled (disabled wins when the config entry is off).
  static String _stateWord(Map<String, dynamic> entry) {
    if (!_serverEnabled(entry)) return 'disabled';
    final raw = '${_statsOf(entry)['state'] ?? ''}'.trim().toLowerCase();
    switch (raw) {
      case 'active':
        return 'active';
      case 'error':
        return 'error';
      case 'inactive':
        return 'inactive';
      default:
        return 'inactive';
    }
  }

  Color _stateColor(String state) {
    final palette = CyberpunkColors.active;
    switch (state) {
      case 'active':
        return palette.success;
      case 'error':
        return palette.error;
      case 'inactive':
        return palette.warning;
      default:
        return palette.textMuted;
    }
  }

  Future<void> _load() async {
    setState(() {
      _loading = _servers.isEmpty;
      _loadError = null;
    });
    await _refresh();
  }

  Future<void> _refresh({bool silent = false}) async {
    if (_refreshing) return;
    _refreshing = true;
    try {
      final servers = await _client.listMcpServers();
      if (!mounted) return;
      final sorted =
          servers.map((entry) => Map<String, dynamic>.from(entry)).toList()
            ..sort((a, b) => _serverName(a).compareTo(_serverName(b)));
      setState(() {
        _servers = sorted;
        _loading = false;
        _loadError = null;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        if (!silent || _servers.isEmpty) {
          _loadError = _friendlyError(e);
        }
      });
    } finally {
      _refreshing = false;
    }
  }

  Future<void> _poll() async {
    if (!mounted) return;
    if (_writing || _refreshing || _dialogOpen) return;
    await _refresh(silent: true);
  }

  void _replaceServer(String name, Map<String, dynamic> entry) {
    final next = <Map<String, dynamic>>[];
    var replaced = false;
    for (final server in _servers) {
      if (_serverName(server) == name) {
        next.add(entry);
        replaced = true;
      } else {
        next.add(server);
      }
    }
    if (!replaced) next.add(entry);
    next.sort((a, b) => _serverName(a).compareTo(_serverName(b)));
    _servers = next;
  }

  Future<void> _toggle(Map<String, dynamic> entry, bool enabled) async {
    final name = _serverName(entry);
    if (name.isEmpty) return;
    final previous = _copyMap(entry);
    final optimistic = _copyMap(entry);
    final config = _configOf(optimistic);
    config['enabled'] = enabled;
    optimistic['config'] = config;
    final stats = _statsOf(optimistic);
    final currentState = '${stats['state'] ?? ''}'.trim().toLowerCase();
    if (!enabled) {
      stats['state'] = 'disabled';
    } else if (currentState == 'disabled' || currentState.isEmpty) {
      stats['state'] = 'inactive';
    }
    optimistic['stats'] = stats;
    _writeDepth++;
    setState(() {
      _replaceServer(name, optimistic);
      _error = null;
    });
    try {
      final updated = await _client.setMcpServerEnabled(name, enabled);
      if (!mounted) return;
      final replacement = updated['config'] is Map
          ? Map<String, dynamic>.from(updated)
          : optimistic;
      setState(() {
        _replaceServer(name, replacement);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _replaceServer(name, previous);
        _error = 'could not change $name: ${_friendlyError(e)}';
      });
    } finally {
      _writeDepth--;
    }
  }

  Future<void> _confirmDelete(Map<String, dynamic> entry) async {
    final name = _serverName(entry);
    if (name.isEmpty) return;
    final palette = CyberpunkColors.active;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        backgroundColor: palette.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(8),
          side: BorderSide(color: palette.border),
        ),
        title: Text(
          'delete server?',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: palette.textPrimary,
            fontSize: 14,
          ),
        ),
        content: Text(
          'remove $name from the mcp servers list?',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 11.5,
          ),
        ),
        actions: [
          TextButton(
            key: const ValueKey('mcp-delete-cancel'),
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: Text(
              'cancel',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
          FilledButton(
            key: const ValueKey('mcp-delete-confirm'),
            onPressed: () => Navigator.of(dialogContext).pop(true),
            style: FilledButton.styleFrom(
              backgroundColor: palette.error,
              foregroundColor: palette.background,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(6),
              ),
            ),
            child: Text(
              'delete',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.background,
                fontSize: 11,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    _writeDepth++;
    try {
      await _client.deleteMcpServer(name);
      if (!mounted) return;
      setState(() {
        _servers = _servers
            .where((server) => _serverName(server) != name)
            .toList(growable: false);
        _error = null;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _error = 'could not delete $name: ${_friendlyError(e)}';
      });
    } finally {
      _writeDepth--;
    }
  }

  Future<void> _openForm({Map<String, dynamic>? entry}) async {
    setState(() {
      _dialogOpen = true;
      _error = null;
    });
    final saved = await showDialog<bool>(
      context: context,
      barrierDismissible: false,
      builder: (dialogContext) => _McpServerFormDialog(
        client: _client,
        existing: entry == null ? null : _configOf(entry),
      ),
    );
    if (!mounted) return;
    setState(() => _dialogOpen = false);
    if (saved == true) {
      await _refresh(silent: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('mcp-servers-section'),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(6),
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: palette.border)),
            ),
            child: Row(
              children: [
                Text(
                  'mcp servers',
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    letterSpacing: 0.2,
                  ),
                ),
                const SizedBox(width: 8),
                const InfoTip(
                  message:
                      'mcp client servers the daemon can call tools on. '
                      'secret values stay masked here and are kept on the '
                      'daemon when you save without changing that line',
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'enable, add, edit and remove servers',
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                FilledButton(
                  key: const ValueKey('mcp-add-server'),
                  onPressed: () => _openForm(),
                  style: FilledButton.styleFrom(
                    backgroundColor: palette.primary,
                    foregroundColor: palette.background,
                    padding: const EdgeInsets.symmetric(
                      horizontal: 12,
                      vertical: 6,
                    ),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(6),
                    ),
                  ),
                  child: Text(
                    'add server',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.background,
                      fontSize: 11,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
              ],
            ),
          ),
          if (_error != null)
            Container(
              key: const ValueKey('mcp-error'),
              width: double.infinity,
              padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 8),
              color: palette.error.withValues(alpha: 0.12),
              child: Text(
                _error!,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.error,
                  fontSize: 11,
                ),
              ),
            ),
          if (_loading)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 24),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  // ignore: prefer_const_constructors
                  InlineSpinner(size: 14),
                  const SizedBox(width: 8),
                  Text(
                    'loading mcp servers...',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11.5,
                    ),
                  ),
                ],
              ),
            )
          else if (_loadError != null)
            Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'could not load mcp servers: $_loadError',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.error,
                      fontSize: 11.5,
                    ),
                  ),
                  const SizedBox(height: 8),
                  OutlinedButton(
                    onPressed: _load,
                    child: Text(
                      'retry',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textPrimary,
                        fontSize: 11,
                      ),
                    ),
                  ),
                ],
              ),
            )
          else if (_servers.isEmpty)
            Padding(
              padding: const EdgeInsets.all(14),
              child: Text(
                'no mcp servers configured yet. use add server to connect one.',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11.5,
                ),
              ),
            )
          else
            for (final server in _servers) _buildServerRow(server),
        ],
      ),
    );
  }

  Widget _buildServerRow(Map<String, dynamic> entry) {
    final palette = CyberpunkColors.active;
    final config = _configOf(entry);
    final stats = _statsOf(entry);
    final name = _serverName(entry);
    final enabled = _serverEnabled(entry);
    final state = _stateWord(entry);
    final stateColor = _stateColor(state);
    final description = '${config['description'] ?? ''}'.trim();
    final transport = _transportOf(config);
    final requests = _intOf(stats['requests']);
    final errors = _intOf(stats['errors']);
    final lastError = '${stats['last_error'] ?? ''}'.trim();
    return Container(
      key: ValueKey('mcp-server-row-$name'),
      padding: const EdgeInsets.fromLTRB(14, 8, 8, 8),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.55)),
        ),
      ),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: 2),
            child: Switch(
              key: ValueKey('mcp-server-enabled-$name'),
              value: enabled,
              onChanged: (value) => _toggle(entry, value),
              activeTrackColor: palette.primary.withValues(alpha: 0.35),
              activeThumbColor: palette.primary,
              inactiveThumbColor: palette.textMuted,
              inactiveTrackColor: palette.surfaceAlt,
            ),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: Padding(
              padding: const EdgeInsets.only(top: 5),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Row(
                    children: [
                      Flexible(
                        child: Text(
                          name,
                          overflow: TextOverflow.ellipsis,
                          style: CyberpunkTypography.bodyMedium.copyWith(
                            color: palette.textPrimary,
                            fontSize: 12,
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Container(
                        key: ValueKey('mcp-server-state-$name'),
                        padding: const EdgeInsets.symmetric(
                          horizontal: 6,
                          vertical: 2,
                        ),
                        decoration: BoxDecoration(
                          border: Border.all(color: stateColor),
                          borderRadius: BorderRadius.circular(3),
                        ),
                        child: Text(
                          state,
                          style: CyberpunkTypography.bodySmall.copyWith(
                            color: stateColor,
                            fontSize: 10,
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Text(
                        transport,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 10,
                        ),
                      ),
                    ],
                  ),
                  if (description.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      description,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textMuted,
                        fontSize: 11,
                      ),
                    ),
                  ],
                  const SizedBox(height: 2),
                  Text(
                    '$requests requests, $errors errors',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10.5,
                    ),
                  ),
                  if (lastError.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      'last error: $lastError',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.error,
                        fontSize: 10.5,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
          IconButton(
            key: ValueKey('mcp-server-edit-$name'),
            tooltip: 'edit server',
            visualDensity: VisualDensity.compact,
            padding: EdgeInsets.zero,
            constraints: const BoxConstraints(),
            iconSize: 16,
            icon: Icon(Icons.edit_outlined, size: 16, color: palette.primary),
            onPressed: () => _openForm(entry: entry),
          ),
          const SizedBox(width: 8),
          IconButton(
            key: ValueKey('mcp-server-delete-$name'),
            tooltip: 'delete server',
            visualDensity: VisualDensity.compact,
            padding: EdgeInsets.zero,
            constraints: const BoxConstraints(),
            iconSize: 16,
            icon: Icon(Icons.delete_outline, size: 16, color: palette.error),
            onPressed: () => _confirmDelete(entry),
          ),
        ],
      ),
    );
  }
}

/// Create/edit dialog for one mcp server entry. Prefills from the entry's
/// config when editing; masked secret values ("***") stay verbatim in the env
/// and headers text unless the user edits that line.
class _McpServerFormDialog extends StatefulWidget {
  const _McpServerFormDialog({required this.client, this.existing});

  final SdkApiClient client;
  final Map<String, dynamic>? existing;

  @override
  State<_McpServerFormDialog> createState() => _McpServerFormDialogState();
}

class _McpServerFormDialogState extends State<_McpServerFormDialog> {
  late final TextEditingController _name;
  late final TextEditingController _command;
  late final TextEditingController _url;
  late final TextEditingController _env;
  late final TextEditingController _headers;
  late final TextEditingController _description;
  late final TextEditingController _category;
  late final TextEditingController _allowedTools;
  late final TextEditingController _deniedTools;
  late final TextEditingController _rateLimitRps;
  late final TextEditingController _rateLimitBurst;

  String _type = 'stdio';
  bool _enabled = true;
  bool _allowPrivate = false;
  String _installHint = '';
  bool _saving = false;
  String? _error;

  bool get _isEdit => widget.existing != null;

  @override
  void initState() {
    super.initState();
    final config = widget.existing ?? const <String, dynamic>{};
    _name = TextEditingController(text: '${config['name'] ?? ''}');
    _type = _normalizeType(config);
    _enabled = config['enabled'] != false;
    _command = TextEditingController(text: _commandText(config['command']));
    _url = TextEditingController(text: '${config['url'] ?? ''}');
    _env = TextEditingController(text: _envText(config['env']));
    _headers = TextEditingController(text: _headersText(config['headers']));
    _description = TextEditingController(
      text: '${config['description'] ?? ''}',
    );
    _category = TextEditingController(text: '${config['category'] ?? ''}');
    _allowedTools = TextEditingController(
      text: _listText(config['allowed_tools']),
    );
    _deniedTools = TextEditingController(
      text: _listText(config['denied_tools']),
    );
    _rateLimitRps = TextEditingController(
      text: _numText(config['rate_limit_rps']),
    );
    _rateLimitBurst = TextEditingController(
      text: _numText(config['rate_limit_burst']),
    );
    _allowPrivate = config['allow_private'] == true;
    _installHint = '${config['install_hint'] ?? ''}';
  }

  @override
  void dispose() {
    _name.dispose();
    _command.dispose();
    _url.dispose();
    _env.dispose();
    _headers.dispose();
    _description.dispose();
    _category.dispose();
    _allowedTools.dispose();
    _deniedTools.dispose();
    _rateLimitRps.dispose();
    _rateLimitBurst.dispose();
    super.dispose();
  }

  static String _normalizeType(Map<String, dynamic> config) {
    final raw = '${config['type'] ?? ''}'.trim().toLowerCase();
    if (raw == 'http' || raw == 'stdio') return raw;
    final url = '${config['url'] ?? ''}'.trim();
    return url.isNotEmpty ? 'http' : 'stdio';
  }

  static String _commandText(dynamic value) {
    if (value is List) return value.map((part) => '$part').join(' ');
    if (value is String) return value;
    return '';
  }

  static String _envText(dynamic value) {
    if (value is! Map) return '';
    final lines = <String>[];
    value.forEach((key, val) => lines.add('$key=$val'));
    return lines.join('\n');
  }

  static String _headersText(dynamic value) {
    if (value is! Map) return '';
    final lines = <String>[];
    value.forEach((key, val) => lines.add('$key: $val'));
    return lines.join('\n');
  }

  static String _listText(dynamic value) {
    if (value is List) return value.map((part) => '$part').join(', ');
    if (value is String) return value;
    return '';
  }

  static String _numText(dynamic value) {
    if (value == null) return '';
    if (value is int) return '$value';
    if (value is num) {
      if (value == value.roundToDouble()) return '${value.toInt()}';
      return '$value';
    }
    return '$value';
  }

  static Map<String, String> _parseEnv(String text) {
    final out = <String, String>{};
    for (final rawLine in text.split('\n')) {
      final line = rawLine.endsWith('\r')
          ? rawLine.substring(0, rawLine.length - 1)
          : rawLine;
      if (line.trim().isEmpty) continue;
      final index = line.indexOf('=');
      if (index <= 0) continue;
      final key = line.substring(0, index).trim();
      if (key.isEmpty) continue;
      // Keep the value verbatim so a masked secret ("***") round-trips
      // unchanged and the daemon restores the stored value for that key.
      out[key] = line.substring(index + 1);
    }
    return out;
  }

  static Map<String, String> _parseHeaders(String text) {
    final out = <String, String>{};
    for (final rawLine in text.split('\n')) {
      final line = rawLine.replaceAll('\r', '');
      if (line.trim().isEmpty) continue;
      final index = line.indexOf(':');
      if (index <= 0) continue;
      final key = line.substring(0, index).trim();
      if (key.isEmpty) continue;
      // Verbatim masked values ("***") stay untouched; surrounding spaces
      // after the colon are just formatting.
      out[key] = line.substring(index + 1).trim();
    }
    return out;
  }

  static List<String> _parseList(String text) {
    return text
        .split(',')
        .map((part) => part.trim())
        .where((part) => part.isNotEmpty)
        .toList(growable: false);
  }

  Map<String, dynamic>? _buildConfig() {
    final name = _name.text.trim();
    if (name.isEmpty) {
      setState(() => _error = 'enter a server name');
      return null;
    }
    final rpsText = _rateLimitRps.text.trim();
    double? rateLimitRps;
    if (rpsText.isNotEmpty) {
      rateLimitRps = double.tryParse(rpsText);
      if (rateLimitRps == null) {
        setState(() => _error = 'rate limit rps must be a number');
        return null;
      }
    }
    final burstText = _rateLimitBurst.text.trim();
    int? rateLimitBurst;
    if (burstText.isNotEmpty) {
      rateLimitBurst = int.tryParse(burstText);
      if (rateLimitBurst == null) {
        setState(() => _error = 'rate limit burst must be a whole number');
        return null;
      }
    }
    final config = <String, dynamic>{
      'name': name,
      'enabled': _enabled,
      'type': _type,
    };
    if (_type == 'stdio') {
      config['command'] = _command.text
          .trim()
          .split(RegExp(r'\s+'))
          .where((part) => part.isNotEmpty)
          .toList(growable: false);
    } else {
      config['url'] = _url.text.trim();
    }
    config['env'] = _parseEnv(_env.text);
    config['headers'] = _parseHeaders(_headers.text);
    config['description'] = _description.text.trim();
    config['category'] = _category.text.trim();
    if (_installHint.isNotEmpty) config['install_hint'] = _installHint;
    if (rateLimitRps != null) config['rate_limit_rps'] = rateLimitRps;
    if (rateLimitBurst != null) config['rate_limit_burst'] = rateLimitBurst;
    config['allowed_tools'] = _parseList(_allowedTools.text);
    config['denied_tools'] = _parseList(_deniedTools.text);
    config['allow_private'] = _allowPrivate;
    return config;
  }

  Future<void> _submit() async {
    if (_saving) return;
    final config = _buildConfig();
    if (config == null) return;
    setState(() {
      _saving = true;
      _error = null;
    });
    try {
      if (_isEdit) {
        await widget.client.updateMcpServer(_name.text.trim(), config);
      } else {
        await widget.client.createMcpServer(config);
      }
      if (!mounted) return;
      Navigator.of(context).pop(true);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = _friendlyError(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return AlertDialog(
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: palette.border),
      ),
      title: Text(
        _isEdit ? 'edit server' : 'add server',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
          fontSize: 14,
        ),
      ),
      content: SizedBox(
        width: 480,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              _formField(
                keyName: 'mcp-form-name',
                controller: _name,
                label: 'name',
                hint: _isEdit
                    ? 'the server name cannot be changed'
                    : 'short id used in the config file',
                enabled: !_isEdit && !_saving,
              ),
              const SizedBox(height: 8),
              _switchRow(
                keyName: 'mcp-form-enabled',
                label: 'enabled',
                help: 'start this server when the daemon boots',
                value: _enabled,
                onChanged: _saving
                    ? null
                    : (value) => setState(() => _enabled = value),
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'type',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.textPrimary,
                        fontSize: 11.5,
                      ),
                    ),
                  ),
                  const InfoTip(
                    message:
                        'stdio runs a local command and talks over its '
                        'standard input and output. http connects to a remote '
                        'url',
                  ),
                  const SizedBox(width: 8),
                  DropdownButton<String>(
                    key: const ValueKey('mcp-form-type'),
                    value: _type,
                    isDense: true,
                    dropdownColor: palette.surface,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                    underline: Container(height: 1, color: palette.border),
                    items: const <DropdownMenuItem<String>>[
                      DropdownMenuItem<String>(
                        value: 'stdio',
                        child: Text('stdio'),
                      ),
                      DropdownMenuItem<String>(
                        value: 'http',
                        child: Text('http'),
                      ),
                    ],
                    onChanged: _saving
                        ? null
                        : (value) {
                            if (value == null) return;
                            setState(() => _type = value);
                          },
                  ),
                ],
              ),
              const SizedBox(height: 8),
              if (_type == 'stdio')
                _formField(
                  keyName: 'mcp-form-command',
                  controller: _command,
                  label: 'command',
                  hint: 'space separated argv, for example npx -y some-server',
                  enabled: !_saving,
                )
              else
                _formField(
                  keyName: 'mcp-form-url',
                  controller: _url,
                  label: 'url',
                  hint: 'server endpoint, for example https://host/mcp',
                  enabled: !_saving,
                ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-env',
                controller: _env,
                label: 'environment',
                hint: 'one KEY=VALUE per line; masked values are kept as ***',
                enabled: !_saving,
                maxLines: 3,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-headers',
                controller: _headers,
                label: 'headers',
                hint:
                    "one 'Key: Value' per line; masked values are kept as ***",
                enabled: !_saving,
                maxLines: 3,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-description',
                controller: _description,
                label: 'description',
                hint: 'plain words shown in the server list',
                enabled: !_saving,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-category',
                controller: _category,
                label: 'category',
                hint: 'optional group name',
                enabled: !_saving,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-allowed-tools',
                controller: _allowedTools,
                label: 'allowed tools',
                hint:
                    'comma separated short tool names; empty allows every tool',
                enabled: !_saving,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-denied-tools',
                controller: _deniedTools,
                label: 'denied tools',
                hint: 'comma separated short tool names that are always hidden',
                enabled: !_saving,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-rate-limit-rps',
                controller: _rateLimitRps,
                label: 'rate limit rps',
                hint: 'requests per second; empty uses the daemon default',
                enabled: !_saving,
                numeric: true,
              ),
              const SizedBox(height: 8),
              _formField(
                keyName: 'mcp-form-rate-limit-burst',
                controller: _rateLimitBurst,
                label: 'rate limit burst',
                hint: 'burst size; empty uses the daemon default',
                enabled: !_saving,
                numeric: true,
              ),
              const SizedBox(height: 8),
              _switchRow(
                keyName: 'mcp-form-allow-private',
                label: 'allow private addresses',
                help:
                    'lets an http server live on loopback or a private '
                    'network address. link local and metadata addresses stay '
                    'blocked',
                value: _allowPrivate,
                onChanged: _saving
                    ? null
                    : (value) => setState(() => _allowPrivate = value),
              ),
              if (_error != null) ...[
                const SizedBox(height: 8),
                Text(
                  _error!,
                  key: const ValueKey('mcp-form-error'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.error,
                    fontSize: 11,
                  ),
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          key: const ValueKey('mcp-form-cancel'),
          onPressed: _saving ? null : () => Navigator.of(context).pop(false),
          child: Text(
            'cancel',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
        ),
        FilledButton(
          key: const ValueKey('mcp-form-save'),
          onPressed: _saving ? null : _submit,
          style: FilledButton.styleFrom(
            backgroundColor: palette.primary,
            foregroundColor: palette.background,
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(6),
            ),
          ),
          child: Text(
            _saving ? 'saving...' : 'save',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.background,
              fontSize: 11,
              fontWeight: FontWeight.w600,
            ),
          ),
        ),
      ],
    );
  }

  Widget _formField({
    required String keyName,
    required TextEditingController controller,
    required String label,
    required String hint,
    required bool enabled,
    int maxLines = 1,
    bool numeric = false,
  }) {
    final palette = CyberpunkColors.active;
    return TextField(
      key: ValueKey(keyName),
      controller: controller,
      enabled: enabled,
      maxLines: maxLines,
      keyboardType: numeric
          ? const TextInputType.numberWithOptions(decimal: true)
          : TextInputType.text,
      style: CyberpunkTypography.bodySmall.copyWith(
        color: enabled ? palette.textPrimary : palette.textMuted,
        fontSize: 11,
      ),
      decoration: InputDecoration(
        isDense: true,
        labelText: label,
        hintText: hint,
        labelStyle: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 11,
        ),
        hintStyle: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textMuted,
          fontSize: 10.5,
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 9, vertical: 8),
        filled: true,
        fillColor: palette.background,
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border),
        ),
        disabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.border.withValues(alpha: 0.45)),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(6),
          borderSide: BorderSide(color: palette.primary),
        ),
      ),
    );
  }

  Widget _switchRow({
    required String keyName,
    required String label,
    required String help,
    required bool value,
    required ValueChanged<bool>? onChanged,
  }) {
    final palette = CyberpunkColors.active;
    return Row(
      children: [
        Expanded(
          child: Text(
            label,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11.5,
            ),
          ),
        ),
        InfoTip(message: help),
        const SizedBox(width: 8),
        Switch(
          key: ValueKey(keyName),
          value: value,
          onChanged: onChanged,
          activeTrackColor: palette.primary.withValues(alpha: 0.35),
          activeThumbColor: palette.primary,
          inactiveThumbColor: palette.textMuted,
          inactiveTrackColor: palette.surfaceAlt,
        ),
      ],
    );
  }
}
