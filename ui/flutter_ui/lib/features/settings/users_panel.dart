import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/constants.dart';
import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'json5_ish.dart';
import '../ios/ios_shell_state.dart' show kIosTouchTarget;

/// Multi-user awareness section for the settings panel (client-tooling leaf).
///
/// Parity rule with the TUI users view: both surfaces offer the identical
/// capability set. v1 capability set = awareness only:
///
/// - reports whether multi-user auth is enabled, read live from the daemon
///   config (`multiuser.enabled`, fetched via GET /api/v1/config/main)
/// - points every management action at the `meept users` CLI on the daemon
///   host — the daemon exposes no client-callable user-management path yet
///   (no /api/v1/users routes; even the filesystem surface is directories
///   only, so the users store cannot be listed remotely).
///
/// Disabled empty state points at `multiuser.enabled` per spec. Raw keys can
/// never leak here: nothing key-shaped is ever displayed, and the store
/// persists sha256 hashes only anyway.
class UsersPanel extends ConsumerStatefulWidget {
  const UsersPanel({super.key, this.reloadToken = 0});

  /// Bumped by the legacy panel after a raw meept.json5 save so the
  /// multi-user status reflects the saved file without a remount (issue #342).
  final int reloadToken;

  /// Static builder so the command palette can push this panel directly
  /// (no dedicated go_router route yet).
  static WidgetBuilder get builder =>
      (_) => const UsersPanel();

  @override
  ConsumerState<UsersPanel> createState() => _UsersPanelState();
}

class _UsersPanelState extends ConsumerState<UsersPanel> {
  late final SdkApiClient _client;
  Timer? _refreshTimer;

  bool _isLoading = true;
  // null while unknown (config fetch failed); otherwise reflects
  // multiuser.enabled from the live daemon config.
  bool? _multiUserEnabled;

  /// Single-flight guard (FQ-13): the 30s poll skips a tick while a load is
  /// still in flight instead of stacking concurrent config GETs.
  bool _loadInFlight = false;

  /// Generation guard (FQ-13): a forced reload (reloadToken bump) starts a
  /// newer generation; a stale completion never overwrites the newer result.
  int _loadGeneration = 0;

  // ERR-18 (qa-theme-ux-findings.md LOW group): the failed load must say WHY.
  // SdkApiException already carries the daemon's error message for 409/400
  // responses; strip that prefix (the same treatment the drawer's changes tab
  // applies) so the note reads "could not load …: <reason>" instead of a bare
  // class name.
  String? _loadFailureReason;

  /// Strip the SdkApiException prefix, mirroring the drawer's changes tab.
  static String _friendlyError(Object e) =>
      e.toString().replaceFirst('SdkApiException: ', '');

  /// Copy for a failed config/main load. A 403 is the loopback-only gate:
  /// name the daemon flag that admits authenticated remote clients so an
  /// off-host user knows how to open the route (C7 off-host copy).
  static const String _offhostConfigHint =
      'remote clients need transport.http.allow_remote_config=true in '
      'meept.json5 on the daemon host, then restart the daemon';

  static String _loadFailureCopy(Object e) {
    if (e is SdkApiException && e.statusCode == 403) {
      return _offhostConfigHint;
    }
    return _friendlyError(e);
  }

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _load();
    // Poll lightly so toggling multiuser.enabled shows up without reopening
    // settings. Cheap: one small read-only GET.
    _refreshTimer = Timer.periodic(const Duration(seconds: 30), (_) => _load());
  }

  @override
  void dispose() {
    _refreshTimer?.cancel();
    super.dispose();
  }

  @override
  void didUpdateWidget(covariant UsersPanel oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.reloadToken != oldWidget.reloadToken) {
      // An explicit reload wins over an in-flight load: start a new
      // generation so the older completion is discarded when it lands.
      _load(force: true);
    }
  }

  Future<void> _load({bool force = false}) async {
    if (_loadInFlight && !force) return;
    _loadInFlight = true;
    final gen = ++_loadGeneration;
    try {
      // One endpoint for the daemon's main config: GET /api/v1/config/main
      // (path + content + writable). The older duplicate memory-config route
      // is retired; this panel only needs the raw JSON5 text, which is
      // [MainConfigFile.content].
      final file = await _client.getMainConfig();
      if (!mounted || gen != _loadGeneration) return;
      final cfg = decodeJson5Object(file.content);
      final mu = cfg['multiuser'];
      setState(() {
        _isLoading = false;
        _multiUserEnabled = mu is Map && mu['enabled'] == true;
        _loadFailureReason = null;
      });
    } catch (e) {
      if (!mounted || gen != _loadGeneration) return;
      setState(() {
        _isLoading = false;
        _multiUserEnabled = null;
        _loadFailureReason = _loadFailureCopy(e);
      });
    } finally {
      if (gen == _loadGeneration) _loadInFlight = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final ios = isIosPlatform;
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: CyberpunkColors.midGray)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(Icons.people_alt, color: CyberpunkColors.blueInfo, size: 16),
              const SizedBox(width: 8),
              Text(
                'users',
                style: CyberpunkTypography.label.copyWith(
                  color: CyberpunkColors.blueInfo,
                ),
              ),
              const SizedBox(width: 8),
              if (_isLoading)
                SizedBox(
                  width: 12,
                  height: 12,
                  child: CircularProgressIndicator(
                    strokeWidth: 2,
                    valueColor: AlwaysStoppedAnimation<Color>(
                      CyberpunkColors.orangePrimary,
                    ),
                  ),
                )
              else ...[
                Flexible(
                  child: Text(
                    switch (_multiUserEnabled) {
                      true => 'multi-user: on',
                      false => 'multi-user: off',
                      null => 'multi-user: unknown',
                    },
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontFamily: 'SourceCodePro',
                      fontSize: 10,
                      color: switch (_multiUserEnabled) {
                        true => CyberpunkColors.greenSuccess,
                        false => CyberpunkColors.active.textMuted,
                        null => CyberpunkColors.redAlert,
                      },
                    ),
                  ),
                ),
                IconButton(
                  visualDensity: ios
                      ? VisualDensity.standard
                      : VisualDensity.compact,
                  iconSize: 14,
                  constraints: ios
                      ? const BoxConstraints(
                          minWidth: kIosTouchTarget,
                          minHeight: kIosTouchTarget,
                        )
                      : null,
                  tooltip: 'refresh',
                  icon: Icon(
                    Icons.refresh,
                    size: 14,
                    color: CyberpunkColors.orangePrimary,
                  ),
                  onPressed: _load,
                ),
              ],
            ],
          ),
          const SizedBox(height: 4),
          _buildBody(),
        ],
      ),
    );
  }

  Widget _buildBody() {
    final palette = CyberpunkColors.active;
    // Config fetch failed — say so rather than implying anything about mode,
    // and name the failure reason (ERR-18).
    if (!_isLoading && _multiUserEnabled == null) {
      final reason = _loadFailureReason;
      return Text(
        reason == null || reason.isEmpty
            ? 'could not load daemon config to check multi-user state'
            : 'could not load daemon config to check multi-user state: $reason',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.redAlert,
        ),
      );
    }

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        // Spec-mandated disabled empty state when off.
        if (_multiUserEnabled == false)
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Text(
              'multi-user is disabled - set multiuser.enabled = true in '
              'meept.json5 and restart the daemon',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontStyle: FontStyle.italic,
              ),
            ),
          )
        else
          Padding(
            padding: const EdgeInsets.only(bottom: 6),
            child: Text(
              'multi-user auth is active: clients authenticate per user/key '
              '(ids, labels, expiry managed server-side)',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
              ),
            ),
          ),
        Text(
          '// manage via cli on the daemon host:',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontFamily: 'SourceCodePro',
            fontSize: 10,
          ),
        ),
        Text(
          AppConstants.defaultCliGuidance,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontFamily: 'SourceCodePro',
            fontSize: 10,
          ),
        ),
      ],
    );
  }
}
