import 'dart:io';
import 'dart:typed_data';

import '../ui/file_dialogs.dart';

import 'package:material_ui/material_ui.dart';
import 'package:path_provider/path_provider.dart';

import '../api/client.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';

String _message(Object e) => errorText(e);

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

/// The site detector on the System page: what it finds, and the way to
/// label pictures, install a trained model or remove it.
class SiteDetectorTile extends StatefulWidget {
  const SiteDetectorTile({
    super.key,
    required this.source,
    this.cameras = const [],
  });

  final TrainingSource source;
  final List<Camera> cameras;

  @override
  State<SiteDetectorTile> createState() => _SiteDetectorTileState();
}

class _SiteDetectorTileState extends State<SiteDetectorTile> {
  SiteDetector? _status;
  bool _busy = false;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final s = await widget.source.siteDetector();
      if (mounted) setState(() => _status = s);
    } catch (_) {
      // Older servers have no site detector; leave it out.
    }
  }

  Future<void> _install() async {
    final file = await openFile(
      acceptedTypeGroups: const [
        XTypeGroup(
          label: 'Trained detector',
          extensions: ['zip'],
          uniformTypeIdentifiers: ['public.zip-archive'],
        ),
      ],
    );
    if (file == null || !mounted) return;
    setState(() => _busy = true);
    try {
      final s = await widget.source.installSiteDetector(
        await file.readAsBytes(),
      );
      if (!mounted) return;
      setState(() => _status = s);
      _snack(
        context,
        'Installed. Cameras that look for people and vehicles now also '
        'look for: ${s.classes.join(', ')}.',
      );
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _remove() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Remove the site detector?'),
        content: const Text(
          'Cameras go back to finding people and vehicles only. The '
          'labelled pictures stay, to train it again.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      await widget.source.removeSiteDetector();
      _load();
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = _status;
    if (s == null) return const SizedBox.shrink();
    final body = s.installed
        ? 'Also finds ${s.classes.join(', ')}, raising alarms of those kinds. '
              'Learned from ${s.pictures} pictures'
              '${s.map50 > 0 ? ', and found ${(s.map50 * 100).round()}% of the '
                        'things in the pictures kept back to check it' : ''}.'
              '${s.error.isNotEmpty ? ' Last problem: ${s.error}' : ''}'
        : 'Teach the detector new kinds of things to find, such as forklifts '
              'or hard hats: label camera pictures here, train on a computer '
              'with a graphics card, then install the result.';
    return ListTile(
      contentPadding: EdgeInsets.zero,
      leading: const Icon(Icons.model_training),
      title: Text(s.installed ? 'Site detector on' : 'Site detector'),
      subtitle: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(body),
          const SizedBox(height: 8),
          Wrap(
            spacing: 8,
            runSpacing: 8,
            children: [
              FilledButton.tonal(
                onPressed: () => Navigator.of(context).push(
                  MaterialPageRoute<void>(
                    builder: (_) => TrainingPage(
                      source: widget.source,
                      cameras: widget.cameras,
                    ),
                  ),
                ),
                child: const Text('Label pictures'),
              ),
              OutlinedButton(
                onPressed: _busy ? null : _install,
                child: Text(_busy ? 'Installing…' : 'Install model'),
              ),
              if (s.installed)
                TextButton(onPressed: _remove, child: const Text('Remove')),
            ],
          ),
        ],
      ),
    );
  }
}

/// The labelled pictures: take more from cameras, label them, and
/// download the training kit.
class TrainingPage extends StatefulWidget {
  const TrainingPage({
    super.key,
    required this.source,
    this.cameras = const [],
  });

  final TrainingSource source;
  final List<Camera> cameras;

  @override
  State<TrainingPage> createState() => _TrainingPageState();
}

class _TrainingPageState extends State<TrainingPage> {
  TrainingSet? _set;
  String? _error;
  bool _taking = false;
  final _pictures = <int, Future<Uint8List>>{};

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final s = await widget.source.trainingPictures();
      if (mounted) {
        setState(() {
          _set = s;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Future<Uint8List> _picture(int id) =>
      _pictures[id] ??= widget.source.trainingPicture(id);

  Future<void> _take() async {
    // Pictures are taken by the home server, from its own cameras.
    final cams = [
      for (final c in widget.cameras)
        if (isHomeId(c.id)) c,
    ]..sort((a, b) => a.name.compareTo(b.name));
    final cam = await showDialog<Camera>(
      context: context,
      builder: (context) => SimpleDialog(
        title: const Text('Take a picture from'),
        children: [
          if (cams.isEmpty)
            const Padding(
              padding: EdgeInsets.all(24),
              child: Text('There are no cameras yet.'),
            ),
          for (final c in cams)
            SimpleDialogOption(
              onPressed: () => Navigator.pop(context, c),
              child: Text(c.name),
            ),
        ],
      ),
    );
    if (cam == null || !mounted) return;
    setState(() => _taking = true);
    try {
      final p = await widget.source.takeTrainingPicture(cam.id);
      if (!mounted) return;
      setState(() => _taking = false);
      await _label(p);
    } catch (e) {
      if (mounted) {
        setState(() => _taking = false);
        _snack(context, _message(e));
      }
    }
  }

  Future<void> _label(TrainingPicture p) async {
    await Navigator.of(context).push(
      MaterialPageRoute<void>(
        builder: (_) => LabelPage(
          source: widget.source,
          picture: p,
          image: _picture(p.id),
          classes: (_set?.classes.keys.toList() ?? [])..sort(),
          title: _cameraName(p.cameraId),
        ),
      ),
    );
    _load();
  }

  String _cameraName(int id) =>
      widget.cameras.where((c) => c.id == id).map((c) => c.name).firstOrNull ??
      (id == 0 ? 'Uploaded picture' : 'Camera $id');

  Future<void> _download() async {
    const name = 'amaxvms-training.zip';
    try {
      final kit = await widget.source.trainingKit();
      String? path;
      if (Platform.isAndroid || Platform.isIOS) {
        path = '${(await getApplicationDocumentsDirectory()).path}/$name';
      } else {
        path = (await getSaveLocation(
          suggestedName: name,
          acceptedTypeGroups: const [
            XTypeGroup(label: 'Zip', extensions: ['zip']),
          ],
        ))?.path;
      }
      if (path == null) return;
      await File(path).writeAsBytes(kit);
      if (mounted) {
        _snack(
          context,
          'Saved $path. Train with packaging/models/train_detector.py on a '
          'computer with a graphics card, then install the result.',
        );
      }
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final muted = theme.textTheme.bodyMedium?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final s = _set;
    final labelled = s?.pictures.where((p) => p.boxes.isNotEmpty).length ?? 0;
    return Scaffold(
      appBar: AppBar(
        title: const Text('Teach the detector'),
        actions: [
          TextButton.icon(
            onPressed: labelled == 0 ? null : _download,
            icon: const Icon(Icons.download),
            label: const Text('Download training kit'),
          ),
          const SizedBox(width: 8),
        ],
      ),
      floatingActionButton: FloatingActionButton.extended(
        onPressed: _taking ? null : _take,
        icon: _taking
            ? const SizedBox.square(
                dimension: 20,
                child: CircularProgressIndicator(strokeWidth: 2),
              )
            : const Icon(Icons.add_a_photo_outlined),
        label: const Text('Take a picture'),
      ),
      body: s == null
          ? Center(
              child: _error == null
                  ? const CircularProgressIndicator()
                  : EmptyState(
                      icon: Icons.cloud_off,
                      title: 'Could not load the pictures',
                      message: _error,
                      action: OutlinedButton(
                        onPressed: _load,
                        child: const Text('Try again'),
                      ),
                    ),
            )
          : CustomScrollView(
              slivers: [
                SliverPadding(
                  padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
                  sliver: SliverToBoxAdapter(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          'Take pictures from the cameras and draw a box '
                          'around each thing to find, such as every forklift '
                          'or hard hat. Aim for 100 or more boxes of each, in '
                          'different places, light and weather; pictures with '
                          'none of them help too. Then download the training '
                          'kit and train it on a computer with a graphics '
                          'card.',
                          style: muted,
                        ),
                        if (s.classes.isNotEmpty) ...[
                          const SizedBox(height: 8),
                          Wrap(
                            spacing: 8,
                            runSpacing: 4,
                            children: [
                              for (final e
                                  in s.classes.entries.toList()
                                    ..sort((a, b) => a.key.compareTo(b.key)))
                                Chip(
                                  avatar: Icon(
                                    e.value >= 100
                                        ? Icons.check_circle
                                        : Icons.radio_button_unchecked,
                                    size: 18,
                                  ),
                                  label: Text('${e.key}: ${e.value} boxes'),
                                ),
                            ],
                          ),
                        ],
                      ],
                    ),
                  ),
                ),
                if (s.pictures.isEmpty)
                  const SliverFillRemaining(
                    hasScrollBody: false,
                    child: EmptyState(
                      icon: Icons.photo_library_outlined,
                      title: 'No pictures yet',
                      message: 'Take a picture from a camera to start.',
                    ),
                  )
                else
                  SliverPadding(
                    padding: const EdgeInsets.fromLTRB(16, 0, 16, 96),
                    sliver: SliverGrid.builder(
                      gridDelegate:
                          const SliverGridDelegateWithMaxCrossAxisExtent(
                            maxCrossAxisExtent: 260,
                            mainAxisSpacing: 12,
                            crossAxisSpacing: 12,
                            childAspectRatio: 1.2,
                          ),
                      itemCount: s.pictures.length,
                      itemBuilder: (context, i) {
                        final p = s.pictures[i];
                        return Card(
                          clipBehavior: Clip.antiAlias,
                          margin: EdgeInsets.zero,
                          child: InkWell(
                            onTap: () => _label(p),
                            child: Column(
                              crossAxisAlignment: CrossAxisAlignment.stretch,
                              children: [
                                Expanded(
                                  child: ColoredBox(
                                    color: theme
                                        .colorScheme
                                        .surfaceContainerHighest,
                                    child: FutureBuilder<Uint8List>(
                                      future: _picture(p.id),
                                      builder: (context, snap) => snap.hasData
                                          ? _BoxedPicture(
                                              image: snap.data!,
                                              picture: p,
                                              boxes: p.boxes,
                                            )
                                          : snap.hasError
                                          ? Icon(
                                              Icons.broken_image_outlined,
                                              color: theme.colorScheme.outline,
                                              semanticLabel:
                                                  'Picture not loaded',
                                            )
                                          : const SizedBox.expand(),
                                    ),
                                  ),
                                ),
                                Padding(
                                  padding: const EdgeInsets.all(8),
                                  child: Text(
                                    '${_cameraName(p.cameraId)} · '
                                    '${p.boxes.isEmpty
                                        ? 'no boxes'
                                        : p.boxes.length == 1
                                        ? '1 box'
                                        : '${p.boxes.length} boxes'}',
                                    maxLines: 1,
                                    overflow: TextOverflow.ellipsis,
                                  ),
                                ),
                              ],
                            ),
                          ),
                        );
                      },
                    ),
                  ),
              ],
            ),
    );
  }
}

/// A picture with its boxes drawn on, fitted to the space.
class _BoxedPicture extends StatelessWidget {
  const _BoxedPicture({
    required this.image,
    required this.picture,
    required this.boxes,
    this.selected,
    this.drawing,
  });

  final Uint8List image;
  final TrainingPicture picture;
  final List<TrainingBox> boxes;
  final int? selected;
  final Rect? drawing;

  @override
  Widget build(BuildContext context) {
    final aspect = picture.width > 0 && picture.height > 0
        ? picture.width / picture.height
        : 16 / 9;
    return Center(
      child: AspectRatio(
        aspectRatio: aspect,
        child: Stack(
          fit: StackFit.expand,
          children: [
            Image.memory(image, fit: BoxFit.fill, gaplessPlayback: true),
            CustomPaint(
              painter: _BoxPainter(
                boxes,
                selected,
                drawing,
                Theme.of(context).colorScheme,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _BoxPainter extends CustomPainter {
  _BoxPainter(this.boxes, this.selected, this.drawing, this.colors);

  final List<TrainingBox> boxes;
  final int? selected;
  final Rect? drawing;
  final ColorScheme colors;

  static const _palette = [
    Color(0xFFFFC107),
    Color(0xFF4FC3F7),
    Color(0xFF81C784),
    Color(0xFFF48FB1),
    Color(0xFFCE93D8),
    Color(0xFFFF8A65),
  ];

  @override
  void paint(Canvas canvas, Size size) {
    final names = <String>[];
    Rect scaled(Rect r) => Rect.fromLTRB(
      r.left * size.width,
      r.top * size.height,
      r.right * size.width,
      r.bottom * size.height,
    );
    for (var i = 0; i < boxes.length; i++) {
      final b = boxes[i];
      if (!names.contains(b.label)) names.add(b.label);
      final colour = _palette[names.indexOf(b.label) % _palette.length];
      final r = scaled(b.box);
      canvas.drawRect(
        r,
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = i == selected ? 4 : 2
          ..color = colour,
      );
      if (i == selected) {
        canvas.drawRect(r, Paint()..color = colour.withValues(alpha: 0.2));
      }
      final tp = TextPainter(
        text: TextSpan(
          text: b.label,
          style: const TextStyle(color: Colors.black, fontSize: 12),
        ),
        textDirection: TextDirection.ltr,
      )..layout();
      final tag = Rect.fromLTWH(
        r.left,
        (r.top - tp.height - 2).clamp(0, size.height),
        tp.width + 6,
        tp.height + 2,
      );
      canvas.drawRect(tag, Paint()..color = colour);
      tp.paint(canvas, tag.topLeft + const Offset(3, 1));
    }
    final d = drawing;
    if (d != null) {
      canvas.drawRect(
        scaled(d),
        Paint()
          ..style = PaintingStyle.stroke
          ..strokeWidth = 2
          ..color = colors.primary,
      );
    }
  }

  @override
  bool shouldRepaint(_BoxPainter old) =>
      old.boxes != boxes || old.selected != selected || old.drawing != drawing;
}

/// Draws boxes on one training picture: drag to draw, tap a box to pick
/// it.
class LabelPage extends StatefulWidget {
  const LabelPage({
    super.key,
    required this.source,
    required this.picture,
    required this.image,
    this.classes = const [],
    this.title = '',
  });

  final TrainingSource source;
  final TrainingPicture picture;
  final Future<Uint8List> image;

  /// The classes other pictures use, offered first.
  final List<String> classes;
  final String title;

  @override
  State<LabelPage> createState() => _LabelPageState();
}

class _LabelPageState extends State<LabelPage> {
  late List<TrainingBox> _boxes = [...widget.picture.boxes];
  late final List<String> _classes = {
    ...widget.classes,
    for (final b in widget.picture.boxes) b.label,
  }.toList();
  int? _selected;
  Offset? _start;
  Rect? _drawing;
  bool _changed = false, _saving = false;

  Rect _rect(Offset a, Offset b) => Rect.fromLTRB(
    a.dx < b.dx ? a.dx : b.dx,
    a.dy < b.dy ? a.dy : b.dy,
    a.dx < b.dx ? b.dx : a.dx,
    a.dy < b.dy ? b.dy : a.dy,
  );

  Offset _norm(Offset p, Size size) => Offset(
    (p.dx / size.width).clamp(0.0, 1.0),
    (p.dy / size.height).clamp(0.0, 1.0),
  );

  Future<void> _finish() async {
    final d = _drawing;
    setState(() {
      _drawing = null;
      _start = null;
    });
    if (d == null || d.width < 0.01 || d.height < 0.01) return;
    final name = await _askClass();
    if (name == null || !mounted) return;
    setState(() {
      _boxes = [..._boxes, TrainingBox(name, d)];
      if (!_classes.contains(name)) _classes.add(name);
      _selected = _boxes.length - 1;
      _changed = true;
    });
  }

  Future<String?> _askClass() {
    final text = TextEditingController(
      text: _selected != null && _selected! < _boxes.length
          ? _boxes[_selected!].label
          : _classes.lastOrNull ?? '',
    );
    return showDialog<String>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('What is in the box?'),
        content: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (_classes.isNotEmpty)
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final c in _classes)
                    ActionChip(
                      label: Text(c),
                      onPressed: () => Navigator.pop(context, c),
                    ),
                ],
              ),
            const SizedBox(height: 8),
            TextField(
              controller: text,
              autofocus: true,
              style: AmaxType.field,
              maxLength: 40,
              decoration: const InputDecoration(
                labelText: 'Name',
                hintText: 'Such as "forklift"',
                counterText: '',
              ),
              onSubmitted: (v) =>
                  Navigator.pop(context, v.trim().toLowerCase()),
            ),
          ],
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () =>
                Navigator.pop(context, text.text.trim().toLowerCase()),
            child: const Text('Add'),
          ),
        ],
      ),
    ).then((v) => v == null || v.isEmpty ? null : v);
  }

  void _tap(Offset p) {
    // The smallest box under the tap, so boxes inside others can be
    // picked.
    int? hit;
    for (var i = 0; i < _boxes.length; i++) {
      final b = _boxes[i].box;
      if (b.contains(p) &&
          (hit == null ||
              b.width * b.height <
                  _boxes[hit].box.width * _boxes[hit].box.height)) {
        hit = i;
      }
    }
    setState(() => _selected = hit);
  }

  Future<void> _save() async {
    setState(() => _saving = true);
    try {
      await widget.source.setTrainingBoxes(widget.picture.id, _boxes);
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (mounted) {
        setState(() => _saving = false);
        _snack(context, _message(e));
      }
    }
  }

  Future<void> _deletePicture() async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Delete this picture?'),
        content: const Text(
          'It and its boxes leave the training set. This cannot be undone.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep picture'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Delete picture'),
          ),
        ],
      ),
    );
    if (ok != true || !mounted) return;
    try {
      await widget.source.deleteTrainingPicture(widget.picture.id);
      if (mounted) Navigator.pop(context);
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  @override
  Widget build(BuildContext context) {
    final sel = _selected;
    return PopScope(
      canPop: !_changed,
      onPopInvokedWithResult: (didPop, _) async {
        if (didPop) return;
        final leave = await showDialog<bool>(
          context: context,
          builder: (context) => AlertDialog(
            title: const Text('Leave without saving the boxes?'),
            actions: [
              TextButton(
                onPressed: () => Navigator.pop(context, false),
                child: const Text('Stay'),
              ),
              FilledButton(
                onPressed: () => Navigator.pop(context, true),
                child: const Text('Leave'),
              ),
            ],
          ),
        );
        if (leave == true && context.mounted) {
          setState(() => _changed = false);
          Navigator.pop(context);
        }
      },
      child: Scaffold(
        appBar: AppBar(
          title: Text(widget.title.isEmpty ? 'Label picture' : widget.title),
          actions: [
            if (sel != null) ...[
              TextButton.icon(
                onPressed: () async {
                  final name = await _askClass();
                  if (name == null || !mounted) return;
                  setState(() {
                    _boxes = [
                      for (var i = 0; i < _boxes.length; i++)
                        i == sel ? TrainingBox(name, _boxes[i].box) : _boxes[i],
                    ];
                    _changed = true;
                  });
                },
                icon: const Icon(Icons.edit_outlined),
                label: const Text('Rename'),
              ),
              TextButton.icon(
                onPressed: () => setState(() {
                  _boxes = [..._boxes]..removeAt(sel);
                  _selected = null;
                  _changed = true;
                }),
                icon: const Icon(Icons.delete_outline),
                label: const Text('Remove box'),
              ),
            ],
            IconButton(
              tooltip: 'Delete picture',
              onPressed: _deletePicture,
              icon: const Icon(Icons.delete_forever_outlined),
            ),
            const SizedBox(width: 8),
            FilledButton(
              onPressed: _saving ? null : _save,
              child: const Text('Save'),
            ),
            const SizedBox(width: 12),
          ],
        ),
        body: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.fromLTRB(16, 12, 16, 4),
              child: Text(
                'Drag to draw a box around each thing to find, tight to its '
                'edges. Tap a box to rename or remove it.',
                style: Theme.of(context).textTheme.bodyMedium,
              ),
            ),
            Expanded(
              child: Padding(
                padding: const EdgeInsets.all(16),
                child: FutureBuilder<Uint8List>(
                  future: widget.image,
                  builder: (context, snap) {
                    if (snap.hasError) {
                      return EmptyState(
                        icon: Icons.broken_image_outlined,
                        title: 'Could not load the picture',
                        message: _message(snap.error!),
                      );
                    }
                    if (!snap.hasData) {
                      return const Center(child: CircularProgressIndicator());
                    }
                    final p = widget.picture;
                    final aspect = p.width > 0 && p.height > 0
                        ? p.width / p.height
                        : 16 / 9;
                    return Center(
                      child: AspectRatio(
                        aspectRatio: aspect,
                        child: LayoutBuilder(
                          builder: (context, box) {
                            final size = box.biggest;
                            return GestureDetector(
                              onTapUp: (d) =>
                                  _tap(_norm(d.localPosition, size)),
                              // The box starts where the finger came
                              // down, not where the drag was noticed.
                              onPanDown: (d) =>
                                  _start = _norm(d.localPosition, size),
                              onPanStart: (d) => setState(() {
                                _start ??= _norm(d.localPosition, size);
                                _drawing = Rect.fromPoints(_start!, _start!);
                              }),
                              onPanUpdate: (d) => setState(
                                () => _drawing = _rect(
                                  _start!,
                                  _norm(d.localPosition, size),
                                ),
                              ),
                              onPanEnd: (_) => _finish(),
                              child: _BoxedPicture(
                                image: snap.data!,
                                picture: p,
                                boxes: _boxes,
                                selected: _selected,
                                drawing: _drawing,
                              ),
                            );
                          },
                        ),
                      ),
                    );
                  },
                ),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
