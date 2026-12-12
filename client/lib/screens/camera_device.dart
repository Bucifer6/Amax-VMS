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
                    ? CameraMessage(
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
                              ? CameraMessage(text: s.pictureError)
                              : CameraPictureForm(
                                  source: widget.source,
                                  cameraId: widget.camera.id,
                                  picture: s.picture!,
                                  options: s.pictureOptions,
                                ),
                          s.streams.isEmpty
                              ? CameraMessage(
                                  text: s.streamsError.isEmpty
                                      ? 'The camera did not list its streams.'
                                      : s.streamsError,
                                )
                              : CameraStreamsForm(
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

class CameraMessage extends StatelessWidget {
  const CameraMessage({super.key, required this.text, this.onRetry});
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

class CameraPictureForm extends StatefulWidget {
  const CameraPictureForm({
    super.key,
    required this.source,
    required this.cameraId,
    required this.picture,
    required this.options,
    this.padding = const EdgeInsets.fromLTRB(24, 16, 24, 16),
    this.leading = const [],
  });

  final CameraDeviceSource source;
  final int cameraId;
  final PictureSettings picture;
  final PictureOptions options;
  final EdgeInsets padding;

  /// Shown above the picture settings, in the same scrolling list.
  final List<Widget> leading;

  @override
  State<CameraPictureForm> createState() => _CameraPictureFormState();
}

class _CameraPictureFormState extends State<CameraPictureForm>
    with _Applying, AutomaticKeepAliveClientMixin {
  late double? _brightness = widget.picture.brightness;
  late double? _contrast = widget.picture.contrast;
  late double? _saturation = widget.picture.saturation;
  late double? _sharpness = widget.picture.sharpness;
  late String _irCut = widget.picture.irCut;
  late String _wdr = widget.picture.wdr;
  late double? _wdrLevel = widget.picture.wdrLevel;
  late String _backlight = widget.picture.backlight;
  late String _whiteBalance = widget.picture.whiteBalance;
  late String _stabilization = widget.picture.stabilization;
  late String _defog = widget.picture.defog;
  late String _tone = widget.picture.tone;
  late double? _noise = widget.picture.noiseReduction;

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
      whiteBalance: changed(_whiteBalance, p.whiteBalance),
      stabilization: changed(_stabilization, p.stabilization),
      defog: changed(_defog, p.defog),
      tone: changed(_tone, p.tone),
      noiseReduction: diff(_noise, p.noiseReduction),
    );
  }

  /// A row of buttons for a mode the camera offers more than one of;
  /// [names] gives the modes shown and their words.
  Widget _modes(
    String label,
    String value,
    List<String> offered,
    Map<String, String> names,
    ValueChanged<String> onChanged, {
    Key? key,
  }) {
    String? match(String m) =>
        names.keys.where((k) => k.toUpperCase() == m.toUpperCase()).firstOrNull;
    final shown = [
      for (final m in offered)
        if (match(m) != null) m,
    ];
    if (shown.length < 2 || value.isEmpty) return const SizedBox.shrink();
    final selected = shown
        .where((m) => m.toUpperCase() == value.toUpperCase())
        .toSet();
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Row(
        children: [
          SizedBox(width: _labelWidth, child: Text(label)),
          Expanded(
            child: SegmentedButton<String>(
              key: key,
              showSelectedIcon: false,
              emptySelectionAllowed: true,
              style: const ButtonStyle(visualDensity: VisualDensity.compact),
              segments: [
                for (final m in shown)
                  ButtonSegment(value: m, label: Text(names[match(m)]!)),
              ],
              selected: selected,
              onSelectionChanged: busy
                  ? null
                  : (v) {
                      if (v.isNotEmpty) onChanged(v.first);
                    },
            ),
          ),
        ],
      ),
    );
  }

  static const _labelWidth = 120.0;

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
        SizedBox(width: _labelWidth, child: Text(label)),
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
      padding: widget.padding,
      children: [
        ...widget.leading,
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
              const SizedBox(width: _labelWidth, child: Text('Day and night')),
              Expanded(
                child: SegmentedButton<String>(
                  style: const ButtonStyle(
                    visualDensity: VisualDensity.compact,
                  ),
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
            dense: true,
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
            dense: true,
            contentPadding: EdgeInsets.zero,
            title: const Text('Backlight compensation'),
            subtitle: const Text('Brightens people against a bright light.'),
            value: _backlight == 'ON',
            onChanged: busy
                ? null
                : (on) => setState(() => _backlight = on ? 'ON' : 'OFF'),
          ),
        _modes('White balance', _whiteBalance, o.whiteBalance, const {
          'AUTO': 'Auto',
          'MANUAL': 'Hold',
        }, (v) => setState(() => _whiteBalance = v)),
        _modes('Stabilisation', _stabilization, o.stabilization, const {
          'OFF': 'Off',
          'ON': 'On',
          'AUTO': 'Auto',
        }, (v) => setState(() => _stabilization = v)),
        _modes(
          'Defog',
          _defog,
          o.defog,
          const {'OFF': 'Off', 'ON': 'On', 'AUTO': 'Auto'},
          (v) => setState(() => _defog = v),
          key: const ValueKey('picture-defog'),
        ),
        _modes('Tone balance', _tone, o.tone, const {
          'OFF': 'Off',
          'ON': 'On',
          'AUTO': 'Auto',
        }, (v) => setState(() => _tone = v)),
        if (o.noiseReduction != null && _noise != null)
          _slider(
            'Noise reduction',
            _noise! * 100,
            const SettingRange(0, 100),
            (v) => setState(() => _noise = v.roundToDouble() / 100),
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

/// The stream a camera's video is recorded from: its largest one, as the
/// server picks it (Motion JPEG only when there is nothing else).
String recordedStreamToken(List<StreamSettings> streams) {
  if (streams.isEmpty) return '';
  final pool = streams.where((s) => !s.encoding.toUpperCase().contains('JPEG'));
  final list = pool.isEmpty ? streams : pool.toList();
  return list
      .reduce((a, b) => a.width * a.height >= b.width * b.height ? a : b)
      .token;
}

/// The stream small live tiles, phones and remote viewing use: the
/// camera's smallest, as the server picks it; "" when it has only one.
String liveStreamToken(List<StreamSettings> streams) {
  final pool = streams
      .where((s) => !s.encoding.toUpperCase().contains('JPEG'))
      .toList();
  if (pool.length < 2) return '';
  final rec = recordedStreamToken(streams);
  final small = pool.reduce(
    (a, b) => a.width * a.height < b.width * b.height ? a : b,
  );
  final big = pool.firstWhere((s) => s.token == rec, orElse: () => small);
  return small.token == rec ||
          small.width * small.height >= big.width * big.height
      ? ''
      : small.token;
}

/// A bandwidth in words: 2.60 Mbit/s, or 800 kbit/s.
String bandwidthText(int kbps) => kbps >= 1000
    ? '${(kbps / 1000).toStringAsFixed(2)} Mbit/s'
    : '$kbps kbit/s';

/// Every stream of a camera, as its compression and image rate settings:
/// format, image rate, quality, bit rate, resolution and key frames.
class CameraStreamsForm extends StatelessWidget {
  const CameraStreamsForm({
    super.key,
    required this.source,
    required this.cameraId,
    required this.streams,
    this.onApplyToOthers,
    this.padding = const EdgeInsets.fromLTRB(24, 16, 24, 16),
  });

  final CameraDeviceSource source;
  final int cameraId;
  final List<StreamSettings> streams;
  final EdgeInsets padding;

  /// Copies the recorded stream's settings to other cameras; null hides
  /// the button.
  final void Function(StreamSettings recorded)? onApplyToOthers;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final recorded = recordedStreamToken(streams);
    final total = streams.fold<int>(0, (n, s) => n + s.bitrate);
    final rec = streams.where((s) => s.token == recorded).firstOrNull;
    final liveToken = liveStreamToken(streams);
    final live = streams.where((s) => s.token == liveToken).firstOrNull;
    final more = [
      for (final s in streams)
        if (s.token != recorded && s.token != liveToken) s,
    ];
    return ListView(
      padding: padding,
      children: [
        Center(
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: 760),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Wrap(
                  spacing: 24,
                  runSpacing: 8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    if (total > 0)
                      Text(
                        'Total camera bandwidth: ${bandwidthText(total)} at most',
                        key: const ValueKey('total-bandwidth'),
                        style: theme.textTheme.titleSmall,
                      ),
                    if (onApplyToOthers != null && rec != null)
                      OutlinedButton.icon(
                        key: const ValueKey('streams-apply-others'),
                        onPressed: () => onApplyToOthers!(rec),
                        icon: const Icon(Icons.copy_all_outlined),
                        label: const Text('Apply to other cameras…'),
                      ),
                  ],
                ),
                const SizedBox(height: 8),
                Text(
                  'Amax VMS records the main stream and uses the live '
                  'stream for small tiles, phones and remote viewing. '
                  'Changing a stream restarts its video for a few seconds.',
                  style: theme.textTheme.bodySmall,
                ),
                if (rec != null)
                  _StreamCard(
                    source: source,
                    cameraId: cameraId,
                    stream: rec,
                    recorded: true,
                    role: 'Main stream',
                  ),
                if (live != null)
                  _StreamCard(
                    source: source,
                    cameraId: cameraId,
                    stream: live,
                    role: 'Live stream',
                  ),
                if (more.isNotEmpty)
                  Card(
                    margin: const EdgeInsets.only(top: 12),
                    clipBehavior: Clip.antiAlias,
                    child: ExpansionTile(
                      key: const ValueKey('more-streams'),
                      title: Text('More streams (${more.length})'),
                      subtitle: const Text(
                        'Other streams the camera offers. Amax VMS does not '
                        'use them.',
                      ),
                      childrenPadding: const EdgeInsets.fromLTRB(8, 0, 8, 8),
                      children: [
                        for (final s in more)
                          _StreamCard(
                            source: source,
                            cameraId: cameraId,
                            stream: s,
                          ),
                      ],
                    ),
                  ),
              ],
            ),
          ),
        ),
      ],
    );
  }
}

class _StreamCard extends StatefulWidget {
  const _StreamCard({
    required this.source,
    required this.cameraId,
    required this.stream,
    this.recorded = false,
    this.role = '',
  });

  final CameraDeviceSource source;
  final int cameraId;
  final StreamSettings stream;

  /// What Amax VMS uses the stream for: "Main stream", "Live stream" or
  /// "" for one it doesn't use.
  final String role;

  /// True for the stream the server records.
  final bool recorded;

  @override
  State<_StreamCard> createState() => _StreamCardState();
}

class _StreamCardState extends State<_StreamCard> with _Applying {
  late (int, int) _size = (widget.stream.width, widget.stream.height);
  late double _fps = widget.stream.frameRate.toDouble();
  late double? _quality = widget.stream.quality;
  late final _bitrate = TextEditingController(
    text: widget.stream.bitrate > 0 ? '${widget.stream.bitrate}' : '',
  );
  late final _gop = TextEditingController(
    text: widget.stream.gop > 0 ? '${widget.stream.gop}' : '',
  );

  @override
  void initState() {
    super.initState();
    // The key frame period follows what is typed.
    _gop.addListener(() => setState(() {}));
  }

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
        quality: _quality != s.quality ? _quality : null,
      ),
      '${s.name.isEmpty ? 'Stream' : s.name} saved in the camera.',
    );
  }

  /// Seconds between key frames, as "1.00 seconds".
  String? get _period {
    final gop = int.tryParse(_gop.text.trim()) ?? 0;
    final fps = _fps.round();
    if (gop <= 0 || fps <= 0) return null;
    final secs = (gop / fps).toStringAsFixed(2);
    return '$secs ${secs == '1.00' ? 'second' : 'seconds'}';
  }

  Widget _row(String label, Widget field, {String? trailing}) => Padding(
    padding: const EdgeInsets.only(top: 10),
    child: Row(
      children: [
        SizedBox(width: 120, child: Text(label)),
        Expanded(child: field),
        if (trailing != null)
          SizedBox(width: 64, child: Text(trailing, textAlign: TextAlign.end)),
      ],
    ),
  );

  @override
  Widget build(BuildContext context) {
    final s = widget.stream;
    final theme = Theme.of(context);
    final sizes = {...s.sizes, (s.width, s.height)}.toList()
      ..sort((a, b) => (b.$1 * b.$2).compareTo(a.$1 * a.$2));
    final full = s.fullSize;
    final fps = s.frameRates;
    final q = s.qualities;
    final belowFull = widget.recorded && _size != full;
    final period = _period;
    return Card(
      key: ValueKey('stream-${s.token}'),
      margin: const EdgeInsets.only(top: 12),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Wrap(
              spacing: 8,
              runSpacing: 4,
              crossAxisAlignment: WrapCrossAlignment.center,
              children: [
                Text(
                  widget.role.isNotEmpty
                      ? widget.role
                      : (s.name.isEmpty ? s.token : s.name),
                  style: theme.textTheme.titleMedium,
                ),
                if (widget.role.isNotEmpty)
                  Text(
                    '(${s.name.isEmpty ? s.token : s.name})',
                    style: theme.textTheme.bodySmall,
                  ),
                if (widget.recorded)
                  const Chip(
                    avatar: Icon(Icons.fiber_manual_record, size: 14),
                    label: Text('Recorded'),
                  ),
                Text(
                  '${s.width} × ${s.height}, ${s.frameRate} fps'
                  '${s.bitrate > 0 ? ', up to ${bandwidthText(s.bitrate)}' : ''}',
                  style: theme.textTheme.bodySmall,
                ),
              ],
            ),
            _row(
              'Format',
              Text(switch (s.encoding.toUpperCase()) {
                'H264' => 'H.264',
                'H265' => 'H.265',
                'JPEG' => 'Motion JPEG',
                final e => e,
              }),
            ),
            if (fps != null && s.frameRate > 0)
              _row(
                'Image rate',
                Slider(
                  value: _fps.clamp(fps.min, fps.max).toDouble(),
                  min: fps.min,
                  max: fps.max,
                  divisions: (fps.max - fps.min).round().clamp(1, 120),
                  label: '${_fps.round()}',
                  semanticFormatterCallback: (v) =>
                      '${v.round()} frames a second',
                  onChanged: busy
                      ? null
                      : (v) => setState(() => _fps = v.roundToDouble()),
                ),
                trailing: '${_fps.round()} fps',
              ),
            if (q != null && _quality != null)
              _row(
                'Image quality',
                DropdownButtonFormField<double>(
                  key: ValueKey('quality-${s.token}'),
                  isExpanded: true,
                  initialValue: _quality,
                  items: [
                    for (final v in {
                      for (var i = q.min.ceil(); i <= q.max.floor(); i++)
                        i.toDouble(),
                      _quality!,
                    }.toList()..sort())
                      DropdownMenuItem(
                        value: v,
                        child: Text(
                          '${v % 1 == 0 ? v.toInt() : v}'
                          '${v == q.max
                              ? ' (best)'
                              : v == q.min
                              ? ' (smallest files)'
                              : ''}',
                        ),
                      ),
                  ],
                  onChanged: busy ? null : (v) => setState(() => _quality = v),
                ),
              ),
            _row(
              'Max bit rate',
              TextField(
                controller: _bitrate,
                enabled: !busy,
                keyboardType: TextInputType.number,
                decoration: InputDecoration(
                  labelText: 'Max bit rate (kbit/s)',
                  helperText: s.bitrates == null
                      ? null
                      : '${s.bitrates!.min.round()} to '
                            '${s.bitrates!.max.round()}',
                ),
              ),
            ),
            _row(
              'Resolution',
              DropdownButtonFormField<(int, int)>(
                isExpanded: true,
                initialValue: _size,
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
            ),
            if (belowFull)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Material(
                  color: theme.colorScheme.errorContainer,
                  borderRadius: BorderRadius.circular(8),
                  child: Padding(
                    padding: const EdgeInsets.fromLTRB(12, 4, 4, 4),
                    child: Row(
                      children: [
                        Icon(
                          Icons.warning_amber_rounded,
                          color: theme.colorScheme.onErrorContainer,
                        ),
                        const SizedBox(width: 8),
                        Expanded(
                          child: Text(
                            'Recordings should be at full resolution: this '
                            'camera can do ${full.$1} × ${full.$2}.',
                            style: TextStyle(
                              color: theme.colorScheme.onErrorContainer,
                            ),
                          ),
                        ),
                        TextButton(
                          key: ValueKey('full-res-${s.token}'),
                          onPressed: busy
                              ? null
                              : () => setState(() => _size = full),
                          child: const Text('Use full resolution'),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            _row(
              'Keyframe interval',
              TextField(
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
              trailing: 'frames',
            ),
            if (period != null)
              _row(
                'Keyframe period',
                Text(period, key: ValueKey('period-${s.token}')),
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
