import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import '../api/client.dart';
import '../api/models.dart';

/// Opens a camera's own web page in the browser.
typedef OpenWebPage = Future<bool> Function(Uri page);

Future<bool> _launch(Uri page) =>
    launchUrl(page, mode: LaunchMode.externalApplication);

/// The camera's own picture and stream settings, read from and written to
/// the camera through the server.
class CameraDeviceDialog extends StatefulWidget {
  const CameraDeviceDialog({
    super.key,
    required this.source,
    required this.camera,
    this.openWebPage = _launch,
  });

  final CameraDeviceSource source;
  final Camera camera;
  final OpenWebPage openWebPage;

  @override
  State<CameraDeviceDialog> createState() => _CameraDeviceDialogState();
}

class _CameraDeviceDialogState extends State<CameraDeviceDialog> {
  CameraDeviceSettings? _settings;
  String? _loadError;

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() => _loadError = null);
    try {
      final s = await widget.source.cameraSettings(widget.camera.id);
      if (mounted) setState(() => _settings = s);
    } catch (e) {
      if (mounted) setState(() => _loadError = '$e');
    }
  }

  @override
  Widget build(BuildContext context) {
    final s = _settings;
    final page = s == null || s.webPage.isEmpty
        ? null
        : Uri.tryParse(s.webPage);
    return Dialog(
      clipBehavior: Clip.antiAlias,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 720, maxHeight: 760),
        child: DefaultTabController(
          length: 2,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Padding(
                padding: const EdgeInsets.fromLTRB(24, 20, 24, 4),
                child: Text(
                  'Picture and streams: ${widget.camera.name}',
                  style: Theme.of(context).textTheme.titleLarge,
                ),
              ),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: 24),
                child: Text(
                  'These settings are kept in the camera itself.',
                  style: Theme.of(context).textTheme.bodySmall,
                ),
              ),
              const TabBar(
                tabs: [
                  Tab(text: 'Picture'),
                  Tab(text: 'Streams'),
                ],
              ),
              Flexible(
                child: _loadError != null
                    ? _Message(
                        text: 'Could not read the camera: $_loadError',
                        onRetry: _load,
                      )
                    : s == null
                    ? const Padding(
                        padding: EdgeInsets.all(48),
                        child: Center(child: CircularProgressIndicator()),
                      )
                    : TabBarView(
                        children: [
                          s.picture == null
                              ? _Message(text: s.pictureError)
                              : _PictureTab(
                                  source: widget.source,
                                  cameraId: widget.camera.id,
                                  picture: s.picture!,
                                  options: s.pictureOptions,
                                ),
                          s.streams.isEmpty
                              ? _Message(
                                  text: s.streamsError.isEmpty
                                      ? 'The camera did not list its streams.'
                                      : s.streamsError,
                                )
                              : _StreamsTab(
                                  source: widget.source,
                                  cameraId: widget.camera.id,
                                  streams: s.streams,
                                ),
                        ],
                      ),
              ),
              const Divider(height: 1),
              Padding(
                padding: const EdgeInsets.fromLTRB(16, 8, 16, 8),
                child: Row(
                  children: [
                    if (page != null)
                      TextButton.icon(
                        onPressed: () => widget.openWebPage(page),
                        icon: const Icon(Icons.open_in_new),
                        label: const Text('Open camera web page'),
                      ),
                    const Spacer(),
                    TextButton(
                      onPressed: () => Navigator.pop(context),
                      child: const Text('Close'),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

class _Message extends StatelessWidget {
  const _Message({required this.text, this.onRetry});
  final String text;
  final VoidCallback? onRetry;

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.all(32),
    child: Column(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          text.isEmpty ? 'The camera did not give these settings.' : text,
          textAlign: TextAlign.center,
        ),
        if (onRetry != null) ...[
          const SizedBox(height: 12),
          OutlinedButton(onPressed: onRetry, child: const Text('Try again')),
        ],
      ],
    ),
  );
}

/// Shows a camera's answer to a change.
mixin _Applying<T extends StatefulWidget> on State<T> {
  bool busy = false;

  Future<void> apply(Future<void> Function() call, String done) async {
    setState(() => busy = true);
    final messenger = ScaffoldMessenger.maybeOf(context);
    try {
      await call();
      messenger?.showSnackBar(SnackBar(content: Text(done)));
    } catch (e) {
      messenger?.showSnackBar(SnackBar(content: Text('$e')));
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }
}

class _PictureTab extends StatefulWidget {
  const _PictureTab({
    required this.source,
    required this.cameraId,
    required this.picture,
    required this.options,
  });

  final CameraDeviceSource source;
  final int cameraId;
  final PictureSettings picture;
  final PictureOptions options;

  @override
  State<_PictureTab> createState() => _PictureTabState();
}

class _PictureTabState extends State<_PictureTab>
    with _Applying, AutomaticKeepAliveClientMixin {
  late double? _brightness = widget.picture.brightness;
  late double? _contrast = widget.picture.contrast;
  late double? _saturation = widget.picture.saturation;
  late double? _sharpness = widget.picture.sharpness;
  late String _irCut = widget.picture.irCut;
  late String _wdr = widget.picture.wdr;
  late double? _wdrLevel = widget.picture.wdrLevel;
  late String _backlight = widget.picture.backlight;

  @override
  bool get wantKeepAlive => true;

  PictureSettings get _change {
    final p = widget.picture;
    T? diff<T>(T? now, T? was) => now == was ? null : now;
    String changed(String now, String was) => now == was ? '' : now;
    return PictureSettings(
      brightness: diff(_brightness, p.brightness),
      contrast: diff(_contrast, p.contrast),
      saturation: diff(_saturation, p.saturation),
      sharpness: diff(_sharpness, p.sharpness),
      irCut: changed(_irCut, p.irCut),
      // The level goes with the mode, so send both when either changed.
      wdr: _wdr != p.wdr || _wdrLevel != p.wdrLevel ? _wdr : '',
      wdrLevel: _wdr != p.wdr || _wdrLevel != p.wdrLevel ? _wdrLevel : null,
      backlight: changed(_backlight, p.backlight),
    );
  }

  Widget _slider(
    String label,
    double? value,
    SettingRange? range,
    ValueChanged<double> onChanged,
  ) {
    if (value == null || range == null) return const SizedBox.shrink();
    final v = value.clamp(range.min, range.max).toDouble();
    return Row(
      children: [
        SizedBox(width: 130, child: Text(label)),
        Expanded(
          child: Slider(
            value: v,
            min: range.min,
            max: range.max,
            label: v.round().toString(),
            divisions: (range.max - range.min) <= 200
                ? (range.max - range.min).round()
                : null,
            onChanged: busy ? null : onChanged,
          ),
        ),
        SizedBox(
          width: 44,
          child: Text(v.round().toString(), textAlign: TextAlign.end),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    super.build(context);
    final o = widget.options;
    const dayNight = {'ON': 'Day', 'OFF': 'Night', 'AUTO': 'Auto'};
    final irModes = [
      for (final m in o.irCut)
        if (dayNight.containsKey(m)) m,
    ];
    return ListView(
      padding: const EdgeInsets.fromLTRB(24, 16, 24, 16),
      children: [
        _slider(
          'Brightness',
          _brightness,
          o.brightness,
          (v) => setState(() => _brightness = v.roundToDouble()),
        ),
        _slider(
          'Contrast',
          _contrast,
          o.contrast,
          (v) => setState(() => _contrast = v.roundToDouble()),
        ),
        _slider(
          'Colour',
          _saturation,
          o.saturation,
          (v) => setState(() => _saturation = v.roundToDouble()),
        ),
        _slider(
          'Sharpness',
          _sharpness,
          o.sharpness,
          (v) => setState(() => _sharpness = v.roundToDouble()),
        ),
        if (irModes.length > 1 && _irCut.isNotEmpty) ...[
          const SizedBox(height: 12),
          Row(
            children: [
              const SizedBox(width: 130, child: Text('Day and night')),
              Expanded(
                child: SegmentedButton<String>(
                  segments: [
                    for (final m in irModes)
                      ButtonSegment(value: m, label: Text(dayNight[m]!)),
                  ],
                  selected: {_irCut},
                  onSelectionChanged: busy
                      ? null
                      : (v) => setState(() => _irCut = v.first),
                ),
              ),
            ],
          ),
        ],
        if (o.wdr.contains('ON') && o.wdr.contains('OFF') && _wdr.isNotEmpty)
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Wide dynamic range'),
            subtitle: const Text('Evens out bright windows and dark corners.'),
            value: _wdr == 'ON',
            onChanged: busy
                ? null
                : (on) => setState(() => _wdr = on ? 'ON' : 'OFF'),
          ),
        if (_wdr == 'ON')
          _slider(
            'Level',
            _wdrLevel,
            o.wdrLevel,
            (v) => setState(() => _wdrLevel = v.roundToDouble()),
          ),
        if (o.backlight.contains('ON') &&
            o.backlight.contains('OFF') &&
            _backlight.isNotEmpty)
          SwitchListTile(
            contentPadding: EdgeInsets.zero,
            title: const Text('Backlight compensation'),
            subtitle: const Text('Brightens people against a bright light.'),
            value: _backlight == 'ON',
            onChanged: busy
                ? null
                : (on) => setState(() => _backlight = on ? 'ON' : 'OFF'),
          ),
        const SizedBox(height: 16),
        Align(
          alignment: Alignment.centerRight,
          child: FilledButton(
            onPressed: busy || _change.toJson().isEmpty
                ? null
                : () => apply(
                    () => widget.source.setPicture(widget.cameraId, _change),
                    'Picture settings saved in the camera.',
                  ),
            child: const Text('Save picture settings'),
          ),
        ),
      ],
    );
  }
}

class _StreamsTab extends StatelessWidget {
  const _StreamsTab({
    required this.source,
    required this.cameraId,
    required this.streams,
  });

  final CameraDeviceSource source;
  final int cameraId;
  final List<StreamSettings> streams;

  @override
  Widget build(BuildContext context) => ListView(
    padding: const EdgeInsets.fromLTRB(24, 16, 24, 16),
    children: [
      Text(
        'Changing a stream restarts its live video and recording for a few '
        'seconds.',
        style: Theme.of(context).textTheme.bodySmall,
      ),
      const SizedBox(height: 8),
      for (final s in streams)
        _StreamCard(source: source, cameraId: cameraId, stream: s),
    ],
  );
}

class _StreamCard extends StatefulWidget {
  const _StreamCard({
    required this.source,
    required this.cameraId,
    required this.stream,
  });

  final CameraDeviceSource source;
  final int cameraId;
  final StreamSettings stream;

  @override
  State<_StreamCard> createState() => _StreamCardState();
}

class _StreamCardState extends State<_StreamCard> with _Applying {
  late (int, int) _size = (widget.stream.width, widget.stream.height);
  late double _fps = widget.stream.frameRate.toDouble();
  late final _bitrate = TextEditingController(
    text: widget.stream.bitrate > 0 ? '${widget.stream.bitrate}' : '',
  );
  late final _gop = TextEditingController(
    text: widget.stream.gop > 0 ? '${widget.stream.gop}' : '',
  );

  @override
  void dispose() {
    _bitrate.dispose();
    _gop.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final s = widget.stream;
    final bitrate = int.tryParse(_bitrate.text.trim()) ?? 0;
    final gop = int.tryParse(_gop.text.trim()) ?? 0;
    final sizeChanged = _size != (s.width, s.height);
    await apply(
      () => widget.source.setStream(
        widget.cameraId,
        s.token,
        width: sizeChanged ? _size.$1 : 0,
        height: sizeChanged ? _size.$2 : 0,
        frameRate: _fps.round() != s.frameRate ? _fps.round() : 0,
        bitrate: bitrate != s.bitrate ? bitrate : 0,
        gop: gop != s.gop ? gop : 0,
      ),
      '${s.name.isEmpty ? 'Stream' : s.name} saved in the camera.',
    );
  }

  @override
  Widget build(BuildContext context) {
    final s = widget.stream;
    final theme = Theme.of(context);
    final sizes = {...s.sizes, (s.width, s.height)}.toList()
      ..sort((a, b) => (b.$1 * b.$2).compareTo(a.$1 * a.$2));
    final fps = s.frameRates;
    return Card(
      margin: const EdgeInsets.only(top: 12),
      child: Padding(
        padding: const EdgeInsets.all(16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Text(
                  s.name.isEmpty ? s.token : s.name,
                  style: theme.textTheme.titleMedium,
                ),
                const SizedBox(width: 8),
                Chip(label: Text(s.encoding)),
                const Spacer(),
                Text(
                  '${s.width} × ${s.height}, ${s.frameRate} fps',
                  style: theme.textTheme.bodySmall,
                ),
              ],
            ),
            const SizedBox(height: 12),
            DropdownButtonFormField<(int, int)>(
              isExpanded: true,
              initialValue: _size,
              decoration: const InputDecoration(labelText: 'Picture size'),
              items: [
                for (final z in sizes)
                  DropdownMenuItem(
                    value: z,
                    child: Text('${z.$1} × ${z.$2}${_label(z)}'),
                  ),
              ],
              onChanged: busy || sizes.length < 2
                  ? null
                  : (v) => setState(() => _size = v!),
            ),
            if (fps != null && s.frameRate > 0) ...[
              const SizedBox(height: 12),
              Row(
                children: [
                  const SizedBox(width: 110, child: Text('Frame rate')),
                  Expanded(
                    child: Slider(
                      value: _fps.clamp(fps.min, fps.max).toDouble(),
                      min: fps.min,
                      max: fps.max,
                      divisions: (fps.max - fps.min).round().clamp(1, 120),
                      label: '${_fps.round()}',
                      onChanged: busy
                          ? null
                          : (v) => setState(() => _fps = v.roundToDouble()),
                    ),
                  ),
                  SizedBox(
                    width: 56,
                    child: Text(
                      '${_fps.round()} fps',
                      textAlign: TextAlign.end,
                    ),
                  ),
                ],
              ),
            ],
            const SizedBox(height: 12),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _bitrate,
                    enabled: !busy,
                    keyboardType: TextInputType.number,
                    decoration: InputDecoration(
                      labelText: 'Bitrate limit (kbit/s)',
                      helperText: s.bitrates == null
                          ? null
                          : '${s.bitrates!.min.round()} to '
                                '${s.bitrates!.max.round()}',
                    ),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: TextField(
                    controller: _gop,
                    enabled: !busy && (s.gop > 0 || s.gops != null),
                    keyboardType: TextInputType.number,
                    decoration: InputDecoration(
                      labelText: 'Key frame every (frames)',
                      helperText: s.gops == null
                          ? null
                          : '${s.gops!.min.round()} to ${s.gops!.max.round()}',
                    ),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 12),
            Align(
              alignment: Alignment.centerRight,
              child: FilledButton.tonal(
                onPressed: busy ? null : _save,
                child: const Text('Save stream'),
              ),
            ),
          ],
        ),
      ),
    );
  }

  static String _label((int, int) z) {
    final h = z.$2;
    if (h >= 2160) return '  (4K)';
    if (h >= 1520) return '  (4 MP)';
    if (h >= 1080) return '  (1080p)';
    if (h >= 720) return '  (720p)';
    return '';
  }
}
