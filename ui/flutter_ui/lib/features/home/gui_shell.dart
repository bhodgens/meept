import 'dart:async';

import 'package:flutter/foundation.dart' show kIsWeb;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/gui_section.dart';
import '../../core/router.dart';
import '../../core/shortcuts.dart';
import '../../models/api_models.dart' show Session;
import '../../providers/automation_provider.dart' show automationProvider;
import '../../providers/providers.dart';
import '../../providers/status_message_provider.dart';
import '../../providers/tool_exit_guard.dart';
import '../../services/storage_service.dart';
import '../../theme/colors.dart';
import '../../theme/palette_provider.dart';
import '../../theme/theme_registry_sync.dart';
import '../../theme/user_tokens.dart';
import '../../widgets/background_image.dart';
import '../../widgets/command_palette.dart' show CommandPalette;

import 'section_content.dart';
import 'tools_dropdown.dart' show rememberToolOrigin;
import 'widgets/connection_status.dart' show showConnectionStatus;
import 'widgets/context_drawer.dart'
    show ContextDrawer, ContextTab, kContextDrawerWidth;
import 'widgets/gui_footer.dart';
import 'widgets/gui_rail.dart'
    show GuiRail, kRailContainerKey, kRailWidthCompact, kRailWidthExpanded;
import 'widgets/gui_topbar.dart' show GuiBrandCell, GuiTopBar, kTopBarHeight;
import 'widgets/help_dialog.dart' show showShortcutHelp;
import 'widgets/palette_dialog.dart' show showCommandPalette, applyPaletteItem;
import 'widgets/project_picker.dart' show projectPickerOpenRequestProvider;
import 'widgets/session_column.dart';
import 'widgets/session_description_dialog.dart'
    show showEditSessionDescription;

/// The section model lives in `core/` because branch leaf 02 and the router
/// need it without dragging the shell in, but a shell consumer should never
/// need a second import to route a section — so it is re-exported here too.
export '../../core/gui_section.dart';

/// GUI-C2: the drawer's frozen width lives beside the drawer itself
/// (`widgets/context_drawer.dart`), so the drawer and its collapsed slot can
/// never disagree about it.
export 'widgets/context_drawer.dart'
    show ContextDrawer, ContextTab, kContextDrawerKey, kContextDrawerWidth;

/// GUI-C2 (amended 2026-12-25): the context column is a FIXED 288. The
/// plan's min 240 / max 380 resize band was withdrawn — no drag-resize
/// affordance ships (see the amendment note under GUI-C2 in
/// plans/20261219-gui-rail-shell/master.md).
const double kContextColumnWidth = 288;

/// F-07 (2026-12-25): the panel open state lives in app-scope providers, not
/// in per-route shell state. Every section route builds its own [GuiShell]
/// (router.dart `_LayoutShell`), so fields on the shell state were reset on
/// every section switch — a closed drawer silently re-opened on navigation.
/// These providers sit above the router, so toggling the drawer, switching
/// sections and coming back preserves the state.
final guiDrawerOpenProvider = StateProvider<bool>((ref) => true);

/// Same lifecycle as [guiDrawerOpenProvider] for the chat sessions sidebar.
final guiColumnOpenProvider = StateProvider<bool>((ref) => true);

/// Selected drawer tab. It lives outside [ContextDrawer] (and outside the
/// shell state) so a collapse or a section switch can unmount the drawer
/// body without losing the tab. Wave B (2026-12-26): the enum grew to the
/// 5-tab consolidation surface (session | plans | trace | tasks | changes);
/// the persistence contract is unchanged — one app-scope StateProvider.
final guiDrawerTabProvider = StateProvider<ContextTab>(
  (ref) => ContextTab.session,
);

/// Stable handle for the drawer slot: 340 wide while open, exactly 0 while
/// collapsed (GUI-C2 — a collapsed drawer must not leave a gap).
const Key kContextDrawerSlotKey = ValueKey('context-drawer-slot');

/// Stable handle for the drawer's focus anchor, which is what `esc` checks
/// before closing.
const Key kContextDrawerFocusKey = ValueKey('context-drawer-focus');

/// R10: below this window height the rail collapses to its compact density.
const double kGuiCompactHeight = 720;

/// Width below which the rail, column and drawer no longer fit alongside a
/// usable chat column: rail 68 + column 288 + drawer 340 + 720px of centre
/// = 1416. Below this the two side panels yield to each other (D-03:
/// bughunt 2026-12-27 — the constant used to say 1200, which contradicted
/// the composition it documents and kept both panels open over a 504–719px
/// centre).
const double kCompetingPanelsWidth = 68 + 288 + 340 + 720;

/// D-03 (bughunt 2026-12-27): one-shot guard for the mount-time
/// narrow-window yield. It is app-scope, not shell state, because the shell
/// is rebuilt per route: without it every section switch at a narrow width
/// would re-apply the yield and fight the operator's own panel state (F-07).
final guiPanelYieldSettledProvider = StateProvider<bool>((ref) => false);

/// Single application shell: `rail | context column | centre pane | drawer`.
///
/// The shell owns the chrome, the keyboard surface and the two panel booleans;
/// the route table hands it a [GuiSection] and the section body comes from
/// [SectionContent] (leaf 01-02). The session column is mounted here too, so
/// every section sees the same session list.
class GuiShell extends ConsumerStatefulWidget {
  const GuiShell({
    super.key,
    required this.section,
    this.body,
    this.column,
    this.drawer,
    this.onSearch,
    this.onFind,
    this.onConnectionTap,
    this.highlightRailSection = true,
    this.toolsActive = false,
    this.settingsActive = false,
    this.showColumn = true,
    this.breadcrumbLabel,
    this.initialDrawerTab,
  });

  /// Section this shell instance is showing.
  final GuiSection section;

  /// Centre-pane body. Null renders [SectionContent] for [section].
  final Widget? body;

  /// Context column content (session list). Null renders [SessionColumn].
  final Widget? column;

  /// Context drawer content (plan / tools / changes). Null reserves the width.
  final Widget? drawer;

  final VoidCallback? onSearch;
  final VoidCallback? onFind;
  final VoidCallback? onConnectionTap;

  /// Whether the rail highlights [section]. False on shell-embedded routes
  /// that belong to no [GuiSection] (for example `/settings` and `/tools`).
  final bool highlightRailSection;

  /// Whether the rail highlights its tools entry (shell-embedded `/tools`
  /// hub).
  final bool toolsActive;

  /// Whether the rail highlights its settings entry (shell-embedded
  /// `/settings`).
  final bool settingsActive;

  /// Whether the session column participates in the layout. True for the chat
  /// section's normal layout; false on the `/tools` hub route, which is not a
  /// chat pane and should give its width to the hub.
  final bool showColumn;

  /// Optional top-bar breadcrumb label for shell-embedded routes that do not
  /// map to a [GuiSection] (tools hub, activity, intake, kanban).
  final String? breadcrumbLabel;

  /// Drawer tab to select when this shell mounts from a redirect
  /// (`/?drawer=<tab>`, see router.dart). Null keeps the remembered tab.
  final ContextTab? initialDrawerTab;

  @override
  ConsumerState<GuiShell> createState() => _GuiShellState();
}

class _GuiShellState extends ConsumerState<GuiShell> {
  /// F-07: drawer/column/tab state is NOT stored on the shell — per-route
  /// shell instances are disposed on section switches (router.dart builds one
  /// `_LayoutShell` per route) and state stored here died with them. The
  /// three providers at the top of this file outlive the router.
  bool get _drawerOpen => ref.read(guiDrawerOpenProvider);

  ContextTab get _drawerTab => ref.read(guiDrawerTabProvider);

  /// Focus anchor for the drawer. `esc` closes only while this subtree holds
  /// focus (a composer-focused or dialog-focused Escape is not ours).
  final FocusNode _drawerFocusNode = FocusNode(debugLabel: 'context-drawer');

  /// One controller for the whole shell: the rail keys, the palette and the
  /// window shortcuts all dispatch through it, and every section callback is
  /// typed to [GuiSection] rather than any per-shell tab enum.
  late final LeaderKeyController _leaderController;

  /// Guard so the one-shot auto-resume runs once per shell instance, exactly
  /// like the legacy shell's `_initialLoadDone`.
  bool _initialResumeDone = false;

  /// #348: guards the post-frame probe for a chat notifier that mounts in a
  /// descendant (ChatTab) after the shell's own build pass.
  bool _footerChatProbeScheduled = false;

  /// D-03: guards the one-shot mount-time narrow-window yield (see build).
  bool _mountYieldScheduled = false;

  /// Process-wide guard for the web user-theme sync (reload-loop fix
  /// 2026-12-30): a palette revision bump re-inflates the shell, so a
  /// per-instance flag would re-run the fetch from every new State.
  ///
  /// It is cleared again by `onFailed` (D-03, 2026-12-31) so a fetch that
  /// failed while the daemon was unreachable retries from the connection
  /// listener instead of leaving saved user themes unresolved until a reload.
  static bool _webThemeSyncStarted = false;

  /// Starts the once-guarded web user-theme sync when it has not completed
  /// yet. Safe to call from initState and from every (re)connect.
  void _maybeStartWebThemeSync() {
    if (!kIsWeb || _webThemeSyncStarted) return;
    _webThemeSyncStarted = true;
    unawaited(_syncWebUserThemes());
  }

  @override
  void initState() {
    super.initState();
    // Web: fold user themes saved in the daemon into the palette registry so
    // saved variants resolve and appear in the palette dropdown. Best-effort:
    // the fetch never blocks the shell (the daemon may not be reachable yet)
    // and a failed attempt clears the guard so the connection listener retries.
    _maybeStartWebThemeSync();
    _leaderController = LeaderKeyController();
    _leaderController.onTabSelected = _onSectionIndex;
    _leaderController.onShowCommandPalette = _openCommandPalette;
    _leaderController.onShowHelp = _showShortcutHelp;
    _leaderController.onFocusInput = _focusChatInput;
    _leaderController.onFind = () =>
        unawaited(_goGuarded(context.goToolSearch));
    _leaderController.onInSessionFind = _openFindBar;
    _leaderController.onGlobalSearch = _globalSearchFromSessions;
    _leaderController.onBranches = () =>
        unawaited(_goGuarded(context.goToolBranches));
    _leaderController.onFuzzyFinder = () =>
        unawaited(_goGuarded(context.goToolSearch));
    _leaderController.onCycleVerbosity = _cycleVerbosity;
    _leaderController.onToggleSteer = _toggleSteerMode;
    _leaderController.onToggleTts = _toggleTts;
    _leaderController.onStopCurrentTurn = _stopCurrentTurn;
    _leaderController.onToggleDrawer = _toggleDrawer;
    _leaderController.onEscape = _closeDrawerOnEscape;
    // Bare letters: the rail prints c s l t e o q and the palette prints one
    // key per row, so this is the path that makes those hints true.
    _leaderController.onSingleKey = _dispatchSingleKey;

    // Nothing is fetched at mount: the daemon is not necessarily reachable
    // yet, and the connection listener in build() is the single refresh
    // trigger (the same posture the top-tab shell had).

    // `/tools/branches` and `/tools/changes` redirect here with
    // `?drawer=<tab>` (router.dart kDrawerRedirectPath). Apply the requested
    // tab AFTER the first frame so the write never marks this widget dirty
    // during its own build — the same shape as `/sessions` forcing the
    // session column open.
    _applyInitialDrawerTab();
  }

  /// Open the drawer on [GuiShell.initialDrawerTab] when a redirect asked for
  /// it. A null tab is a no-op: normal navigation keeps the remembered tab.
  void _applyInitialDrawerTab() {
    final tab = widget.initialDrawerTab;
    if (tab == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      if (ref.read(guiDrawerTabProvider) == tab &&
          ref.read(guiDrawerOpenProvider)) {
        return;
      }
      ref.read(guiDrawerTabProvider.notifier).state = tab;
      ref.read(guiDrawerOpenProvider.notifier).state = true;
    });
  }

  @override
  void dispose() {
    _leaderController.dispose();
    _drawerFocusNode.dispose();
    super.dispose();
  }

  /// Web only: pull user themes from the daemon and publish them to the
  /// registry. After merging, bump [paletteRevisionProvider] and re-apply the
  /// current theme name through [activatePaletteName] so an active user theme
  /// paints immediately. The stored ui theme wins when it names a variant
  /// that only became resolvable after the merge (cold start on web with a
  /// saved user theme: startup resolution fell back to the default before the
  /// daemon was queried).
  Future<void> _syncWebUserThemes() async {
    await syncUserThemesFromDaemon(
      ref.read(sdkClientProvider),
      onMerged: () {
        if (!mounted) return;
        ref.read(paletteRevisionProvider.notifier).state++;
        final current = ref.read(themeNameProvider);
        final stored = StorageService.instance.getUiTheme();
        final desired = stored != null && mergedTokensData.containsKey(stored)
            ? stored
            : current;
        activatePaletteName(
          desired,
          setThemeName: (n) => ref.read(themeNameProvider.notifier).state = n,
        );
      },
      onFailed: () => _webThemeSyncStarted = false,
    );
  }

  /// When the active session changes (session-pane pick, keyboard selection,
  /// restore), adopt that session's bound project as the app-wide project
  /// context. The top-bar dropdown is the other writer of the same provider.
  Future<void> _adoptProjectForSession(Session session) async {
    // Global scope shows all projects and highlights no group; writing the
    // active project here would be invisible to scoped surfaces (and used to
    // leak a stale group highlight). Skip the fetch and the write entirely.
    if (ref.read(projectScopeProvider) == ProjectScope.global) return;
    try {
      final projects = await ref.read(projectsListProvider.future);
      final match = matchProjectForSession(session, projects);
      if (match == null || !mounted) return;
      if (ref.read(activeProjectProvider)?.id == match.id) return;
      ref.read(activeProjectProvider.notifier).state = match;
    } catch (e) {
      debugPrint('[warn] active project sync from session failed: $e');
    }
  }

  @override
  Widget build(BuildContext context) {
    // Reconnect handling: refresh sessions/tasks/agents on every successful
    // connection so the shell reflects daemon state without a restart.
    ref.listen<bool>(connectionStateProvider, (prev, connected) {
      if (connected) unawaited(_onConnected());
    });
    ref.listen<Session?>(activeSessionProvider, (previous, next) {
      if (next == null || next.id == previous?.id) return;
      unawaited(_adoptProjectForSession(next));
    });

    final palette = CyberpunkColors.active;
    // Read once: the top bar, the body and the column all describe the same
    // session, and one watch keeps them from disagreeing mid-rebuild.
    final session = ref.watch(activeSessionProvider);
    // #348: footer state/turn comes from the active session's chat state
    // (same notifier the chat surface owns; only ever one session watched).
    final footerSessionId = session?.id ?? '';
    final footerTurns = footerSessionId.isEmpty
        ? (state: 'idle', turn: 0)
        : _footerTurnsFor(footerSessionId);
    // R10: short windows collapse the rail rather than scrolling it.
    final compact = MediaQuery.sizeOf(context).height < kGuiCompactHeight;
    // F-07: WATCH (not read) the panel state so a drawer/column toggle
    // rebuilds the shell on the next frame — a read-only getter rendered the
    // change one frame late (caught by gui_conversation_test's resize loop).
    final drawerOpen = ref.watch(guiDrawerOpenProvider);
    final columnOpen = ref.watch(guiColumnOpenProvider);
    final drawerTab = ref.watch(guiDrawerTabProvider);
    final railWidth = compact ? kRailWidthCompact : kRailWidthExpanded;
    final columnVisible =
        widget.showColumn && widget.section == GuiSection.chat && columnOpen;
    // A-06/R4-04: with the column closed the reopen strip is painted over the
    // rail's right edge (owner-pinned geometry: right == railWidth). Reserve
    // that same width inside the rail's entries so the overlay never steals
    // the first entries' taps; when the column is open the rail stays full
    // width.
    final columnClosed =
        widget.showColumn && widget.section == GuiSection.chat && !columnOpen;
    // Owner ruling 2026-12-28 (session-citizens): the context drawer is
    // session-specific. It mounts ONLY on the sessions (chat) section — not
    // on plans, tasks, agents, overwatch, queue, automations, nor on the
    // shell-embedded tool/activity/intake/kanban routes (which reuse the
    // chat section with a breadcrumbLabel).
    final drawerAllowed =
        widget.section == GuiSection.chat && widget.breadcrumbLabel == null;
    final drawerVisible = drawerAllowed && drawerOpen;

    // D-03 (bughunt 2026-12-27): the narrow-window yield must run on MOUNT
    // too, not only inside _setDrawerOpen. Both panel providers default to
    // open, so without this a fresh shell below kCompetingPanelsWidth
    // painted drawer + column + a sub-720px centre pane on its first
    // frames. One post-frame pass per app (the settled flag is app-scope)
    // applies the same rule the toggle path applies: the open drawer keeps
    // the space, the column yields to its reopen chevron.
    if (!_mountYieldScheduled) {
      _mountYieldScheduled = true;
      final mountNarrow =
          MediaQuery.sizeOf(context).width < kCompetingPanelsWidth;
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (!mounted) return;
        if (ref.read(guiPanelYieldSettledProvider)) return;
        ref.read(guiPanelYieldSettledProvider.notifier).state = true;
        if (!mountNarrow) return;
        if (!ref.read(guiDrawerOpenProvider)) return;
        if (!ref.read(guiColumnOpenProvider)) return;
        ref.read(guiColumnOpenProvider.notifier).state = false;
      });
    }

    return AppShortcuts(
      controller: _leaderController,
      child: Material(
        color: palette.background,
        // Owner ruling 2026-12-25 (supersedes the plan's per-surface
        // gui-bg.png mount contract): the background image is a WHOLE-APP
        // surface. One BackgroundImage mounts at the shell root, behind the
        // rail, the sessions column, the centre pane AND the context
        // drawer; the side chrome below draws transparent so the image
        // shows through subdued everywhere (single mount per shell tree —
        // never a nested second mount inside a child pane).
        //
        // F-04/F-13 (2026-12-25): the shell now mirrors the mockup grid
        // (02-variant-a-rail-split.html `.app`) as a Column of bands:
        //   row 1: [brand | topbar]           — 48px, top bar spans
        //        context column + main + drawer (the brand cell sits
        //        INSIDE the rail column, above the rail entries)
        //   row 2: [rail | column | main | drawer]
        //   row 3: [footer]                   — 32px, spans the full width
        //        beneath ALL regions (mockup grid-area `foot`).
        child: BackgroundImage(
          child: Column(
            children: [
              // --- grid row 1: brand + top bar ---------------------------
              SizedBox(
                height: kTopBarHeight,
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.stretch,
                  children: [
                    // Brand cell: the rail column's head (mockup
                    // grid-area `brand`) — brand text lives here, not in
                    // the top bar (F-04, 2026-12-25).
                    // ignore: prefer_const_constructors
                    SizedBox(width: railWidth, child: GuiBrandCell()),
                    Expanded(
                      // The 48px top bar spans ctx + main + drawer
                      // (mockup grid-area `topbar`). Brand text moved OUT
                      // of the bar into the rail head (F-04).
                      child: GuiTopBar(
                        section: widget.section,
                        breadcrumbLabel: widget.breadcrumbLabel,
                        drawerOpen: drawerVisible && _drawerOpen,
                        onToggleDrawer: drawerAllowed ? _toggleDrawer : null,
                        onSearch: widget.onSearch ?? _openCommandPalette,
                        onFind:
                            widget.onFind ??
                            () => unawaited(_goGuarded(context.goToolSearch)),
                        onConnectionTap:
                            widget.onConnectionTap ??
                            () => showConnectionStatus(context),
                      ),
                    ),
                  ],
                ),
              ),
              // --- grid row 2: rail | column | main | drawer --------------
              Expanded(
                child: Stack(
                  children: [
                    Row(
                      crossAxisAlignment: CrossAxisAlignment.stretch,
                      children: [
                        GuiRail(
                          key: kRailContainerKey,
                          section: widget.section,
                          compact: compact,
                          onSection: _selectSection,
                          onTools: _openToolsMenu,
                          onSettings: _openSettings,
                          sectionActive: widget.highlightRailSection,
                          toolsActive: widget.toolsActive,
                          settingsActive: widget.settingsActive,
                          reopenInsetRight: columnClosed
                              ? _ReopenStrip.hitWidth
                              : 0,
                        ),
                        // Owner ruling 2026-12-25: the sessions sidebar is a
                        // CHAT-PANE panel, like the pre-remake sidebar
                        // (sidebar_home_screen.dart) was. It never mounts on
                        // the other sections.
                        if (columnVisible)
                          SizedBox(
                            width: kContextColumnWidth,
                            child: widget.column ?? const SessionColumn(),
                          ),
                        Expanded(
                          child: KeyedSubtree(
                            key: const ValueKey('gui-centre-pane'),
                            // F-12: the centre pane is main's `1fr` row —
                            // no header lives here any more. The single
                            // mainhead bar is ChatView's own 48px chat
                            // header (breadcrumb/search/find/drawer/
                            // connection moved up to the shell top bar row
                            // above; title/branch stay in the chat
                            // header).
                            child:
                                widget.body ??
                                SectionContent(
                                  section: widget.section,
                                  activeSession: session,
                                ),
                          ),
                        ),
                        // GUI-C2's "collapsed means exactly 0 width" stands:
                        // the slot never consumes layout while collapsed.
                        // Owner ruling 2026-12-28: the drawer slot renders on
                        // the sessions (chat) section only.
                        // Owner ruling 2026-12-25 (supersedes the
                        // 0-affordance reading): the collapse control must
                        // leave a VISIBLE affordance behind, so the reopen
                        // chevrons are painted as edge OVERLAYS on the
                        // Stack (the pre-remake sidebar's `_SidebarToggle`
                        // idiom), not as extra Row width that would squeeze
                        // the centre pane.
                        if (drawerAllowed)
                          SizedBox(
                            key: kContextDrawerSlotKey,
                            width: drawerOpen ? kContextDrawerWidth : 0,
                            child: drawerOpen
                                ? Stack(
                                    children: [
                                      Focus(
                                        key: kContextDrawerFocusKey,
                                        focusNode: _drawerFocusNode,
                                        child:
                                            widget.drawer ??
                                            ContextDrawer(
                                              tab: drawerTab,
                                              onTab: _selectDrawerTab,
                                              onClose: _closeDrawer,
                                            ),
                                      ),
                                      // Outward collapse strip on the drawer's
                                      // left edge (C3). Mounted INSIDE the
                                      // fixed-width slot so it can never bleed
                                      // over the centre pane or the composer.
                                      Positioned(
                                        left: 0,
                                        top: 0,
                                        bottom: 0,
                                        child: _ReopenStrip(
                                          key: const ValueKey(
                                            'context-drawer-collapse',
                                          ),
                                          onOpen: _closeDrawer,
                                          icon: Icons.chevron_right,
                                          semanticLabel:
                                              'collapse context panel',
                                          expandedHandle: true,
                                        ),
                                      ),
                                    ],
                                  )
                                : null,
                          ),
                      ],
                    ),
                    // Collapsed-drawer reopen affordance: a chevron strip
                    // overlaid at the window's right edge (owner ruling
                    // 2026-12-25: a single click must expand the drawer
                    // again). F-07: the strip now lives in grid row 2 only,
                    // so it no longer covers the top bar or the footer.
                    if (drawerAllowed && !drawerOpen)
                      Positioned(
                        right: 0,
                        top: 0,
                        height: _ReopenStrip.tabHeight,
                        child: _ReopenStrip(
                          key: const ValueKey('context-drawer-reopen'),
                          onOpen: _openDrawer,
                          icon: Icons.chevron_left,
                          semanticLabel: 'open context panel',
                          alignEnd: true,
                        ),
                      ),
                    // Sessions sidebar collapse/reopen chevrons, chat pane
                    // only (owner ruling 2026-12-25; overlay idiom ported
                    // from the pre-remake `_SidebarToggle`). C3: the 22px hit
                    // strip sits INSIDE the column's right edge, with its
                    // 9px visual hugging the pane boundary and the slack on
                    // the column side, so it never crosses into the pane.
                    if (widget.showColumn &&
                        widget.section == GuiSection.chat &&
                        columnOpen)
                      Positioned(
                        left:
                            railWidth +
                            kContextColumnWidth -
                            _ReopenStrip.hitWidth,
                        top: 0,
                        bottom: 0,
                        child: _ReopenStrip(
                          key: const ValueKey('session-column-collapse'),
                          onOpen: _closeColumn,
                          icon: Icons.chevron_left,
                          semanticLabel: 'collapse sessions sidebar',
                          alignEnd: true,
                          expandedHandle: true,
                        ),
                      ),
                    // C3: with the column closed the reopen strip sits at the
                    // rail edge and is bounded to its top handle-length so its
                    // rect never reaches the composer band below. Same bound
                    // for the drawer reopen strip (the composer's 16px side
                    // inset is narrower than the 22px hit strip at right: 0).
                    if (widget.showColumn &&
                        widget.section == GuiSection.chat &&
                        !columnOpen)
                      Positioned(
                        // Owner correction 2026-12-30: the closed-sidebar
                        // reopen tab sits on the panel side of the rail/sidebar
                        // border (left of x=railWidth), mirroring the right
                        // drawer tab which sits at the window edge on the
                        // drawer side of its border.
                        left: railWidth - _ReopenStrip.hitWidth,
                        top: 0,
                        height: _ReopenStrip.tabHeight,
                        child: _ReopenStrip(
                          key: const ValueKey('session-column-reopen'),
                          onOpen: _openColumn,
                          icon: Icons.chevron_right,
                          semanticLabel: 'open sessions sidebar',
                          alignEnd: true,
                        ),
                      ),
                  ],
                ),
              ),
              // --- grid row 3: full-width footer band (F-13) --------------
              GuiFooter(
                section: widget.section,
                session: session,
                state: footerTurns.state,
                turn: footerTurns.turn,
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// `?` opens the shortcut reference (leaf 01-03's dialog), from either
  /// activator [AppShortcuts] binds. Typing `?` into the composer must not
  /// open it, so a focused text field wins.
  void _showShortcutHelp() {
    if (_isTextInputFocused()) return;
    showShortcutHelp(context);
  }

  /// #348: footer state/turn from the active session's chat state.
  ///
  /// The chat notifier is watched only when it already exists in the
  /// container: constructing it from the footer would fire its history-load
  /// HTTP on every section (and arm dio timers in hermetic shell tests). The
  /// chat surface (ChatTab) creates the same family provider when it mounts;
  /// a one-shot post-frame probe picks that up on the next build.
  ({String state, int turn}) _footerTurnsFor(String sessionId) {
    final provider = chatProvider(sessionId);
    final container = ProviderScope.containerOf(context, listen: false);
    if (!container.exists(provider)) {
      _scheduleFooterChatProbe(sessionId);
      return (state: 'idle', turn: 0);
    }
    return footerTurnSummary(ref.watch(provider));
  }

  void _scheduleFooterChatProbe(String sessionId) {
    if (_footerChatProbeScheduled) return;
    _footerChatProbeScheduled = true;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _footerChatProbeScheduled = false;
      if (!mounted) return;
      final provider = chatProvider(sessionId);
      if (ProviderScope.containerOf(context, listen: false).exists(provider)) {
        setState(() {});
      }
    });
  }

  static bool _isTextInputFocused() {
    final focused = FocusManager.instance.primaryFocus?.context;
    if (focused == null) return false;
    return focused.findAncestorWidgetOfExactType<EditableText>() != null;
  }

  void _onSectionIndex(int index) {
    if (index < 0 || index >= GuiSection.values.length) return;
    unawaited(_requestSection(GuiSection.values[index]));
  }

  void _selectSection(GuiSection section) {
    unawaited(_requestSection(section));
  }

  /// Whether the router is currently on [section]'s own route. The `/tools`
  /// hub is hosted by a `GuiShell(section: chat)` whose route is `/tools`, so
  /// `widget.section == chat` alone does not mean the chat pane is showing.
  bool _onSectionRoute(GuiSection section) {
    final path = GoRouter.maybeOf(context)?.state.uri.path;
    return path == kSectionRoutes[section];
  }

  /// Switch sections through the open panel's exit guard.
  ///
  /// A section switch replaces the centre pane, and with it any embedded tool
  /// panel, so it drops unsaved edits exactly like leaving the panel does. A
  /// refused switch changes nothing. Returns true when the switch was allowed
  /// and applied (or the shell was already there), false when refused.
  Future<bool> _requestSection(GuiSection section) async {
    if (section == widget.section && _onSectionRoute(section)) return true;
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return false;
    _go(section);
    return true;
  }

  /// Route change that would replace the open tool panel, guarded the same way.
  /// Remembers the current location as the tool origin so the panel's shared
  /// back control returns to the section the user came from (not a stale
  /// earlier origin or `/`).
  Future<void> _goGuarded(VoidCallback navigate) async {
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    final here = GoRouter.maybeOf(context)?.state.uri.toString();
    if (here != null) rememberToolOrigin(ref, here);
    navigate();
  }

  void _go(GuiSection section) {
    context.go(kSectionRoutes[section]!);
    ref.read(currentProjectProvider.notifier).refresh();
  }

  /// Settings is a full-screen panel route with no unsaved state of its own,
  /// so the rail goes straight there (same as the shipped rail before this
  /// leaf) instead of round-tripping through the open panel's exit guard.
  void _openSettings() {
    context.push('/settings');
  }

  void _openCommandPalette() {
    showCommandPalette(context, onPick: _handlePalettePick);
  }

  /// One bare keystroke → a section (rail keys) or a palette row.
  ///
  /// Text inputs win: while the composer or any other [EditableText] holds
  /// focus the character belongs to typing, so nothing here fires. Both tables
  /// are the ones the UI prints ([kSectionKeys] on the rail,
  /// [CommandPalette.keyIndex] in the palette), so a hint a user can read is a
  /// key that actually dispatches.
  bool _dispatchSingleKey(String char) {
    if (_isTextInputFocused()) return false;
    final key = char.toLowerCase();
    for (final entry in kSectionKeys.entries) {
      if (entry.value == key) {
        unawaited(_requestSection(entry.key));
        return true;
      }
    }
    // 'f' keeps its shipped semantics: global search from the sessions
    // section only (Help row and TUI both say so), not a jump from anywhere.
    if (key == 'f') {
      _globalSearchFromSessions();
      return true;
    }
    final item = CommandPalette.keyIndex[key];
    if (item == null) return false;
    // Same dispatch the palette dialog runs, so a pressed letter and a
    // clicked row behave identically.
    applyPaletteItem(
      item,
      router: GoRouter.of(context),
      navigator: Navigator.of(context),
      onDispatch: _handlePalettePick,
    );
    return true;
  }

  /// Plain-`f` global search fires only where the TUI binds it. Stages 6-8
  /// (2026-12-27): the old sessions section is gone, so the chat section
  /// (the session home) carries the binding — the `f`-from-sessions rule
  /// moves to it unchanged.
  void _globalSearchFromSessions() {
    if (widget.section != GuiSection.chat) return;
    unawaited(_goGuarded(context.goToolSearch));
  }

  /// Ctrl+K: the chat section owns the input, so ask for it first.
  Future<void> _focusChatInput() async {
    if (!await _requestSection(GuiSection.chat)) return;
    if (!mounted) return;
    ref.read(focusInputRequestProvider.notifier).state = true;
  }

  /// Ctrl+F: open the in-session find bar for the active session.
  Future<void> _openFindBar() async {
    if (!await _requestSection(GuiSection.chat)) return;
    if (!mounted) return;
    final session = ref.read(activeSessionProvider);
    if (session == null || session.id.isEmpty) {
      showStatusMessage(ref, 'no active session');
      return;
    }
    ref.read(findBarVisibleProvider(session.id).notifier).state = true;
  }

  /// Cycle the verbosity level (Ctrl+V, all platforms, TUI parity). State
  /// cycles immediately; persistence is fire-and-forget.
  void _cycleVerbosity() {
    ref.read(verbosityProvider.notifier).cycle();
    final level = ref.read(verbosityProvider);
    showStatusMessage(ref, 'verbosity: ${VerbosityLevel.name(level)}');
  }

  /// Ctrl+S (TUI parity): arm/disarm steer while the agent is processing.
  /// The idle fallback used to jump to the sessions section; stages 6-8
  /// (2026-12-27) retired that section, so an idle press now focuses the
  /// chat section's session column semantics: go to chat (the session home)
  /// with the column forced open — the same landing the `/sessions`
  /// redirect serves.
  void _toggleSteerMode() {
    final session = ref.read(activeSessionProvider);
    final sid = session?.id;
    if (sid == null) {
      showStatusMessage(ref, 'no active session');
      return;
    }
    final chat = ref.read(chatProvider(sid).notifier);
    final state = ref.read(chatProvider(sid));
    if (state.isAgentProcessing || state.isLoading) {
      final armed = chat.toggleSteerMode();
      showStatusMessage(ref, 'steer mode: ${armed ? 'on' : 'off'}');
    } else {
      unawaited(_showChatColumn());
    }
  }

  /// Idle Ctrl+S landing: chat section with the session column forced open.
  /// Waits for the exit guard so a refused switch never opens the column.
  Future<void> _showChatColumn() async {
    if (!await _requestSection(GuiSection.chat)) return;
    if (!mounted) return;
    ref.read(guiColumnOpenProvider.notifier).state = true;
  }

  Future<void> _toggleTts() async {
    // One store: client.json5 (tts.enabled), same path as the composer rail
    // button and the Settings toggle. Prefs are only a mirror.
    final next = !ref.read(ttsProvider.notifier).enabled;
    try {
      await ref
          .read(clientConfigProvider.notifier)
          .setValue('tts.enabled', next);
      if (!mounted) return;
      showStatusMessage(ref, 'tts ${next ? 'on' : 'off'}');
    } catch (_) {
      if (!mounted) return;
      showStatusMessage(ref, 'tts change failed');
    }
  }

  /// Ctrl+C (TUI parity): stop the active turn; the GUI has no quit semantics,
  /// so an idle press is a no-op with a status line.
  void _stopCurrentTurn() {
    final session = ref.read(activeSessionProvider);
    final sid = session?.id;
    if (sid == null) {
      showStatusMessage(ref, 'no active session');
      return;
    }
    final state = ref.read(chatProvider(sid));
    if (!state.isAgentProcessing && !state.isLoading) {
      showStatusMessage(ref, 'nothing to stop');
      return;
    }
    // One stop mechanism: [ChatNotifier.stopTurn] delivers the same '/stop'
    // steer this call site used to send inline, and records the transcript
    // notice (issue #282). The composer's esc binding calls it too.
    unawaited(ref.read(chatProvider(sid).notifier).stopTurn());
    showStatusMessage(ref, 'stop requested');
  }

  /// Dispatch a palette pick. Labels that name a section route through the
  /// same guard the rail uses; the rest reuse the shortcut callbacks.
  void _handlePalettePick(String label) {
    final section = _sectionForLabel(label);
    if (section != null) {
      unawaited(_requestSection(section));
      return;
    }
    switch (label) {
      case 'collections':
        unawaited(_openCollectionsLane());
      case 'find…':
        unawaited(_goGuarded(context.goToolSearch));
      case 'new session':
        unawaited(_openNewSession());
      case 'edit description':
        final session = ref.read(activeSessionProvider);
        if (session == null) {
          showStatusMessage(ref, 'no active session');
          return;
        }
        unawaited(showEditSessionDescription(context, ref, session));
      case 'projects':
        // The top-bar project picker is the projects surface; the retired
        // `/tools/branches` route now opens the plan-scoped drawer branches
        // tab, which is not project management.
        ref.read(projectPickerOpenRequestProvider.notifier).state++;
    }
  }

  /// Palette section labels map through the frozen routes so a label and its
  /// path can never drift apart. The map is unique now (stages 6-8,
  /// 2026-12-27): the chat section is the only 'sessions' label, so a
  /// palette pick of 'sessions' resolves to chat directly.
  GuiSection? _sectionForLabel(String label) {
    for (final entry in kSectionRoutes.entries) {
      if (kSectionLabels[entry.key] == label) return entry.key;
    }
    return null;
  }

  /// Palette 'collections' (2026-12-31 owner directive: ctrl+x c = collections,
  /// matching the TUI): open the sessions home with the session column
  /// switched to its collections lane and load the collections list.
  Future<void> _openCollectionsLane() async {
    if (!await _requestSection(GuiSection.chat)) return;
    if (!mounted) return;
    ref.read(sessionColumnViewLaneProvider.notifier).state =
        SessionColumnViewLane.collections;
    unawaited(
      ref
          .read(storageProvider)
          .setString(kSessionColumnViewLanePref, 'collections'),
    );
    ref.read(sessionProvider.notifier).setActiveCollection(null);
    unawaited(ref.read(sessionProvider.notifier).loadCollections());
  }

  /// Palette 'new session': the chat section IS the sessions home now
  /// (stages 6-8, 2026-12-27), so a pick from any other section routes
  /// there; the column answers `createSessionRequestProvider` by opening
  /// the new-session modal (session_column.dart wave A wiring).
  Future<void> _openNewSession() async {
    if (!await _requestSection(GuiSection.chat)) return;
    if (!mounted) return;
    ref.read(createSessionRequestProvider.notifier).state = true;
  }

  void _toggleDrawer() {
    // Owner ruling 2026-12-28: the drawer exists on the sessions section only.
    if (widget.section != GuiSection.chat || widget.breadcrumbLabel != null) {
      return;
    }
    _setDrawerOpen(!_drawerOpen);
  }

  /// Owner ruling 2026-12-25: the collapsed drawer strip must re-open the
  /// drawer on a single click.
  void _openDrawer() => _setDrawerOpen(true);

  /// Re-open the collapsed sessions sidebar (same click-to-expand contract
  /// as the drawer strip; ported from the pre-remake sidebar's chevron
  /// toggle in sidebar_home_screen.dart `_SidebarToggle`).
  void _openColumn() {
    ref.read(guiColumnOpenProvider.notifier).state = true;
  }

  /// Collapse the sessions sidebar (chat pane only, owner ruling
  /// 2026-12-25). The reopen chevron overlay stays visible at the left
  /// edge, so this is never a dead end.
  void _closeColumn() {
    ref.read(guiColumnOpenProvider.notifier).state = false;
  }

  /// Single place that moves the drawer, so the narrow-window yield rule
  /// (opening one side panel closes the other) can never be skipped by a
  /// caller. F-07: both sides of the yield now live in providers, so the
  /// swap survives a section switch either way (a yielded column re-opens
  /// from its chevron, and that state persists).
  void _setDrawerOpen(bool open) {
    final narrow = MediaQuery.sizeOf(context).width < kCompetingPanelsWidth;
    ref.read(guiDrawerOpenProvider.notifier).state = open;
    // Under this width the two side panels compete for the same space;
    // opening one yields the other instead of squeezing the centre pane
    // below the conversation-column contract. Wide windows keep both, which
    // is the default layout at 1440 and above. The yield is symmetric and
    // reversible: opening the drawer closes the column, and the column's
    // reopen chevron (chat pane) brings it back.
    if (narrow) {
      ref.read(guiColumnOpenProvider.notifier).state = !open;
    }
  }

  void _selectDrawerTab(ContextTab tab) {
    if (tab == _drawerTab) return;
    ref.read(guiDrawerTabProvider.notifier).state = tab;
  }

  void _closeDrawer() => _setDrawerOpen(false);

  /// `esc`: close only when the drawer holds focus and no dialog sits above
  /// the shell. Returning false leaves the press to the Focus system, so
  /// dialog/dismissal EscapeIntent keeps working.
  bool _closeDrawerOnEscape() {
    if (!_drawerOpen) return false;
    if (!_drawerFocusNode.hasFocus) return false;
    // A dialog is its own route; while one is on top the shell's route is no
    // longer current, so this also covers dialogs that took focus with them.
    final route = ModalRoute.of(context);
    if (route != null && !route.isCurrent) return false;
    _closeDrawer();
    return true;
  }

  /// Rail tools entry: opens the grouped tools hub inside the shell instead
  /// of the old flat popup menu (contract delta 2026-12-26, T-1/T-2). The
  /// hub remembers the route the user came from so back returns here.
  Future<void> _openToolsMenu() async {
    final here = GoRouter.maybeOf(context)?.state.uri.toString();
    rememberToolOrigin(ref, here ?? kSectionRoutes[widget.section]!);
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed || !mounted) return;
    context.go('/tools');
  }

  /// Connection work the shell took over from the deleted top-tab shell:
  /// refresh the lists on every successful (re)connect, then - once - resume
  /// the most recent session so the chat section always has a target.
  Future<void> _onConnected() async {
    // Retry the web user-theme sync if the mount-time attempt failed while
    // the daemon was still unreachable (D-03).
    _maybeStartWebThemeSync();
    // R2-05: pull client.json5 once per connect so a theme chosen from the
    // TUI/CLI (`meept config set rendering.ui_theme …`) is applied to the
    // live palette at startup without opening Settings.
    unawaited(ref.read(clientConfigProvider.notifier).load());
    await _refreshAllData();
    if (!mounted || _initialResumeDone) return;
    _initialResumeDone = true;
    if (!ref.read(renderingPrefsProvider).autoResume) return;
    if (ref.read(activeSessionProvider) != null) return;

    final notifier = ref.read(sessionProvider.notifier);
    var session = await notifier.findMostRecentSessionForRestore();
    session ??= await notifier.findReusableEmptyForRestore();
    session ??= await notifier.createSession('new session');
    if (!mounted) return;
    if (session != null) {
      ref.read(activeSessionProvider.notifier).state = session;
    }
  }

  /// Refresh all data providers from the daemon. Best-effort: the notifiers
  /// swallow their own errors and surface them through provider state.
  Future<void> _refreshAllData() async {
    await ref.read(sessionProvider.notifier).loadSessions();
    if (!mounted) return;
    ref.read(taskProvider.notifier).loadTasks();
    ref.read(agentProvider.notifier).loadAgents();
    // Session-citizens C1: the column renders automation rows under project
    // groups, so the job list refreshes with the rest of the shell data.
    unawaited(ref.read(automationProvider.notifier).refresh());
    ref.read(currentProjectProvider.notifier).refresh();
  }
}

/// Slim vertical chevron affordance overlaid on a panel edge (owner ruling
/// 2026-12-25). Ported from the pre-remake sidebar's `_SidebarToggle`
/// (sidebar_home_screen.dart, deleted in 178da2442): a narrow clickable
/// strip with a chevron, overlaid so it never consumes layout width.
/// Used for the context drawer's collapse/reopen pair and the sessions
/// sidebar's collapse/reopen pair.
///
/// Owner ruling 2026-12-29 (second):
/// - EXPOSED panels (collapse handle): full height, subdued (muted border and
///   chevron, no fill).
/// - CLOSED panels (reopen handle): a small colored (primary) tab, only as
///   tall as the session header, with the chevron visible (< left, > right).
class _ReopenStrip extends StatelessWidget {
  const _ReopenStrip({
    super.key,
    required this.onOpen,
    required this.icon,
    required this.semanticLabel,
    this.alignEnd = false,
    this.expandedHandle = false,
  });

  final VoidCallback onOpen;
  final IconData icon;
  final String semanticLabel;

  /// Whether the 9px visual tab hugs the END (right) edge of the 22px hit
  /// area instead of the start (left) edge, putting the slack on the side
  /// away from the centre pane.
  final bool alignEnd;

  /// True for a collapse handle on an exposed panel: full height and subdued.
  final bool expandedHandle;

  /// Visual tab width.
  static const double visualWidth = 9;

  /// Pointer/touch hit target width (22px; slack placed away from the pane).
  static const double hitWidth = 22;

  /// Height of the closed-panel reopen tab: the session header height.
  static const double tabHeight = 48;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final visual = Container(
      width: visualWidth,
      // Owner correction 2026-12-29: no inner line on an exposed handle. The
      // panel border line plus the chevron is the whole border; hover shading
      // is the feedback.
      decoration: expandedHandle
          ? null
          : BoxDecoration(
              color: palette.primary.withValues(alpha: 0.16),
              border: Border.all(
                color: palette.primary.withValues(alpha: 0.75),
              ),
              borderRadius: alignEnd
                  ? const BorderRadius.horizontal(left: Radius.circular(3))
                  : const BorderRadius.horizontal(right: Radius.circular(3)),
            ),
      alignment: Alignment.center,
      child: Icon(
        icon,
        size: 14,
        color: expandedHandle ? palette.textMuted : palette.primary,
      ),
    );
    const slack = SizedBox(width: hitWidth - visualWidth);
    return Semantics(
      button: true,
      label: semanticLabel,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onOpen,
          child: SizedBox(
            width: hitWidth,
            height: expandedHandle ? null : tabHeight,
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [if (alignEnd) slack, visual, if (!alignEnd) slack],
            ),
          ),
        ),
      ),
    );
  }
}
