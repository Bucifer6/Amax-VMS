import '../video/live_engine.dart';

import 'dart:async';
import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/rendering.dart'
    show RenderAbstractViewport, SemanticsAnnotationsMixin;
import 'package:flutter/semantics.dart' show CustomSemanticsAction;
import 'package:flutter/services.dart';
import 'package:material_ui/material_ui.dart';

import '../api/activity.dart';
import '../api/client.dart';
import '../api/models.dart';
import '../state/app_prefs.dart';
import '../state/board.dart';
import '../state/camera_list_width.dart';
import '../state/groups.dart';
import '../state/live_audio.dart';
import '../state/live_budget.dart';
import '../state/overlays.dart';
import '../state/tile_fit.dart';
import '../state/views.dart';
import '../ui/theme.dart';
import '../ui/action_buttons.dart';
import '../ui/alarm_tile.dart';
import '../ui/keyboard.dart';
import '../ui/layout_canvas.dart';
import '../ui/panel_tile.dart';
import '../ui/splitter.dart';
import '../ui/tile_items.dart';
import '../ui/live_controls.dart';
import '../ui/tile_actions.dart';
import '../ui/widgets.dart';
import '../video/live_frames.dart';
import 'camera_settings.dart';
import 'cameras.dart';
import 'event_dock.dart';
import 'layout_editor.dart';
import 'recording_strip.dart';
import 'view_editor.dart';

/// Live video. In a wide window: a camera list beside a grid of tiles that
/// the user arranges into saved views. On a phone: every camera as a card.
class LivePage extends StatefulWidget {
  const LivePage({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
    required this.wide,
    this.onAddCamera,
    this.review,
    this.openReview,
    this.openAlarms,
    this.returnLive,
    this.maps,
    this.commands,
  });

  final Board board;
  final Views views;

  /// The keyboard's and command palette's way in; null leaves them out.
  final LiveCommands? commands;

  /// Site maps, for tiles that show one; null leaves maps out.
  final MapSource? maps;

  /// Shown under the camera list in wide windows; admins only.
  final void Function(BuildContext context)? onAddCamera;
  final User user;
  final VmsActions actions;

  /// True when there is room for the camera list and the grid.
  final bool wide;
  final ({int id, DateTime? at, int serial})? review;
  final void Function(int id, DateTime? at)? openReview;
  final VoidCallback? returnLive;
  final VoidCallback? openAlarms;

  @override
  State<LivePage> createState() => _LivePageState();
}

/// What the shell's keys and command palette ask of the Live page: the
/// full-screen wall and the camera search. The page answers while it is
/// built; each returns false when it can't now.
class LiveCommands {
  _LivePageState? _page;

  /// Shows the view full screen (F11); only with the view grid, not
  /// while reviewing recordings.
  bool fullScreen() => _page?._keyFullScreen() ?? false;

  /// Puts the keyboard in the camera search (/), showing the camera list
  /// first if it is hidden.
  bool findCamera() => _page?._keyFindCamera() ?? false;

  /// Opens Edit layouts for the open view; only with the view grid, not
  /// while reviewing recordings.
  bool editLayouts() => _page?._keyEditLayouts() ?? false;
}

/// How long the pointer rests on the camera list's splitter before the
/// tiles, which kept their streams while it moved, pick again for their
/// new size.
const listRest = Duration(seconds: 1);

class _LivePageState extends State<LivePage> {
  bool _showCameras = true;

  /// The camera list's width is changing: tiles keep the stream they play
  /// until it has rested for [listRest].
  bool _resizing = false;
  Timer? _rest;
  bool? _showEvents;
  bool _mobileEvents = false;
  DateTime? _position;

  @override
  void initState() {
    super.initState();
    widget.commands?._page = this;
  }

  @override
  void didUpdateWidget(LivePage oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (widget.review != oldWidget.review) _position = widget.review?.at;
    if (oldWidget.commands != widget.commands) {
      if (oldWidget.commands?._page == this) oldWidget.commands!._page = null;
      widget.commands?._page = this;
    }
  }

  final _search = TextEditingController();

  /// The camera search, for the / key.
  final _find = FocusNode(debugLabel: 'Find a camera');

  /// The Hide camera list button, and the strip that takes its place.
  /// Each hands the keyboard to the other, as it goes.
  final _hideFocus = FocusNode(debugLabel: 'Hide camera list');
  final _stripFocus = FocusNode(debugLabel: 'Show camera list');

  @override
  void dispose() {
    if (widget.commands?._page == this) widget.commands!._page = null;
    _rest?.cancel();
    _search.dispose();
    _find.dispose();
    _hideFocus.dispose();
    _stripFocus.dispose();
    super.dispose();
  }

  bool _keyFullScreen() {
    if (!widget.wide || widget.review != null) return false;
    _fullScreen(context);
    return true;
  }

  bool _keyEditLayouts() {
    if (!widget.wide || widget.review != null) return false;
    _editLayouts(context, widget.views);
    return true;
  }

  bool _keyFindCamera() {
    var hidden = false;
    if (widget.wide) {
      final width = MediaQuery.sizeOf(context).width;
      final sideBySide = width >= 1320;
      final events = _showEvents ?? width >= 1450;
      hidden = !_showCameras || events && !sideBySide;
      if (hidden) {
        setState(() {
          _showCameras = true;
          if (!sideBySide) _showEvents = false;
        });
      }
    } else if (_mobileEvents) {
      hidden = true;
      setState(() => _mobileEvents = false);
    }
    if (!hidden) {
      _find.requestFocus();
    } else {
      // Once the search is laid out and showing.
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _find.requestFocus();
      });
    }
    return true;
  }

  @override
  Widget build(BuildContext context) {
    final LivePage(:board, :views, :user, :actions, :wide, :onAddCamera) =
        widget;
    if (!wide) {
      final title = Text(
        'Monitoring desk',
        style: Theme.of(context).textTheme.titleMedium,
      );
      final switcher = SegmentedButton<bool>(
        showSelectedIcon: false,
        segments: const [
          ButtonSegment(value: false, label: Text('Cameras')),
          ButtonSegment(value: true, label: Text('Events')),
        ],
        selected: {_mobileEvents},
        onSelectionChanged: (s) => setState(() => _mobileEvents = s.first),
      );
      return Column(
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.md,
              vertical: Space.iconGap,
            ),
            // With large text the switch goes under the title, full width.
            child: largeText(context)
                ? Column(
                    crossAxisAlignment: CrossAxisAlignment.stretch,
                    children: [
                      title,
                      const SizedBox(height: Space.xs),
                      switcher,
                    ],
                  )
                : Row(
                    children: [
                      Expanded(child: title),
                      switcher,
                    ],
                  ),
          ),
          if (!_mobileEvents)
            Padding(
              padding: const EdgeInsets.fromLTRB(12, 0, 12, 0),
              child: TextField(
                controller: _search,
                focusNode: _find,
                onChanged: (_) => setState(() {}),
                decoration: const InputDecoration(
                  labelText: 'Find a camera',
                  prefixIcon: Icon(Icons.search),
                ),
              ),
            ),
          Expanded(
            child: _mobileEvents
                ? EventDock(
                    board: board,
                    actions: actions,
                    openAlarms: widget.openAlarms ?? () {},
                    close: () => setState(() => _mobileEvents = false),
                  )
                : CameraWall(
                    board: board,
                    user: user,
                    actions: actions,
                    query: _search.text,
                  ),
          ),
        ],
      );
    }
    final review = widget.review;
    final width = MediaQuery.sizeOf(context).width;
    final events = _showEvents ?? width >= 1450;
    final sideBySide = width >= 1320;
    final showExplorer = _showCameras && (!events || sideBySide);
    return ValueListenableBuilder(
      valueListenable: cameraListWidth,
      builder: (context, _, _) =>
          _wide(context, review, events, sideBySide, showExplorer),
    );
  }

  /// The camera list's width moved to [width]. Tiles hold their streams
  /// until it rests.
  void _resizeList(double width) {
    cameraListWidth.value = width;
    _rest?.cancel();
    if (!_resizing) setState(() => _resizing = true);
    _rest = Timer(listRest, () {
      if (mounted) setState(() => _resizing = false);
    });
  }

  Widget _wide(
    BuildContext context,
    ({int id, DateTime? at, int serial})? review,
    bool events,
    bool sideBySide,
    bool showExplorer,
  ) {
    final LivePage(:board, :views, :user, :actions, :onAddCamera) = widget;
    final window = MediaQuery.sizeOf(context).width;
    final listWidth = CameraListWidth.fit(cameraListWidth.value, window);
    // Each column is its own group, so Tab finishes the camera list, then
    // the view, then the events, rather than crossing them by height.
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Offstage(
          offstage: !showExplorer,
          child: SizedBox(
            width: listWidth,
            child: FocusTraversalGroup(
              // The list marks what the open view shows, and follows its
              // selected tile.
              child: ListenableBuilder(
                listenable: views,
                builder: (context, _) {
                  final shown = shownCameras(views.current, views.selectedCell);
                  return CameraList(
                    board: board,
                    searchFocus: _find,
                    reviewing: review != null,
                    onPick: (id) {
                      if (review == null) {
                        views.place(views.selectedCell, id);
                      } else {
                        widget.openReview?.call(id, _position ?? review.at);
                      }
                    },
                    onShowAll: review == null ? views.showAll : null,
                    onOpen: (id) =>
                        openCamera(context, board, user, actions, id),
                    onSettings: user.isAdmin && actions.editCamera != null
                        ? (id) => openCameraSettings(
                            context,
                            board: board,
                            actions: actions,
                            cameraId: id,
                          )
                        : null,
                    footer: onAddCamera == null
                        ? null
                        : Padding(
                            padding: const EdgeInsets.all(16),
                            child: OutlinedButton.icon(
                              onPressed: () => onAddCamera(context),
                              icon: const Icon(Icons.add),
                              label: const Text('Add camera'),
                            ),
                          ),
                    selectedCamera: review?.id ?? shown.selected,
                    onScreen: review == null ? shown.onScreen : const {},
                  );
                },
              ),
            ),
          ),
        ),
        if (showExplorer)
          PaneSplitter(
            value: listWidth,
            min: CameraListWidth.least,
            max: CameraListWidth.widest(window),
            step: CameraListWidth.step,
            onChanged: _resizeList,
            onChangeEnd: () => cameraListWidth.set(cameraListWidth.value),
            onReset: () {
              _resizeList(CameraListWidth.standard);
              cameraListWidth.set(CameraListWidth.standard);
            },
          )
        else ...[
          // Hidden, the list leaves a strip at the edge to bring it back.
          FoldedPaneStrip(
            focusNode: _stripFocus,
            onOpen: () => _toggleExplorer(false, sideBySide),
          ),
          const VerticalDivider(width: 1),
        ],
        Expanded(
          child: FocusTraversalGroup(
            child: ListenableBuilder(
              listenable: Listenable.merge([views, board]),
              builder: (context, _) => Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  if (review != null)
                    _reviewBar(review.id, showExplorer, events)
                  else
                    _ViewBar(
                      views: views,
                      cameras: board.cameras,
                      mode: (tight) => _modeSwitch(false, iconsOnly: tight),
                      showCameras: showExplorer,
                      hideFocus: _hideFocus,
                      toggleCameras: () =>
                          _toggleExplorer(showExplorer, sideBySide),
                      onButtons: actions.buttons == null || !user.canAcknowledge
                          ? null
                          : () => showActionButtons(context, actions.buttons!),
                    ),
                  const Divider(height: 1),
                  Expanded(
                    child: review != null
                        ? _reviewSurface(review)
                        : ColoredBox(
                            color: VideoColors.backdrop,
                            // While the camera list's width changes, the
                            // tiles keep their streams, as while they glide.
                            child: TileMotion(
                              moving: _resizing,
                              child: ViewGrid(
                                board: board,
                                views: views,
                                user: user,
                                actions: actions,
                                maps: widget.maps,
                                onReplay: _replay,
                              ),
                            ),
                          ),
                  ),
                  const Divider(height: 1),
                  if (review == null)
                    _selectionBar(context, events)
                  else if (widget.actions.recordedSpans != null)
                    _timeline(review.id),
                ],
              ),
            ),
          ),
        ),
        if (events) ...[
          const VerticalDivider(width: 1),
          SizedBox(
            width: sideBySide ? 240 : 220,
            child: FocusTraversalGroup(
              child: EventDock(
                board: board,
                actions: actions,
                openAlarms: widget.openAlarms ?? () {},
                close: () => setState(() => _showEvents = false),
              ),
            ),
          ),
        ],
      ],
    );
  }

  void _toggleExplorer(bool visible, bool sideBySide) {
    _handOverFocus();
    setState(() {
      _showCameras = !visible;
      if (_showCameras && !sideBySide) _showEvents = false;
    });
  }

  Widget _eventToggle(bool visible) => IconButton(
    tooltip: visible ? 'Hide event monitor' : 'Show event monitor',
    isSelected: visible,
    icon: const Icon(Icons.notifications_active_outlined),
    onPressed: () => setState(() => _showEvents = !visible),
  );

  Widget _reviewBar(int id, bool explorer, bool events) => Row(
    children: [
      if (explorer)
        IconButton(
          tooltip: 'Hide camera list',
          focusNode: _hideFocus,
          icon: const Icon(Icons.view_sidebar_outlined),
          onPressed: () => _toggleExplorer(
            explorer,
            MediaQuery.sizeOf(context).width >= 1320,
          ),
        )
      else
        const SizedBox(width: Space.sm),
      const Icon(Icons.history, size: 18),
      const SizedBox(width: 8),
      Expanded(
        child: Text(
          'Recorded  /  ${widget.board.tile(id)?.name ?? 'Camera $id'}',
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
        ),
      ),
      _eventToggle(events),
      Padding(
        padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        child: _modeSwitch(true),
      ),
    ],
  );

  Widget _reviewSurface(({int id, DateTime? at, int serial}) review) {
    final tile = widget.board.tile(review.id);
    final stream = widget.board.media.fullStream(review.id);
    final player = widget.actions.reviewPlayer;
    if (tile == null || stream == null || player == null) {
      return const EmptyState(
        icon: Icons.history,
        title: 'Recording stream unavailable',
      );
    }
    return KeyedSubtree(
      key: ValueKey(review.serial),
      child: player(tile.camera, stream, review.at, (at) {
        if (mounted && widget.review == review) _position = at;
      }),
    );
  }

  /// Switches between live video and recordings. Recordings opens the
  /// selected tile's camera (or the view's first) a minute back, with the
  /// timeline under it.
  ///
  /// With [iconsOnly] the words go, each segment keeping its icon and
  /// its name as a tooltip, for a view bar short of room (a wide camera
  /// list in a small window).
  Widget _modeSwitch(bool recordings, {bool iconsOnly = false}) {
    final views = widget.views;
    final id =
        views.current.cells[views.selectedCell] ??
        views.current.cells.whereType<int>().firstOrNull;
    return SegmentedButton<bool>(
      showSelectedIcon: false,
      style: ButtonStyle(visualDensity: compactDensity(context)),
      segments: [
        ButtonSegment(
          value: false,
          icon: const Icon(Icons.live_tv, size: 16),
          label: iconsOnly ? null : const Text('Live'),
          tooltip: iconsOnly ? 'Live' : null,
        ),
        ButtonSegment(
          value: true,
          enabled:
              recordings || (id != null && widget.actions.reviewPlayer != null),
          icon: const Icon(Icons.history, size: 16),
          label: iconsOnly ? null : const Text('Recordings'),
          tooltip: iconsOnly ? 'Recordings' : null,
        ),
      ],
      selected: {recordings},
      onSelectionChanged: (s) {
        if (s.first == recordings) return;
        if (s.first) {
          widget.openReview?.call(
            id!,
            DateTime.now().subtract(const Duration(minutes: 1)),
          );
        } else {
          widget.returnLive?.call();
        }
      },
    );
  }

  Widget _timeline(int id) {
    final stream = widget.board.media.fullStream(id);
    if (stream == null) return const SizedBox.shrink();
    // The board's source routes the camera to its own server in a fleet.
    final source = widget.board.source;
    return RecordingStrip(
      key: ValueKey(stream.path),
      stream: stream,
      load: widget.actions.recordedSpans!,
      alarms: widget.board.alarms.where((a) => a.cameraId == id).toList(),
      activity: source is ActivitySource
          ? (from, to) => (source as ActivitySource).activity(id, from, to)
          : null,
      recordMode: widget.board.tile(id)?.camera.recordMode ?? '',
      onSeek: (time) => widget.openReview?.call(id, time),
    );
  }

  Widget _selectionBar(BuildContext context, bool events) {
    final views = widget.views;
    final cell = views.selectedCell;
    final id = views.current.cells[cell];
    final tile = id == null ? null : widget.board.tile(id);
    final theme = Theme.of(context);
    return ColoredBox(
      color: theme.colorScheme.surfaceContainerLow,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 2),
        child: Row(
          children: [
            Icon(Icons.grid_view, size: 16, color: theme.colorScheme.primary),
            const SizedBox(width: 8),
            Expanded(
              child: Text(
                'Tile ${cell + 1}  ·  ${tile?.name ?? 'Empty'}',
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: theme.textTheme.labelLarge,
              ),
            ),
            IconButton(
              tooltip: _panelsShown(events)
                  ? 'Hide side panels'
                  : 'Show side panels',
              icon: Icon(
                _panelsShown(events)
                    ? Icons.view_compact_alt_outlined
                    : Icons.view_quilt_outlined,
              ),
              onPressed: () => _setPanels(!_panelsShown(events)),
            ),
            _eventToggle(events),
            IconButton(
              tooltip: 'Full screen (F11)',
              icon: const Icon(Icons.fullscreen),
              onPressed: () => _fullScreen(context),
            ),
          ],
        ),
      ),
    );
  }

  bool _panelsShown(bool events) => _showCameras || events;

  /// Hiding or showing the camera list takes away the control that has
  /// the keyboard, the Hide camera list button or the strip. The keyboard
  /// moves to the one that takes its place, rather than back to the top
  /// of the page.
  void _handOverFocus() {
    final to = _hideFocus.hasFocus
        ? _stripFocus
        : (_stripFocus.hasFocus ? _hideFocus : null);
    if (to == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && to.context != null) to.requestFocus();
    });
  }

  void _setPanels(bool show) => setState(() {
    _showCameras = show;
    _showEvents = show;
  });

  /// Plays a camera's last 30 seconds in the page; null when recordings
  /// can't be played here.
  void Function(int cameraId)? get _replay =>
      widget.actions.reviewPlayer == null || widget.openReview == null
      ? null
      : (id) => widget.openReview!(
          id,
          DateTime.now().subtract(const Duration(seconds: 30)),
        );

  /// Shows only the view's tiles, on black, filling the window. Escape,
  /// F11 or the close button go back. It follows the open view, so an
  /// alarm view that opens shows here too.
  Future<void> _fullScreen(BuildContext context) {
    final replay = _replay;
    return Navigator.of(context).push(
      PageRouteBuilder<void>(
        opaque: true,
        pageBuilder: (context, _, _) => _FullScreenWall(
          views: widget.views,
          board: widget.board,
          child: ViewGrid(
            board: widget.board,
            views: widget.views,
            user: widget.user,
            actions: widget.actions,
            maps: widget.maps,
            // Replay plays in the page, so full screen closes first.
            onReplay: replay == null
                ? null
                : (id) {
                    Navigator.of(context).pop();
                    replay(id);
                  },
          ),
        ),
      ),
    );
  }
}

/// Every camera, searchable, with its state. Drag one onto a tile, or
/// select it to put it in the selected tile. Cameras the open view shows
/// are in bold and say "On screen"; the selected tile's camera is marked,
/// and the list scrolls to it when the selection moves.
class CameraList extends StatefulWidget {
  const CameraList({
    super.key,
    required this.board,
    required this.onPick,
    this.onShowAll,
    this.reviewing = false,
    this.footer,
    this.onOpen,
    this.onSettings,
    this.searchFocus,
    this.selectedCamera,
    this.onScreen = const {},
  });

  final Board board;
  final ValueChanged<int> onPick;

  /// The camera in the view's selected tile; null for none.
  final int? selectedCamera;

  /// The cameras the open view shows, each with the tiles it is in,
  /// counted from 1.
  final Map<int, List<int>> onScreen;

  /// The search box's focus, so the / key can put the keyboard there.
  final FocusNode? searchFocus;

  /// Opens a camera full size, from its right-click menu.
  final ValueChanged<int>? onOpen;

  /// Opens a camera's settings page, from its right-click or long-press
  /// menu (admins); null leaves the menu out.
  final ValueChanged<int>? onSettings;
  final bool reviewing;

  /// Shows a whole group's cameras in the view.
  final ValueChanged<List<int>>? onShowAll;
  final Widget? footer;

  @override
  State<CameraList> createState() => _CameraListState();
}

class _CameraListState extends State<CameraList> {
  final _search = TextEditingController();
  final _collapsed = <String>{};
  final _scroll = ScrollController();

  /// On the selected camera's row, to scroll to it.
  final _selectedRow = GlobalKey(debugLabel: 'Selected camera');

  /// Where each camera's row is among the list's items as last built, and
  /// how many items there were.
  Map<int, int> _rowAt = const {};
  int _items = 0;

  @override
  void didUpdateWidget(CameraList old) {
    super.didUpdateWidget(old);
    final id = widget.selectedCamera;
    if (id != null && id != old.selectedCamera) _reveal(id);
  }

  @override
  void dispose() {
    _search.dispose();
    _scroll.dispose();
    super.dispose();
  }

  /// Scrolls until camera [id]'s row shows in full, once it is laid out.
  /// A row the list hasn't built yet, being far off, is reached in a few
  /// steps: a jump to about where it is, then to it.
  void _reveal(int id, [int tries = 4]) {
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted || widget.selectedCamera != id || !_scroll.hasClients) {
        return;
      }
      final row = _selectedRow.currentContext;
      if (row != null) {
        _show(row);
        return;
      }
      final at = _rowAt[id];
      if (at == null || tries == 0) return;
      final p = _scroll.position;
      final each = (p.maxScrollExtent + p.viewportDimension) / _items;
      _scroll.jumpTo(
        (at * each - p.viewportDimension / 2).clamp(
          p.minScrollExtent,
          p.maxScrollExtent,
        ),
      );
      _reveal(id, tries - 1);
    });
  }

  /// Brings [row] to the middle of the list, unless it shows in full.
  void _show(BuildContext row) {
    final box = row.findRenderObject();
    if (box is! RenderBox || !box.attached) return;
    final viewport = RenderAbstractViewport.maybeOf(box);
    if (viewport == null) return;
    final now = _scroll.position.pixels;
    final atTop = viewport.getOffsetToReveal(box, 0).offset;
    final atBottom = viewport.getOffsetToReveal(box, 1).offset;
    if (now <= atTop && now >= atBottom) return;
    Scrollable.ensureVisible(
      row,
      alignment: 0.5,
      duration: MediaQuery.disableAnimationsOf(context)
          ? Duration.zero
          : const Duration(milliseconds: 200),
      curve: Curves.easeInOut,
    );
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 14, 16, 0),
            child: Row(
              children: [
                const Icon(Icons.videocam_outlined, size: 18),
                const SizedBox(width: 8),
                Expanded(
                  child: Text('Cameras', style: theme.textTheme.titleMedium),
                ),
                Text(
                  '${widget.board.tiles.length}',
                  style: theme.textTheme.labelLarge,
                ),
              ],
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: TextField(
              controller: _search,
              focusNode: widget.searchFocus,
              onChanged: (_) => setState(() {}),
              style: AmaxType.field,
              decoration: const InputDecoration(
                labelText: 'Find a camera',
                hintText: 'Name, model or group',
                prefixIcon: Icon(Icons.search),
              ),
            ),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
            child: Text(
              widget.reviewing
                  ? 'Select a camera to review at the current playback time.'
                  : 'Drag a camera onto a tile, or select it to fill the selected '
                        'tile.',
              style: theme.textTheme.bodySmall?.copyWith(
                color: theme.colorScheme.onSurfaceVariant,
              ),
            ),
          ),
          Expanded(
            child: ListenableBuilder(
              listenable: widget.board,
              builder: (context, _) {
                final q = _search.text.trim().toLowerCase();
                final tiles = widget.board.tiles
                    .where((t) => t.matchesSearch(q))
                    .toList();
                if (tiles.isEmpty) {
                  return EmptyState(
                    icon: Icons.videocam_off,
                    title: q.isEmpty ? 'No cameras yet' : 'No cameras match',
                  );
                }
                final groups = groupTiles(tiles);
                // Without any groups the list stays a plain list.
                final headed =
                    groups.length > 1 || groups.first.path.isNotEmpty;
                final rowAt = <int, int>{};
                final items = <Widget>[];
                for (final g in groups) {
                  if (headed) {
                    items.add(
                      _GroupHeader(
                        group: g,
                        collapsed: _collapsed.contains(g.path) && q.isEmpty,
                        onToggle: () => setState(() {
                          if (!_collapsed.remove(g.path)) {
                            _collapsed.add(g.path);
                          }
                        }),
                        onShowAll: widget.onShowAll == null
                            ? null
                            : () => widget.onShowAll!([
                                for (final t in g.tiles) t.camera.id,
                              ]),
                      ),
                    );
                  }
                  if (headed && _collapsed.contains(g.path) && q.isEmpty) {
                    continue;
                  }
                  for (final t in g.tiles) {
                    final id = t.camera.id;
                    final selected = id == widget.selectedCamera;
                    rowAt.putIfAbsent(id, () => items.length);
                    items.add(
                      _CameraRow(
                        t,
                        key: selected ? _selectedRow : null,
                        selected: selected,
                        onScreen: widget.onScreen[id] ?? const [],
                        onPick: () => widget.onPick(id),
                        onOpen: widget.onOpen == null
                            ? null
                            : () => widget.onOpen!(id),
                        onSettings: widget.onSettings == null
                            ? null
                            : () => widget.onSettings!(id),
                      ),
                    );
                  }
                }
                _rowAt = rowAt;
                _items = items.length;
                return ListView(controller: _scroll, children: items);
              },
            ),
          ),
          if (widget.footer != null) ...[
            const Divider(height: 1),
            widget.footer!,
          ],
        ],
      ),
    );
  }
}

class _GroupHeader extends StatelessWidget {
  const _GroupHeader({
    required this.group,
    required this.collapsed,
    required this.onToggle,
    this.onShowAll,
  });

  final CameraGroup group;
  final bool collapsed;
  final VoidCallback onToggle;
  final VoidCallback? onShowAll;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final n = group.tiles.length;
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          Expanded(
            child: Semantics(
              button: true,
              expanded: !collapsed,
              child: InkWell(
                onTap: onToggle,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(minHeight: 44),
                  child: Padding(
                    padding: const EdgeInsets.symmetric(horizontal: 8),
                    child: Row(
                      children: [
                        Icon(
                          collapsed ? Icons.chevron_right : Icons.expand_more,
                        ),
                        const SizedBox(width: 4),
                        Expanded(
                          child: Text(
                            '${group.label} ($n)',
                            maxLines: 2,
                            overflow: TextOverflow.ellipsis,
                            style: theme.textTheme.titleSmall,
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          ),
          if (onShowAll != null)
            TextButton(
              onPressed: onShowAll,
              child: Text(n > 16 ? 'Show first 16' : 'Show all'),
            ),
          const SizedBox(width: 8),
        ],
      ),
    );
  }
}

class _CameraRow extends StatelessWidget {
  const _CameraRow(
    this.tile, {
    super.key,
    required this.onPick,
    this.onOpen,
    this.onSettings,
    this.selected = false,
    this.onScreen = const [],
  });

  final CameraTile tile;
  final VoidCallback onPick;
  final VoidCallback? onOpen, onSettings;

  /// True for the camera in the view's selected tile.
  final bool selected;

  /// The tiles of the open view the camera is in, counted from 1.
  final List<int> onScreen;

  /// The camera's state in words: alarms or motion, online or offline,
  /// what its recording dot says (unless that is "Motion" again), and
  /// whether the open view shows it.
  List<String> get _words {
    final attention = tile.attention == Attention.alarm && tile.alarms > 1
        ? '${tile.alarms} alarms'
        : attentionLabel(tile.attention);
    final video = switch (tile.videoState) {
      final VideoState s => videoStateLabel(s),
      null => null,
    };
    return [attention, if (video != null && video != attention) video];
  }

  /// What a screen reader says: "Front door, Online, recording, on screen
  /// in tile 3".
  String get _said => [
    tile.name,
    for (final (i, w) in _words.indexed) i == 0 ? w : w.toLowerCase(),
    if (onScreen case [final only]) 'on screen in tile $only',
    if (onScreen case [...final some, final last] when some.isNotEmpty)
      'on screen in tiles ${some.join(', ')} and $last',
  ].join(', ');

  /// What the right-click, long-press or menu-key menu offers.
  List<(String, VoidCallback)> get _choices => [
    ('Show in the view', onPick),
    if (onOpen case final open?) ('Open full size', open),
    if (onSettings case final settings?) ('Camera settings', settings),
  ];

  Future<void> _menu(BuildContext context, Offset at) async {
    final overlay = Overlay.of(context).context.findRenderObject() as RenderBox;
    final choices = _choices;
    final v = await showMenu<int>(
      context: context,
      position: RelativeRect.fromRect(
        at & const Size(1, 1),
        Offset.zero & overlay.size,
      ),
      items: [
        for (final (i, (label, _)) in choices.indexed)
          PopupMenuItem(value: i, child: Text(label)),
      ],
    );
    if (v != null) choices[v].$2();
  }

  /// Opens the menu under the row, for the keyboard's menu key.
  void _menuHere(BuildContext context) {
    final box = context.findRenderObject() as RenderBox?;
    if (box == null) return;
    _menu(context, box.localToGlobal(box.size.bottomLeft(Offset.zero)));
  }

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    final color = colors.of(tile.attention);
    final shown = onScreen.isNotEmpty;
    final words = _words.join(' · ');
    // The selected tile's camera has a bar down its side, as the tile has
    // its border; cameras the view shows are in bold and say so.
    final row = DecoratedBox(
      decoration: BoxDecoration(
        border: Border(
          left: BorderSide(
            color: selected ? colors.selected : Colors.transparent,
            width: 3,
          ),
        ),
      ),
      child: ListTile(
        minTileHeight: 48,
        selected: selected,
        leading: Icon(attentionIcon(tile.attention), color: color),
        title: Semantics(
          label: _said,
          child: ExcludeSemantics(
            child: Text(
              tile.name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: shown
                  ? const TextStyle(fontWeight: FontWeight.bold)
                  : null,
            ),
          ),
        ),
        subtitle: ExcludeSemantics(
          child: Text.rich(
            TextSpan(
              children: [
                TextSpan(text: words),
                if (shown) ...[
                  const TextSpan(text: ' · '),
                  WidgetSpan(
                    alignment: PlaceholderAlignment.middle,
                    child: Padding(
                      padding: const EdgeInsets.only(right: 2),
                      child: Icon(
                        Icons.visibility_outlined,
                        size: MediaQuery.textScalerOf(context).scale(14),
                      ),
                    ),
                  ),
                  const TextSpan(text: 'On screen'),
                ],
              ],
            ),
          ),
        ),
        onTap: onPick,
      ),
    );
    // The menu is reached by right-click, long press, the menu key or
    // Shift+F10, and screen readers offer its choices as actions.
    final menu = onOpen == null && onSettings == null
        ? row
        : Semantics(
            customSemanticsActions: {
              for (final (label, run) in _choices.skip(1))
                CustomSemanticsAction(label: label): run,
            },
            child: CallbackShortcuts(
              bindings: {
                const SingleActivator(LogicalKeyboardKey.contextMenu): () =>
                    _menuHere(context),
                const SingleActivator(
                  LogicalKeyboardKey.f10,
                  shift: true,
                ): () =>
                    _menuHere(context),
              },
              child: GestureDetector(
                excludeFromSemantics: true,
                onSecondaryTapUp: (d) => _menu(context, d.globalPosition),
                onLongPressStart: (d) => _menu(context, d.globalPosition),
                child: row,
              ),
            ),
          );
    return Draggable<int>(
      data: tile.camera.id,
      // On a touch screen a swipe up or down scrolls the list; a camera
      // is dragged out sideways, towards the tiles.
      affinity: switch (Theme.of(context).platform) {
        TargetPlatform.android || TargetPlatform.iOS => Axis.horizontal,
        _ => null,
      },
      dragAnchorStrategy: pointerDragAnchorStrategy,
      feedback: Material(
        elevation: 4,
        borderRadius: BorderRadius.circular(8),
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
          child: Text(tile.name),
        ),
      ),
      child: menu,
    );
  }
}

class _ViewBar extends StatelessWidget {
  const _ViewBar({
    required this.views,
    required this.cameras,
    required this.mode,
    required this.showCameras,
    required this.toggleCameras,
    this.hideFocus,
    this.onButtons,
  });

  final bool showCameras;
  final VoidCallback toggleCameras;

  /// The Hide camera list button's focus, so the strip that replaces it
  /// can take the keyboard.
  final FocusNode? hideFocus;

  final Views views;

  /// Every camera, for the view editor.
  final List<Camera> cameras;

  /// The Live / Recordings switch; tight when the bar is short of room.
  final Widget Function(bool tight) mode;

  /// Shows the action buttons; null hides the button.
  final VoidCallback? onButtons;

  Future<void> _rename(BuildContext context, int index) async {
    final ctl = TextEditingController(text: views.views[index].name);
    final name = await showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Rename view'),
        content: TextField(
          controller: ctl,
          autofocus: true,
          style: AmaxType.field,
          decoration: const InputDecoration(labelText: 'View name'),
          onSubmitted: (v) => Navigator.pop(context, v),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, ctl.text),
            child: const Text('Rename'),
          ),
        ],
      ),
    );
    ctl.dispose();
    if (name != null) views.rename(index, name);
  }

  Future<void> _edit(BuildContext context) async {
    // An alarm may open another view while the editor is open: the edit
    // goes to the view it started from.
    final editing = views.current;
    final got = await editView(
      context,
      view: editing,
      cameras: cameras,
      layouts: views.layouts.layouts,
    );
    if (got == null) return;
    if (got.asNew) {
      views.addView(got.view);
    } else {
      views.replaceView(editing, got.view);
    }
  }

  /// Asks, then deletes a view, with a moment to undo it.
  Future<void> _delete(BuildContext context, int index) async {
    final view = views.views[index];
    final messenger = ScaffoldMessenger.of(context);
    final sure = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete view?'),
        content: Text(
          '“${view.name}” and its tiles are deleted from this device.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete'),
          ),
        ],
      ),
    );
    if (sure != true) return;
    final at = views.views.indexWhere((v) => identical(v, view));
    if (at < 0 || views.remove(at) == null) return;
    messenger.showSnackBar(
      SnackBar(
        content: Text('Deleted “${view.name}”.'),
        action: SnackBarAction(
          label: 'Undo',
          onPressed: () => views.restore(at, view),
        ),
      ),
    );
  }

  /// Below this width the bar drops its separate Edit view button (Edit
  /// view stays in View options) and narrows its gap, so it never
  /// overflows.
  static const _narrow = 720.0;

  /// Below this width the Live / Recordings switch keeps only its icons.
  /// Only a camera list widened in a small window leaves the bar this
  /// short.
  static const _tight = 640.0;

  /// How much wider the switch's words are at this text size than at the
  /// usual one. Both cut-offs move out by that much, so with large text
  /// the bar drops the words before it runs out of room. Icons keep their
  /// size, so scaling the cut-offs whole would drop them too soon.
  static double _grown(BuildContext context) {
    final scaler = MediaQuery.textScalerOf(context);
    if (scaler == TextScaler.noScaling) return 0;
    final style = Theme.of(context).textTheme.labelLarge;
    final direction = Directionality.of(context);
    double words(TextScaler s) {
      var width = 0.0;
      for (final word in const ['Live', 'Recordings']) {
        final p = TextPainter(
          text: TextSpan(text: word, style: style),
          textDirection: direction,
          textScaler: s,
        )..layout();
        width += p.width;
        p.dispose();
      }
      return width;
    }

    return math.max(0, words(scaler) - words(TextScaler.noScaling));
  }

  @override
  Widget build(BuildContext context) {
    final grown = _grown(context);
    return LayoutBuilder(
      builder: (context, box) => _bar(
        context,
        box.maxWidth < _narrow + grown,
        box.maxWidth < _tight + grown,
      ),
    );
  }

  Widget _bar(BuildContext context, bool narrow, bool tight) {
    final current = views.current;
    return Padding(
      padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
      child: Row(
        children: [
          // Hidden, the list brings itself back from the strip at the edge.
          if (showCameras)
            IconButton(
              tooltip: 'Hide camera list',
              focusNode: hideFocus,
              onPressed: toggleCameras,
              icon: const Icon(Icons.chevron_left),
            ),
          mode(tight),
          const SizedBox(width: 12),
          Expanded(
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (var i = 0; i < views.views.length; i++)
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: Material(
                        color: i == views.selected
                            ? Theme.of(context).colorScheme.surfaceContainerHigh
                            : Colors.transparent,
                        child: InkWell(
                          onTap: () => views.select(i),
                          child: Container(
                            decoration: BoxDecoration(
                              border: Border(
                                bottom: BorderSide(
                                  width: 2,
                                  color: i == views.selected
                                      ? Theme.of(context).colorScheme.primary
                                      : Colors.transparent,
                                ),
                              ),
                            ),
                            padding: const EdgeInsets.symmetric(
                              vertical: 10,
                              horizontal: 12,
                            ),
                            child: Row(
                              children: [
                                const Icon(Icons.dashboard_outlined, size: 15),
                                const SizedBox(width: 6),
                                Text(views.views[i].name),
                              ],
                            ),
                          ),
                        ),
                      ),
                    ),
                  IconButton(
                    tooltip: 'New view',
                    icon: const Icon(Icons.add),
                    onPressed: views.add,
                  ),
                ],
              ),
            ),
          ),
          SizedBox(width: narrow ? 4 : 16),
          _LayoutPicker(views: views),
          if (!narrow)
            IconButton(
              tooltip: 'Edit view: layout, merged tiles and cameras',
              icon: const Icon(Icons.dashboard_customize_outlined),
              onPressed: () => _edit(context),
            ),
          if (onButtons != null)
            IconButton(
              tooltip: 'Action buttons',
              icon: const Icon(Icons.touch_app_outlined),
              onPressed: onButtons,
            ),
          PopupMenuButton<String>(
            tooltip: 'View options',
            onSelected: (v) => switch (v) {
              'edit' => _edit(context),
              'copy' => views.duplicate('${current.name} copy'),
              'rename' => _rename(context, views.selected),
              'remove' => _delete(context, views.selected),
              _ => null,
            },
            itemBuilder: (_) => [
              const PopupMenuItem(value: 'edit', child: Text('Edit view')),
              const PopupMenuItem(
                value: 'copy',
                child: Text('Save as new view'),
              ),
              const PopupMenuItem(value: 'rename', child: Text('Rename view')),
              if (views.views.length > 1)
                const PopupMenuItem(
                  value: 'remove',
                  child: Text('Delete view…'),
                ),
            ],
          ),
        ],
      ),
    );
  }
}

/// Opens Edit layouts, then says what didn't fit the layout picked.
Future<void> _editLayouts(BuildContext context, Views views) async {
  final done = await openLayoutEditor(context, views);
  if (context.mounted) sayLayoutChange(context, views, done);
}

/// Picks one of the layouts kept for the layout button (see [LayoutList])
/// for the open view; the last item opens Edit layouts.
class _LayoutPicker extends StatelessWidget {
  const _LayoutPicker({required this.views});

  final Views views;

  /// The menu item that opens Edit layouts.
  static const _edit = -1;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: views.layouts,
    builder: (context, _) {
      final theme = Theme.of(context);
      final layout = views.current.layout;
      final list = views.layouts.layouts;
      final ticked = list.indexOf(layout);
      return PopupMenuButton<int>(
        tooltip: 'Layout',
        onSelected: (i) {
          final now = views.layouts.layouts;
          if (i == _edit) {
            _editLayouts(context, views);
          } else if (i >= 0 && i < now.length) {
            sayLayoutChange(context, views, views.setLayout(now[i]));
          }
        },
        itemBuilder: (_) => [
          for (final (i, l) in list.indexed)
            PopupMenuItem(
              value: i,
              child: Row(
                children: [
                  SizedBox(width: 30, child: LayoutIcon(layout: l)),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        Text(l.name, overflow: TextOverflow.ellipsis),
                        Text(
                          l.gridText,
                          // Where the bigger tiles are, for screen readers.
                          semanticsLabel: l.gridSpoken,
                          overflow: TextOverflow.ellipsis,
                          style: theme.textTheme.bodySmall,
                        ),
                      ],
                    ),
                  ),
                  if (i == ticked)
                    Icon(
                      Icons.check,
                      size: 18,
                      color: theme.colorScheme.primary,
                    ),
                ],
              ),
            ),
          const PopupMenuDivider(),
          const PopupMenuItem(
            value: _edit,
            child: Row(
              children: [
                Icon(Icons.dashboard_customize_outlined, size: 20),
                SizedBox(width: 12),
                Expanded(child: Text('Edit layouts…')),
              ],
            ),
          ),
        ],
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
          decoration: BoxDecoration(
            border: Border.all(color: theme.colorScheme.outlineVariant),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              SizedBox(width: 28, child: LayoutIcon(layout: layout)),
              // With large text the bar has no room for the name; the
              // menu shows it.
              if (!largeText(context)) ...[
                const SizedBox(width: 8),
                Text(layout.name),
              ],
              const Icon(Icons.arrow_drop_down, size: 18),
            ],
          ),
        ),
      );
    },
  );
}

/// The open view's tiles.
class ViewGrid extends StatelessWidget {
  const ViewGrid({
    super.key,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
    this.maps,
    this.onReplay,
  });

  /// Plays a camera's last 30 seconds in the page; null hides the button.
  final void Function(int cameraId)? onReplay;

  final Board board;
  final Views views;
  final User user;
  final VmsActions actions;
  final MapSource? maps;

  @override
  Widget build(BuildContext context) {
    // The open view can change under the grid (an alarm opens an alarm
    // view), so the layout is read each time either changes.
    return ListenableBuilder(
      listenable: Listenable.merge([board, views, tileFit]),
      builder: (context, _) => Padding(
        padding: const EdgeInsets.all(2),
        child: LayoutGrid(
          layout: views.current.layout,
          keys: tileKeys(views.current),
          view: views.current,
          enlarged: views.enlarged,
          duration: MediaQuery.disableAnimationsOf(context)
              ? Duration.zero
              : enlargeDuration,
          glide: MediaQuery.disableAnimationsOf(context)
              ? Duration.zero
              : glideDuration,
          builder: (context, index) => Padding(
            padding: const EdgeInsets.all(2),
            child: _Cell(
              index: index,
              board: board,
              views: views,
              user: user,
              actions: actions,
              maps: maps,
              onReplay: onReplay,
            ),
          ),
        ),
      ),
    );
  }
}

/// The keyboard on a video tile.
class _TileNode extends KeyFocusNode {
  _TileNode() : super(debugLabel: 'Video tile');
}

/// Lets the keyboard onto a tile: Tab reaches each tile in reading order,
/// with a white ring round the one that has the keyboard, and that tile
/// is the selected one. When the arrow or digit keys move the selection
/// on from a tile with the keyboard, the keyboard follows.
class _TileFocus extends StatefulWidget {
  const _TileFocus({
    required this.selected,
    required this.onFocused,
    required this.child,
  });

  final bool selected;
  final VoidCallback onFocused;
  final Widget child;

  @override
  State<_TileFocus> createState() => _TileFocusState();
}

class _TileFocusState extends State<_TileFocus> {
  final _node = _TileNode();
  bool _focused = false;

  @override
  void didUpdateWidget(_TileFocus old) {
    super.didUpdateWidget(old);
    if (widget.selected &&
        !old.selected &&
        !_node.hasFocus &&
        FocusManager.instance.primaryFocus is _TileNode) {
      _node.requestFocus();
    }
  }

  @override
  void dispose() {
    _node.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final ring =
        _focused &&
        FocusManager.instance.highlightMode == FocusHighlightMode.traditional;
    return Focus(
      focusNode: _node,
      onFocusChange: (on) {
        setState(() => _focused = on);
        if (on) widget.onFocused();
      },
      child: Stack(
        fit: StackFit.expand,
        children: [
          widget.child,
          if (ring)
            // White with a black edge, so it shows on any picture and
            // apart from the gold of the selected tile.
            IgnorePointer(
              child: DecoratedBox(
                decoration: BoxDecoration(
                  borderRadius: BorderRadius.circular(4),
                  border: Border.all(width: 1),
                ),
                child: Padding(
                  padding: const EdgeInsets.all(1),
                  child: DecoratedBox(
                    decoration: BoxDecoration(
                      borderRadius: BorderRadius.circular(3),
                      border: Border.all(color: Colors.white, width: 3),
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// How long an enlarged tile takes to grow to the whole grid, or to go
/// back to its place.
const enlargeDuration = Duration(milliseconds: 220);

/// How long tiles take to glide to their new places when the layout
/// changes or two tiles swap.
const glideDuration = Duration(milliseconds: 200);

/// The cameras [view] shows, for the camera list: the one in tile [cell]
/// ([selected]; null when it shows none), and each camera with the tiles
/// it is in, counted from 1 ([onScreen]). As on the tiles, an alarm shows
/// its camera; a web page, map or buttons show none, and a camera tour
/// one at a time, so neither counts.
({int? selected, Map<int, List<int>> onScreen}) shownCameras(
  CameraView view,
  int cell,
) {
  int? at(int i) => switch ((view.alarms[i], view.panels[i], view.tours[i])) {
    (final TileAlarm a, _, _) => a.cameraId,
    (null, null, null) => view.cells[i],
    _ => null,
  };
  final onScreen = <int, List<int>>{};
  for (var i = 0; i < view.cells.length; i++) {
    final id = at(i);
    if (id != null) (onScreen[id] ??= []).add(i + 1);
  }
  return (
    selected: cell >= 0 && cell < view.cells.length ? at(cell) : null,
    onScreen: onScreen,
  );
}

/// What each tile of [view] shows, for [LayoutGrid.keys]: the camera (an
/// alarm's too), the page, map or buttons, or the tour. A camera on two
/// tiles has the same one on both; [LayoutGrid] tells them apart. Empty
/// tiles are told apart by their place.
List<Object> tileKeys(CameraView view) => [
  for (var i = 0; i < view.cells.length; i++)
    switch ((view.alarms[i], view.panels[i], view.tours[i], view.cells[i])) {
      (final TileAlarm a, _, _, _) => ('camera', a.cameraId),
      (null, final TilePanel p, _, _) => (
        'panel',
        p.kind.name,
        p.url,
        p.mapId,
        p.title,
      ),
      (null, null, final CameraTour t, _) => (
        'tour',
        t.cameras.join(','),
        t.seconds,
      ),
      (null, null, null, final int id) => ('camera', id),
      _ => ('empty', i),
    },
];

/// Places a widget for each tile of a [TileLayout], sized to the squares
/// the tile covers.
///
/// Each tile's widgets are keyed by what it shows ([keys], see
/// [tileKeys]), so when the layout changes or two tiles swap, a camera
/// glides to its new place in [glide] and its video plays on. A tile
/// that shows what it showed before keeps its widgets: when the same
/// camera newly comes up on another tile (placed there, or an alarm), that
/// tile gets widgets of its own, and the video already playing stays where
/// it is. A
/// still gliding tells the widgets under it (see [TileMotion]), so live
/// video keeps its stream until the tile is in place. When [view]
/// changes, or the window's size, tiles go straight to their places.
///
/// An [enlarged] tile covers the whole grid, over the others, growing from
/// its place in [duration] and shrinking back to it the same way. Every
/// tile keeps its widgets throughout, so live video plays on and a map
/// keeps its zoom. The tiles under an enlarged one are out of reach of the
/// keyboard and screen readers.
class LayoutGrid extends StatefulWidget {
  const LayoutGrid({
    super.key,
    required this.layout,
    required this.builder,
    this.enlarged,
    this.duration = Duration.zero,
    this.keys,
    this.view,
    this.glide = Duration.zero,
  });

  final TileLayout layout;
  final Widget Function(BuildContext context, int index) builder;

  /// The tile covering the whole grid, or null.
  final int? enlarged;

  /// How long a tile takes to grow or shrink; zero for no animation.
  final Duration duration;

  /// What each tile shows; null keys the tiles by their place.
  final List<Object>? keys;

  /// What the grid shows, such as the open view: tiles glide only while
  /// it stays the same.
  final Object? view;

  /// How long tiles take to glide to new places; zero for no animation.
  final Duration glide;

  @override
  State<LayoutGrid> createState() => _LayoutGridState();
}

class _LayoutGridState extends State<LayoutGrid> {
  /// The tile drawn over the others: the enlarged one, and the one that
  /// was until it is back in its place.
  Object? _top;

  /// How long the tiles take to reach where they are now going, and how:
  /// a tile growing or shrinking, or tiles gliding to new places. Not
  /// when the window or the view changes.
  Duration _move = Duration.zero;
  Curve _curve = Curves.easeOutCubic;

  /// The tiles gliding to new places now.
  final _gliding = <Object>{};

  // What the grid showed last time, to see what changed.
  Size? _size;
  Object? _view;
  int? _enlarged;
  TileLayout? _layout;
  var _rects = <Object, Rect>{};

  /// By tile, last time: what it showed ([LayoutGrid.keys]) and the key
  /// its widgets had.
  var _shown = <(Object, Object)>[];

  /// Counts keys made for a second tile showing the same thing.
  var _copies = 0;

  Object _showing(int i) {
    final keys = widget.keys;
    return keys != null && i < keys.length ? keys[i] : i;
  }

  /// The keys of [n] tiles' widgets, which stay with what each shows: a
  /// tile showing what it showed before keeps its key; else what moved
  /// there from another tile brings its key along; else what newly
  /// arrives gets a key of its own. So a camera put on a second tile, or
  /// an alarm for a camera already on screen, never takes the key, and
  /// with it the playing video, of the tile already showing it.
  List<Object> _keysOf(int n) {
    final shows = [for (var i = 0; i < n; i++) _showing(i)];
    final keys = List<Object?>.filled(n, null);
    final taken = <int>{};
    for (var i = 0; i < n && i < _shown.length; i++) {
      if (_shown[i].$1 == shows[i]) {
        keys[i] = _shown[i].$2;
        taken.add(i);
      }
    }
    for (var i = 0; i < n; i++) {
      if (keys[i] != null) continue;
      for (var j = 0; j < _shown.length; j++) {
        if (!taken.contains(j) && _shown[j].$1 == shows[i]) {
          keys[i] = _shown[j].$2;
          taken.add(j);
          break;
        }
      }
    }
    final used = {...keys.nonNulls};
    for (var i = 0; i < n; i++) {
      if (keys[i] != null) continue;
      final key = used.contains(shows[i]) ? (shows[i], ++_copies) : shows[i];
      keys[i] = key;
      used.add(key);
    }
    _shown = [for (var i = 0; i < n; i++) (shows[i], keys[i]!)];
    return [for (final k in keys) k!];
  }

  /// A tile reached its place: once the frame is drawn, the widgets on it
  /// hear it stopped.
  void _arrived(Object key) {
    if (!_gliding.contains(key)) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && _gliding.contains(key)) {
        setState(() => _gliding.remove(key));
      }
    });
  }

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      // The whole grid is held still (the camera list is being resized):
      // every tile keeps its stream, as one that glides does.
      final held = TileMotion.of(context);
      final layout = widget.layout;
      final n = layout.tiles.length;
      final w = box.maxWidth / layout.cols;
      final h = box.maxHeight / layout.rows;
      final keys = _keysOf(n);
      final big = widget.enlarged != null && widget.enlarged! < n
          ? widget.enlarged
          : null;
      final rects = <Object, Rect>{
        for (var i = 0; i < n; i++)
          keys[i]: Rect.fromLTWH(
            layout.tiles[i].col * w,
            layout.tiles[i].row * h,
            layout.tiles[i].cols * w,
            layout.tiles[i].rows * h,
          ),
      };
      // What changed since last time decides how the tiles get there.
      final size = box.biggest;
      final first = _size == null;
      final moved = {
        for (final e in rects.entries)
          if (_rects[e.key] case final was? when was != e.value) e.key,
      };
      if (first || size != _size || !identical(widget.view, _view)) {
        _move = Duration.zero;
        _gliding.clear();
      } else if (moved.isNotEmpty) {
        _move = widget.glide;
        _curve = Curves.easeInOut;
        _gliding
          ..clear()
          ..addAll(_move == Duration.zero ? const {} : moved);
      } else if (widget.enlarged != _enlarged && layout == _layout) {
        _move = widget.duration;
        _curve = Curves.easeOutCubic;
      }
      if (big != null) {
        _top = keys[big];
      } else if (layout != _layout || !identical(widget.view, _view)) {
        _top = null;
      }
      _size = size;
      _view = widget.view;
      _enlarged = widget.enlarged;
      _layout = layout;
      _rects = rects;
      _gliding.retainAll(rects.keys);

      Widget place(int i) {
        final key = keys[i];
        final whole = i == big;
        final hidden = big != null && !whole;
        final r = whole ? Offset.zero & size : rects[key]!;
        // Keyed by what the tile shows, so a tile that moves or is drawn
        // on top keeps what it shows.
        return AnimatedPositioned(
          key: ValueKey<Object>(key),
          duration: _move,
          curve: _curve,
          onEnd: () => _arrived(key),
          left: r.left,
          top: r.top,
          width: r.width,
          height: r.height,
          child: TileMotion(
            moving: held || _gliding.contains(key),
            child: ExcludeFocus(
              excluding: hidden,
              child: ExcludeSemantics(
                excluding: hidden,
                child: widget.builder(context, i),
              ),
            ),
          ),
        );
      }

      final top = keys.indexOf(_top ?? const Object());
      return Stack(
        children: [
          for (var i = 0; i < n; i++)
            if (i != top) place(i),
          if (top >= 0) place(top),
        ],
      );
    },
  );
}

/// Tells the widgets on a tile of a [LayoutGrid] whether the tile is
/// gliding to a new place, so live video can keep its stream until the
/// tile is in place rather than change it as the tile's size changes.
/// Put around a whole [ViewGrid], it holds every tile the same way, as
/// while the camera list beside it is resized.
class TileMotion extends InheritedWidget {
  const TileMotion({super.key, required this.moving, required super.child});

  final bool moving;

  /// Whether the tile around [context] is gliding.
  static bool of(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<TileMotion>()?.moving ?? false;

  @override
  bool updateShouldNotify(TileMotion old) => moving != old.moving;
}

class _Cell extends StatelessWidget {
  const _Cell({
    required this.index,
    required this.board,
    required this.views,
    required this.user,
    required this.actions,
    this.maps,
    this.onReplay,
  });

  final void Function(int cameraId)? onReplay;

  final int index;
  final Board board;
  final Views views;
  final User user;
  final VmsActions actions;
  final MapSource? maps;

  @override
  Widget build(BuildContext context) => _TileFocus(
    selected: views.selectedCell == index,
    onFocused: () => views.selectCell(index),
    child: _content(context),
  );

  Widget _content(BuildContext context) {
    // An alarm on the tile shows its camera until acknowledged.
    final alarm = views.current.alarms[index];
    if (alarm != null) return _build(context, alarm.cameraId);
    final panel = views.current.panels[index];
    if (panel != null) return _panel(context, panel);
    final tour = views.current.tours[index];
    if (tour == null) return _build(context, views.current.cells[index]);
    return _TourStepper(
      // Not keyed by place: a tour moved to another tile goes on.
      key: ValueKey('tour-${tour.cameras.join(',')}-${tour.seconds}'),
      tour: tour,
      board: board,
      builder: (context, id, badge) => _build(context, id, badge: badge),
    );
  }

  Widget _build(BuildContext context, int? id, {Widget? badge}) {
    final tile = id == null ? null : board.tile(id);
    final selected = views.selectedCell == index;
    final tour = views.current.tours[index];
    // The players on the tile give "Save picture" the frame on screen.
    return LiveFramesScope(
      child: LayoutBuilder(
        builder: (context, box) => _target(
          context,
          id,
          tile,
          selected,
          tour,
          badge: badge,
          width: box.maxWidth,
        ),
      ),
    );
  }

  /// Whether the bar of camera [tile], [width] wide, has room for [count]
  /// one-click buttons (Enlarge, Take off this view, Save picture) as well
  /// as a short name, its marks and its other buttons, at the text and
  /// button sizes in use. Where it hasn't, the keyboard, a double-click,
  /// the tile menu and screen readers still do what they do.
  bool _roomFor(
    BuildContext context,
    CameraTile tile,
    double width, {
    required int count,
    required bool quick,
    required bool trigger,
  }) {
    // The tile menu's button, as Material sizes an icon button here.
    final menu =
        Theme.of(context).materialTapTargetSize == MaterialTapTargetSize.padded
        ? kMinInteractiveDimension
        : 40.0;
    final buttons =
        menu +
        onVideoButtonSize(context, compact: true) * count +
        (quick ? TileQuickActions.widthOf(context, tile, trigger: trigger) : 0);
    final name = MediaQuery.textScalerOf(context).scale(48);
    return VideoTile.barWithoutName(context, tile, tileWidth: width) +
            name +
            buttons <=
        width;
  }

  /// The buttons at the top right of camera [tile], shown while the
  /// pointer is over it: record and trigger an action ([quick]), Save
  /// picture, Enlarge, Take off this view, and the tile menu. Where the bar
  /// is short of room Enlarge stays longest, then Take off this view.
  Widget _bar(
    BuildContext context,
    CameraTile tile,
    TileMenuActions menu, {
    required double width,
    required bool quick,
    required bool big,
  }) {
    bool room(int count) => _roomFor(
      context,
      tile,
      width,
      count: count,
      quick: quick,
      trigger: actions.buttons != null,
    );
    final enlarge = _canEnlarge && room(1);
    // An alarm stays on its tile until someone acknowledges it.
    final takeOff = menu.onClear != null && room(enlarge ? 2 : 1);
    final save =
        actions.savePicture != null &&
        room((enlarge ? 1 : 0) + (takeOff ? 1 : 0) + 1);
    return Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        if (quick)
          TileQuickActions(
            board: board,
            tile: tile,
            onTrigger: actions.buttons == null
                ? null
                : () => showActionButtons(
                    context,
                    actions.buttons!,
                    cameraId: tile.camera.id,
                    cameraName: tile.name,
                  ),
            onOpen: () =>
                openCamera(context, board, user, actions, tile.camera.id),
          ),
        if (save)
          _OnVideoButton(
            tooltip: 'Save picture',
            icon: Icons.photo_camera,
            onPressed: () => _savePicture(context, tile),
          ),
        if (enlarge)
          _EnlargeButton(
            enlarged: big,
            onPressed: () => views.toggleEnlarged(index),
          ),
        if (takeOff)
          _OnVideoButton(
            tooltip: 'Take off this view (Delete)',
            icon: Icons.close,
            onPressed: () =>
                takeOffTile(context, views: views, board: board, cell: index),
          ),
        _TileMenu(menu),
      ],
    );
  }

  /// Saves the picture on the tile (see [VmsActions.savePicture]).
  void _savePicture(BuildContext context, CameraTile tile) {
    final frames = LiveFramesScope.of(context);
    actions.savePicture?.call(
      context,
      tile.camera,
      () => frames?.grab() ?? Future.value(),
    );
  }

  Widget _target(
    BuildContext context,
    int? id,
    CameraTile? tile,
    bool selected,
    CameraTour? tour, {
    Widget? badge,
    required double width,
  }) {
    return _dropTarget(
      context,
      builder: (context, hovering, hint) {
        final quick = user.canAcknowledge && board.tileActions != null;
        final roomy = width >= 260;
        final armed = views.current.armed.contains(index);
        final alarm = views.current.alarms[index];
        final big = views.enlarged == index;
        // Whether the picture fills the tile, cutting off its edges, or
        // shows whole with black bars: the tile's own choice, else the
        // device's. An enlarged tile always shows the whole picture.
        final fill = !big && (views.current.fills[index] ?? tileFit.value);
        final menu = tile == null
            ? null
            : _menuFor(context, tile, tour, quick, fill: fill);
        final Widget body;
        if (tile == null) {
          body = _EmptyCell(
            selected: selected || hovering,
            missing: id != null,
            missingText: id == null ? null : actions.missingText?.call(id),
            armed: armed,
            onArm: () => views.arm(index, !armed),
            onPanel: (kind) => _pickPanel(context, kind: kind),
            onItems: () => views.placeItems(index),
            panelKinds: [
              PanelKind.web,
              if (maps != null) PanelKind.map,
              if (actions.buttons != null) PanelKind.buttons,
            ],
          );
        } else {
          body = VideoTile(
            tile: tile,
            selected: selected || hovering,
            video: actions.video == null
                ? null
                : LiveCameraVideo(
                    board: board,
                    cameraId: tile.camera.id,
                    controls: user.canAcknowledge ? actions.ptz : null,
                    compact: true,
                    cover: fill,
                    soundMark: true,
                    onReplay: onReplay == null
                        ? null
                        : () => onReplay!(tile.camera.id),
                    video: _AdaptiveVideo(
                      board: board,
                      cameraId: tile.camera.id,
                      actions: actions,
                      single: views.current.cells.length == 1,
                      enlarged: big,
                      whole: !fill,
                    ),
                  ),
            menu: _bar(
              context,
              tile,
              menu!,
              width: width,
              quick: quick && roomy,
              big: big,
            ),
          );
        }
        return Semantics(
          button: true,
          selected: selected,
          label: tile == null ? 'Empty tile ${index + 1}' : tile.name,
          customSemanticsActions: _tileActions(context),
          child: GestureDetector(
            onTap: () => views.selectCell(index),
            onSecondaryTapUp: menu == null
                ? null
                : (d) {
                    views.selectCell(index);
                    menu.showAt(context, d.globalPosition);
                  },
            onLongPressStart: menu == null
                ? null
                : (d) => menu.showAt(context, d.globalPosition),
            onDoubleTap: tile == null || !_canEnlarge
                ? null
                : () => views.toggleEnlarged(index),
            child: _dragSource(
              context,
              icon: tile == null ? Icons.crop_square : Icons.videocam,
              onHold: menu == null ? null : (at) => menu.showAt(context, at),
              child: ClipRRect(
                borderRadius: BorderRadius.circular(4),
                child: Stack(
                  fit: StackFit.expand,
                  children: [
                    body,
                    _items(tile?.camera.id ?? 0),
                    if (badge != null)
                      Positioned(left: 8, bottom: 8, child: badge),
                    if (armed && tile != null && alarm == null)
                      Positioned(
                        left: 8,
                        bottom: 8 + (badge == null ? 0 : 32),
                        child: const ArmedBadge(),
                      ),
                    if (alarm != null)
                      TileAlarmOverlay(
                        board: board,
                        alarm: alarm,
                        canAcknowledge: user.canAcknowledge,
                      ),
                    ?hint,
                  ],
                ),
              ),
            ),
          ),
        );
      },
    );
  }

  /// Whether the view has other tiles for this one to cover.
  bool get _canEnlarge => views.current.cells.length > 1;

  /// Takes a camera dragged from the camera list, which shows here, or
  /// another tile of the view, which swaps places with this one. [builder]
  /// gets whether a camera is over the tile, and what to lay over the tile
  /// while another tile is.
  Widget _dropTarget(
    BuildContext context, {
    required Widget Function(BuildContext context, bool hovering, Widget? hint)
    builder,
  }) => DragTarget<Object>(
    onWillAcceptWithDetails: (d) => switch (d.data) {
      int() => true,
      final TileDrag t => _fromHere(t),
      _ => false,
    },
    onAcceptWithDetails: (d) {
      switch (d.data) {
        case final int id:
          views.place(index, id);
        case final TileDrag t:
          swapTiles(
            context,
            views: views,
            board: board,
            from: t.cell,
            to: index,
          );
      }
    },
    builder: (context, candidates, _) {
      final tiles = candidates.whereType<TileDrag>();
      Widget? hint;
      if (tiles.isNotEmpty) {
        final here = tileName(board, views.current, index);
        hint = _DropHint(
          swap: here != null,
          text: here == null ? 'Move here' : 'Swap with $here',
        );
      }
      return builder(context, candidates.whereType<int>().isNotEmpty, hint);
    },
  );

  /// Whether [t] is another tile of the view open here, so it can swap
  /// with this one.
  bool _fromHere(TileDrag t) =>
      identical(t.views, views) &&
      identical(t.view, views.current) &&
      t.cell != index &&
      t.cell < views.current.cells.length;

  /// Lets this tile be dragged onto another; [handle] limits where it can
  /// be picked up, from the top, such as a panel's bar.
  Widget _dragSource(
    BuildContext context, {
    required IconData icon,
    required Widget child,
    ValueChanged<Offset>? onHold,
    VoidCallback? onDoubleTap,
    double? handle,
  }) {
    final view = views.current;
    return _TileDragSource(
      data: TileDrag(
        views: views,
        view: view,
        cell: index,
        name: tileName(board, view, index) ?? 'Tile ${index + 1}',
      ),
      icon: icon,
      enabled:
          _canEnlarge &&
          views.enlarged == null &&
          views.placingItems == null &&
          !view.isBare(index),
      onStarted: () => views.selectCell(index),
      onHold: onHold,
      onDoubleTap: onDoubleTap,
      handle: handle,
      child: child,
    );
  }

  /// What screen readers offer on the tile: enlarge or restore it, and
  /// move it to the tile beside it.
  Map<CustomSemanticsAction, VoidCallback> _tileActions(BuildContext context) {
    if (!_canEnlarge) return const {};
    final view = views.current;
    final big = views.enlarged == index;
    return {
      if (big || !view.isFree(index))
        CustomSemanticsAction(
          label: big ? 'Restore tile' : 'Enlarge tile',
        ): () =>
            views.toggleEnlarged(index),
      if (!view.isBare(index))
        for (final (label, way) in const [
          ('Move left', TraversalDirection.left),
          ('Move right', TraversalDirection.right),
          ('Move up', TraversalDirection.up),
          ('Move down', TraversalDirection.down),
        ])
          if (nextTile(view.layout.tiles, index, way) != index)
            CustomSemanticsAction(label: label): () => swapTiles(
              context,
              views: views,
              board: board,
              from: index,
              to: nextTile(view.layout.tiles, index, way),
            ),
    };
  }

  /// The action buttons and input icons placed on this tile.
  Widget _items(int cameraId) => TileItemsLayer(
    views: views,
    cell: index,
    board: board,
    user: user,
    actions: actions,
    points: maps,
    cameraId: cameraId,
  );

  /// A tile showing a web page, map or buttons. It is picked up, and
  /// double-clicked to enlarge, by its bar, leaving the page, map or
  /// buttons under it to work as usual.
  Widget _panel(BuildContext context, TilePanel panel) {
    final armed = views.current.armed.contains(index);
    final big = views.enlarged == index;
    final title = panelTitle(panel);
    return _dropTarget(
      context,
      builder: (context, hovering, hint) => Semantics(
        selected: views.selectedCell == index,
        label: '${panel.kind.label}: $title',
        customSemanticsActions: _tileActions(context),
        child: GestureDetector(
          onTap: () => views.selectCell(index),
          child: _dragSource(
            context,
            icon: panel.kind.icon,
            handle: PanelTile.barHeight,
            onDoubleTap: _canEnlarge ? () => views.toggleEnlarged(index) : null,
            child: ClipRRect(
              borderRadius: BorderRadius.circular(4),
              child: Stack(
                fit: StackFit.expand,
                children: [
                  PanelTile(
                    panel: panel,
                    board: board,
                    user: user,
                    actions: actions,
                    maps: maps,
                    armed: armed,
                    selected: views.selectedCell == index || hovering,
                    menu: Row(
                      mainAxisSize: MainAxisSize.min,
                      children: [
                        if (_canEnlarge)
                          _EnlargeButton(
                            enlarged: big,
                            onVideo: false,
                            onPressed: () => views.toggleEnlarged(index),
                          ),
                        PopupMenuButton<String>(
                          tooltip: 'Tile options for $title',
                          iconSize: 18,
                          onSelected: (v) => switch (v) {
                            'change' => _pickPanel(context, current: panel),
                            'enlarge' => views.toggleEnlarged(index),
                            'move' => moveTileTo(
                              context,
                              views: views,
                              board: board,
                              cell: index,
                            ),
                            'items' => views.placeItems(index),
                            'arm' => views.arm(index, !armed),
                            'clear' => takeOffTile(
                              context,
                              views: views,
                              board: board,
                              cell: index,
                            ),
                            _ => null,
                          },
                          itemBuilder: (_) => [
                            const PopupMenuItem(
                              value: 'change',
                              child: Text('Change…'),
                            ),
                            if (_canEnlarge) ...[
                              PopupMenuItem(
                                value: 'enlarge',
                                child: Text(big ? 'Restore' : 'Enlarge'),
                              ),
                              const PopupMenuItem(
                                value: 'move',
                                child: Text('Move to tile…'),
                              ),
                            ],
                            const PopupMenuItem(
                              value: 'items',
                              child: Text('Buttons and input icons…'),
                            ),
                            PopupMenuItem(
                              value: 'arm',
                              child: Text(
                                armed ? 'Disarm for alarms' : 'Arm for alarms',
                              ),
                            ),
                            const PopupMenuItem(
                              value: 'clear',
                              child: Text('Take off this view'),
                            ),
                          ],
                        ),
                      ],
                    ),
                  ),
                  _items(0),
                  ?hint,
                ],
              ),
            ),
          ),
        ),
      ),
    );
  }

  Future<void> _pickPanel(
    BuildContext context, {
    TilePanel? current,
    PanelKind kind = PanelKind.web,
  }) async {
    final got = await pickPanel(
      context,
      current: current,
      kind: kind,
      maps: maps,
      buttons: actions.buttons != null,
    );
    if (got != null) views.setPanel(index, got);
  }

  TileMenuActions _menuFor(
    BuildContext context,
    CameraTile tile,
    CameraTour? tour,
    bool quick, {
    required bool fill,
  }) {
    final stream = board.media.fullStream(tile.camera.id);
    return TileMenuActions(
      cameraId: tile.camera.id,
      name: tile.name,
      audio: board.hasAudio(tile.camera.id),
      boxes: board.source is LiveBoxSource,
      touring: tour != null,
      onOpen: () => openCamera(context, board, user, actions, tile.camera.id),
      onRecordings: actions.recordings == null || stream == null
          ? null
          : () => actions.recordings!(context, tile.camera, stream),
      onReplay: actions.recordings == null || stream == null
          ? null
          : () => actions.recordings!(
              context,
              tile.camera,
              stream,
              at: DateTime.now().subtract(const Duration(seconds: 30)),
            ),
      onTour: () => _editTour(context, tile.camera.id),
      onRecord: quick ? () => toggleRecordNow(context, board, tile) : null,
      recordingNow: tile.recordingUntil != null,
      onClear: views.current.alarms.containsKey(index)
          ? null
          : () => takeOffTile(context, views: views, board: board, cell: index),
      onSavePicture: actions.savePicture == null
          ? null
          : () => _savePicture(context, tile),
      // An enlarged tile always shows the whole picture.
      onFit: views.enlarged == index ? null : () => views.setFill(index, !fill),
      filled: fill,
      onItems: () => views.placeItems(index),
      onEnlarge: _canEnlarge ? () => views.toggleEnlarged(index) : null,
      enlarged: views.enlarged == index,
      onMove: _canEnlarge
          ? () => moveTileTo(context, views: views, board: board, cell: index)
          : null,
      armed: views.current.armed.contains(index),
      onArm: () => views.arm(index, !views.current.armed.contains(index)),
      onSettings: user.isAdmin && actions.editCamera != null
          ? () => openCameraSettings(
              context,
              board: board,
              actions: actions,
              cameraId: tile.camera.id,
            )
          : null,
      onButtons: actions.buttons == null || !user.canAcknowledge
          ? null
          : () => showActionButtons(
              context,
              actions.buttons!,
              cameraId: tile.camera.id,
              cameraName: tile.name,
            ),
    );
  }

  Future<void> _editTour(BuildContext context, int cameraId) async {
    final now = views.current.tours[index];
    final got = await showDialog<CameraTour?>(
      context: context,
      builder: (_) => TourDialog(
        cameras: [for (final t in board.tiles) t.camera],
        // A new tour starts with App settings' seconds per camera.
        tour:
            now ??
            CameraTour(cameras: [cameraId], seconds: appPrefs.tourSeconds),
        editing: now != null,
      ),
    );
    if (got == null) return;
    views.setTour(index, got.cameras.length < 2 ? null : got);
  }
}

/// What a tile shows, in a few words, for messages about moving it: the
/// camera's name, the page, map or buttons, or "Camera tour". Null for a
/// tile with nothing on it.
String? tileName(Board board, CameraView view, int cell) {
  if (cell < 0 || cell >= view.cells.length) return null;
  String camera(int id) => board.tile(id)?.name ?? 'Camera $id';
  final alarm = view.alarms[cell];
  if (alarm != null) return camera(alarm.cameraId);
  final panel = view.panels[cell];
  if (panel != null) return panelTitle(panel);
  if (view.tours[cell] != null) return 'Camera tour';
  final id = view.cells[cell];
  if (id != null) return camera(id);
  return view.isBare(cell) ? null : 'Tile ${cell + 1}';
}

/// Swaps tiles [from] and [to] of the open view, or moves one to an
/// empty tile, then says what moved with Undo.
void swapTiles(
  BuildContext context, {
  required Views views,
  required Board board,
  required int from,
  required int to,
}) {
  final view = views.current;
  final moved = tileName(board, view, from);
  final other = tileName(board, view, to);
  final done = views.swap(from, to);
  if (done == null) return;
  final text = switch ((moved, other)) {
    (final a?, final b?) => 'Swapped $a and $b.',
    (final a?, null) => 'Moved $a to tile ${to + 1}.',
    (null, final b?) => 'Moved $b to tile ${from + 1}.',
    _ => 'Swapped tiles ${from + 1} and ${to + 1}.',
  };
  ScaffoldMessenger.maybeOf(context)
    ?..hideCurrentSnackBar()
    ..showSnackBar(
      SnackBar(
        content: Text(text),
        action: SnackBarAction(
          label: 'Undo',
          onPressed: () => views.undoSwap(done),
        ),
      ),
    );
}

/// Takes what tile [cell] of the open view shows off the view at once,
/// saying what went, with Undo: the tile's "Take off this view" button,
/// its menu and the Delete key. A tile showing an alarm offers neither
/// button nor menu item, and the Delete key says to acknowledge it.
void takeOffTile(
  BuildContext context, {
  required Views views,
  required Board board,
  required int cell,
}) {
  // An alarm stays on its tile until someone acknowledges it; taking off
  // the camera under it would change nothing on screen.
  if (views.current.alarms.containsKey(cell)) {
    ScaffoldMessenger.maybeOf(context)
      ?..hideCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text(
            'Tile ${cell + 1} shows an alarm. '
            'Acknowledge it to clear the tile.',
          ),
        ),
      );
    return;
  }
  final done = views.clear(cell);
  if (done == null) return;
  final name = switch (done) {
    TileClear(panel: final p?) => panelTitle(p),
    TileClear(tour: _?) => 'the camera tour',
    TileClear(camera: final id?) => board.tile(id)?.name ?? 'Camera $id',
    _ => 'tile ${cell + 1}',
  };
  ScaffoldMessenger.maybeOf(context)
    ?..hideCurrentSnackBar()
    ..showSnackBar(
      SnackBar(
        content: Text('Took $name off the view.'),
        action: SnackBarAction(
          label: 'Undo',
          onPressed: () => views.undoClear(done),
        ),
      ),
    );
}

/// Says what a layout change ([Views.setLayout]) took off the view when
/// the new layout has fewer tiles than the view showed, with Undo.
void sayLayoutChange(BuildContext context, Views views, LayoutChange? done) {
  if (done == null || done.dropped.isEmpty) return;
  final n = done.dropped.length;
  final what = done.droppedCameras == n
      ? (n == 1 ? 'camera' : 'cameras')
      : (n == 1 ? 'tile' : 'tiles');
  final text = n == 1
      ? "1 $what didn't fit and was taken off the view."
      : "$n $what didn't fit and were taken off the view.";
  ScaffoldMessenger.maybeOf(context)
    ?..hideCurrentSnackBar()
    ..showSnackBar(
      SnackBar(
        content: Text(text),
        action: SnackBarAction(
          label: 'Undo',
          onPressed: () => views.undoLayout(done),
        ),
      ),
    );
}

/// Asks which tile to move tile [cell] of the open view to, then swaps
/// the two: the keyboard and screen reader way to drag a tile.
Future<void> moveTileTo(
  BuildContext context, {
  required Views views,
  required Board board,
  required int cell,
}) async {
  final view = views.current;
  final layout = view.layout;
  final name = tileName(board, view, cell) ?? 'tile ${cell + 1}';
  final to = await showDialog<int>(
    context: context,
    builder: (context) => AlertDialog(
      title: Text('Move $name to'),
      content: SizedBox(
        width: 360,
        child: ListView(
          shrinkWrap: true,
          children: [
            for (var i = 0; i < view.cells.length; i++)
              if (i != cell)
                ListTile(
                  leading: Icon(
                    tileName(board, view, i) == null
                        ? Icons.crop_square
                        : Icons.swap_horiz,
                  ),
                  title: Text('Tile ${i + 1}'),
                  subtitle: Text(switch (tileName(board, view, i)) {
                    final other? => 'Swap with $other',
                    null => 'Empty: move here',
                  }),
                  onTap: () => Navigator.pop(context, i),
                ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
      ],
    ),
  );
  if (to == null || !context.mounted) return;
  // The view changed while the list was open: its tiles may be others.
  if (!identical(views.current, view) || !identical(view.layout, layout)) {
    return;
  }
  swapTiles(context, views: views, board: board, from: cell, to: to);
}

/// A tile of the open view being dragged onto another.
@immutable
class TileDrag {
  const TileDrag({
    required this.views,
    required this.view,
    required this.cell,
    required this.name,
  });

  final Views views;
  final CameraView view;
  final int cell;

  /// What the tile shows, on the copy that follows the pointer.
  final String name;
}

/// How long a finger rests on a tile before the tile can be dragged
/// onto another.
const tileHoldToDrag = Duration(milliseconds: 400);

/// Lets a tile be dragged onto another tile: as soon as the mouse moves
/// with its button down, or after a finger rests on it for
/// [tileHoldToDrag]. A drag never starts on a button, or on anything else
/// with a pointer of its own such as a zoomed-in picture, so those work
/// as before.
class _TileDragSource extends StatefulWidget {
  const _TileDragSource({
    required this.data,
    required this.icon,
    required this.enabled,
    required this.onStarted,
    required this.child,
    this.onHold,
    this.onDoubleTap,
    this.handle,
  });

  final TileDrag data;

  /// Stands for the tile on the copy that follows the pointer.
  final IconData icon;

  /// Whether the tile can be dragged now. The tile keeps its widgets
  /// either way, so its video plays on.
  final bool enabled;
  final VoidCallback onStarted;

  /// A finger rested on the tile and lifted without dragging: opens the
  /// tile's menu there, as a long press does on a tile that can't be
  /// dragged.
  final ValueChanged<Offset>? onHold;

  /// A double click or double tap where the tile is picked up.
  final VoidCallback? onDoubleTap;

  /// How far down from its top the tile is picked up, such as a panel's
  /// bar; null for anywhere on it.
  final double? handle;
  final Widget child;

  @override
  State<_TileDragSource> createState() => _TileDragSourceState();
}

class _TileDragSourceState extends State<_TileDragSource> {
  PointerDownEvent? _down;

  /// How far the pointer went from [_down] while dragging.
  double _travel = 0;

  /// Runs while a second press counts as a double click.
  Timer? _second;
  Offset? _firstAt;

  @override
  void dispose() {
    _second?.cancel();
    super.dispose();
  }

  /// Whether [event] presses the tile itself, not a control on it: a
  /// button, slider or other control a screen reader can use, or an area
  /// with a pointer of its own, such as a zoomed-in picture or the PTZ
  /// pointing area.
  bool _onTile(PointerDownEvent event) {
    final tile = context.findRenderObject();
    if (tile == null) return false;
    final result = HitTestResult();
    WidgetsBinding.instance.hitTestInView(result, event.position, event.viewId);
    for (final entry in result.path) {
      final target = entry.target;
      // The tile and what is around it come after what is on it.
      if (identical(target, tile)) return true;
      if (_isControl(target) && _inside(target as RenderObject, tile)) {
        return false;
      }
    }
    return true;
  }

  static bool _inside(RenderObject o, RenderObject tile) {
    for (RenderObject? p = o; p != null; p = p.parent) {
      if (identical(p, tile)) return true;
    }
    return false;
  }

  static bool _isControl(HitTestTarget target) {
    if (target is SemanticsAnnotationsMixin) {
      final p = target.properties;
      return p.button == true ||
          p.link == true ||
          p.slider == true ||
          p.textField == true ||
          p.toggled != null ||
          p.checked != null ||
          p.onTap != null ||
          p.onIncrease != null;
    }
    if (target is MouseTrackerAnnotation && target is RenderObject) {
      final cursor = (target as MouseTrackerAnnotation).cursor;
      return cursor != MouseCursor.defer && cursor != SystemMouseCursors.basic;
    }
    return false;
  }

  void _pressed(PointerDownEvent event) {
    _down = event;
    _travel = 0;
    final twice = widget.onDoubleTap;
    if (twice == null || event.buttons != kPrimaryButton || !_onTile(event)) {
      _second?.cancel();
      return;
    }
    final first = _firstAt;
    if ((_second?.isActive ?? false) &&
        first != null &&
        (event.position - first).distance <= kDoubleTapSlop) {
      _second!.cancel();
      twice();
      return;
    }
    _firstAt = event.position;
    _second?.cancel();
    _second = Timer(kDoubleTapTimeout, () {});
  }

  void _ended() {
    final down = _down;
    final hold = widget.onHold;
    if (down == null || hold == null || !mounted) return;
    if (down.kind == PointerDeviceKind.mouse) return;
    if (_travel < computeHitSlop(down.kind, null)) hold(down.position);
  }

  @override
  Widget build(BuildContext context) {
    final handle = widget.handle;
    final grip = Listener(
      behavior: HitTestBehavior.translucent,
      onPointerDown: _pressed,
      child: _TileDraggable(
        allowed: _onTile,
        data: widget.data,
        maxSimultaneousDrags: widget.enabled ? 1 : 0,
        hitTestBehavior: HitTestBehavior.translucent,
        // The copy sits below and right of the pointer, leaving the tile
        // under it in sight.
        dragAnchorStrategy: (_, _, _) => const Offset(-12, -12),
        feedback: _TileDragFeedback(icon: widget.icon, name: widget.data.name),
        childWhenDragging: const IgnorePointer(
          child: ColoredBox(color: VideoColors.shade),
        ),
        onDragStarted: widget.onStarted,
        onDragUpdate: (d) {
          final down = _down;
          if (down == null) return;
          final far = (d.globalPosition - down.position).distance;
          if (far > _travel) _travel = far;
        },
        onDraggableCanceled: (_, _) => _ended(),
        child: const SizedBox.expand(),
      ),
    );
    return Stack(
      fit: StackFit.expand,
      children: [
        widget.child,
        if (handle == null)
          Positioned.fill(child: grip)
        else
          Positioned(left: 0, top: 0, right: 0, height: handle, child: grip),
      ],
    );
  }
}

/// A [Draggable] that starts as [_TileDragRecognizer] decides.
class _TileDraggable extends Draggable<TileDrag> {
  const _TileDraggable({
    required this.allowed,
    required super.data,
    required super.feedback,
    required super.child,
    super.childWhenDragging,
    super.dragAnchorStrategy,
    super.maxSimultaneousDrags,
    super.hitTestBehavior,
    super.onDragStarted,
    super.onDragUpdate,
    super.onDraggableCanceled,
  });

  final bool Function(PointerDownEvent event) allowed;

  @override
  MultiDragGestureRecognizer createRecognizer(
    GestureMultiDragStartCallback onStart,
  ) => _TileDragRecognizer(allowed: allowed)..onStart = onStart;
}

/// Starts a tile drag once a mouse moves the smallest step with its
/// button down, before a zoomable picture takes the gesture, or once a
/// finger has rested for [tileHoldToDrag], so a quick swipe still pans and
/// zooms.
class _TileDragRecognizer extends MultiDragGestureRecognizer {
  _TileDragRecognizer({required this.allowed}) : super(debugOwner: null);

  final bool Function(PointerDownEvent event) allowed;

  @override
  bool isPointerAllowed(PointerDownEvent event) =>
      super.isPointerAllowed(event) && allowed(event);

  @override
  MultiDragPointerState createNewPointerState(PointerDownEvent event) =>
      switch (event.kind) {
        PointerDeviceKind.mouse || PointerDeviceKind.trackpad =>
          _QuickPointerState(event.position, event.kind, gestureSettings),
        _ => _HeldPointerState(event.position, event.kind, gestureSettings),
      };

  @override
  String get debugDescription => 'tile drag';
}

class _QuickPointerState extends MultiDragPointerState {
  _QuickPointerState(super.initialPosition, super.kind, super.gestureSettings);

  /// Under the 2 pixels after which a picture starts to pan.
  static const _slop = 1.5;

  @override
  void checkForResolutionAfterMove() {
    if (pendingDelta!.distance > _slop) resolve(GestureDisposition.accepted);
  }

  @override
  void accepted(GestureMultiDragStartCallback starter) =>
      starter(initialPosition);
}

class _HeldPointerState extends MultiDragPointerState {
  _HeldPointerState(super.initialPosition, super.kind, super.gestureSettings) {
    _timer = Timer(tileHoldToDrag, _held);
  }

  Timer? _timer;
  GestureMultiDragStartCallback? _starter;

  void _held() {
    _timer = null;
    final starter = _starter;
    if (starter != null) {
      _starter = null;
      starter(initialPosition);
    } else {
      resolve(GestureDisposition.accepted);
    }
  }

  @override
  void accepted(GestureMultiDragStartCallback starter) {
    if (_timer == null) {
      starter(initialPosition);
    } else {
      _starter = starter;
    }
  }

  @override
  void checkForResolutionAfterMove() {
    if (_timer == null) return;
    if (pendingDelta!.distance > computeHitSlop(kind, gestureSettings)) {
      resolve(GestureDisposition.rejected);
      _timer?.cancel();
      _timer = null;
    }
  }

  @override
  void dispose() {
    _timer?.cancel();
    _timer = null;
    super.dispose();
  }
}

/// The small copy of a tile that follows the pointer while it is dragged.
class _TileDragFeedback extends StatelessWidget {
  const _TileDragFeedback({required this.icon, required this.name});

  final IconData icon;
  final String name;

  @override
  Widget build(BuildContext context) => Material(
    elevation: 8,
    color: VideoColors.backdrop,
    borderRadius: BorderRadius.circular(6),
    clipBehavior: Clip.antiAlias,
    child: SizedBox(
      width: 160,
      height: 90,
      child: Stack(
        fit: StackFit.expand,
        children: [
          Center(
            child: Icon(
              icon,
              size: 32,
              color: VideoColors.text.withValues(alpha: 0.6),
            ),
          ),
          Positioned(
            left: 0,
            right: 0,
            bottom: 0,
            child: ColoredBox(
              color: VideoColors.scrim,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
                child: Text(
                  name,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: Theme.of(context).textTheme.labelLarge
                      ?.copyWith(color: VideoColors.text),
                ),
              ),
            ),
          ),
        ],
      ),
    ),
  );
}

/// Over a tile while another is dragged onto it: what dropping it there
/// does, such as "Swap with Gate" or "Move here".
class _DropHint extends StatelessWidget {
  const _DropHint({required this.swap, required this.text});

  final bool swap;
  final String text;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return IgnorePointer(
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: scheme.primary.withValues(alpha: 0.2),
          border: Border.all(color: scheme.primary, width: 3),
          borderRadius: BorderRadius.circular(4),
        ),
        child: Padding(
          padding: const EdgeInsets.all(8),
          child: Center(
            child: FittedBox(
              fit: BoxFit.scaleDown,
              child: Material(
                color: scheme.primary,
                shape: const StadiumBorder(),
                child: Padding(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 12,
                    vertical: 6,
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        swap ? Icons.swap_horiz : Icons.input,
                        size: 18,
                        color: scheme.onPrimary,
                      ),
                      const SizedBox(width: 6),
                      Text(
                        text,
                        style: Theme.of(context).textTheme.labelLarge
                            ?.copyWith(color: scheme.onPrimary),
                      ),
                    ],
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Enlarges a tile over the whole grid, or puts it back. [onVideo] draws
/// it for the picture's hover bar, otherwise for a panel's bar.
class _EnlargeButton extends StatelessWidget {
  const _EnlargeButton({
    required this.enlarged,
    required this.onPressed,
    this.onVideo = true,
  });

  final bool enlarged;
  final VoidCallback onPressed;
  final bool onVideo;

  @override
  Widget build(BuildContext context) {
    final tip = enlarged ? 'Restore (Esc)' : 'Enlarge (Z)';
    final icon = Icon(enlarged ? Icons.close_fullscreen : Icons.open_in_full);
    if (!onVideo) {
      return IconButton(
        tooltip: tip,
        iconSize: 18,
        onPressed: onPressed,
        icon: icon,
      );
    }
    return _OnVideoButton(tooltip: tip, icon: icon.icon!, onPressed: onPressed);
  }
}

/// A round button on a tile's video, sized for the text size in use.
class _OnVideoButton extends StatelessWidget {
  const _OnVideoButton({
    required this.tooltip,
    required this.icon,
    required this.onPressed,
  });

  final String tooltip;
  final IconData icon;
  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    final side = onVideoButtonSize(context, compact: true);
    return IconButton(
      tooltip: tooltip,
      style: onVideoButtonStyle,
      padding: EdgeInsets.zero,
      constraints: BoxConstraints.tightFor(width: side, height: side),
      iconSize: 20,
      color: VideoColors.text,
      onPressed: onPressed,
      icon: Icon(icon),
    );
  }
}

/// Steps a tile through a tour's cameras, skipping removed ones; the
/// badge shows where it is and pauses or resumes.
class _TourStepper extends StatefulWidget {
  const _TourStepper({
    super.key,
    required this.tour,
    required this.board,
    required this.builder,
  });

  final CameraTour tour;
  final Board board;
  final Widget Function(BuildContext context, int? cameraId, Widget badge)
  builder;

  @override
  State<_TourStepper> createState() => _TourStepperState();
}

class _TourStepperState extends State<_TourStepper> {
  int _at = 0;
  bool _paused = false;
  Timer? _timer;

  @override
  void initState() {
    super.initState();
    _start();
  }

  void _start() {
    _timer?.cancel();
    _timer = Timer.periodic(
      Duration(seconds: widget.tour.seconds),
      (_) => _step(1),
    );
  }

  void _step(int by) {
    final cams = widget.tour.cameras;
    setState(() => _at = (_at + by) % cams.length);
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final cams = widget.tour.cameras;
    // Skip cameras that are gone.
    var i = _at;
    for (
      var n = 0;
      n < cams.length && widget.board.tile(cams[i]) == null;
      n++
    ) {
      i = (i + 1) % cams.length;
    }
    final badge = Material(
      color: Colors.black.withValues(alpha: 0.6),
      shape: const StadiumBorder(),
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          const SizedBox(width: 10),
          const Icon(Icons.autorenew, size: 14, color: VideoColors.on),
          const SizedBox(width: 6),
          Text(
            'Tour ${i + 1}/${cams.length}',
            style: const TextStyle(color: Colors.white, fontSize: 12),
          ),
          IconButton(
            tooltip: 'Previous camera',
            visualDensity: compactDensity(context),
            iconSize: 16,
            color: Colors.white,
            onPressed: () {
              _step(cams.length - 1);
              if (!_paused) _start();
            },
            icon: const Icon(Icons.chevron_left),
          ),
          IconButton(
            tooltip: _paused ? 'Carry on touring' : 'Hold this camera',
            visualDensity: compactDensity(context),
            iconSize: 16,
            color: Colors.white,
            onPressed: () => setState(() {
              _paused = !_paused;
              if (_paused) {
                _timer?.cancel();
              } else {
                _start();
              }
            }),
            icon: Icon(_paused ? Icons.play_arrow : Icons.pause),
          ),
          IconButton(
            tooltip: 'Next camera',
            visualDensity: compactDensity(context),
            iconSize: 16,
            color: Colors.white,
            onPressed: () {
              _step(1);
              if (!_paused) _start();
            },
            icon: const Icon(Icons.chevron_right),
          ),
        ],
      ),
    );
    return widget.builder(context, cams[i], badge);
  }
}

/// Picks the cameras a tile steps through and how long each shows; pops
/// the tour, or one with fewer than two cameras to stop it.
class TourDialog extends StatefulWidget {
  const TourDialog({
    super.key,
    required this.cameras,
    required this.tour,
    this.editing = false,
  });

  final List<Camera> cameras;
  final CameraTour tour;
  final bool editing;

  @override
  State<TourDialog> createState() => _TourDialogState();
}

class _TourDialogState extends State<TourDialog> {
  late final List<int> _picked = [...widget.tour.cameras];

  /// The tour's time, which may be one App settings chose (3 to 600)
  /// rather than one of [CameraTour.choices].
  late int _seconds = widget.tour.seconds.clamp(
    AppPrefs.leastTourSeconds,
    AppPrefs.mostTourSeconds,
  );

  @override
  Widget build(BuildContext context) {
    final byId = {for (final c in widget.cameras) c.id: c};
    final rest = [
      for (final c in widget.cameras)
        if (!_picked.contains(c.id)) c,
    ];
    return AlertDialog(
      title: const Text('Camera tour'),
      content: SizedBox(
        width: 420,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const Text('The tile shows these cameras in turn.'),
            const SizedBox(height: 12),
            DropdownButtonFormField<int>(
              initialValue: _seconds,
              decoration: const InputDecoration(labelText: 'Show each for'),
              items: [
                for (final s in ({
                  ...CameraTour.choices,
                  _seconds,
                }.toList()..sort()))
                  DropdownMenuItem(value: s, child: Text('$s seconds')),
              ],
              onChanged: (v) => setState(() => _seconds = v!),
            ),
            const SizedBox(height: 12),
            Flexible(
              child: ListView(
                shrinkWrap: true,
                children: [
                  for (final (i, id) in _picked.indexed)
                    ListTile(
                      dense: true,
                      leading: CircleAvatar(
                        radius: 12,
                        child: Text(
                          '${i + 1}',
                          style: const TextStyle(fontSize: 12),
                        ),
                      ),
                      title: Text(byId[id]?.name ?? 'Camera $id'),
                      trailing: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          IconButton(
                            tooltip: 'Earlier',
                            onPressed: i == 0
                                ? null
                                : () => setState(() {
                                    _picked.insert(i - 1, _picked.removeAt(i));
                                  }),
                            icon: const Icon(Icons.arrow_upward),
                          ),
                          IconButton(
                            tooltip: 'Take out',
                            onPressed: () =>
                                setState(() => _picked.removeAt(i)),
                            icon: const Icon(Icons.close),
                          ),
                        ],
                      ),
                    ),
                  if (rest.isNotEmpty)
                    Align(
                      alignment: Alignment.centerLeft,
                      child: PopupMenuButton<int>(
                        tooltip: 'Add a camera',
                        onSelected: (id) => setState(() => _picked.add(id)),
                        itemBuilder: (_) => [
                          for (final c in rest)
                            PopupMenuItem(value: c.id, child: Text(c.name)),
                        ],
                        child: const Padding(
                          padding: EdgeInsets.symmetric(vertical: 12),
                          child: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              Icon(Icons.add),
                              SizedBox(width: 8),
                              Text('Add a camera'),
                            ],
                          ),
                        ),
                      ),
                    ),
                ],
              ),
            ),
          ],
        ),
      ),
      actions: [
        if (widget.editing)
          TextButton(
            onPressed: () =>
                Navigator.pop(context, const CameraTour(cameras: [])),
            child: const Text('Stop tour'),
          ),
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _picked.length < 2
              ? null
              : () => Navigator.pop(
                  context,
                  CameraTour(cameras: [..._picked], seconds: _seconds),
                ),
          child: const Text('Start tour'),
        ),
      ],
    );
  }
}

class _EmptyCell extends StatelessWidget {
  const _EmptyCell({
    required this.selected,
    this.missing = false,
    this.missingText,
    this.armed = false,
    this.onArm,
    this.onPanel,
    this.onItems,
    this.panelKinds = const [],
  });

  /// Shows a web page, map or buttons here instead of a camera.
  final void Function(PanelKind kind)? onPanel;

  /// Places action buttons and input icons on the tile.
  final VoidCallback? onItems;
  final List<PanelKind> panelKinds;

  final bool selected;

  /// True when the tile holds a camera the app can't find now, such as
  /// one on a server that is not answering.
  final bool missing;

  /// Why the camera is missing, when the app knows.
  final String? missingText;

  /// True when alarms come up on this tile; [onArm] switches it.
  final bool armed;
  final VoidCallback? onArm;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: scheme.surfaceContainer,
        border: Border.all(
          color: selected ? scheme.primary : scheme.outlineVariant,
          width: selected ? 3 : 1,
        ),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Stack(
        children: [
          Center(
            // A small tile of a layout with many tiles may not hold all
            // the words at large text sizes: they are cut off at its edge.
            child: SingleChildScrollView(
              physics: const NeverScrollableScrollPhysics(),
              padding: const EdgeInsets.all(8),
              child: Column(
                mainAxisSize: MainAxisSize.min,
                children: [
                  if (armed)
                    const Padding(
                      padding: EdgeInsets.only(bottom: 6),
                      child: ArmedBadge(),
                    ),
                  Text(
                    missing
                        ? missingText ?? 'Camera not available'
                        : armed
                        ? 'Alarms come up here'
                        : selected
                        ? 'Pick a camera from the list, or drag one here'
                        : 'Empty tile',
                    textAlign: TextAlign.center,
                    style: TextStyle(color: scheme.onSurfaceVariant),
                  ),
                ],
              ),
            ),
          ),
          Positioned(
            top: 2,
            right: 2,
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                if (onPanel != null && panelKinds.isNotEmpty)
                  PopupMenuButton<Object>(
                    tooltip: 'Show a web page, map or buttons here',
                    iconSize: 18,
                    iconColor: scheme.onSurfaceVariant,
                    icon: const Icon(Icons.add_box_outlined),
                    onSelected: (v) =>
                        v is PanelKind ? onPanel!(v) : onItems?.call(),
                    itemBuilder: (_) => [
                      for (final k in panelKinds)
                        PopupMenuItem(
                          value: k,
                          child: ListTile(
                            dense: true,
                            leading: Icon(k.icon),
                            title: Text(switch (k) {
                              PanelKind.web => 'Show a web page…',
                              PanelKind.map => 'Show a map…',
                              PanelKind.buttons => 'Show action buttons…',
                            }),
                          ),
                        ),
                      if (onItems != null)
                        const PopupMenuItem(
                          value: 'items',
                          child: ListTile(
                            dense: true,
                            leading: Icon(Icons.sensors),
                            title: Text('Buttons and input icons…'),
                          ),
                        ),
                    ],
                  ),
                if (onArm != null)
                  IconButton(
                    tooltip: armed
                        ? 'Disarm: alarms no longer come here'
                        : 'Arm for alarms',
                    iconSize: 18,
                    visualDensity: compactDensity(context),
                    color: armed ? scheme.primary : scheme.onSurfaceVariant,
                    onPressed: onArm,
                    icon: Icon(
                      armed
                          ? Icons.notifications_active
                          : Icons.notification_add_outlined,
                    ),
                  ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

/// What a live tile's menu offers. The same list opens from the tile's
/// menu button and from a right click (or a long press) on the tile.
class TileMenuActions {
  const TileMenuActions({
    required this.cameraId,
    required this.name,
    required this.onOpen,
    this.onClear,
    required this.onTour,
    this.touring = false,
    this.audio = false,
    this.boxes = false,
    this.onRecordings,
    this.onReplay,
    this.onButtons,
    this.onRecord,
    this.recordingNow = false,
    this.onSettings,
    this.armed = false,
    this.onArm,
    this.onItems,
    this.onEnlarge,
    this.enlarged = false,
    this.onMove,
    this.onSavePicture,
    this.onFit,
    this.filled = false,
  });

  /// Saves the picture on screen; null hides it.
  final VoidCallback? onSavePicture;

  /// Switches the tile between filling it and showing the whole picture
  /// ([filled] says which it does now); null hides it.
  final VoidCallback? onFit;
  final bool filled;

  /// Places action buttons and input icons on the tile; null hides it.
  final VoidCallback? onItems;

  /// Enlarges the tile over the whole grid, or puts it back when
  /// [enlarged]; null hides it.
  final VoidCallback? onEnlarge;
  final bool enlarged;

  /// Asks which tile to move this one to; null hides it.
  final VoidCallback? onMove;

  /// True when the tile is armed for alarms; [onArm] switches it, and
  /// null hides the item.
  final bool armed;
  final VoidCallback? onArm;
  final int cameraId;
  final String name;

  /// The camera sends sound: offer listening.
  final bool audio;

  /// The server draws analytics outlines: offer showing them.
  final bool boxes;

  /// Opens the camera's settings page (admins); null hides it.
  final VoidCallback? onSettings;

  /// Starts or stops recording on demand; null hides it.
  final VoidCallback? onRecord;
  final bool recordingNow;

  /// Shows the action buttons for this camera.
  final VoidCallback? onButtons;
  final VoidCallback onOpen;

  /// Takes the tile's camera off the view; null on a tile showing an
  /// alarm, which stays until someone acknowledges it.
  final VoidCallback? onClear;
  final VoidCallback onTour;
  final bool touring;
  final VoidCallback? onRecordings;

  /// Plays the last 30 seconds.
  final VoidCallback? onReplay;

  void handle(String? v) => switch (v) {
    'open' => onOpen(),
    'enlarge' => onEnlarge?.call(),
    'move' => onMove?.call(),
    'recordings' => onRecordings?.call(),
    'replay' => onReplay?.call(),
    'tour' => onTour(),
    'buttons' => onButtons?.call(),
    'record' => onRecord?.call(),
    'arm' => onArm?.call(),
    'items' => onItems?.call(),
    'listen' => LiveAudio.instance.toggle(cameraId),
    'boxes' => OverlayPrefs.instance.toggleBoxes(cameraId),
    'picture' => onSavePicture?.call(),
    'fit' => onFit?.call(),
    'clear' => onClear?.call(),
    'settings' => onSettings?.call(),
    _ => null,
  };

  List<PopupMenuEntry<String>> items() => [
    const PopupMenuItem(value: 'open', child: Text('Open camera page')),
    if (onEnlarge != null)
      PopupMenuItem(
        value: 'enlarge',
        child: Text(enlarged ? 'Restore' : 'Enlarge'),
      ),
    if (onMove != null)
      const PopupMenuItem(value: 'move', child: Text('Move to tile…')),
    if (onRecord != null)
      PopupMenuItem(
        value: 'record',
        child: Text(recordingNow ? 'Stop recording' : 'Record now…'),
      ),
    if (onArm != null)
      PopupMenuItem(
        value: 'arm',
        child: Text(armed ? 'Disarm for alarms' : 'Arm for alarms'),
      ),
    if (onItems != null)
      const PopupMenuItem(
        value: 'items',
        child: Text('Buttons and input icons…'),
      ),
    if (onReplay != null)
      const PopupMenuItem(
        value: 'replay',
        child: Text('Replay last 30 seconds'),
      ),
    if (onRecordings != null)
      const PopupMenuItem(value: 'recordings', child: Text('Recordings')),
    if (onSavePicture != null)
      const PopupMenuItem(value: 'picture', child: Text('Save picture')),
    if (onButtons != null)
      const PopupMenuItem(value: 'buttons', child: Text('Trigger action…')),
    if (audio)
      PopupMenuItem(
        value: 'listen',
        child: Text(
          LiveAudio.instance.listening(cameraId) ? 'Mute sound' : 'Listen',
        ),
      ),
    if (boxes)
      PopupMenuItem(
        value: 'boxes',
        child: Text(
          OverlayPrefs.instance.showsBoxes(cameraId)
              ? 'Hide analytics outlines'
              : 'Show analytics outlines',
        ),
      ),
    if (onFit != null)
      PopupMenuItem(
        value: 'fit',
        child: Text(filled ? 'Show the whole picture' : 'Fill this tile'),
      ),
    PopupMenuItem(
      value: 'tour',
      child: Text(touring ? 'Change camera tour' : 'Camera tour'),
    ),
    if (onSettings != null)
      const PopupMenuItem(value: 'settings', child: Text('Camera settings')),
    if (onClear != null)
      const PopupMenuItem(value: 'clear', child: Text('Take off this view')),
  ];

  /// Opens the menu where the pointer is.
  Future<void> showAt(BuildContext context, Offset at) async {
    final overlay = Overlay.of(context).context.findRenderObject() as RenderBox;
    final local = overlay.globalToLocal(at);
    final v = await showMenu<String>(
      context: context,
      position: RelativeRect.fromLTRB(
        local.dx,
        local.dy,
        overlay.size.width - local.dx,
        overlay.size.height - local.dy,
      ),
      items: items(),
    );
    handle(v);
  }
}

class _TileMenu extends StatelessWidget {
  const _TileMenu(this.actions);

  final TileMenuActions actions;

  @override
  Widget build(BuildContext context) => PopupMenuButton<String>(
    tooltip: 'Tile options for ${actions.name}',
    iconColor: Colors.white,
    onSelected: actions.handle,
    itemBuilder: (_) => actions.items(),
  );
}

/// Adaptive Stream: plays the small stream while the tile is small enough
/// for it to look sharp, and the best live stream when it is larger. A view
/// with one tile, and an [enlarged] tile, always play the best stream.
/// [whole] shows the whole picture with black bars rather than fill the
/// tile and cut off the edges of the scene; an enlarged tile always does,
/// as the camera page does. While the tile glides to a new place (see
/// [TileMotion]) it keeps the stream it plays, and picks again once the
/// tile is in place.
class _AdaptiveVideo extends StatefulWidget {
  const _AdaptiveVideo({
    required this.board,
    required this.cameraId,
    required this.actions,
    this.single = false,
    this.enlarged = false,
    this.whole = true,
  });

  final Board board;
  final int cameraId;
  final VmsActions actions;
  final bool single;
  final bool enlarged;
  final bool whole;

  @override
  State<_AdaptiveVideo> createState() => _AdaptiveVideoState();
}

class _AdaptiveVideoState extends State<_AdaptiveVideo> {
  /// The stream played before the tile started gliding.
  StreamPath? _playing;

  @override
  void dispose() {
    liveBudget.drop(this);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final moving = TileMotion.of(context);
    return ListenableBuilder(
      // App settings > Video > "Most live video at once" shares out what
      // the tiles may play (see [LiveBudget]).
      listenable: liveBudget,
      builder: (context, _) => LayoutBuilder(
        builder: (context, box) {
          final board = widget.board, cameraId = widget.cameraId;
          // A picture the app turns sideways shows the stream's width down
          // the tile.
          final across = board.turnOf(cameraId) % 180 == 90
              ? box.maxHeight
              : box.maxWidth;
          final px = across * MediaQuery.devicePixelRatioOf(context);
          final anyCodec = LiveEngineChoice.instance.startWithPlayer(
            board.media.rtspsPort,
          );
          final best = widget.single || widget.enlarged;
          final wanted = best
              ? board.media.liveFull(cameraId, anyCodec: anyCodec)
              : board.media.liveFor(cameraId, px, anyCodec: anyCodec);
          // The small stream it falls back to over the limit, when it has
          // one this engine plays.
          final lo = board.media.tileStream(cameraId);
          final small = lo != null && (anyCodec || lo.playsLive) ? lo : wanted;
          if (wanted == null) {
            liveBudget.drop(this);
          } else {
            liveBudget.claim(
              this,
              best: streamMbit(wanted),
              small: streamMbit(small ?? wanted),
              first: best,
            );
          }
          final limited =
              wanted != null &&
              small != null &&
              small.path != wanted.path &&
              !liveBudget.allows(this);
          final held = _playing;
          final StreamPath? stream;
          if (moving && !best && held != null && held.cameraId == cameraId) {
            stream = held;
          } else {
            stream = limited ? small : wanted;
          }
          _playing = stream;
          if (stream == null) return const SizedBox.shrink();
          final video = _StreamHandOver(
            stream: stream,
            play: (s) => widget.actions.video!(
              context,
              s,
              widget.enlarged || widget.whole,
            ),
          );
          if (!limited) return video;
          return Stack(
            fit: StackFit.expand,
            children: [
              video,
              Positioned(
                right: 8,
                bottom: 40,
                child: SmallStreamMark(wide: box.maxWidth >= 240),
              ),
            ],
          );
        },
      ),
    );
  }
}

/// Marks a tile that plays its small stream because of the limit on live
/// video (App settings > Video): the speed icon, with "Small stream" when
/// the tile has room. Screen readers and the tooltip say why.
class SmallStreamMark extends StatelessWidget {
  const SmallStreamMark({super.key, this.wide = true});

  /// Whether the words show beside the icon.
  final bool wide;

  static const why = 'Small stream: bandwidth limit';

  @override
  Widget build(BuildContext context) => Tooltip(
    message: why,
    excludeFromSemantics: true,
    child: Semantics(
      label: why,
      child: ExcludeSemantics(
        child: DecoratedBox(
          decoration: BoxDecoration(
            color: VideoColors.scrim,
            borderRadius: BorderRadius.circular(Corners.small),
          ),
          child: Padding(
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 2),
            child: Row(
              mainAxisSize: MainAxisSize.min,
              children: [
                const Icon(Icons.speed, size: 16, color: Colors.white),
                if (wide) ...[
                  const SizedBox(width: 4),
                  Text(
                    'Small stream',
                    style: Theme.of(context).textTheme.labelSmall
                        ?.copyWith(color: Colors.white),
                  ),
                ],
              ],
            ),
          ),
        ),
      ),
    ),
  );
}

/// How long a camera's old stream plays on over the new one while the new
/// one connects, as when a tile is enlarged.
const streamHandOver = Duration(seconds: 3);

/// Plays [stream]. When it changes to another stream of the same camera,
/// the old one plays on over the new one for [streamHandOver], so the
/// picture doesn't go black while the new one connects.
class _StreamHandOver extends StatefulWidget {
  const _StreamHandOver({required this.stream, required this.play});

  final StreamPath stream;
  final Widget Function(StreamPath stream) play;

  @override
  State<_StreamHandOver> createState() => _StreamHandOverState();
}

class _StreamHandOverState extends State<_StreamHandOver> {
  StreamPath? _old;
  Timer? _timer;

  @override
  void didUpdateWidget(_StreamHandOver old) {
    super.didUpdateWidget(old);
    final was = old.stream;
    if (was.path == widget.stream.path) return;
    _timer?.cancel();
    if (was.cameraId != widget.stream.cameraId) {
      _old = null;
      return;
    }
    _old = was;
    _timer = Timer(streamHandOver, () {
      if (mounted) setState(() => _old = null);
    });
  }

  @override
  void dispose() {
    _timer?.cancel();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final now = widget.stream;
    final old = _old;
    // Keyed by stream, so each keeps playing as the other comes and goes.
    return Stack(
      fit: StackFit.expand,
      children: [
        KeyedSubtree(key: ValueKey(now.path), child: widget.play(now)),
        if (old != null && old.path != now.path)
          KeyedSubtree(key: ValueKey(old.path), child: widget.play(old)),
      ],
    );
  }
}

/// The keys a wall of tiles takes on its own, away from the Live page: Z
/// enlarges the selected tile or puts it back, Esc puts an enlarged tile
/// back (else runs [onEscape]), Delete takes the selected tile off the
/// view, and Ctrl+Shift (⌘+Shift on a Mac) with an arrow swaps the
/// selected tile with the next one that way. For the
/// full-screen wall and the extra windows for other monitors.
Map<ShortcutActivator, VoidCallback> wallKeys(
  BuildContext context, {
  required Views views,
  required Board board,
  VoidCallback? onEscape,
}) {
  void swap(TraversalDirection way) {
    final from = views.selectedCell;
    final to = nextTile(views.current.layout.tiles, from, way);
    if (to == from) return;
    swapTiles(context, views: views, board: board, from: from, to: to);
  }

  return {
    const SingleActivator(LogicalKeyboardKey.escape): () {
      if (views.enlarged != null) {
        views.enlarge(null);
      } else {
        onEscape?.call();
      }
    },
    const SingleActivator(LogicalKeyboardKey.keyZ): () {
      if (views.current.cells.length > 1) {
        views.toggleEnlarged(views.selectedCell);
      }
    },
    for (final key in const [
      LogicalKeyboardKey.delete,
      LogicalKeyboardKey.backspace,
    ])
      SingleActivator(key): () => takeOffTile(
        context,
        views: views,
        board: board,
        cell: views.selectedCell,
      ),
    for (final (key, way) in const [
      (LogicalKeyboardKey.arrowLeft, TraversalDirection.left),
      (LogicalKeyboardKey.arrowRight, TraversalDirection.right),
      (LogicalKeyboardKey.arrowUp, TraversalDirection.up),
      (LogicalKeyboardKey.arrowDown, TraversalDirection.down),
    ]) ...{
      SingleActivator(key, control: true, shift: true): () => swap(way),
      SingleActivator(key, meta: true, shift: true): () => swap(way),
    },
  };
}

/// The view's tiles alone, filling the window, for a video wall, with the
/// keys of [wallKeys]: Esc puts an enlarged tile back first, then leaves.
class _FullScreenWall extends StatelessWidget {
  const _FullScreenWall({
    required this.views,
    required this.board,
    required this.child,
  });

  final Views views;
  final Board board;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    void close() => Navigator.of(context).maybePop();
    return CallbackShortcuts(
      bindings: {
        ...wallKeys(context, views: views, board: board, onEscape: close),
        const SingleActivator(LogicalKeyboardKey.f11): close,
      },
      child: Focus(
        autofocus: true,
        child: Scaffold(
          backgroundColor: Colors.black,
          body: Stack(
            fit: StackFit.expand,
            children: [
              child,
              Positioned(
                top: 8,
                right: 8,
                child: _HoverReveal(
                  child: Material(
                    color: Colors.black54,
                    shape: const StadiumBorder(),
                    child: TextButton.icon(
                      style: TextButton.styleFrom(
                        foregroundColor: Colors.white,
                      ),
                      onPressed: close,
                      icon: const Icon(Icons.fullscreen_exit),
                      label: const Text('Exit full screen (Esc)'),
                    ),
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

/// Faint until the pointer comes near or the keyboard reaches it, so it
/// doesn't cover the wall.
class _HoverReveal extends StatefulWidget {
  const _HoverReveal({required this.child});

  final Widget child;

  @override
  State<_HoverReveal> createState() => _HoverRevealState();
}

class _HoverRevealState extends State<_HoverReveal> {
  bool _near = false;
  bool _focused = false;

  @override
  Widget build(BuildContext context) => MouseRegion(
    onEnter: (_) => setState(() => _near = true),
    onExit: (_) => setState(() => _near = false),
    child: Focus(
      canRequestFocus: false,
      skipTraversal: true,
      onFocusChange: (f) => setState(() => _focused = f),
      child: AnimatedOpacity(
        opacity: _near || _focused ? 1 : 0.25,
        duration: const Duration(milliseconds: 150),
        child: widget.child,
      ),
    ),
  );
}
