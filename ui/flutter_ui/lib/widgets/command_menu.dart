// Meept command menu — the ONE dropdown menu family for the GUI (V2 design).
//
// Picked from `sketches/dropdown-menus/03-command-menu` (2026-12-31 owner
// ruling: every dropdown becomes the V2 command menu, with one exception —
// no footer bar / "x of y" counter).
//
// Grammar:
//   * panel: surfaceAlt fill, 1px border, 6px radius, soft drop shadow,
//     280..380px wide (text-measured, clamped), 380px max height.
//   * rows: 30px min height, monospace 11px, hover / keyboard-active row gets
//     primary @ 0.12 fill and a 2px left primary rule; the picked option shows
//     a leading check mark and accent text.
//   * destructive rows paint error-red. When [confirmDestructive] is set a
//     first click arms the row (`confirm: <label>` + `again` badge) and the
//     second click commits. Surfaces that already confirm via a dialog leave
//     it off (the dialog is the confirm step).
//   * a type-to-filter field appears automatically when the menu has more
//     than [kMeeptMenuFilterThreshold] options; arrows / enter / esc work in
//     every menu.
//   * no footer bar (owner exception): the menu ends after its last row.
import 'dart:math' as math;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

import '../theme/app_palette.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';

/// Options above this count get the auto-focused filter field.
const int kMeeptMenuFilterThreshold = 5;

const double kMeeptMenuMinWidth = 280;
const double kMeeptMenuMaxWidth = 380;
const double kMeeptMenuMaxHeight = 380;
const double kMeeptMenuMinRowHeight = 30;

/// One row in a [showMeeptMenu]. The value is what the caller gets back.
class MeeptMenuOption<T> {
  const MeeptMenuOption({
    required this.value,
    required this.label,
    this.description,
    this.group,
    this.destructive = false,
    this.enabled = true,
    this.key,
  });

  final T value;
  final String label;

  /// Optional second line under the label (10px muted).
  final String? description;

  /// Optional section header; consecutive options sharing a group render
  /// under one header.
  final String? group;

  /// Destructive rows paint error-red.
  final bool destructive;

  /// Disabled rows paint muted and never pick.
  final bool enabled;

  /// Key on the row's widget (tests address rows through this).
  final Key? key;
}

/// Open the V2 command menu anchored beneath [anchorRect] (a trigger button)
/// or at [pointerPosition] (a right-click / long-press menu). Returns the
/// picked value, or null when dismissed.
Future<T?> showMeeptMenu<T>({
  required BuildContext context,
  required List<MeeptMenuOption<T>> options,
  T? value,
  Rect? anchorRect,
  Offset? pointerPosition,
  Key? menuKey,
  String? header,
  bool confirmDestructive = false,
}) {
  assert(options.isNotEmpty, 'showMeeptMenu needs at least one option');
  assert(
    (anchorRect == null) != (pointerPosition == null),
    'pass exactly one of anchorRect or pointerPosition',
  );
  final navigator = Navigator.of(context, rootNavigator: true);
  return navigator.push<T>(
    _MeeptMenuRoute<T>(
      options: options,
      value: value,
      anchorRect: anchorRect,
      pointerPosition: pointerPosition,
      menuKey: menuKey,
      header: header,
      confirmDestructive: confirmDestructive,
      barrierLabel: MaterialLocalizations.of(context).modalBarrierDismissLabel,
    ),
  );
}

/// Open a V2-style panel around arbitrary content ([builder]) anchored at
/// [anchorRect]. Used by custom popovers that are not option lists (the
/// sessions filter popover). Dismisses on outside tap; content that handles
/// esc should pop the route itself.
Future<void> showMeeptPanel({
  required BuildContext context,
  required Rect anchorRect,
  required WidgetBuilder builder,
  Key? panelKey,
  double minWidth = 248,
  double maxWidth = kMeeptMenuMaxWidth,
}) {
  final navigator = Navigator.of(context, rootNavigator: true);
  return navigator.push<void>(
    _MeeptMenuRoute<void>(
      options: const <MeeptMenuOption<void>>[],
      anchorRect: anchorRect,
      panelKey: panelKey,
      panelBuilder: builder,
      panelMinWidth: minWidth,
      panelMaxWidth: maxWidth,
      barrierLabel: MaterialLocalizations.of(context).modalBarrierDismissLabel,
    ),
  );
}

class _MeeptMenuRoute<T> extends PopupRoute<T> {
  _MeeptMenuRoute({
    required this.options,
    this.value,
    this.anchorRect,
    this.pointerPosition,
    this.menuKey,
    this.panelKey,
    this.panelBuilder,
    this.panelMinWidth = kMeeptMenuMinWidth,
    this.panelMaxWidth = kMeeptMenuMaxWidth,
    this.header,
    this.confirmDestructive = false,
    required this.barrierLabel,
  });

  final List<MeeptMenuOption<T>> options;
  final T? value;
  final Rect? anchorRect;
  final Offset? pointerPosition;
  final Key? menuKey;
  final Key? panelKey;
  final WidgetBuilder? panelBuilder;
  final double panelMinWidth;
  final double panelMaxWidth;
  final String? header;
  final bool confirmDestructive;
  @override
  final String barrierLabel;

  @override
  Color? get barrierColor => Colors.transparent;

  @override
  bool get barrierDismissible => true;

  @override
  Duration get transitionDuration => const Duration(milliseconds: 90);

  @override
  Duration get reverseTransitionDuration => const Duration(milliseconds: 70);

  @override
  Widget buildTransitions(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
    Widget child,
  ) {
    return FadeTransition(
      opacity: CurvedAnimation(parent: animation, curve: Curves.easeOut),
      child: child,
    );
  }

  @override
  Widget buildPage(
    BuildContext context,
    Animation<double> animation,
    Animation<double> secondaryAnimation,
  ) {
    final palette = CyberpunkColors.active;
    final Widget content = panelBuilder != null
        ? Container(
            decoration: _meeptPanelDecoration(palette),
            clipBehavior: Clip.antiAlias,
            child: SingleChildScrollView(
              primary: false,
              child: ConstrainedBox(
                constraints: BoxConstraints(
                  minWidth: panelMinWidth,
                  maxWidth: panelMaxWidth,
                ),
                child: Builder(builder: panelBuilder!),
              ),
            ),
          )
        : _MeeptMenuPanel<T>(
            menuKey: menuKey,
            options: options,
            value: value,
            header: header,
            confirmDestructive: confirmDestructive,
          );
    return CustomSingleChildLayout(
      delegate: _MeeptMenuLayout(
        anchorRect: anchorRect,
        pointerPosition: pointerPosition,
      ),
      child: Material(
        key: panelKey,
        type: MaterialType.transparency,
        child: content,
      ),
    );
  }
}

/// The V2 panel chrome: surfaceAlt fill, 1px border, 6px radius, soft shadow.
BoxDecoration _meeptPanelDecoration(AppPalette palette) => BoxDecoration(
  color: palette.surfaceAlt,
  border: Border.all(color: palette.border),
  borderRadius: BorderRadius.circular(6),
  boxShadow: [
    BoxShadow(
      color: Colors.black.withValues(alpha: 0.55),
      blurRadius: 28,
      offset: const Offset(0, 10),
    ),
  ],
);

/// Positions the menu in the overlay: beneath the trigger (flipping above
/// when there is no room), or at a pointer, growing leftwards when the
/// pointer sits on the right half of the screen (Material showMenu parity —
/// pinned by the session row menu anchor test).
class _MeeptMenuLayout extends SingleChildLayoutDelegate {
  const _MeeptMenuLayout({this.anchorRect, this.pointerPosition});

  final Rect? anchorRect;
  final Offset? pointerPosition;

  static const double _edge = 8;
  static const double _gap = 4;

  @override
  BoxConstraints getConstraintsForChild(BoxConstraints constraints) {
    final maxW = math.max(
      120.0,
      math.min(kMeeptMenuMaxWidth, constraints.maxWidth - 2 * _edge),
    );
    final maxH = math.max(
      120.0,
      math.min(kMeeptMenuMaxHeight, constraints.maxHeight - 2 * _edge),
    );
    return BoxConstraints(
      minWidth: math.min(kMeeptMenuMinWidth, maxW),
      maxWidth: maxW,
      maxHeight: maxH,
    );
  }

  @override
  Offset getPositionForChild(Size size, Size childSize) {
    final w = childSize.width;
    final h = childSize.height;
    final pointer = pointerPosition;
    if (pointer != null) {
      // Material showMenu parity: the flipped-left menu's RIGHT edge sits on
      // the pointer (no edge inset on that side), pinned by the session row
      // menu anchor test.
      var left = pointer.dx;
      if (left + w > size.width - _edge) left = pointer.dx - w;
      left = left.clamp(0.0, math.max(0.0, size.width - w));
      var top = pointer.dy;
      if (top + h > size.height - _edge) top = pointer.dy - h;
      top = top.clamp(0.0, math.max(0.0, size.height - h));
      return Offset(left, top);
    }
    final anchor = anchorRect ?? Rect.zero;
    var left = anchor.left;
    if (left + w > size.width - _edge) left = size.width - w - _edge;
    left = left.clamp(_edge, math.max(_edge, size.width - w - _edge));
    var top = anchor.bottom + _gap;
    if (top + h > size.height - _edge) {
      final above = anchor.top - h - _gap;
      top = above >= _edge ? above : math.max(_edge, size.height - h - _edge);
    }
    return Offset(left, top);
  }

  @override
  bool shouldRelayout(_MeeptMenuLayout oldDelegate) {
    return oldDelegate.anchorRect != anchorRect ||
        oldDelegate.pointerPosition != pointerPosition;
  }
}

/// The interactive menu body: optional filter field, option rows, keyboard.
class _MeeptMenuPanel<T> extends StatefulWidget {
  const _MeeptMenuPanel({
    required this.menuKey,
    required this.options,
    required this.value,
    required this.header,
    required this.confirmDestructive,
  });

  final Key? menuKey;
  final List<MeeptMenuOption<T>> options;
  final T? value;
  final String? header;
  final bool confirmDestructive;

  @override
  State<_MeeptMenuPanel<T>> createState() => _MeeptMenuPanelState<T>();
}

class _MeeptMenuPanelState<T> extends State<_MeeptMenuPanel<T>> {
  final TextEditingController _filterController = TextEditingController();
  final FocusNode _filterFocus = FocusNode(debugLabel: 'meept-menu-filter');
  final FocusNode _listFocus = FocusNode(debugLabel: 'meept-menu-list');
  final ScrollController _scrollController = ScrollController();
  final Map<int, GlobalKey> _rowKeys = {};

  int _active = 0;

  /// The armed destructive value (only with confirmDestructive).
  T? _armed;
  bool _hasArmed = false;

  bool get _filterable => widget.options.length > kMeeptMenuFilterThreshold;

  @override
  void initState() {
    super.initState();
    _filterFocus.onKeyEvent = _handleKey;
    _filterController.addListener(_onFilterChanged);
    _active = _initialActive();
  }

  @override
  void dispose() {
    _filterFocus.onKeyEvent = null;
    _filterController.removeListener(_onFilterChanged);
    _filterController.dispose();
    _filterFocus.dispose();
    _listFocus.dispose();
    _scrollController.dispose();
    super.dispose();
  }

  List<MeeptMenuOption<T>> get _filtered {
    final query = _filterController.text.trim().toLowerCase();
    if (query.isEmpty) return widget.options;
    return widget.options
        .where(
          (o) =>
              o.label.toLowerCase().contains(query) ||
              (o.description ?? '').toLowerCase().contains(query),
        )
        .toList();
  }

  List<MeeptMenuOption<T>> get _selectable =>
      _filtered.where((o) => o.enabled).toList();

  int _initialActive() {
    final sel = _selectable;
    if (sel.isEmpty) return 0;
    final picked = sel.indexWhere(
      (o) => widget.value != null && o.value == widget.value,
    );
    return picked >= 0 ? picked : 0;
  }

  void _onFilterChanged() {
    if (!mounted) return;
    setState(() {
      _active = 0;
      _hasArmed = false;
    });
  }

  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    if (key == LogicalKeyboardKey.escape) {
      Navigator.of(context).pop();
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowDown) {
      _moveActive(1);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.arrowUp) {
      _moveActive(-1);
      return KeyEventResult.handled;
    }
    if (key == LogicalKeyboardKey.enter ||
        key == LogicalKeyboardKey.numpadEnter) {
      _activateActive();
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  void _moveActive(int delta) {
    final sel = _selectable;
    if (sel.isEmpty) return;
    final next = (_active + delta) % sel.length;
    setState(() {
      _active = next < 0 ? next + sel.length : next;
    });
    _ensureActiveVisible();
  }

  void _activateActive() {
    final sel = _selectable;
    if (sel.isEmpty) return;
    final index = _active.clamp(0, sel.length - 1);
    _choose(sel[index]);
  }

  void _choose(MeeptMenuOption<T> option) {
    if (!option.enabled) return;
    if (widget.confirmDestructive &&
        option.destructive &&
        !(_hasArmed && _armed == option.value)) {
      setState(() {
        _armed = option.value;
        _hasArmed = true;
      });
      return;
    }
    Navigator.of(context).pop<T>(option.value);
  }

  void _ensureActiveVisible() {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final key = _rowKeys[_active];
      final ctx = key?.currentContext;
      if (ctx != null) {
        Scrollable.ensureVisible(
          ctx,
          alignment: 0.5,
          duration: const Duration(milliseconds: 60),
        );
      }
    });
  }

  GlobalKey _rowKey(int index) =>
      _rowKeys.putIfAbsent(index, () => GlobalKey());

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final filtered = _filtered;
    final selectable = _selectable;
    final width = _naturalWidth(context);
    final children = <Widget>[];
    final header = widget.header;
    if (header != null && header.isNotEmpty) {
      children.add(
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: Text(
            header,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              fontFamily: CyberpunkTypography.monoFont,
              fontSize: 10,
              color: palette.textMuted,
            ),
          ),
        ),
      );
    }
    if (_filterable) {
      children.add(_buildFilterField(palette));
    }
    children.add(
      Flexible(child: _buildList(context, palette, filtered, selectable)),
    );
    final panel = Container(
      key: widget.menuKey,
      width: width,
      decoration: _meeptPanelDecoration(palette),
      clipBehavior: Clip.antiAlias,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: children,
      ),
    );
    return panel;
  }

  Widget _buildFilterField(AppPalette palette) {
    return Container(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
      child: TextField(
        controller: _filterController,
        focusNode: _filterFocus,
        autofocus: true,
        style: CyberpunkTypography.bodySmall.copyWith(
          fontFamily: CyberpunkTypography.monoFont,
          fontSize: 11,
          color: palette.textPrimary,
        ),
        cursorColor: palette.primary,
        cursorWidth: 1.5,
        decoration: InputDecoration(
          isDense: true,
          border: InputBorder.none,
          enabledBorder: InputBorder.none,
          focusedBorder: InputBorder.none,
          disabledBorder: InputBorder.none,
          errorBorder: InputBorder.none,
          focusedErrorBorder: InputBorder.none,
          contentPadding: EdgeInsets.zero,
          hintText: 'filter ${widget.options.length} options…',
          hintStyle: CyberpunkTypography.bodySmall.copyWith(
            fontFamily: CyberpunkTypography.monoFont,
            fontSize: 11,
            color: palette.textMuted,
          ),
        ),
      ),
    );
  }

  Widget _buildList(
    BuildContext context,
    AppPalette palette,
    List<MeeptMenuOption<T>> filtered,
    List<MeeptMenuOption<T>> selectable,
  ) {
    final rows = <Widget>[];
    String? lastGroup;
    for (var i = 0; i < filtered.length; i++) {
      final option = filtered[i];
      final group = option.group;
      if (group != null && group.isNotEmpty && group != lastGroup) {
        rows.add(
          Padding(
            padding: const EdgeInsets.fromLTRB(10, 8, 10, 3),
            child: Text(
              group,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontFamily: CyberpunkTypography.monoFont,
                fontSize: 9.5,
                letterSpacing: 0.5,
                color: palette.textMuted,
              ),
            ),
          ),
        );
      }
      lastGroup = group;
      final selectableIndex = option.enabled ? selectable.indexOf(option) : -1;
      final isActive = selectableIndex >= 0 && selectableIndex == _active;
      final isSelected = widget.value != null && option.value == widget.value;
      final isArmed = _hasArmed && option.destructive && _armed == option.value;
      final row = MeeptMenuRow<T>(
        key: _rowKey(i),
        option: option,
        selected: isSelected,
        active: isActive,
        armed: isArmed,
        onTap: () => _choose(option),
        onHover: (hover) {
          if (!hover || !option.enabled) return;
          if (_active == selectableIndex) return;
          setState(() => _active = selectableIndex);
        },
      );
      final keyed = option.key != null
          ? KeyedSubtree(key: option.key, child: row)
          : row;
      rows.add(keyed);
    }
    if (rows.isEmpty) {
      rows.add(
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          child: Text(
            'no match',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 11,
              color: palette.textMuted,
            ),
          ),
        ),
      );
    }
    // Eager Column inside a scroll view (Material popup-menu parity): every
    // row is built, so finders and keyboard ensure-visible reach rows that
    // are scrolled out of the 380px viewport.
    final body = SingleChildScrollView(
      controller: _scrollController,
      padding: const EdgeInsets.symmetric(vertical: 4),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: rows,
      ),
    );
    if (_filterable) return body;
    // No filter field: the list itself takes focus so arrows/enter/esc work.
    return Focus(
      focusNode: _listFocus,
      autofocus: true,
      onKeyEvent: _handleKey,
      child: body,
    );
  }

  /// Measure the widest label (or description) so the panel hugs its content
  /// between the 280..380px bounds instead of a fixed width.
  double _naturalWidth(BuildContext context) {
    final textScaler = MediaQuery.textScalerOf(context);
    final textDirection = Directionality.of(context);
    final labelStyle = CyberpunkTypography.bodySmall.copyWith(
      fontFamily: CyberpunkTypography.monoFont,
      fontSize: 11,
    );
    final descStyle = CyberpunkTypography.bodySmall.copyWith(fontSize: 10);
    var widest = 0.0;
    for (final option in widget.options) {
      final label = TextPainter(
        text: TextSpan(text: option.label, style: labelStyle),
        textDirection: textDirection,
        textScaler: textScaler,
        maxLines: 1,
      )..layout();
      widest = math.max(widest, label.width);
      final desc = option.description;
      if (desc != null && desc.isNotEmpty) {
        final painter = TextPainter(
          text: TextSpan(text: desc, style: descStyle),
          textDirection: textDirection,
          textScaler: textScaler,
          maxLines: 1,
        )..layout();
        widest = math.max(widest, painter.width);
      }
    }
    // check (12) + gap (8) + the `again` badge allowance (44) + 2px rule + insets.
    final wanted = widest + 12 + 8 + 44 + 2 + 20;
    return wanted.clamp(kMeeptMenuMinWidth, kMeeptMenuMaxWidth);
  }
}

/// One row of the V2 command menu. Public so tests can inspect the option
/// (enabled / destructive) the row renders.
class MeeptMenuRow<T> extends StatelessWidget {
  const MeeptMenuRow({
    super.key,
    required this.option,
    required this.selected,
    required this.active,
    required this.armed,
    required this.onTap,
    this.onHover,
  });

  final MeeptMenuOption<T> option;
  final bool selected;
  final bool active;
  final bool armed;
  final VoidCallback onTap;
  final ValueChanged<bool>? onHover;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final enabled = option.enabled;
    final Color labelColor;
    if (!enabled) {
      labelColor = palette.textMuted;
    } else if (option.destructive) {
      labelColor = palette.error;
    } else if (selected) {
      labelColor = palette.accent;
    } else {
      labelColor = palette.textPrimary;
    }
    final armedFill = armed
        ? Color.alphaBlend(
            palette.error.withValues(alpha: 0.16),
            palette.surfaceAlt,
          )
        : null;
    final activeFill = active && enabled
        ? Color.alphaBlend(
            palette.primary.withValues(alpha: 0.12),
            palette.surfaceAlt,
          )
        : null;
    final label = armed ? 'confirm: ${option.label}' : option.label;
    final desc = option.description;
    return MouseRegion(
      onEnter: (_) => onHover?.call(true),
      onExit: (_) => onHover?.call(false),
      child: InkWell(
        onTap: enabled ? onTap : null,
        hoverColor: Colors.transparent,
        splashColor: Colors.transparent,
        highlightColor: Colors.transparent,
        child: Container(
          constraints: const BoxConstraints(minHeight: kMeeptMenuMinRowHeight),
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 3),
          decoration: BoxDecoration(
            color: armedFill ?? activeFill,
            border: Border(
              left: BorderSide(
                color: (active && enabled) || armed
                    ? (armed ? palette.error : palette.primary)
                    : Colors.transparent,
                width: 2,
              ),
            ),
          ),
          child: Row(
            children: [
              SizedBox(
                width: 12,
                child: selected
                    ? Text(
                        '✓',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          fontFamily: CyberpunkTypography.monoFont,
                          fontSize: 10,
                          height: 1,
                          color: palette.accent,
                        ),
                      )
                    : null,
              ),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  mainAxisSize: MainAxisSize.min,
                  children: [
                    Text(
                      label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        fontFamily: CyberpunkTypography.monoFont,
                        fontSize: 11,
                        height: 1.25,
                        color: labelColor,
                      ),
                    ),
                    if (desc != null && desc.isNotEmpty)
                      Text(
                        desc,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          fontSize: 10,
                          height: 1.25,
                          color: palette.textMuted,
                        ),
                      ),
                  ],
                ),
              ),
              if (armed)
                Container(
                  margin: const EdgeInsets.only(left: 6),
                  padding: const EdgeInsets.symmetric(horizontal: 4),
                  decoration: BoxDecoration(
                    border: Border.all(color: palette.error),
                    borderRadius: BorderRadius.circular(3),
                  ),
                  child: Text(
                    'again',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontFamily: CyberpunkTypography.monoFont,
                      fontSize: 9.5,
                      height: 1.3,
                      color: palette.error,
                    ),
                  ),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// A trigger that opens a V2 command menu. The state exposes [openMenu] so a
/// surface can open the SAME menu from a keyboard binding (the automations
/// row `a` action).
class MeeptMenuButton<T> extends StatefulWidget {
  const MeeptMenuButton({
    super.key,
    required this.options,
    required this.onSelected,
    required this.child,
    this.value,
    this.enabled = true,
    this.tooltip,
    this.menuKey,
    this.header,
    this.confirmDestructive = false,
  });

  final List<MeeptMenuOption<T>> options;
  final ValueChanged<T> onSelected;
  final Widget child;
  final T? value;
  final bool enabled;
  final String? tooltip;
  final Key? menuKey;
  final String? header;
  final bool confirmDestructive;

  @override
  State<MeeptMenuButton<T>> createState() => MeeptMenuButtonState<T>();
}

class MeeptMenuButtonState<T> extends State<MeeptMenuButton<T>> {
  /// The trigger's global rect, or a small stand-in when it is not laid out.
  Rect _anchorRect() {
    final box = context.findRenderObject();
    if (box is RenderBox && box.hasSize) {
      return box.localToGlobal(Offset.zero) & box.size;
    }
    final size = MediaQuery.of(context).size;
    return Rect.fromLTWH(8, 8, math.min(200.0, size.width - 16), 28);
  }

  /// Open the menu (pointer and keyboard share this one path).
  Future<void> openMenu() async {
    if (!mounted || !widget.enabled) return;
    final selected = await showMeeptMenu<T>(
      context: context,
      options: widget.options,
      value: widget.value,
      anchorRect: _anchorRect(),
      menuKey: widget.menuKey,
      header: widget.header,
      confirmDestructive: widget.confirmDestructive,
    );
    if (selected != null) widget.onSelected(selected);
  }

  @override
  Widget build(BuildContext context) {
    Widget trigger = GestureDetector(
      behavior: HitTestBehavior.opaque,
      onTap: widget.enabled ? openMenu : null,
      child: widget.child,
    );
    if (widget.tooltip != null && widget.tooltip!.isNotEmpty) {
      trigger = Tooltip(message: widget.tooltip!, child: trigger);
    }
    return trigger;
  }
}

/// The V2 pill trigger (`value ▾`, optional muted leading label) plus its
/// command menu — the one control family every "pick one" settings row and
/// filter uses.
class MeeptSelect<T> extends StatelessWidget {
  const MeeptSelect({
    super.key,
    required this.options,
    required this.value,
    required this.onSelected,
    this.enabled = true,
    this.hint,
    this.label,
    this.isExpanded = false,
    this.tooltip,
    this.menuKey,
    this.confirmDestructive = false,
  });

  final List<MeeptMenuOption<T>> options;
  final T? value;
  final ValueChanged<T> onSelected;
  final bool enabled;

  /// Shown when [value] is null.
  final String? hint;

  /// Optional muted leading word (for example `project` or `palette`).
  final String? label;
  final bool isExpanded;
  final String? tooltip;
  final Key? menuKey;
  final bool confirmDestructive;

  String _displayText() {
    if (value == null) return hint ?? '';
    for (final option in options) {
      if (option.value == value) return option.label;
    }
    return '$value';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final display = _displayText();
    final valueColor = enabled
        ? (value == null ? palette.textMuted : palette.textPrimary)
        : palette.textMuted;
    final trigger = Container(
      height: 28,
      padding: const EdgeInsets.symmetric(horizontal: 8),
      decoration: BoxDecoration(
        color: palette.background,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Row(
        mainAxisSize: isExpanded ? MainAxisSize.max : MainAxisSize.min,
        children: [
          if (label != null) ...[
            Text(
              label!,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                letterSpacing: 0.4,
                color: palette.textMuted,
              ),
            ),
            const SizedBox(width: 6),
          ],
          Flexible(
            child: Text(
              display,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 11,
                color: valueColor,
              ),
            ),
          ),
          const SizedBox(width: 4),
          Text(
            '▾',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              color: palette.textMuted,
            ),
          ),
        ],
      ),
    );
    return MeeptMenuButton<T>(
      options: options,
      value: value,
      enabled: enabled,
      tooltip: tooltip,
      menuKey: menuKey,
      confirmDestructive: confirmDestructive,
      onSelected: onSelected,
      // The 28px visual pill sits in a 44px hit target (repo tap-target floor).
      child: ConstrainedBox(
        constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
        child: Center(widthFactor: 1, heightFactor: 1, child: trigger),
      ),
    );
  }
}
