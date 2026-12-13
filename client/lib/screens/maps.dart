import 'dart:math' as math;
import 'dart:typed_data';

import '../ui/file_dialogs.dart';

import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../state/board.dart';
import '../ui/map_symbols.dart';
import '../ui/pdf_plan.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import 'cameras.dart';

/// Site plans with cameras on them, coloured by state. Admins upload the
/// plan, place cameras and draw lines, areas and labels.
class MapsPage extends StatefulWidget {
  const MapsPage({
    super.key,
    required this.board,
    required this.user,
    required this.source,
    this.actions = const VmsActions(),
    this.pickImage = pickPlanImage,
    this.pdfToImage = pdfToPng,
    this.mapId,
    this.embedded = false,
  });

  /// The map to open first; null opens the first map.
  final int? mapId;

  /// True inside a live tile: just the map, with no list of maps and no
  /// editing.
  final bool embedded;

  final Board board;
  final User user;
  final MapSource source;
  final VmsActions actions;

  /// Asks the user for a plan file (PNG, JPEG, PDF or DXF); null if they
  /// cancel.
  final Future<Uint8List?> Function() pickImage;

  /// Draws a PDF's first page as a PNG.
  final Future<Uint8List> Function(Uint8List pdf) pdfToImage;

  @override
  State<MapsPage> createState() => _MapsPageState();
}

/// Opens a file dialog for a floor plan: a picture, PDF or CAD drawing.
Future<Uint8List?> pickPlanImage() async {
  final file = await openFile(
    acceptedTypeGroups: const [
      XTypeGroup(
        label: 'Plans',
        extensions: ['png', 'jpg', 'jpeg', 'pdf', 'dxf'],
        uniformTypeIdentifiers: [
          'public.png',
          'public.jpeg',
          'com.adobe.pdf',
          'public.data',
        ],
      ),
    ],
  );
  return file?.readAsBytes();
}

enum MapTool { move, line, arrow, rect, circle, text }

/// Colours offered for drawings, with names for screen readers.
const drawingColors = {
  '#1F5FAD': 'Blue',
  '#C62828': 'Red',
  '#2E7D32': 'Green',
  '#EF6C00': 'Orange',
  '#37474F': 'Grey',
};

class _MapsPageState extends State<MapsPage> {
  List<SiteMap> _list = const [];
  SiteMap? _map;
  Uint8List? _image;
  bool _loading = true;
  String? _error;
  int _seenVersion = 0;

  // Editing (admins): a copy that becomes the map when saved.
  SiteMap? _draft;
  MapTool _tool = MapTool.move;
  String _color = drawingColors.keys.first;
  int? _selCamera;
  int? _selShape;
  int? _selDevice;

  // Points and doors that icons can show, with their latest states.
  List<Point> _points = const [];
  List<Door> _doors = const [];
  bool _saving = false;

  // A line or rectangle being drawn, in fractions.
  (double, double)? _dragFrom, _dragTo;

  /// Counts map loads, so a slow answer for a map no longer picked is
  /// dropped instead of replacing the one now picked.
  int _openRun = 0;

  /// The map last asked for, which a reload keeps to.
  int? _wanted;

  @override
  void initState() {
    super.initState();
    _seenVersion = widget.board.mapsVersion;
    widget.board.addListener(_onBoard);
    _loadList();
  }

  @override
  void dispose() {
    widget.board.removeListener(_onBoard);
    super.dispose();
  }

  void _onBoard() {
    if (widget.board.mapsVersion == _seenVersion) return;
    _seenVersion = widget.board.mapsVersion;
    // Someone changed a map: reload, unless we are part-way through editing.
    if (_draft == null) _loadList();
  }

  Future<void> _loadList({int? keep}) async {
    try {
      final list = await widget.source.maps();
      if (!mounted) return;
      setState(() {
        _list = list;
        _error = null;
      });
      final id = keep ?? _wanted ?? _map?.id ?? widget.mapId;
      final pick =
          list.where((m) => m.id == id).firstOrNull ?? list.firstOrNull;
      if (pick == null) {
        setState(() {
          _map = null;
          _image = null;
          _loading = false;
        });
      } else {
        await _open(pick.id);
      }
    } catch (e) {
      if (mounted) {
        setState(() {
          _error = errorText(e);
          _loading = false;
        });
      }
    }
  }

  Future<void> _open(int id) async {
    final run = ++_openRun;
    _wanted = id;
    setState(() => _loading = true);
    try {
      final m = await widget.source.map(id);
      Uint8List? img;
      if (m.hasImage) img = await widget.source.mapImage(id);
      // Older servers, and users without access, have no points or doors.
      final points = await widget.source.points().catchError((_) => <Point>[]);
      final doors = await widget.source.doors().catchError((_) => <Door>[]);
      if (!mounted || run != _openRun) return;
      setState(() {
        _map = m;
        _image = img;
        _points = points;
        _doors = doors;
        _loading = false;
        _error = null;
      });
    } catch (e) {
      if (!mounted || run != _openRun) return;
      setState(() {
        _error = errorText(e);
        _loading = false;
      });
      // With a map on screen the error page doesn't show, so say it here.
      if (_map != null) _snack('Could not open the map: ${errorText(e)}');
    }
  }

  void _snack(String text) {
    if (!mounted) return;
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));
  }

  Future<String?> _askName(
    String title,
    String action, [
    String initial = '',
  ]) => showDialog<String>(
    context: context,
    builder: (context) =>
        _NameDialog(title: title, action: action, initial: initial),
  );

  Future<void> _create() async {
    final name = (await _askName('New map', 'Create map'))?.trim();
    if (name == null || name.isEmpty) return;
    try {
      final m = await widget.source.createMap(name);
      await _loadList(keep: m.id);
      if (mounted) _startEdit();
    } catch (e) {
      _snack('Could not create the map: ${errorText(e)}');
    }
  }

  void _startEdit() {
    final m = _map;
    if (m == null) return;
    setState(() {
      _draft = m.copy();
      _tool = MapTool.move;
      _selCamera = _selShape = _selDevice = null;
    });
  }

  void _cancelEdit() => setState(() {
    _draft = null;
    _selCamera = _selShape = _selDevice = null;
  });

  Future<void> _save() async {
    final d = _draft;
    if (d == null) return;
    setState(() => _saving = true);
    try {
      final saved = await widget.source.saveMap(d);
      if (!mounted) return;
      setState(() {
        _map = saved;
        _draft = null;
        _selCamera = _selShape = _selDevice = null;
        _list = [for (final m in _list) m.id == saved.id ? saved : m];
      });
    } catch (e) {
      _snack('Could not save the map: ${errorText(e)}');
    }
    if (mounted) setState(() => _saving = false);
  }

  Future<void> _upload() async {
    final m = _map;
    if (m == null) return;
    var bytes = await widget.pickImage();
    if (bytes == null) return;
    try {
      // A PDF is drawn here; a DXF drawing is drawn by the server.
      if (isPdf(bytes)) bytes = await widget.pdfToImage(bytes);
      final updated = await widget.source.uploadMapImage(m.id, bytes);
      final image = isPicture(bytes)
          ? bytes
          : await widget.source.mapImage(m.id);
      if (!mounted) return;
      setState(() {
        _image = image;
        _map = updated;
        // Keep what was being drawn; only the picture changed.
        if (_draft != null) {
          final d = updated.copy()
            ..name = _draft!.name
            ..cameras.clear()
            ..shapes.clear()
            ..devices.clear();
          d.cameras.addAll(_draft!.cameras);
          d.shapes.addAll(_draft!.shapes);
          d.devices.addAll(_draft!.devices);
          _draft = d;
        }
      });
    } catch (e) {
      _snack('Could not upload the plan: ${errorText(e)}');
    }
  }

  Future<void> _delete() async {
    final m = _map;
    if (m == null) return;
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Delete ${m.name}?'),
        content: const Text(
          'The plan, camera positions and drawings are deleted for everyone. '
          'Cameras and recordings are not affected.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep map'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
              foregroundColor: Theme.of(context).colorScheme.onError,
            ),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete map'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await widget.source.deleteMap(m.id);
      _draft = null;
      _map = null;
      await _loadList();
    } catch (e) {
      _snack('Could not delete the map: ${errorText(e)}');
    }
  }

  void _addCamera(int id) {
    final d = _draft;
    if (d == null) return;
    // New cameras land near the middle, a little apart from each other.
    final n = d.cameras.length;
    final off = (n % 5 - 2) * 0.04;
    setState(() {
      d.cameras.add(MapCamera(cameraId: id, x: 0.5 + off, y: 0.5 + off));
      _selCamera = id;
      _selShape = _selDevice = null;
      _tool = MapTool.move;
    });
  }

  Future<void> _addDevice() async {
    final d = _draft;
    if (d == null) return;
    final icon = await showDialog<String>(
      context: context,
      builder: (_) => const SymbolPicker(),
    );
    if (icon == null || !mounted) return;
    final n = d.devices.length;
    final off = (n % 5 - 2) * 0.03;
    setState(() {
      d.devices.add(MapDevice(x: 0.5 + off, y: 0.5 - off, icon: icon));
      _selDevice = d.devices.length - 1;
      _selCamera = _selShape = null;
      _tool = MapTool.move;
    });
  }

  Future<void> _editDevice() async {
    final d = _draft;
    final i = _selDevice;
    if (d == null || i == null || i >= d.devices.length) return;
    final changed = await showDialog<MapDevice>(
      context: context,
      builder: (_) => DeviceDialog(
        device: d.devices[i],
        points: _points,
        doors: _doors,
        tiles: [
          for (final t in widget.board.tiles)
            if (isHomeId(t.camera.id)) t,
        ],
      ),
    );
    if (changed != null && mounted) setState(() => d.devices[i] = changed);
  }

  /// A point's latest state: from live events, else as loaded.
  Point? _point(int id) =>
      widget.board.pointUpdates[id] ??
      _points.where((p) => p.id == id).firstOrNull;

  /// What a device shows: active, fault or normal.
  String _deviceState(MapDevice dev) {
    if (dev.pointId != 0) return _point(dev.pointId)?.state ?? 'normal';
    if (dev.doorId != 0) {
      final door = _doors.where((x) => x.id == dev.doorId).firstOrNull;
      if (door == null) return 'normal';
      final open = widget.board.alarms.any(
        (a) =>
            a.source == door.name &&
            (a.kind == 'door_forced' || a.kind == 'door_held') &&
            (a.active || a.needsAck),
      );
      return open ? 'active' : 'normal';
    }
    return 'normal';
  }

  /// The cameras a device opens: its own, else its point's or door's.
  List<int> _deviceCameras(MapDevice dev) {
    if (dev.cameras.isNotEmpty) return dev.cameras;
    if (dev.pointId != 0) return _point(dev.pointId)?.cameras ?? const [];
    if (dev.doorId != 0) {
      return _doors.where((x) => x.id == dev.doorId).firstOrNull?.cameras ??
          const [];
    }
    return const [];
  }

  String _deviceName(MapDevice dev) {
    if (dev.label.isNotEmpty) return dev.label;
    if (dev.pointId != 0) {
      final p = _point(dev.pointId);
      if (p != null) return p.name;
    }
    if (dev.doorId != 0) {
      final door = _doors.where((x) => x.id == dev.doorId).firstOrNull;
      if (door != null) return door.name;
    }
    return mapSymbol(dev.icon).$1;
  }

  void _openDevice(MapDevice dev) {
    final tiles = {for (final t in widget.board.tiles) t.camera.id: t};
    final cams = [
      for (final id in _deviceCameras(dev))
        if (tiles[id] != null) tiles[id]!,
    ];
    final state = _deviceState(dev);
    final point = dev.pointId == 0 ? null : _point(dev.pointId);
    if (cams.length == 1 && state == 'normal') {
      _preview(cams.single);
      return;
    }
    showModalBottomSheet<void>(
      context: context,
      showDragHandle: true,
      builder: (sheet) => SafeArea(
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                _deviceName(dev),
                style: Theme.of(sheet).textTheme.titleLarge,
              ),
              const SizedBox(height: 4),
              Text(
                [
                  switch (state) {
                    'active' => 'Active',
                    'fault' => 'Fault',
                    _ => 'Normal',
                  },
                  if (point != null && point.text.isNotEmpty) point.text,
                ].join(' · '),
              ),
              const SizedBox(height: 12),
              if (cams.isEmpty)
                const Text('No camera is linked to it.')
              else
                for (final t in cams)
                  ListTile(
                    contentPadding: EdgeInsets.zero,
                    leading: const Icon(Icons.videocam_outlined),
                    title: Text(t.name),
                    trailing: const Icon(Icons.chevron_right),
                    onTap: () {
                      Navigator.pop(sheet);
                      _preview(t);
                    },
                  ),
            ],
          ),
        ),
      ),
    );
  }

  void _deleteSelected() {
    final d = _draft;
    if (d == null) return;
    setState(() {
      if (_selDevice != null && _selDevice! < d.devices.length) {
        d.devices.removeAt(_selDevice!);
      } else if (_selCamera != null) {
        d.cameras.removeWhere((c) => c.cameraId == _selCamera);
      } else if (_selShape != null && _selShape! < d.shapes.length) {
        d.shapes.removeAt(_selShape!);
      }
      _selCamera = _selShape = _selDevice = null;
    });
  }

  @override
  Widget build(BuildContext context) {
    final admin = widget.user.isAdmin && !widget.embedded;
    if (_loading && _map == null) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_error != null && _map == null) {
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load maps',
        message: _error,
        action: OutlinedButton(
          onPressed: _loadList,
          child: const Text('Try again'),
        ),
      );
    }
    if (_list.isEmpty || _map == null) {
      return EmptyState(
        icon: Icons.map_outlined,
        title: 'No maps yet',
        message: admin
            ? 'Make a map of a site: upload its floor plan, then place the '
                  'cameras on it.'
            : 'An admin can add site maps with the cameras on them.',
        action: admin
            ? FilledButton.icon(
                onPressed: _create,
                icon: const Icon(Icons.add),
                label: const Text('New map'),
              )
            : null,
      );
    }
    final shown = _draft ?? _map!;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (!widget.embedded) ...[
          _header(context, admin),
          if (_draft != null) _editBar(context),
          // Another map is on its way.
          if (_loading)
            const LinearProgressIndicator(minHeight: 1)
          else
            const Divider(height: 1),
        ],
        Expanded(
          child: ListenableBuilder(
            listenable: widget.board,
            builder: (context, _) => _canvas(context, shown),
          ),
        ),
      ],
    );
  }

  Widget _header(BuildContext context, bool admin) {
    final editing = _draft != null;
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 8, 8, 8),
      child: Row(
        children: [
          Expanded(
            child: SingleChildScrollView(
              scrollDirection: Axis.horizontal,
              child: Row(
                children: [
                  for (final m in _list)
                    Padding(
                      padding: const EdgeInsets.only(right: 8),
                      child: ChoiceChip(
                        label: Text(m.name),
                        selected: m.id == _map?.id,
                        onSelected: editing ? null : (_) => _open(m.id),
                      ),
                    ),
                ],
              ),
            ),
          ),
          if (admin && !editing) ...[
            IconButton(
              tooltip: 'New map',
              icon: const Icon(Icons.add),
              onPressed: _create,
            ),
            const SizedBox(width: 8),
            OutlinedButton.icon(
              onPressed: _startEdit,
              icon: const Icon(Icons.edit),
              label: const Text('Edit map'),
            ),
          ],
          if (editing) ...[
            TextButton(onPressed: _cancelEdit, child: const Text('Cancel')),
            const SizedBox(width: 8),
            FilledButton(
              onPressed: _saving ? null : _save,
              child: Text(_saving ? 'Saving...' : 'Save map'),
            ),
          ],
        ],
      ),
    );
  }

  Widget _editBar(BuildContext context) {
    final d = _draft!;
    final placed = {for (final c in d.cameras) c.cameraId};
    // Maps belong to the home server, which knows only its own cameras.
    final free = widget.board.tiles
        .where((t) => isHomeId(t.camera.id) && !placed.contains(t.camera.id))
        .toList();
    final sel = _selCamera == null
        ? null
        : d.cameras.where((c) => c.cameraId == _selCamera).firstOrNull;
    final theme = Theme.of(context);
    return Material(
      color: theme.colorScheme.surfaceContainerLow,
      child: Padding(
        padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
        child: Wrap(
          spacing: 8,
          runSpacing: 8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            SegmentedButton<MapTool>(
              showSelectedIcon: false,
              segments: const [
                ButtonSegment(
                  value: MapTool.move,
                  icon: Icon(Icons.open_with),
                  label: Text('Select'),
                ),
                ButtonSegment(
                  value: MapTool.line,
                  icon: Icon(Icons.horizontal_rule),
                  label: Text('Line'),
                ),
                ButtonSegment(
                  value: MapTool.arrow,
                  icon: Icon(Icons.arrow_right_alt),
                  label: Text('Arrow'),
                ),
                ButtonSegment(
                  value: MapTool.rect,
                  icon: Icon(Icons.crop_square),
                  label: Text('Area'),
                ),
                ButtonSegment(
                  value: MapTool.circle,
                  icon: Icon(Icons.circle_outlined),
                  label: Text('Circle'),
                ),
                ButtonSegment(
                  value: MapTool.text,
                  icon: Icon(Icons.title),
                  label: Text('Label'),
                ),
              ],
              selected: {_tool},
              onSelectionChanged: (s) => setState(() {
                _tool = s.first;
                _selCamera = _selShape = _selDevice = null;
              }),
            ),
            for (final e in drawingColors.entries)
              Semantics(
                label: '${e.value} drawing colour',
                selected: _color == e.key,
                button: true,
                child: InkResponse(
                  onTap: () => setState(() {
                    _color = e.key;
                    if (_selShape != null) d.shapes[_selShape!].color = e.key;
                  }),
                  radius: 22,
                  child: Container(
                    width: 28,
                    height: 28,
                    margin: const EdgeInsets.all(8),
                    decoration: BoxDecoration(
                      color: parseHex(e.key),
                      shape: BoxShape.circle,
                      border: Border.all(
                        color: _color == e.key
                            ? theme.colorScheme.onSurface
                            : Colors.transparent,
                        width: 3,
                      ),
                    ),
                  ),
                ),
              ),
            MenuAnchor(
              menuChildren: [
                for (final t in free)
                  MenuItemButton(
                    onPressed: () => _addCamera(t.camera.id),
                    child: Text(t.name),
                  ),
              ],
              builder: (context, ctl, _) => OutlinedButton.icon(
                onPressed: free.isEmpty
                    ? null
                    : () => ctl.isOpen ? ctl.close() : ctl.open(),
                icon: const Icon(Icons.add_a_photo_outlined),
                label: Text(
                  free.isEmpty ? 'All cameras placed' : 'Place camera',
                ),
              ),
            ),
            OutlinedButton.icon(
              onPressed: _addDevice,
              icon: const Icon(Icons.add_location_alt_outlined),
              label: const Text('Add icon'),
            ),
            OutlinedButton.icon(
              onPressed: _upload,
              icon: const Icon(Icons.image_outlined),
              label: Text(_map!.hasImage ? 'Replace plan' : 'Upload plan'),
            ),
            if (_selDevice != null)
              OutlinedButton.icon(
                onPressed: _editDevice,
                icon: const Icon(Icons.tune),
                label: const Text('Edit icon'),
              ),
            if (sel != null) ...[
              Text('Direction', style: theme.textTheme.labelLarge),
              SizedBox(
                width: 180,
                child: Slider(
                  value: sel.angle % 360,
                  max: 359,
                  divisions: 72,
                  label: '${sel.angle.round()}°',
                  onChanged: (v) => setState(() => sel.angle = v),
                ),
              ),
            ],
            OutlinedButton.icon(
              onPressed:
                  _selCamera != null || _selShape != null || _selDevice != null
                  ? _deleteSelected
                  : null,
              icon: const Icon(Icons.delete_outline),
              label: Text(
                _selCamera != null
                    ? 'Take camera off map'
                    : _selDevice != null
                    ? 'Remove icon'
                    : 'Delete drawing',
              ),
            ),
            MenuAnchor(
              menuChildren: [
                MenuItemButton(
                  onPressed: () async {
                    final n = await _askName('Rename map', 'Rename', d.name);
                    if (n != null && n.trim().isNotEmpty && mounted) {
                      setState(() => d.name = n.trim());
                    }
                  },
                  child: const Text('Rename map'),
                ),
                MenuItemButton(
                  onPressed: _delete,
                  child: const Text('Delete map'),
                ),
              ],
              builder: (context, ctl, _) => IconButton(
                tooltip: 'More map options',
                icon: const Icon(Icons.more_vert),
                onPressed: () => ctl.isOpen ? ctl.close() : ctl.open(),
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _canvas(BuildContext context, SiteMap m) {
    final editing = _draft != null;
    final aspect = m.width > 0 && m.height > 0 ? m.width / m.height : 4 / 3;
    return LayoutBuilder(
      builder: (context, box) {
        // Fit the plan in the space, keeping its shape.
        final pad = 16.0;
        final maxW = box.maxWidth - 2 * pad, maxH = box.maxHeight - 2 * pad;
        var w = maxW, h = maxW / aspect;
        if (h > maxH) {
          h = maxH;
          w = maxH * aspect;
        }
        final size = Size(math.max(w, 1), math.max(h, 1));
        final tiles = {for (final t in widget.board.tiles) t.camera.id: t};
        (double, double) frac(Offset p) => (
          (p.dx / size.width).clamp(0.0, 1.0),
          (p.dy / size.height).clamp(0.0, 1.0),
        );

        final plan = Stack(
          clipBehavior: Clip.none,
          children: [
            Positioned.fill(
              child: _image != null
                  ? Image.memory(
                      _image!,
                      fit: BoxFit.fill,
                      gaplessPlayback: true,
                      semanticLabel: '${m.name} plan',
                    )
                  : _NoPlan(admin: widget.user.isAdmin),
            ),
            Positioned.fill(
              child: CustomPaint(
                painter: MapPainter(
                  map: m,
                  tiles: tiles,
                  colors: StateColors.read(context),
                  selectedShape: _selShape,
                  drawing: _dragFrom == null || _dragTo == null
                      ? null
                      : MapShape(
                          type: _shapeType(_tool),
                          points: [_dragFrom!, _dragTo!],
                          color: _color,
                        ),
                ),
              ),
            ),
            if (editing && _tool != MapTool.move)
              Positioned.fill(
                child: GestureDetector(
                  behavior: HitTestBehavior.opaque,
                  onTapUp: _tool == MapTool.text
                      ? (d) => _addLabel(frac(d.localPosition))
                      : null,
                  onPanStart: _tool == MapTool.text
                      ? null
                      : (d) => setState(() {
                          _dragFrom = frac(d.localPosition);
                          _dragTo = _dragFrom;
                        }),
                  onPanUpdate: _tool == MapTool.text
                      ? null
                      : (d) => setState(() => _dragTo = frac(d.localPosition)),
                  onPanEnd: _tool == MapTool.text ? null : (_) => _finishDrag(),
                ),
              ),
            if (editing && _tool == MapTool.move)
              Positioned.fill(
                child: GestureDetector(
                  behavior: HitTestBehavior.translucent,
                  onTapUp: (d) => setState(() {
                    _selCamera = _selDevice = null;
                    _selShape = hitShape(m, d.localPosition, size);
                  }),
                ),
              ),
            for (final c in m.cameras)
              if (tiles[c.cameraId] != null)
                Positioned(
                  left: c.x * size.width - 24,
                  top: c.y * size.height - 24,
                  child: _Marker(
                    tile: tiles[c.cameraId]!,
                    selected: editing && _selCamera == c.cameraId,
                    onTap: editing
                        ? () => setState(() {
                            _selCamera = c.cameraId;
                            _selShape = _selDevice = null;
                            _tool = MapTool.move;
                          })
                        : () => _preview(tiles[c.cameraId]!),
                    onDrag: editing && _tool == MapTool.move
                        ? (delta) => setState(() {
                            _selCamera = c.cameraId;
                            _selDevice = null;
                            c.x = (c.x + delta.dx / size.width).clamp(0, 1);
                            c.y = (c.y + delta.dy / size.height).clamp(0, 1);
                          })
                        : null,
                  ),
                ),
            for (final (i, dev) in m.devices.indexed)
              Positioned(
                left: dev.x * size.width - 24 * dev.size,
                top: dev.y * size.height - 24 * dev.size,
                child: DeviceMarker(
                  device: dev,
                  name: _deviceName(dev),
                  state: _deviceState(dev),
                  selected: editing && _selDevice == i,
                  onTap: editing
                      ? () => setState(() {
                          _selDevice = i;
                          _selCamera = _selShape = null;
                          _tool = MapTool.move;
                        })
                      : () => _openDevice(dev),
                  onDrag: editing && _tool == MapTool.move
                      ? (delta) => setState(() {
                          _selDevice = i;
                          dev.x = (dev.x + delta.dx / size.width).clamp(0, 1);
                          dev.y = (dev.y + delta.dy / size.height).clamp(0, 1);
                        })
                      : null,
                ),
              ),
          ],
        );
        return InteractiveViewer(
          // While drawing, one finger draws; zoom with two fingers or the
          // mouse wheel.
          panEnabled:
              !editing ||
              _tool == MapTool.move && _selCamera == null && _selDevice == null,
          maxScale: 8,
          boundaryMargin: const EdgeInsets.all(200),
          child: Center(
            child: Padding(
              padding: EdgeInsets.all(pad),
              child: SizedBox.fromSize(size: size, child: plan),
            ),
          ),
        );
      },
    );
  }

  void _finishDrag() {
    final d = _draft, a = _dragFrom, b = _dragTo;
    setState(() {
      _dragFrom = _dragTo = null;
      if (d == null || a == null || b == null) return;
      // Ignore taps that barely moved.
      if ((a.$1 - b.$1).abs() < 0.005 && (a.$2 - b.$2).abs() < 0.005) return;
      d.shapes.add(
        MapShape(type: _shapeType(_tool), points: [a, b], color: _color),
      );
    });
  }

  static String _shapeType(MapTool t) => switch (t) {
    MapTool.rect => 'rect',
    MapTool.circle => 'circle',
    MapTool.arrow => 'arrow',
    _ => 'line',
  };

  Future<void> _addLabel((double, double) at) async {
    final d = _draft;
    if (d == null) return;
    final text = (await _askName('Add a label', 'Add label'))?.trim();
    if (text == null || text.isEmpty || !mounted) return;
    setState(() {
      d.shapes.add(
        MapShape(
          type: 'text',
          points: [at],
          text: text.length > 200 ? text.substring(0, 200) : text,
          color: _color,
        ),
      );
    });
  }

  void _preview(CameraTile t) {
    final board = widget.board;
    final actions = widget.actions;
    final stream = board.media.tileStream(t.camera.id);
    final full = board.media.fullStream(t.camera.id);
    showModalBottomSheet<void>(
      context: context,
      showDragHandle: true,
      isScrollControlled: true,
      builder: (sheet) => SafeArea(
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 640),
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 0, 16, 16),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(t.name, style: Theme.of(sheet).textTheme.titleLarge),
                const SizedBox(height: 8),
                StateRow(t),
                const SizedBox(height: 16),
                ClipRRect(
                  borderRadius: BorderRadius.circular(8),
                  child: AspectRatio(
                    aspectRatio: 16 / 9,
                    child: VideoTile(
                      tile: t,
                      labels: false,
                      video: stream == null || actions.video == null
                          ? null
                          : actions.video!(sheet, stream, false),
                    ),
                  ),
                ),
                const SizedBox(height: 16),
                Wrap(
                  spacing: 8,
                  runSpacing: 8,
                  children: [
                    FilledButton.icon(
                      onPressed: () {
                        Navigator.pop(sheet);
                        openCamera(
                          context,
                          board,
                          widget.user,
                          actions,
                          t.camera.id,
                        );
                      },
                      icon: const Icon(Icons.open_in_full),
                      label: const Text('Open'),
                    ),
                    if (full != null && actions.recordings != null)
                      OutlinedButton.icon(
                        onPressed: () {
                          Navigator.pop(sheet);
                          actions.recordings!(context, t.camera, full);
                        },
                        icon: const Icon(Icons.history),
                        label: const Text('Recordings'),
                      ),
                  ],
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

class _NoPlan extends StatelessWidget {
  const _NoPlan({required this.admin});

  final bool admin;

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    return DecoratedBox(
      decoration: BoxDecoration(
        color: scheme.surfaceContainer,
        border: Border.all(color: scheme.outlineVariant),
      ),
      child: Center(
        child: Padding(
          padding: const EdgeInsets.all(16),
          child: Text(
            admin
                ? 'No floor plan yet. Choose Edit map, then Upload plan.'
                : 'No floor plan yet.',
            textAlign: TextAlign.center,
            style: TextStyle(color: scheme.onSurfaceVariant),
          ),
        ),
      ),
    );
  }
}

/// A camera on the map: a round icon in its state colour with its name.
class _Marker extends StatelessWidget {
  const _Marker({
    required this.tile,
    required this.onTap,
    this.onDrag,
    this.selected = false,
  });

  final CameraTile tile;
  final VoidCallback onTap;
  final ValueChanged<Offset>? onDrag;
  final bool selected;

  @override
  Widget build(BuildContext context) {
    final colors = StateColors.read(context);
    final scheme = Theme.of(context).colorScheme;
    final a = tile.attention;
    final fill = colors.of(a);
    return Semantics(
      button: true,
      label: '${tile.name}, ${attentionLabel(a)}',
      child: GestureDetector(
        onTap: onTap,
        onPanUpdate: onDrag == null ? null : (d) => onDrag!(d.delta),
        child: SizedBox(
          width: 48,
          height: 48,
          child: Stack(
            clipBehavior: Clip.none,
            alignment: Alignment.center,
            children: [
              Container(
                width: 32,
                height: 32,
                decoration: BoxDecoration(
                  color: fill,
                  shape: BoxShape.circle,
                  border: Border.all(
                    color: selected ? scheme.primary : scheme.surface,
                    width: selected ? 4 : 2,
                  ),
                ),
                child: Icon(
                  attentionIcon(a),
                  size: 18,
                  color: readableOn(fill),
                ),
              ),
              Positioned(
                top: 44,
                child: ExcludeSemantics(
                  child: Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 4,
                      vertical: 2,
                    ),
                    decoration: BoxDecoration(
                      color: scheme.surface.withValues(alpha: 0.9),
                      borderRadius: BorderRadius.circular(4),
                    ),
                    child: Text(
                      tile.name,
                      style: Theme.of(context).textTheme.labelSmall,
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

Color parseHex(String hex) {
  final v = int.tryParse(hex.replaceFirst('#', ''), radix: 16) ?? 0x1F5FAD;
  return Color(0xFF000000 | v);
}

/// Index of the drawing under [p], or null.
int? hitShape(SiteMap m, Offset p, Size size) {
  Offset at((double, double) f) =>
      Offset(f.$1 * size.width, f.$2 * size.height);
  for (var i = m.shapes.length - 1; i >= 0; i--) {
    final s = m.shapes[i];
    switch (s.type) {
      case 'text':
        final o = at(s.points.first);
        if ((p - o).dx.abs() < 80 && (p - o).dy.abs() < 16) return i;
      case 'rect' when s.points.length >= 2:
        final r = Rect.fromPoints(at(s.points[0]), at(s.points[1]));
        if (r.inflate(8).contains(p)) return i;
      case 'circle' when s.points.length >= 2:
        final c = at(s.points[0]);
        if ((p - c).distance <= (at(s.points[1]) - c).distance + 8) return i;
      default:
        for (var j = 0; j + 1 < s.points.length; j++) {
          if (_segDist(p, at(s.points[j]), at(s.points[j + 1])) < 10) return i;
        }
    }
  }
  return null;
}

double _segDist(Offset p, Offset a, Offset b) {
  final ab = b - a;
  final len2 = ab.dx * ab.dx + ab.dy * ab.dy;
  if (len2 == 0) return (p - a).distance;
  final t = (((p - a).dx * ab.dx + (p - a).dy * ab.dy) / len2).clamp(0.0, 1.0);
  return (p - (a + ab * t)).distance;
}

/// Draws a map's lines, areas, labels and each camera's view direction.
class MapPainter extends CustomPainter {
  MapPainter({
    required this.map,
    required this.tiles,
    required this.colors,
    this.selectedShape,
    this.drawing,
  });

  final SiteMap map;
  final Map<int, CameraTile> tiles;
  final StateColors colors;
  final int? selectedShape;

  /// A shape being drawn right now.
  final MapShape? drawing;

  @override
  void paint(Canvas canvas, Size size) {
    Offset at((double, double) f) =>
        Offset(f.$1 * size.width, f.$2 * size.height);
    final shapes = [...map.shapes, ?drawing];
    for (var i = 0; i < shapes.length; i++) {
      final s = shapes[i];
      final color = parseHex(s.color);
      final selected = i == selectedShape;
      final stroke = Paint()
        ..color = color
        ..strokeWidth = selected ? 5 : 3
        ..style = PaintingStyle.stroke
        ..strokeCap = StrokeCap.round;
      switch (s.type) {
        case 'rect' when s.points.length >= 2:
          final r = Rect.fromPoints(at(s.points[0]), at(s.points[1]));
          canvas.drawRect(r, Paint()..color = color.withValues(alpha: 0.15));
          canvas.drawRect(r, stroke);
        case 'circle' when s.points.length >= 2:
          final c = at(s.points[0]);
          final r = (at(s.points[1]) - c).distance;
          canvas.drawCircle(
            c,
            r,
            Paint()..color = color.withValues(alpha: 0.15),
          );
          canvas.drawCircle(c, r, stroke);
        case 'arrow' when s.points.length >= 2:
          final a = at(s.points[0]), b = at(s.points[1]);
          canvas.drawLine(a, b, stroke);
          final dir = math.atan2(b.dy - a.dy, b.dx - a.dx);
          const head = 14.0;
          final path = Path()
            ..moveTo(b.dx, b.dy)
            ..lineTo(
              b.dx - head * math.cos(dir - 0.45),
              b.dy - head * math.sin(dir - 0.45),
            )
            ..lineTo(
              b.dx - head * math.cos(dir + 0.45),
              b.dy - head * math.sin(dir + 0.45),
            )
            ..close();
          canvas.drawPath(path, Paint()..color = color);
        case 'text':
          final tp = TextPainter(
            text: TextSpan(
              text: s.text,
              style: TextStyle(
                color: color,
                fontSize: 14,
                fontWeight: FontWeight.w600,
                backgroundColor: selected
                    ? color.withValues(alpha: 0.2)
                    : const Color(0xCCFFFFFF),
              ),
            ),
            textDirection: TextDirection.ltr,
          )..layout(maxWidth: 240);
          final o = at(s.points.first);
          tp.paint(canvas, o - Offset(tp.width / 2, tp.height / 2));
        default:
          final path = Path();
          for (var j = 0; j < s.points.length; j++) {
            final p = at(s.points[j]);
            j == 0 ? path.moveTo(p.dx, p.dy) : path.lineTo(p.dx, p.dy);
          }
          canvas.drawPath(path, stroke);
      }
    }
    // Each camera's view, as a soft cone in its state colour.
    for (final c in map.cameras) {
      final t = tiles[c.cameraId];
      if (t == null) continue;
      final centre = at((c.x, c.y));
      final r = math.min(size.width, size.height) * 0.12 + 24;
      final dir = (c.angle - 90) * math.pi / 180;
      const spread = 0.5; // radians either side
      final path = Path()
        ..moveTo(centre.dx, centre.dy)
        ..arcTo(
          Rect.fromCircle(center: centre, radius: r),
          dir - spread,
          spread * 2,
          false,
        )
        ..close();
      canvas.drawPath(
        path,
        Paint()..color = colors.of(t.attention).withValues(alpha: 0.25),
      );
    }
  }

  @override
  bool shouldRepaint(MapPainter old) => true;
}

/// Asks for a name. Owns its text controller, so it is disposed only once
/// the dialog has left the screen.
class _NameDialog extends StatefulWidget {
  const _NameDialog({
    required this.title,
    required this.action,
    required this.initial,
  });

  final String title, action, initial;

  @override
  State<_NameDialog> createState() => _NameDialogState();
}

class _NameDialogState extends State<_NameDialog> {
  late final _ctl = TextEditingController(text: widget.initial);

  @override
  void dispose() {
    _ctl.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => AlertDialog(
    title: Text(widget.title),
    content: TextField(
      controller: _ctl,
      autofocus: true,
      style: const TextStyle(fontSize: 16),
      decoration: const InputDecoration(labelText: 'Name'),
      onSubmitted: (v) => Navigator.pop(context, v),
    ),
    actions: [
      TextButton(
        onPressed: () => Navigator.pop(context),
        child: const Text('Cancel'),
      ),
      FilledButton(
        onPressed: () => Navigator.pop(context, _ctl.text),
        child: Text(widget.action),
      ),
    ],
  );
}

/// An icon on the map. When its point or door is active it flashes red (or
/// stays red with a ring when the system asks for less motion); a fault is
/// amber. The state is also in its label, so colour is not the only sign.
class DeviceMarker extends StatefulWidget {
  const DeviceMarker({
    super.key,
    required this.device,
    required this.name,
    required this.state,
    required this.onTap,
    this.onDrag,
    this.selected = false,
  });

  final MapDevice device;
  final String name;

  /// normal, active or fault.
  final String state;
  final VoidCallback onTap;
  final ValueChanged<Offset>? onDrag;
  final bool selected;

  @override
  State<DeviceMarker> createState() => _DeviceMarkerState();
}

class _DeviceMarkerState extends State<DeviceMarker>
    with SingleTickerProviderStateMixin {
  late final _blink = AnimationController(
    vsync: this,
    duration: const Duration(milliseconds: 600),
  );

  void _sync(bool calm) {
    if (widget.state == 'active' && !calm) {
      if (!_blink.isAnimating) _blink.repeat(reverse: true);
    } else {
      _blink
        ..stop()
        ..value = 0;
    }
  }

  @override
  void dispose() {
    _blink.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final scheme = Theme.of(context).colorScheme;
    final colors = StateColors.read(context);
    final dev = widget.device;
    final sym = mapSymbol(dev.icon);
    final base = dev.color.isEmpty ? sym.$3 : parseHex(dev.color);
    final calm = MediaQuery.of(context).disableAnimations;
    _sync(calm);
    final side = 48 * dev.size;
    final stateText = switch (widget.state) {
      'active' => 'active',
      'fault' => 'fault',
      _ => '',
    };
    return Semantics(
      button: true,
      label: [widget.name, if (stateText.isNotEmpty) stateText].join(', '),
      child: GestureDetector(
        onTap: widget.onTap,
        onPanUpdate: widget.onDrag == null
            ? null
            : (d) => widget.onDrag!(d.delta),
        child: SizedBox(
          width: side,
          height: side,
          child: AnimatedBuilder(
            animation: _blink,
            builder: (context, _) {
              final active = widget.state == 'active';
              final fill = active
                  ? Color.lerp(
                      colors.alarm,
                      Colors.white,
                      calm ? 0 : _blink.value * 0.7,
                    )!
                  : widget.state == 'fault'
                  ? faultColor(context)
                  : scheme.surface;
              final fg = active || widget.state == 'fault'
                  ? readableOn(fill)
                  : base;
              return Stack(
                clipBehavior: Clip.none,
                alignment: Alignment.center,
                children: [
                  if (active)
                    Container(
                      width: side * 0.95,
                      height: side * 0.95,
                      decoration: BoxDecoration(
                        shape: BoxShape.circle,
                        border: Border.all(color: colors.alarm, width: 3),
                      ),
                    ),
                  Container(
                    width: side * 0.66,
                    height: side * 0.66,
                    decoration: BoxDecoration(
                      color: fill,
                      shape: BoxShape.circle,
                      border: Border.all(
                        color: widget.selected ? scheme.primary : base,
                        width: widget.selected ? 4 : 2,
                      ),
                    ),
                    child: Icon(sym.$2, size: side * 0.4, color: fg),
                  ),
                  if (dev.label.isNotEmpty || stateText.isNotEmpty)
                    Positioned(
                      top: side * 0.88,
                      child: ExcludeSemantics(
                        child: Container(
                          padding: const EdgeInsets.symmetric(
                            horizontal: 4,
                            vertical: 2,
                          ),
                          decoration: BoxDecoration(
                            color: active
                                ? colors.alarm
                                : scheme.surface.withValues(alpha: 0.9),
                            borderRadius: BorderRadius.circular(4),
                          ),
                          child: Text(
                            [
                              if (dev.label.isNotEmpty) dev.label,
                              if (stateText.isNotEmpty) stateText.toUpperCase(),
                            ].join(' · '),
                            style: Theme.of(context).textTheme.labelSmall
                                ?.copyWith(
                                  color: active
                                      ? readableOn(colors.alarm)
                                      : null,
                                ),
                          ),
                        ),
                      ),
                    ),
                ],
              );
            },
          ),
        ),
      ),
    );
  }
}

/// Picks a symbol for a new map icon; pops its name.
class SymbolPicker extends StatelessWidget {
  const SymbolPicker({super.key});

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return AlertDialog(
      title: const Text('Add an icon'),
      content: SizedBox(
        width: 560,
        child: SingleChildScrollView(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              for (final g in mapSymbolGroups.entries) ...[
                Padding(
                  padding: const EdgeInsets.only(top: 8, bottom: 4),
                  child: Text(g.key, style: theme.textTheme.titleSmall),
                ),
                Wrap(
                  spacing: 4,
                  runSpacing: 4,
                  children: [
                    for (final e in g.value.entries)
                      SizedBox(
                        width: 104,
                        child: InkWell(
                          borderRadius: BorderRadius.circular(8),
                          onTap: () => Navigator.pop(context, e.key),
                          child: Padding(
                            padding: const EdgeInsets.all(8),
                            child: Column(
                              children: [
                                Icon(e.value.$2, color: e.value.$3, size: 28),
                                const SizedBox(height: 4),
                                Text(
                                  e.value.$1,
                                  textAlign: TextAlign.center,
                                  style: theme.textTheme.labelSmall,
                                ),
                              ],
                            ),
                          ),
                        ),
                      ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
      ],
    );
  }
}

/// Changes a map icon: its label, size, and what it shows and opens.
class DeviceDialog extends StatefulWidget {
  const DeviceDialog({
    super.key,
    required this.device,
    this.points = const [],
    this.doors = const [],
    this.tiles = const [],
  });

  final MapDevice device;
  final List<Point> points;
  final List<Door> doors;
  final List<CameraTile> tiles;

  @override
  State<DeviceDialog> createState() => _DeviceDialogState();
}

class _DeviceDialogState extends State<DeviceDialog> {
  late final _label = TextEditingController(text: widget.device.label);
  late String _icon = widget.device.icon;
  late double _size = widget.device.size;
  late int _point = widget.points.any((p) => p.id == widget.device.pointId)
      ? widget.device.pointId
      : 0;
  late int _door = widget.doors.any((d) => d.id == widget.device.doorId)
      ? widget.device.doorId
      : 0;
  late final Set<int> _cams = {...widget.device.cameras};

  @override
  void dispose() {
    _label.dispose();
    super.dispose();
  }

  Future<void> _changeIcon() async {
    final icon = await showDialog<String>(
      context: context,
      builder: (_) => const SymbolPicker(),
    );
    if (icon != null) setState(() => _icon = icon);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final sym = mapSymbol(_icon);
    return AlertDialog(
      title: const Text('Map icon'),
      content: SizedBox(
        width: 460,
        child: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              ListTile(
                contentPadding: EdgeInsets.zero,
                leading: Icon(sym.$2, color: sym.$3),
                title: Text(sym.$1),
                trailing: TextButton(
                  onPressed: _changeIcon,
                  child: const Text('Change'),
                ),
              ),
              TextField(
                controller: _label,
                decoration: const InputDecoration(
                  labelText: 'Label (optional)',
                  hintText: 'Kitchen',
                ),
              ),
              const SizedBox(height: 12),
              Text('Size', style: theme.textTheme.labelLarge),
              Slider(
                value: _size,
                min: 0.5,
                max: 3,
                divisions: 10,
                label: '${(_size * 100).round()}%',
                onChanged: (v) => setState(() => _size = v),
              ),
              DropdownButtonFormField<int>(
                initialValue: _point,
                isExpanded: true,
                decoration: const InputDecoration(
                  labelText: 'Shows the state of',
                  helperText:
                      'A detector or input from Integrations; it flashes red '
                      'when active',
                ),
                items: [
                  const DropdownMenuItem(value: 0, child: Text('Nothing')),
                  for (final p in widget.points)
                    DropdownMenuItem(
                      value: p.id,
                      child: Text(
                        p.name == p.key ? p.name : '${p.name} (${p.key})',
                        overflow: TextOverflow.ellipsis,
                      ),
                    ),
                ],
                onChanged: (v) => setState(() {
                  _point = v ?? 0;
                  if (_point != 0) _door = 0;
                }),
              ),
              if (widget.doors.isNotEmpty) ...[
                const SizedBox(height: 12),
                DropdownButtonFormField<int>(
                  initialValue: _door,
                  isExpanded: true,
                  decoration: const InputDecoration(
                    labelText: 'Or a door',
                    helperText: 'It flashes while the door is forced or held',
                  ),
                  items: [
                    const DropdownMenuItem(value: 0, child: Text('No door')),
                    for (final d in widget.doors)
                      DropdownMenuItem(value: d.id, child: Text(d.name)),
                  ],
                  onChanged: (v) => setState(() {
                    _door = v ?? 0;
                    if (_door != 0) _point = 0;
                  }),
                ),
              ],
              const SizedBox(height: 16),
              Text('Cameras it opens', style: theme.textTheme.titleSmall),
              Text(
                'None ticked uses the cameras linked to its detector or door.',
                style: theme.textTheme.bodySmall,
              ),
              for (final t in widget.tiles)
                CheckboxListTile(
                  contentPadding: EdgeInsets.zero,
                  value: _cams.contains(t.camera.id),
                  title: Text(t.name),
                  onChanged: (v) => setState(
                    () => v == true
                        ? _cams.add(t.camera.id)
                        : _cams.remove(t.camera.id),
                  ),
                ),
            ],
          ),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: () => Navigator.pop(
            context,
            MapDevice(
              x: widget.device.x,
              y: widget.device.y,
              icon: _icon,
              label: _label.text.trim(),
              color: widget.device.color,
              size: _size,
              pointId: _point,
              doorId: _door,
              cameras: _cams.toList(),
            ),
          ),
          child: const Text('Done'),
        ),
      ],
    );
  }
}
