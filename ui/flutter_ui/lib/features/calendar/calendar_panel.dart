import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart';

import '../../models/api_models.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../services/sdk_client.dart' show SdkApiException;
import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../widgets/error_banner.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import '../../widgets/tool_panel_shell.dart';

/// Calendar panel - displays upcoming events and allows creating new ones
class CalendarPanel extends ConsumerStatefulWidget {
  const CalendarPanel({super.key});

  @override
  ConsumerState<CalendarPanel> createState() => _CalendarPanelState();
}

class _CalendarPanelState extends ConsumerState<CalendarPanel> {
  List<CalendarEvent> _events = [];
  bool _isLoading = false;
  String? _error;

  /// The daemon answered 503 "calendar service not available", i.e. it booted
  /// with `calendar.enabled = false`. That is a configuration state, not a
  /// failure: nothing is busy and nothing is broken, so the panel explains
  /// how to switch the feature on instead of showing an error banner (whose
  /// retry button could never succeed).
  bool _notConfigured = false;

  @override
  void initState() {
    super.initState();
    _loadEvents();
  }

  Future<void> _loadEvents() async {
    setState(() => _isLoading = true);
    try {
      final client = ref.read(sdkClientProvider);
      // Get today's events
      final data = await client.getCalendarTodayRaw();
      final eventsData = data['events'] as List? ?? [];
      if (mounted) {
        setState(() {
          _events = eventsData
              .map((e) => CalendarEvent.fromJson(e as Map<String, dynamic>))
              .toList();
          _isLoading = false;
          // Clear stale error on successful retry so the error banner
          // does not persist after the issue is resolved.
          _error = null;
          _notConfigured = false;
        });
      }
    } catch (e) {
      if (mounted) {
        // A switched-off feature is not an error: the client tags it with a
        // typed marker so the panel never has to match the server's wording.
        final unavailable = e is SdkApiException && e.isServiceUnavailable;
        setState(() {
          _notConfigured = unavailable;
          _error = unavailable ? null : surfaceErrorLine(e);
          _isLoading = false;
        });
      }
    }
  }

  void _showCreateEventDialog() {
    showDialog(
      context: context,
      builder: (context) => _CreateEventDialog(onCreate: _createEvent),
    );
  }

  Future<void> _createEvent(
    String summary,
    DateTime start,
    DateTime end,
    String? description,
  ) async {
    try {
      final client = ref.read(sdkClientProvider);
      await client.createCalendarEvent(
        summary: summary,
        start: start,
        end: end,
        description: description,
      );
      if (mounted) {
        Navigator.pop(context);
        _loadEvents();
        ScaffoldMessenger.of(context).showSnackBar(
          SnackBar(
            content: const Text('event created'),
            backgroundColor: CyberpunkColors.greenSuccess,
          ),
        );
      }
    } catch (e) {
      if (!mounted) return;
      // A write failed because the feature is switched off: flip to the
      // not-configured state rather than a snackbar about a write failure the
      // operator cannot retry into success.
      if (e is SdkApiException && e.isServiceUnavailable) {
        setState(() {
          _notConfigured = true;
          _error = null;
        });
        return;
      }
      ScaffoldMessenger.of(context).showSnackBar(
        SnackBar(
          content: Text('failed to create event: ${surfaceErrorLine(e)}'),
          backgroundColor: CyberpunkColors.redAlert,
        ),
      );
    }
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      color: CyberpunkColors.darkGray,
      child: ToolPanelShell(
        title: 'calendar',
        icon: Icons.calendar_today,
        actions: [
          // While the feature is switched off every one of these would answer
          // the same 503 again, so the not-configured state offers none of
          // them (no retry that cannot succeed, no create dialog that cannot
          // write).
          if (!_notConfigured) ...[
            IconButton(
              icon: const Icon(Icons.add, size: 18),
              onPressed: _showCreateEventDialog,
              constraints: isIosPlatform
                  ? const BoxConstraints(
                      minWidth: kIosTouchTarget,
                      minHeight: kIosTouchTarget,
                    )
                  : null,
              tooltip: 'create event',
            ),
            IconButton(
              icon: const Icon(Icons.refresh, size: 16),
              onPressed: _loadEvents,
              constraints: isIosPlatform
                  ? const BoxConstraints(
                      minWidth: kIosTouchTarget,
                      minHeight: kIosTouchTarget,
                    )
                  : null,
              tooltip: 'refresh',
            ),
          ],
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (_error != null)
              ErrorBanner(message: _error!, onDismiss: _loadEvents),
            Expanded(
              child: _notConfigured ? _buildNotConfigured() : _buildEventList(),
            ),
          ],
        ),
      ),
    );
  }

  /// Explicit "feature is switched off" state.
  ///
  /// Rendered when the daemon answers 503 "calendar service not available",
  /// which happens whenever it booted with `calendar.enabled = false`
  /// (internal/daemon/components_boot_multagent.go gates the calendar service
  /// on that key, so every /api/v1/calendar/* route 503s). Deliberately NOT
  /// an [ErrorBanner]: nothing failed, and the banner's retry affordance
  /// would loop forever.
  Widget _buildNotConfigured() {
    return Center(
      key: const ValueKey('calendar-not-configured'),
      child: Padding(
        padding: const EdgeInsets.all(24),
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(
              Icons.event_busy,
              color: CyberpunkColors.active.textMuted,
              size: 40,
            ),
            const SizedBox(height: 12),
            Text(
              'calendar is not configured on this daemon '
              '(calendar.enabled = false)',
              textAlign: TextAlign.center,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textPrimary,
              ),
            ),
            const SizedBox(height: 8),
            Text(
              'enable it in settings -> config files -> meept.json5, '
              'then restart the daemon',
              textAlign: TextAlign.center,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 10,
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildEventList() {
    if (_isLoading) {
      return Center(
        child: SizedBox(
          width: 20,
          height: 20,
          child: CircularProgressIndicator(
            strokeWidth: 2,
            valueColor: AlwaysStoppedAnimation<Color>(
              CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      );
    }

    if (_events.isEmpty) {
      return Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Icon(
              Icons.event_busy,
              color: CyberpunkColors.active.textMuted,
              size: 48,
            ),
            const SizedBox(height: 8),
            Text(
              'no events today',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
              ),
            ),
          ],
        ),
      );
    }

    return ListView.builder(
      itemCount: _events.length,
      itemBuilder: (context, index) => _buildEventItem(_events[index]),
    );
  }

  Widget _buildEventItem(CalendarEvent event) {
    final timeFormat = DateFormat('HH:mm');
    final duration = event.end.difference(event.start);
    final isAllDay =
        event.start.hour == 0 &&
        event.start.minute == 0 &&
        event.end.hour == 0 &&
        event.end.minute == 0 &&
        duration.inHours >= 23;

    return Container(
      margin: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: CyberpunkColors.black.withValues(alpha: 0.3),
        border: Border.all(
          color: CyberpunkColors.orangePrimary.withValues(alpha: 0.3),
          width: 1,
        ),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Icon(
                Icons.access_time,
                size: 14,
                color: CyberpunkColors.orangeBright,
              ),
              const SizedBox(width: 6),
              Text(
                isAllDay
                    ? 'all day'
                    : '${timeFormat.format(event.start)} - ${timeFormat.format(event.end)}',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.orangeBright,
                  fontSize: 10,
                  fontFamily: 'SourceCodePro',
                ),
              ),
              const Spacer(),
              if (event.location != null)
                Icon(
                  Icons.location_on,
                  size: 14,
                  color: CyberpunkColors.active.textMuted,
                ),
            ],
          ),
          const SizedBox(height: 6),
          Text(
            event.summary,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.active.textPrimary,
              fontWeight: FontWeight.bold,
            ),
          ),
          if (event.description != null && event.description!.isNotEmpty) ...[
            const SizedBox(height: 4),
            Text(
              event.description!,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.active.textMuted,
                fontSize: 10,
              ),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ],
        ],
      ),
    );
  }
}

class _CreateEventDialog extends StatefulWidget {
  final Function(String, DateTime, DateTime, String?) onCreate;

  const _CreateEventDialog({required this.onCreate});

  @override
  State<_CreateEventDialog> createState() => _CreateEventDialogState();
}

class _CreateEventDialogState extends State<_CreateEventDialog> {
  final _summaryController = TextEditingController();
  final _descriptionController = TextEditingController();
  String? _summaryError;
  DateTime _startDate = DateTime.now();
  DateTime _endDate = DateTime.now().add(const Duration(hours: 1));

  /// Ensures [_endDate] is strictly greater than [_startDate].
  /// If they are equal or [_endDate] is earlier, bumps [_endDate] to
  /// [_startDate] + 1 minute. Called after every date/time mutation.
  void _clampEndDate() {
    if (!_endDate.isAfter(_startDate)) {
      _endDate = _startDate.add(const Duration(minutes: 1));
    }
  }

  @override
  Widget build(BuildContext context) {
    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      // On iOS keep the dialog within screen - 32pt so the phone layout has
      // room for the stacked pickers; desktop keeps the default inset.
      insetPadding: isIosPlatform
          ? const EdgeInsets.symmetric(horizontal: 16, vertical: 24)
          : null,
      title: const Text('create event'),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              controller: _summaryController,
              onChanged: (_) {
                if (_summaryError != null) {
                  setState(() => _summaryError = null);
                }
              },
              decoration: InputDecoration(
                labelText: 'summary',
                errorText: _summaryError,
                border: const OutlineInputBorder(),
              ),
              style: CyberpunkTypography.bodySmall,
            ),
            const SizedBox(height: 12),
            TextField(
              controller: _descriptionController,
              decoration: const InputDecoration(
                labelText: 'description',
                border: OutlineInputBorder(),
              ),
              maxLines: 3,
              style: CyberpunkTypography.bodySmall,
            ),
            const SizedBox(height: 12),
            Align(
              alignment: Alignment.centerLeft,
              child: Text(
                'start',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                  fontSize: 10,
                ),
              ),
            ),
            const SizedBox(height: 4),
            _PickerPair(
              first: ElevatedButton.icon(
                onPressed: () async {
                  final picked = await showDatePicker(
                    context: context,
                    initialDate: _startDate,
                    firstDate: DateTime.now(),
                    lastDate: DateTime.now().add(const Duration(days: 365)),
                  );
                  if (picked != null) {
                    setState(() {
                      // Preserve the time component and duration delta.
                      final duration = _endDate.difference(_startDate);
                      _startDate = DateTime(
                        picked.year,
                        picked.month,
                        picked.day,
                        _startDate.hour,
                        _startDate.minute,
                      );
                      _endDate = _startDate.add(duration);
                      _clampEndDate();
                    });
                  }
                },
                icon: const Icon(Icons.calendar_today),
                label: Text(DateFormat('yyyy-MM-dd').format(_startDate)),
              ),
              second: ElevatedButton.icon(
                onPressed: () async {
                  final time = await showTimePicker(
                    context: context,
                    initialTime: TimeOfDay.fromDateTime(_startDate),
                  );
                  if (time != null) {
                    setState(() {
                      final newStart = DateTime(
                        _startDate.year,
                        _startDate.month,
                        _startDate.day,
                        time.hour,
                        time.minute,
                      );
                      // Preserve positive duration; collapse to +1m if needed.
                      final duration = _endDate.difference(_startDate);
                      _startDate = newStart;
                      if (duration.inMinutes < 1) {
                        _endDate = newStart.add(const Duration(minutes: 1));
                      } else {
                        _endDate = newStart.add(duration);
                      }
                      _clampEndDate();
                    });
                  }
                },
                icon: const Icon(Icons.access_time),
                label: Text(DateFormat('HH:mm').format(_startDate)),
              ),
            ),
            const SizedBox(height: 12),
            Align(
              alignment: Alignment.centerLeft,
              child: Text(
                'end',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.active.textMuted,
                  fontSize: 10,
                ),
              ),
            ),
            const SizedBox(height: 4),
            _PickerPair(
              first: ElevatedButton.icon(
                onPressed: () async {
                  final picked = await showDatePicker(
                    context: context,
                    initialDate: _endDate.isAfter(_startDate)
                        ? _endDate
                        : _startDate.add(const Duration(minutes: 1)),
                    firstDate: _startDate,
                    lastDate: _startDate.add(const Duration(days: 365)),
                  );
                  if (picked != null) {
                    setState(() {
                      _endDate = DateTime(
                        picked.year,
                        picked.month,
                        picked.day,
                        _endDate.hour,
                        _endDate.minute,
                      );
                      _clampEndDate();
                    });
                  }
                },
                icon: const Icon(Icons.event),
                label: Text(DateFormat('yyyy-MM-dd').format(_endDate)),
              ),
              second: ElevatedButton.icon(
                onPressed: () async {
                  final time = await showTimePicker(
                    context: context,
                    initialTime: TimeOfDay.fromDateTime(_endDate),
                  );
                  if (time != null) {
                    setState(() {
                      _endDate = DateTime(
                        _endDate.year,
                        _endDate.month,
                        _endDate.day,
                        time.hour,
                        time.minute,
                      );
                      _clampEndDate();
                    });
                  }
                },
                icon: const Icon(Icons.access_time),
                label: Text(DateFormat('HH:mm').format(_endDate)),
              ),
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('cancel'),
        ),
        ElevatedButton(
          onPressed: () {
            final summary = _summaryController.text.trim();
            if (summary.isEmpty) {
              setState(() => _summaryError = 'enter a summary');
              return;
            }
            setState(() => _summaryError = null);
            widget.onCreate(
              summary,
              _startDate,
              _endDate,
              _descriptionController.text.trim().isEmpty
                  ? null
                  : _descriptionController.text.trim(),
            );
          },
          child: const Text('create'),
        ),
      ],
    );
  }

  @override
  void dispose() {
    _summaryController.dispose();
    _descriptionController.dispose();
    super.dispose();
  }
}

/// Lays out a date button and a time button. On phone-width screens
/// (< 600pt, where the dialog body is too narrow for both buttons side by
/// side) the pair stacks vertically; wider (desktop) dialogs keep the
/// side-by-side row. Uses MediaQuery rather than LayoutBuilder because
/// AlertDialog measures its content with intrinsics, which LayoutBuilder
/// does not support.
class _PickerPair extends StatelessWidget {
  final Widget first;
  final Widget second;

  const _PickerPair({required this.first, required this.second});

  @override
  Widget build(BuildContext context) {
    final narrow = MediaQuery.sizeOf(context).width < 600;
    if (narrow) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [first, const SizedBox(height: 8), second],
      );
    }
    return Row(
      children: [
        Expanded(child: first),
        const SizedBox(width: 8),
        Expanded(child: second),
      ],
    );
  }
}
