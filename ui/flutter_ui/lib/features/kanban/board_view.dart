// Kanban board VIEW — the board renderer (plan tree: kanban-board 05/05
// 'flutter-board-view', surface-kit pass).
//
// GUI twin of the TUI kanban panel (internal/tui/kanban_view*.go): a
// horizontal column list, each column a vertical card list, with the same
// lowercase wip legend semantics ("doing(1/2 wip)" → rendered here as
// "doing (1/2 wip)" per the leaf spec).
//
// This widget is PRESENTATIONAL: the surface (kanban_tab.dart) owns the load,
// the project scope / search filters, the mutations (move / takeover), the
// card sheet and the snackbars, and hands this renderer the columns plus the
// cards that survived filtering. Keeping it dumb is what lets one board be
// scoped honestly: the renderer never decides what a card belongs to.
//
// Column legends are the TUI's columnLegend text and a card's state is always
// carried by those WORDS (plus the column heading above it) — never by colour
// alone (design principle 4).
//
// All UI text lowercase per the repo convention (data like card titles is
// shown verbatim; column NAMES are lowercased at render like the TUI's
// strings.ToLower). No dart:io, web-safe by construction.

import 'package:material_ui/material_ui.dart';

import '../../theme/colors.dart';
import 'card_tile.dart';
import 'kanban_models.dart';

/// The column legend with TUI semantics: `"<name> (<count>)"` or
/// `"<name> (<count>/<limit> wip)"` when the column has a wip limit
/// (internal/tui/kanban_view_render.go columnLegend). Exported so the
/// surface's tests pin the exact words the board claims.
String kanbanColumnLegend(KanbanColumn column, int count) {
  final wip = column.wip > 0 ? '/${column.wip} wip' : '';
  return '${column.name.toLowerCase()} ($count$wip)';
}

/// One board: every column in position order, each with its cards in `order`
/// order.
///
/// [cards] is the already-filtered card set (the surface applies the project
/// scope and the search); [onMove]/[onOpenDetail] are the surface's callbacks,
/// so this widget never talks to the service.
class KanbanBoardView extends StatelessWidget {
  const KanbanBoardView({
    super.key,
    required this.columns,
    required this.cards,
    required this.onMove,
    required this.onOpenDetail,
  });

  /// Columns in `position` order (the surface sorts them).
  final List<KanbanColumn> columns;

  /// Cards that survived the surface's filters, in any order (each column
  /// sorts its own slice by `order`).
  final List<KanbanCard> cards;

  /// Called with the card and the chosen target column's id.
  final void Function(KanbanCard card, String targetColumnId) onMove;

  /// Called when a card body is tapped (the surface opens the sheet).
  final void Function(KanbanCard card) onOpenDetail;

  List<KanbanCard> _cardsIn(String columnId) {
    final inColumn = cards.where((c) => c.columnId == columnId).toList();
    inColumn.sort((a, b) => a.order.compareTo(b.order));
    return inColumn;
  }

  @override
  Widget build(BuildContext context) {
    return ListView.builder(
      scrollDirection: Axis.horizontal,
      padding: const EdgeInsets.all(8),
      itemCount: columns.length,
      itemBuilder: (context, index) => _buildColumn(columns[index]),
    );
  }

  Widget _buildColumn(KanbanColumn column) {
    final inColumn = _cardsIn(column.id);
    final moveTargets = columns.where((c) => c.id != column.id).toList();
    return SizedBox(
      width: 300,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 4),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            // The column's WORD: the state of every card under it is read
            // from this heading, so it is never colour-only.
            Text(
              kanbanColumnLegend(column, inColumn.length),
              key: ValueKey('kanban-column-legend-${column.id}'),
              style: TextStyle(
                color: CyberpunkColors.orangePrimary,
                fontSize: 13,
                fontWeight: FontWeight.bold,
              ),
            ),
            const SizedBox(height: 6),
            Expanded(
              child: inColumn.isEmpty
                  ? Center(
                      child: Text(
                        'no cards',
                        style: TextStyle(
                          color: CyberpunkColors.active.textMuted,
                          fontSize: 12,
                        ), // TX-1: white38 -> border-muted (AX-3 contrast)
                      ),
                    )
                  : ListView.builder(
                      key: ValueKey('kanban-column-${column.id}'),
                      itemCount: inColumn.length,
                      itemBuilder: (context, index) => KanbanCardTile(
                        card: inColumn[index],
                        moveTargets: moveTargets,
                        onMove: (targetId) => onMove(inColumn[index], targetId),
                        onOpenDetail: () => onOpenDetail(inColumn[index]),
                      ),
                    ),
            ),
          ],
        ),
      ),
    );
  }
}

/// Humanized lease age for the C10 snackbar (lowercase, short form):
/// "45 s" / "12 m" / "3 h 20 m" / "2 d". Null age reads "age unknown".
String humanizeLeaseAge(Duration? age) {
  if (age == null) return 'age unknown';
  final inSeconds = age.inSeconds;
  if (inSeconds < 60) return '${inSeconds}s';
  if (age.inMinutes < 60) return '${age.inMinutes}m';
  if (age.inHours < 24) return '${age.inHours}h ${age.inMinutes % 60}m';
  return '${age.inDays}d';
}
