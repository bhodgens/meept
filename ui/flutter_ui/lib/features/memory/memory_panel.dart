import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../models/api_models.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../widgets/error_banner.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../../widgets/tool_panel_shell.dart';

/// Memory panel - search and browse episodic and task memories
class MemoryPanel extends ConsumerStatefulWidget {
  const MemoryPanel({super.key});

  @override
  ConsumerState<MemoryPanel> createState() => _MemoryPanelState();
}

class _MemoryPanelState extends ConsumerState<MemoryPanel> {
  final _queryController = TextEditingController();
  List<MemoryResultModel> _memories = [];
  bool _isLoading = false;
  bool _hasSearched = false;
  String? _error;
  Timer? _debounceTimer;

  @override
  void initState() {
    super.initState();
    _loadRecentMemories();
  }

  @override
  void dispose() {
    _queryController.dispose();
    _debounceTimer?.cancel();
    super.dispose();
  }

  Future<void> _loadRecentMemories() async {
    setState(() {
      _isLoading = true;
    });
    try {
      // SdkApiClient.getRecentMemoriesRaw returns the raw `memories`
      // array; we deserialize via the local MemoryResultModel.fromJson
      // because it expects a nested `memory` Map shape.
      final client = ref.read(sdkClientProvider);
      final data = await client.getRecentMemoriesRaw(limit: 20);
      if (mounted) {
        setState(() {
          _memories = data.map((m) => MemoryResultModel.fromJson(m)).toList();
          _isLoading = false;
          _hasSearched = false;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = surfaceErrorLine(e);
          _isLoading = false;
        });
      }
    }
  }

  Future<void> _searchMemories() async {
    final query = _queryController.text.trim();
    if (query.isEmpty) {
      _loadRecentMemories();
      return;
    }

    setState(() {
      _isLoading = true;
      _hasSearched = true;
    });
    try {
      final client = ref.read(sdkClientProvider);
      final data = await client.queryMemoryRaw(query: query, limit: 20);
      if (mounted) {
        setState(() {
          _memories = data.map((m) => MemoryResultModel.fromJson(m)).toList();
          _isLoading = false;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = surfaceErrorLine(e);
          _isLoading = false;
        });
      }
    }
  }

  void _onQueryChanged(String query) {
    _debounceTimer?.cancel();
    if (query.trim().isEmpty) {
      // Clearing the search returns to the recent-memories browser instead
      // of leaving the last query's results (or 'no memories found') stuck.
      setState(() => _hasSearched = false);
      _loadRecentMemories();
      return;
    }
    _debounceTimer = Timer(const Duration(milliseconds: 500), () {
      if (query.trim().isNotEmpty) {
        _searchMemories();
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        color: CyberpunkColors.darkGray.withValues(alpha: 0.5),
        border: Border(
          top: BorderSide(
            color: CyberpunkColors.orangePrimary.withValues(alpha: 0.3),
            width: 1,
          ),
        ),
      ),
      child: ToolPanelShell(
        title: 'memory',
        icon: Icons.memory,
        actions: [
          IconButton(
            icon: const Icon(Icons.refresh, size: 16),
            onPressed: _loadRecentMemories,
            padding: EdgeInsets.zero,
            constraints: const BoxConstraints(),
            tooltip: 'refresh',
          ),
        ],
        header: _buildSearchField(),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (_error != null)
              ErrorBanner(message: _error!, onDismiss: _loadRecentMemories),
            Expanded(
              child: _isLoading && _memories.isEmpty
                  ? Center(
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
                    )
                  : _memories.isNotEmpty
                  ? ListView.builder(
                      itemCount: _memories.length,
                      itemBuilder: (context, index) {
                        return _buildMemoryItem(_memories[index]);
                      },
                    )
                  : _hasSearched
                  ? Center(
                      child: Column(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            Icons.search_off,
                            color: CyberpunkColors.active.textMuted,
                            size: 48,
                          ),
                          const SizedBox(height: 8),
                          Text(
                            'no memories found',
                            style: CyberpunkTypography.bodySmall.copyWith(
                              color: CyberpunkColors.active.textMuted,
                            ),
                          ),
                        ],
                      ),
                    )
                  : const Center(
                      child: Text(
                        'search or browse memories',
                        style: CyberpunkTypography.bodySmall,
                      ),
                    ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildSearchField() {
    return TextField(
      controller: _queryController,
      onChanged: _onQueryChanged,
      style: CyberpunkTypography.bodySmall.copyWith(
        fontFamily: 'SourceCodePro',
      ),
      decoration: InputDecoration(
        hintText: 'search memories...',
        hintStyle: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.active.textMuted,
        ),
        prefixIcon: const Icon(Icons.search, size: 18),
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(8),
          borderSide: BorderSide(color: CyberpunkColors.midGray),
        ),
        contentPadding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
        filled: true,
        fillColor: CyberpunkColors.black,
      ),
    );
  }

  Widget _buildMemoryItem(MemoryResultModel memory) {
    return Container(
      margin: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: CyberpunkColors.black.withValues(alpha: 0.3),
        border: Border.all(
          color: _getRelevanceColor(
            memory.relevanceScore,
          ).withValues(alpha: 0.3),
          width: 1,
        ),
        borderRadius: BorderRadius.circular(8),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              _buildTypeIcon(memory.type),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  memory.source.toLowerCase(),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.active.textMuted,
                    fontSize: 10,
                  ),
                ),
              ),
              Text(
                '${(memory.relevanceScore * 100).toInt()}%',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: _getRelevanceColor(memory.relevanceScore),
                  fontWeight: FontWeight.bold,
                  fontSize: 10,
                ),
              ),
            ],
          ),
          const SizedBox(height: 8),
          Text(
            memory.content,
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: 'SourceCodePro',
              height: 1.4,
            ),
            maxLines: 4,
            overflow: TextOverflow.ellipsis,
          ),
          if (memory.category.isNotEmpty || memory.sessionId != null) ...[
            const SizedBox(height: 6),
            Wrap(
              spacing: 4,
              runSpacing: 4,
              children: [
                if (memory.category.isNotEmpty) _buildChip(memory.category),
                if (memory.sessionId != null) _buildChip('session'),
                if (memory.taskId != null) _buildChip('task'),
              ],
            ),
          ],
        ],
      ),
    );
  }

  Widget _buildTypeIcon(String type) {
    IconData icon;
    Color color;
    switch (type.toLowerCase()) {
      case 'episodic':
        icon = Icons.chat_bubble_outline;
        color = CyberpunkColors.blueInfo;
        break;
      case 'task':
        icon = Icons.assignment_outlined;
        color = CyberpunkColors.orangePrimary;
        break;
      case 'personality':
        icon = Icons.person_outline;
        color = CyberpunkColors.orangeAccent; // TX-1: purple -> accent role
        break;
      default:
        icon = Icons.storage_outlined;
        color = CyberpunkColors.active.textMuted;
    }
    return Icon(icon, color: color, size: 14);
  }

  Widget _buildChip(String label) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
      decoration: BoxDecoration(
        color: CyberpunkColors.midGray.withValues(alpha: 0.2),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Text(
        label.toLowerCase(),
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 9,
          color: CyberpunkColors.active.textMuted,
        ),
      ),
    );
  }

  Color _getRelevanceColor(double score) {
    if (score >= 0.8) return CyberpunkColors.greenSuccess;
    if (score >= 0.6) return CyberpunkColors.orangePrimary;
    // TX-1: amber -> warning role
    if (score >= 0.4) return CyberpunkColors.yellowWarning;
    return CyberpunkColors.redAlert;
  }
}
