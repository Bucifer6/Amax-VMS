import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../ui/schedule_editor.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../ui/zones.dart';
import 'analytics_rules.dart';
import 'cameras.dart' show ApplyToCamerasDialog;
import 'motion_now.dart';

/// The settings of one camera that the server keeps, while an admin
/// changes them: name, group and location; recording; the server's own
/// analytics; and privacy zones. The camera settings page and the
/// compact camera dialog both edit one of these.
class CameraDraft extends ChangeNotifier {
  CameraDraft({
    required String name,
    required String group,
    String? location,
    this.groups = const [],
    bool recordingOff = false,
    this.mainStreamOnly = false,
    this.recordMode = '',
    this.preEvent = 0,
    this.postEvent = 0,
    int retentionDays = 0,
    int keepAllDays = 0,
    RuleSchedule? recordSchedule,
    Analytics? analytics,
    this.picture,
    this.objectDetection = false,
    this.defaultRetentionDays = 0,
    this.others = const [],
    this.templates = const [],
    String recordTemplate = '',
    this.privacyBefore,
    this.turn = 0,
    bool analyticsTuning = false,
    this.analyticsIntervalMs = 0,
    this.ownEvents,
    this.motionPreview,
  }) : initialGroup = group,
       _group = group,
       recording = !recordingOff,
       days = retentionDays,
       keepAll = keepAllDays,
       scheduled = recordSchedule != null,
       template = templates.contains(recordTemplate) ? recordTemplate : '',
       schedule =
           recordSchedule ??
           const RuleSchedule(
             days: [1, 2, 3, 4, 5],
             from: '18:00',
             to: '07:00',
           ),
       motion = analytics?.motion ?? false,
       objects = analytics?.objects ?? false,
       targets = analytics?.targets ?? const [],
       rules = analytics?.rules ?? const [],
       sensitivity = analytics?.sensitivity ?? 5,
       motionSeconds = analytics?.motionSeconds ?? 0,
       detectSensitivity = analytics?.detectSensitivity ?? 0,
       tuning = analyticsTuning || (analytics?.tuning ?? false),
       zones = analytics?.zones ?? const [],
       threshold = analytics?.threshold ?? 0,
       ignoreZones = analytics?.ignoreZones ?? const [],
       privacy = privacyBefore?.zones ?? const [],
       editsLocation = location != null {
    this.name.text = name;
    this.location.text = location ?? '';
    this.name.addListener(_touched);
    this.location.addListener(_touched);
  }

  /// A draft of a saved camera's settings.
  factory CameraDraft.of(
    Camera c, {
    List<String> groups = const [],
    Future<Uint8List> Function()? picture,
    bool objectDetection = false,
    int defaultRetentionDays = 0,
    List<Camera> others = const [],
    List<String> templates = const [],
    bool analyticsTuning = false,
    int analyticsIntervalMs = 0,
    Future<List<AlarmName>> Function()? ownEvents,
    MotionPreviewer? motionPreview,
  }) => CameraDraft(
    name: c.name,
    group: c.group,
    location: c.location,
    groups: groups,
    recordingOff: c.recordingOff,
    mainStreamOnly: c.mainStreamOnly,
    recordMode: c.recordMode,
    preEvent: c.preEventSeconds,
    postEvent: c.postEventSeconds,
    retentionDays: c.retentionDays,
    keepAllDays: c.keepAllDays,
    recordSchedule: c.recordSchedule,
    analytics: c.analytics,
    picture: picture,
    objectDetection: objectDetection,
    defaultRetentionDays: defaultRetentionDays,
    others: others,
    templates: templates,
    recordTemplate: c.recordTemplate,
    privacyBefore: c.privacy,
    turn: c.turn,
    analyticsTuning: analyticsTuning,
    analyticsIntervalMs: analyticsIntervalMs,
    ownEvents: ownEvents,
    motionPreview: motionPreview,
  );

  final name = TextEditingController();
  final location = TextEditingController();

  /// False when the location is not shown, so saving leaves it alone.
  final bool editsLocation;
  final String initialGroup;
  String _group;

  /// Groups already in use, offered as the user types.
  final List<String> groups;

  /// Loads a still picture, for drawing zones.
  final Future<Uint8List> Function()? picture;

  /// Loads the kinds and sources of alarm the camera sent in the last 30
  /// days, for "Events from the camera itself"; null hides them.
  final Future<List<AlarmName>> Function()? ownEvents;

  /// Tries the motion settings on the camera's pictures before they are
  /// saved, for "Motion now"; null shows none.
  final MotionPreviewer? motionPreview;

  /// How far the app turns the camera's picture. Zones and lines are
  /// drawn on the picture as the camera sends it, which says so when this
  /// is not 0. The settings page keeps it in step with the camera, as
  /// the picture can be turned while the page is open.
  int turn;

  /// Offers looking for people and vehicles, when the server can.
  final bool objectDetection;
  final int defaultRetentionDays;

  /// Other cameras the settings can also be applied to.
  final List<Camera> others;

  /// Names of the server's recording schedules.
  final List<String> templates;

  /// The camera's privacy zones as saved; null when none.
  final Privacy? privacyBefore;

  bool recording, scheduled, motion, objects;

  /// Records only the main (full resolution) stream, to save disk.
  bool mainStreamOnly;

  /// What video is kept: "" all, "motion" or "detections" (see
  /// [RecordMode]); and the seconds kept around events (0: default).
  String recordMode;
  int preEvent, postEvent;

  /// What detection looks for (empty: people, vehicles and site
  /// classes), and the enhanced analytics rules.
  List<String> targets;
  List<AnalyticsRule> rules;
  int days, keepAll, sensitivity;

  /// How long movement must last, in seconds, and how sure detection
  /// must be (1 to 10); 0 for the server's defaults.
  int motionSeconds, detectSensitivity;

  /// Whether the server can set [motionSeconds] and [detectSensitivity]:
  /// servers up to 0.20.0 can't.
  final bool tuning;

  /// How often the server's analytics look at a picture, in
  /// milliseconds; 0 when not known. With [motionSeconds] at 0, movement
  /// must last 2 pictures in a row.
  final int analyticsIntervalMs;
  String template;
  RuleSchedule schedule;
  List<Zone> zones, privacy;

  /// How much of the zones must change for motion, 1 to 10; 0 follows
  /// [sensitivity]. See [Analytics.threshold].
  int threshold;

  /// Areas to ignore, even inside a zone.
  List<Zone> ignoreZones;
  bool privacyChanged = false;
  Set<int> copyTo = {};

  /// What is wrong with the name or group; null when nothing.
  String? error;

  /// True once anything was changed.
  bool dirty = false;

  String get group => _group;
  set group(String v) {
    if (v == _group) return;
    _group = v;
    _touched();
  }

  void _touched() {
    if (!dirty) {
      dirty = true;
      notifyListeners();
    }
  }

  /// Changes something and redraws.
  void update(VoidCallback change) {
    change();
    dirty = true;
    notifyListeners();
  }

  /// The settings to save, or null (with [error] set) when the name or
  /// group is not right.
  CameraEdit? toEdit() {
    final n = name.text.trim();
    final g = _group.split('/').map((p) => p.trim()).join('/').trim();
    error = n.isEmpty
        ? 'Give the camera a name.'
        : g.isNotEmpty && g.split('/').any((p) => p.isEmpty)
        ? 'Each part of the group needs a name.'
        : null;
    notifyListeners();
    if (error != null) return null;
    return (
      name: n,
      group: g,
      location: editsLocation
          ? location.text.trim().split(RegExp(r'\s+')).join(' ')
          : null,
      recordingOff: !recording,
      mainStreamOnly: mainStreamOnly,
      recordMode: recordMode,
      preEventSeconds: preEvent,
      postEventSeconds: postEvent,
      retentionDays: days,
      keepAllDays: keepAll,
      recordSchedule: recording && scheduled ? schedule : null,
      recordTemplate: recording ? template : '',
      analytics: motion || objects ? analytics : null,
      privacy: privacyChanged ? privacy : null,
      copyTo: copyTo.isEmpty ? const <int>[] : (copyTo.toList()..sort()),
    );
  }

  /// The analytics settings as they stand.
  Analytics get analytics => Analytics(
    motion: motion,
    sensitivity: sensitivity,
    threshold: threshold,
    motionSeconds: motionSeconds,
    detectSensitivity: detectSensitivity,
    zones: zones,
    ignoreZones: ignoreZones,
    objects: objects,
    targets: targets,
    rules: rules,
  );

  /// Changes when a setting "Motion now" tries changes.
  String get motionKey => [
    sensitivity,
    threshold,
    motionSeconds,
    for (final z in [...zones, ...ignoreZones])
      z.points.map((p) => '${p.dx},${p.dy}').join(' '),
    zones.length,
  ].join('|');

  /// Whether the pixel motion settings are as a new camera's: the middle
  /// sensitivity, the threshold following it, and the whole picture.
  bool get motionDefaults =>
      sensitivity == 5 &&
      threshold == 0 &&
      zones.isEmpty &&
      ignoreZones.isEmpty;

  /// Puts the pixel motion settings back as a new camera's. Saved with
  /// the rest.
  void restoreMotionDefaults() => update(() {
    sensitivity = 5;
    threshold = 0;
    zones = const [];
    ignoreZones = const [];
  });

  Future<Uint8List>? _picture;
  int _pictureCount = 0;

  /// Changes each time the picture kept for the zone preview is taken
  /// again or forgotten, so the preview can load it again.
  int get pictureCount => _pictureCount;

  /// The camera's picture for the zone preview: kept, so the preview
  /// doesn't load it on every change. A failure is tried again next time.
  Future<Uint8List> loadPicture() {
    final kept = _picture;
    if (kept != null) return kept;
    final f = _picture = picture!();
    f.then(
      (_) {},
      onError: (Object _) {
        if (identical(_picture, f)) _picture = null;
      },
    );
    return f;
  }

  /// A new picture from the camera, for the zone editor each time it
  /// opens, as the picture may have changed since: turned on the camera,
  /// or day and night. The preview shows it too, or "No picture" when it
  /// fails, without asking the camera again.
  Future<Uint8List> newPicture() {
    final f = picture!();
    // The editor and the preview read the failure; this keeps it from
    // counting as unhandled before they do.
    f.then((_) {}, onError: (Object _) {});
    _picture = f;
    _pictureCount++;
    notifyListeners();
    return f;
  }

  /// Forgets the kept picture, so the preview takes a new one: when the
  /// Motion and AI settings are shown again, as the camera may have
  /// turned its picture meanwhile. Doesn't redraw.
  void forgetPicture() {
    if (_picture == null) return;
    _picture = null;
    _pictureCount++;
  }

  /// After a save: what was saved is now the starting point.
  void saved() {
    dirty = false;
    privacyChanged = false;
    copyTo = {};
    notifyListeners();
  }

  @override
  void dispose() {
    name.dispose();
    location.dispose();
    super.dispose();
  }
}

/// Builds again when the draft changes.
class _DraftBuilder extends StatelessWidget {
  const _DraftBuilder(this.draft, this.builder);
  final CameraDraft draft;
  final Widget Function(BuildContext context) builder;

  @override
  Widget build(BuildContext context) =>
      ListenableBuilder(listenable: draft, builder: (c, _) => builder(c));
}

/// Name, group and where the camera is.
class CameraGeneralFields extends StatelessWidget {
  const CameraGeneralFields({
    super.key,
    required this.draft,
    this.autofocus = false,
    this.showLocation = true,
  });

  final CameraDraft draft;
  final bool autofocus;
  final bool showLocation;

  @override
  Widget build(BuildContext context) => _DraftBuilder(
    draft,
    (context) => Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        TextField(
          key: const ValueKey('camera-name'),
          controller: draft.name,
          autofocus: autofocus,
          style: AmaxType.field,
          decoration: InputDecoration(
            labelText: 'Name',
            errorText: draft.error,
          ),
        ),
        const SizedBox(height: 16),
        Autocomplete<String>(
          initialValue: TextEditingValue(text: draft.initialGroup),
          optionsBuilder: (v) {
            final q = v.text.toLowerCase();
            return draft.groups.where(
              (g) => g.toLowerCase().contains(q) && g != v.text,
            );
          },
          onSelected: (g) => draft.group = g,
          fieldViewBuilder: (context, ctl, focus, onSubmit) => TextField(
            key: const ValueKey('camera-group'),
            controller: ctl,
            focusNode: focus,
            onChanged: (v) => draft.group = v,
            style: AmaxType.field,
            decoration: const InputDecoration(
              labelText: 'Group (optional)',
              helperText: 'Use / for areas within a site: Head office/Car park',
            ),
          ),
        ),
        if (showLocation) ...[
          const SizedBox(height: 16),
          TextField(
            key: const ValueKey('camera-location'),
            controller: draft.location,
            maxLength: 200,
            style: AmaxType.field,
            decoration: const InputDecoration(
              labelText: 'Location (optional)',
              helperText:
                  'Where it is fitted, such as Above the loading bay door',
              counterText: '',
            ),
          ),
        ],
      ],
    ),
  );
}

/// Whether and when the camera records, and how long video is kept.
class CameraRecordingFields extends StatelessWidget {
  const CameraRecordingFields({super.key, required this.draft});

  final CameraDraft draft;

  static const _choices = [1, 3, 7, 14, 30, 60, 90, 180, 365];
  static const _keepAllChoices = [1, 2, 3, 7, 14, 30];

  @override
  Widget build(BuildContext context) => _DraftBuilder(draft, (context) {
    final d = draft;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Record'),
          subtitle: Text(
            !d.recording
                ? 'Not recording; live video still works'
                : '${_modeText(d.recordMode)}, '
                      '${d.template.isNotEmpty
                          ? 'by the schedule “${d.template}”'
                          : d.scheduled
                          ? describeSchedule(d.schedule)
                          : 'all week'}',
          ),
          value: d.recording,
          onChanged: (v) => d.update(() => d.recording = v),
        ),
        if (d.recording) ...[
          const SizedBox(height: 4),
          SegmentedButton<String>(
            key: const ValueKey('record-mode'),
            showSelectedIcon: false,
            segments: const [
              ButtonSegment(
                value: RecordMode.motion,
                icon: Icon(Icons.directions_run),
                label: Text('On motion'),
              ),
              ButtonSegment(
                value: RecordMode.detections,
                icon: Icon(Icons.person_search),
                label: Text('On detections'),
              ),
              ButtonSegment(
                value: RecordMode.continuous,
                icon: Icon(Icons.fiber_manual_record),
                label: Text('All the time'),
              ),
            ],
            selected: {d.recordMode},
            onSelectionChanged: (v) => d.update(() => d.recordMode = v.first),
          ),
          Padding(
            padding: const EdgeInsets.fromLTRB(0, 6, 0, 8),
            child: Text(switch (d.recordMode) {
              RecordMode.motion =>
                'Keeps the video around motion, detections and alarms. '
                    'Needs the camera\'s own motion events or motion '
                    'detection on the server (Motion and AI).',
              RecordMode.detections =>
                'Keeps the video around people, vehicles and other '
                    'detections and alarms, not plain motion: for busy '
                    'scenes such as trees or traffic.',
              _ => 'Keeps all video. Uses the most disk.',
            }, style: Theme.of(context).textTheme.bodySmall),
          ),
          if (d.recordMode != RecordMode.continuous)
            Padding(
              padding: const EdgeInsets.only(bottom: 8),
              child: Row(
                children: [
                  Expanded(
                    child: _BufferField(
                      key: const ValueKey('pre-event'),
                      label: 'Keep before',
                      value: d.preEvent > 0
                          ? d.preEvent
                          : RecordMode.defaultPre,
                      choices: const [3, 5, 10, 15, 30, 60],
                      onChanged: (v) => d.update(() => d.preEvent = v),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: _BufferField(
                      key: const ValueKey('post-event'),
                      label: 'Keep after',
                      value: d.postEvent > 0
                          ? d.postEvent
                          : RecordMode.defaultPost,
                      choices: const [5, 10, 15, 30, 60, 120, 300],
                      onChanged: (v) => d.update(() => d.postEvent = v),
                    ),
                  ),
                ],
              ),
            ),
        ],
        if (d.recording && d.templates.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(bottom: 8),
            child: DropdownButtonFormField<String>(
              key: const ValueKey('record-template'),
              initialValue: d.template,
              isExpanded: true,
              decoration: const InputDecoration(
                labelText: 'Recording schedule',
              ),
              items: [
                const DropdownMenuItem(
                  value: '',
                  child: Text('Its own setting'),
                ),
                for (final t in d.templates)
                  DropdownMenuItem(value: t, child: Text(t)),
              ],
              onChanged: (v) => d.update(() => d.template = v ?? ''),
            ),
          ),
        if (d.recording)
          CheckboxListTile(
            key: const ValueKey('main-stream-only'),
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            title: const Text('Record the main stream only'),
            subtitle: const Text(
              'Recordings stay at full resolution; the low stream for '
              'small live tiles is not kept too. Saves some disk',
            ),
            value: d.mainStreamOnly,
            onChanged: (v) => d.update(() => d.mainStreamOnly = v ?? false),
          ),
        if (d.recording && d.template.isEmpty) ...[
          CheckboxListTile(
            contentPadding: EdgeInsets.zero,
            controlAffinity: ListTileControlAffinity.leading,
            title: const Text('Only at set times'),
            subtitle: const Text(
              'Outside them the camera does not record; live video still '
              'works',
            ),
            value: d.scheduled,
            onChanged: (v) => d.update(() => d.scheduled = v ?? false),
          ),
          if (d.scheduled)
            Padding(
              padding: const EdgeInsets.only(bottom: 16),
              child: ScheduleEditor(
                schedule: d.schedule,
                onChanged: (v) => d.update(() => d.schedule = v),
              ),
            ),
        ],
        DropdownButtonFormField<int>(
          initialValue: d.days,
          isExpanded: true,
          decoration: const InputDecoration(
            labelText: 'Keep recordings for',
            helperText:
                'Bookmarked recordings are kept until the bookmark is removed',
            helperMaxLines: 2,
          ),
          items: [
            DropdownMenuItem(
              value: 0,
              child: Text(
                d.defaultRetentionDays > 0
                    ? 'Server default (${daysText(d.defaultRetentionDays)})'
                    : 'Server default',
              ),
            ),
            for (final n in {
              ..._choices,
              if (d.days > 0) d.days,
            }.toList()..sort())
              DropdownMenuItem(value: n, child: Text(daysText(n))),
          ],
          onChanged: (v) => d.update(() => d.days = v ?? 0),
        ),
        const SizedBox(height: 16),
        DropdownButtonFormField<int>(
          key: const Key('keep-all'),
          initialValue: d.keepAll,
          isExpanded: true,
          decoration: const InputDecoration(
            labelText: 'Keep all video',
            helperText:
                'After this, only the minutes around alarms, motion, '
                'detections and bookmarks are kept, which saves disk space',
            helperMaxLines: 3,
          ),
          items: [
            const DropdownMenuItem(value: 0, child: Text('For the whole time')),
            for (final n in {
              ..._keepAllChoices,
              if (d.keepAll > 0) d.keepAll,
            }.toList()..sort())
              DropdownMenuItem(
                value: n,
                child: Text('For ${daysText(n)}, then only events'),
              ),
          ],
          onChanged: (v) => d.update(() => d.keepAll = v ?? 0),
        ),
      ],
    );
  });
}

String _modeText(String mode) => switch (mode) {
  RecordMode.motion => 'Recording on motion',
  RecordMode.detections => 'Recording on detections',
  _ => 'Recording all the time',
};

/// How many seconds of video to keep before or after events.
class _BufferField extends StatelessWidget {
  const _BufferField({
    super.key,
    required this.label,
    required this.value,
    required this.choices,
    required this.onChanged,
  });

  final String label;
  final int value;
  final List<int> choices;
  final ValueChanged<int> onChanged;

  @override
  Widget build(BuildContext context) => DropdownButtonFormField<int>(
    initialValue: value,
    isExpanded: true,
    decoration: InputDecoration(labelText: label),
    items: [
      for (final s in {...choices, value}.toList()..sort())
        DropdownMenuItem(value: s, child: Text(secondsText(s))),
    ],
    onChanged: (v) => onChanged(v ?? 0),
  );
}

/// The server's own motion detection and people and vehicle detection,
/// in one card as ACC's classified motion dialog: the picture with its
/// zones, what to look for, both sensitivities, how long movement must
/// last and the video kept around each event. The enhanced analytics
/// rules follow it.
class CameraAnalyticsFields extends StatelessWidget {
  const CameraAnalyticsFields({
    super.key,
    required this.draft,
    this.onOpenRecording,
  });

  final CameraDraft draft;

  /// Opens the Recording tab, from "Change" on the line about the video
  /// kept around events; null shows no button, as where recording is set
  /// just above.
  final VoidCallback? onOpenRecording;

  /// How long movement can be made to last, in seconds.
  static const motionSecondsChoices = [1, 2, 3, 5, 10];

  /// The wait for a camera left at 0: the server's 2 pictures in a row,
  /// [intervalMs] apart, as "Default (about 2 s)"; just "Default" when
  /// the interval isn't known.
  static String defaultMotionWait(int intervalMs) {
    if (intervalMs <= 0) return 'Default';
    final s = 2 * intervalMs / 1000;
    final r = (s * 10).round() / 10;
    final text = r == r.roundToDouble() ? '${r.round()}' : r.toStringAsFixed(1);
    return 'Default (about $text s)';
  }

  Future<void> _drawZones(BuildContext context) async {
    // A new picture each time, taken before the editor builds.
    final shot = draft.picture == null ? null : draft.newPicture();
    // Servers that know the threshold know areas to ignore too.
    final ignore = draft.tuning;
    final got = await showDialog<Object>(
      context: context,
      builder: (_) => ZoneEditorDialog(
        zones: draft.zones,
        ignore: ignore ? draft.ignoreZones : null,
        picture: shot == null ? null : () => shot,
        turned: draft.turn != 0,
      ),
    );
    switch (got) {
      case final ZoneSet set:
        draft.update(() {
          draft.zones = set.zones;
          draft.ignoreZones = set.ignore;
        });
      case final List<Zone> zones:
        draft.update(() => draft.zones = zones);
    }
  }

  Future<void> _restoreDefaults(BuildContext context) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: const Text('Restore default motion settings?'),
        content: const Text(
          'Sensitivity goes back to 5 and the threshold follows it again. '
          'Zones and areas to ignore are removed, so the whole picture '
          'counts. Nothing changes until you save.',
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Cancel'),
          ),
          FilledButton(
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Restore defaults'),
          ),
        ],
      ),
    );
    if (ok == true) draft.restoreMotionDefaults();
  }

  @override
  Widget build(BuildContext context) => _DraftBuilder(draft, (context) {
    final d = draft;
    final theme = Theme.of(context);
    final small = theme.textTheme.bodySmall?.copyWith(
      color: theme.colorScheme.onSurfaceVariant,
    );
    final seconds = d.motionSeconds > 0 ? d.motionSeconds : 0;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Card(
          key: const ValueKey('motion-detection-card'),
          margin: EdgeInsets.zero,
          child: Padding(
            padding: const EdgeInsets.fromLTRB(16, 12, 16, 8),
            child: Column(
              mainAxisSize: MainAxisSize.min,
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Semantics(
                  header: true,
                  child: Text(
                    'Motion and object detection',
                    style: theme.textTheme.titleMedium,
                  ),
                ),
                SwitchListTile(
                  contentPadding: EdgeInsets.zero,
                  title: const Text('Motion detection on the server'),
                  subtitle: Text(
                    d.motion
                        ? 'Movement ${d.zones.isEmpty ? 'anywhere in the picture' : 'in ${d.zones.length == 1 ? '1 zone' : '${d.zones.length} zones'}'} is a motion event'
                        : 'For cameras whose own motion detection is missing '
                              'or not good enough',
                  ),
                  value: d.motion,
                  onChanged: (v) => d.update(() => d.motion = v),
                ),
                if (d.objectDetection || d.objects)
                  SwitchListTile(
                    contentPadding: EdgeInsets.zero,
                    title: const Text('Look for people and vehicles'),
                    subtitle: const Text(
                      'The server checks moving things with its own model and '
                      'reports a person or vehicle event',
                    ),
                    value: d.objects,
                    onChanged: (v) => d.update(() => d.objects = v),
                  ),
                if (d.motion || d.objects) ...[
                  const SizedBox(height: 8),
                  ZonePreview(
                    key: ValueKey('zone-preview-${d.pictureCount}'),
                    zones: d.zones,
                    ignore: d.ignoreZones,
                    picture: d.picture == null ? null : d.loadPicture,
                    onTap: () => _drawZones(context),
                  ),
                  const SizedBox(height: 4),
                  Wrap(
                    crossAxisAlignment: WrapCrossAlignment.center,
                    spacing: 8,
                    children: [
                      Text(
                        watchedText(d.zones.length, d.ignoreZones.length),
                        style: small,
                      ),
                      TextButton.icon(
                        onPressed: () => _drawZones(context),
                        icon: const Icon(Icons.pentagon_outlined),
                        label: Text(
                          d.zones.isEmpty ? 'Draw zones' : 'Change zones',
                        ),
                      ),
                    ],
                  ),
                  if (d.objects) ...[
                    const SizedBox(height: 8),
                    Text('Look for', style: theme.textTheme.titleSmall),
                    const SizedBox(height: 6),
                    TargetChips(
                      value: d.targets,
                      showSite: d.objectDetection,
                      onChanged: (t) => d.update(() => d.targets = t),
                    ),
                    Padding(
                      padding: const EdgeInsets.only(top: 4, bottom: 8),
                      child: Text(
                        'Only these raise events and count for recording on '
                        'detections. ${targetsText(d.targets)}.',
                        style: small,
                      ),
                    ),
                  ],
                  LevelSlider(
                    key: const ValueKey('motion-sensitivity'),
                    label: 'Motion sensitivity',
                    title: d.tuning
                        ? 'Sensitivity: how much a spot must change'
                        : null,
                    value: d.sensitivity,
                    help: 'Higher notices smaller changes.',
                    onChanged: (v) => d.update(() => d.sensitivity = v),
                  ),
                  if (d.tuning) ...[
                    LevelSlider(
                      key: const ValueKey('motion-threshold'),
                      label: 'Motion threshold',
                      title: 'Threshold: how much of the zones must change',
                      value: followedThreshold(d.threshold, d.sensitivity),
                      help: d.threshold == 0
                          ? 'Follows the sensitivity until you move it. '
                                'Higher needs more of the zones to change.'
                          : 'Higher needs more of the zones to change.',
                      onChanged: (v) => d.update(() => d.threshold = v),
                    ),
                    if (d.motionPreview case final preview?) ...[
                      const SizedBox(height: 12),
                      MotionNow(
                        key: const ValueKey('motion-now-preview'),
                        preview: preview,
                        draft: () => d.analytics,
                        settingsKey: d.motionKey,
                        wholePicture: d.zones.isEmpty,
                      ),
                    ],
                    Align(
                      alignment: AlignmentDirectional.centerStart,
                      child: TextButton.icon(
                        key: const ValueKey('motion-restore-defaults'),
                        onPressed: d.motionDefaults
                            ? null
                            : () => _restoreDefaults(context),
                        icon: const Icon(Icons.restart_alt),
                        label: const Text('Restore defaults'),
                      ),
                    ),
                  ],
                  if (d.tuning && d.objects)
                    LevelSlider(
                      key: const ValueKey('detect-sensitivity'),
                      label: 'Detection sensitivity',
                      value: d.detectSensitivity > 0 ? d.detectSensitivity : 5,
                      help:
                          'Higher finds more people and vehicles, and more '
                          'false events.',
                      onChanged: (v) => d.update(() => d.detectSensitivity = v),
                    ),
                  if (d.tuning && d.motion)
                    Padding(
                      padding: const EdgeInsets.only(top: 8, bottom: 4),
                      child: DropdownButtonFormField<int>(
                        key: const ValueKey('motion-seconds'),
                        initialValue: seconds,
                        isExpanded: true,
                        decoration: const InputDecoration(
                          labelText: 'Movement must last',
                          helperText:
                              'Shorter catches more. Longer ignores flicker '
                              'and rain.',
                          helperMaxLines: 3,
                        ),
                        items: [
                          DropdownMenuItem(
                            value: 0,
                            child: Text(
                              defaultMotionWait(d.analyticsIntervalMs),
                            ),
                          ),
                          for (final s in {
                            ...motionSecondsChoices,
                            if (seconds > 0) seconds,
                          }.toList()..sort())
                            DropdownMenuItem(
                              value: s,
                              child: Text(s == 1 ? '1 second' : '$s seconds'),
                            ),
                        ],
                        onChanged: (v) =>
                            d.update(() => d.motionSeconds = v ?? 0),
                      ),
                    ),
                  if (!d.tuning)
                    Padding(
                      padding: const EdgeInsets.only(top: 8),
                      child: Row(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [
                          Icon(
                            Icons.info_outline,
                            size: 16,
                            color: theme.colorScheme.onSurfaceVariant,
                          ),
                          const SizedBox(width: 6),
                          Expanded(
                            child: Text(
                              'This server is older. Update it to set how '
                              'long movement must last, the detection '
                              'sensitivity, the threshold and areas to '
                              'ignore, and to see motion now.',
                              style: small,
                            ),
                          ),
                        ],
                      ),
                    ),
                  const SizedBox(height: 8),
                  _KeptAroundEvents(draft: d, onChange: onOpenRecording),
                ],
              ],
            ),
          ),
        ),
        if (d.objects) ...[
          const Divider(height: 32),
          Text(
            'Enhanced analytics',
            style: Theme.of(context).textTheme.titleSmall,
          ),
          const SizedBox(height: 4),
          AnalyticsRulesList(
            // The small pictures follow the preview's picture.
            key: ValueKey('analytics-rules-${d.pictureCount}'),
            rules: d.rules,
            cameraTargets: d.targets,
            picture: d.picture,
            preview: d.picture == null ? null : d.loadPicture,
            turned: d.turn != 0,
            settings: d.tuning,
            otherNames: [
              for (final o in d.others)
                ...?o.analytics?.rules.map((r) => r.name),
            ],
            onChanged: (r) => d.update(() => d.rules = r),
          ),
        ],
        if (d.ownEvents case final load?) ...[
          const Divider(height: 32),
          CameraOwnEvents(load: load),
        ],
      ],
    );
  });
}

/// A 1 to 10 setting, with its name and value above the slider, so it
/// fits at large text sizes.
class LevelSlider extends StatelessWidget {
  const LevelSlider({
    super.key,
    required this.label,
    required this.value,
    required this.onChanged,
    this.help,
    this.title,
  });

  final String label;

  /// Shown above the slider and read out in place of [label], with the
  /// value apart: "Threshold: how much of the zones must change".
  final String? title;
  final int value;
  final ValueChanged<int> onChanged;

  /// What moving it up does, under the slider.
  final String? help;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: 8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          ExcludeSemantics(
            child: title == null
                ? Text('$label: $value of 10')
                : Wrap(
                    spacing: 8,
                    children: [
                      Text(title!),
                      Text(
                        '$value of 10',
                        style: const TextStyle(fontWeight: FontWeight.w600),
                      ),
                    ],
                  ),
          ),
          MergeSemantics(
            child: Semantics(
              label: title ?? label,
              hint: help,
              child: Slider(
                value: value.toDouble(),
                min: 1,
                max: 10,
                divisions: 9,
                label: '$value',
                semanticFormatterCallback: (v) => '${v.round()} of 10',
                onChanged: (v) => onChanged(v.round()),
              ),
            ),
          ),
          if (help != null)
            ExcludeSemantics(
              child: Text(
                help!,
                style: theme.textTheme.bodySmall?.copyWith(
                  color: theme.colorScheme.onSurfaceVariant,
                ),
              ),
            ),
        ],
      ),
    );
  }
}

/// The video kept around each event, as set on the Recording tab, and
/// how the timeline shows it.
class _KeptAroundEvents extends StatelessWidget {
  const _KeptAroundEvents({required this.draft, this.onChange});

  final CameraDraft draft;
  final VoidCallback? onChange;

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final d = draft;
    final pre = d.preEvent > 0 ? d.preEvent : RecordMode.defaultPre;
    final post = d.postEvent > 0 ? d.postEvent : RecordMode.defaultPost;
    final text = !d.recording
        ? 'Not recording, so no video is kept around events.'
        : d.recordMode == RecordMode.continuous
        ? 'Records all the time. Events show in red on the timeline.'
        : d.recordMode == RecordMode.detections
        ? 'Keeps ${shortSeconds(pre)} before and ${shortSeconds(post)} '
              'after each person, vehicle or other detection, and each '
              'alarm. Motion alone isn\'t kept.'
        : 'Keeps ${shortSeconds(pre)} before and ${shortSeconds(post)} '
              'after each event. Shown in blue either side of red on the '
              'timeline.';
    return Row(
      key: const ValueKey('kept-around-events'),
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        Icon(
          Icons.fiber_manual_record_outlined,
          size: 16,
          color: theme.colorScheme.onSurfaceVariant,
        ),
        const SizedBox(width: 6),
        Expanded(
          child: Text(
            text,
            style: theme.textTheme.bodySmall?.copyWith(
              color: theme.colorScheme.onSurfaceVariant,
            ),
          ),
        ),
        if (onChange != null)
          TextButton(
            key: const ValueKey('kept-change'),
            onPressed: onChange,
            child: Semantics(
              label: 'Change the video kept around events',
              excludeSemantics: true,
              child: const Text('Change'),
            ),
          ),
      ],
    );
  }
}

/// Seconds in short words: "10 s", "2 min".
String shortSeconds(int s) =>
    s >= 60 && s % 60 == 0 ? '${s ~/ 60} min' : '$s s';

/// Areas of the picture hidden from operators.
class CameraPrivacyFields extends StatelessWidget {
  const CameraPrivacyFields({super.key, required this.draft});

  final CameraDraft draft;

  Future<void> _draw(BuildContext context) async {
    final got = await showDialog<List<Zone>>(
      context: context,
      builder: (_) => ZoneEditorDialog(
        zones: draft.privacy,
        picture: draft.picture,
        turned: draft.turn != 0,
        title: 'Privacy zones',
        explain: 'The areas inside the zones are hidden.',
        empty: 'No zones: nothing is hidden.',
      ),
    );
    if (got != null) {
      draft.update(() {
        draft.privacy = got;
        draft.privacyChanged = true;
      });
    }
  }

  String _text() {
    final n = draft.privacy.length;
    if (n == 0) return 'Nothing hidden';
    final areas = n == 1 ? '1 area hidden' : '$n areas hidden';
    if (draft.privacyChanged) {
      return '$areas. Saving asks the camera to hide them in its video';
    }
    final p = draft.privacyBefore;
    if (p != null && p.onCamera) {
      return '$areas by the camera: in live video, recordings and exports';
    }
    final why = p == null || p.error.isEmpty ? '' : ' (${p.error})';
    return '$areas in the app only: recordings and exports still show '
        'them$why';
  }

  @override
  Widget build(BuildContext context) => _DraftBuilder(
    draft,
    (context) => ListTile(
      contentPadding: EdgeInsets.zero,
      leading: const Icon(Icons.visibility_off_outlined),
      title: const Text('Privacy zones'),
      subtitle: Text(_text()),
      trailing: OutlinedButton(
        key: const ValueKey('privacy-zones'),
        onPressed: () => _draw(context),
        child: Text(draft.privacy.isEmpty ? 'Hide areas' : 'Change'),
      ),
    ),
  );
}

/// "Also apply to…": copies recording and analytics settings to other
/// cameras when saving.
class ApplyToOthersButton extends StatelessWidget {
  const ApplyToOthersButton({super.key, required this.draft});

  final CameraDraft draft;

  Future<void> _pick(BuildContext context) async {
    final got = await showDialog<Set<int>>(
      context: context,
      builder: (_) =>
          ApplyToCamerasDialog(cameras: draft.others, chosen: draft.copyTo),
    );
    if (got != null) draft.update(() => draft.copyTo = got);
  }

  @override
  Widget build(BuildContext context) => _DraftBuilder(
    draft,
    (context) => TextButton.icon(
      key: const ValueKey('apply-to-others'),
      onPressed: () => _pick(context),
      icon: const Icon(Icons.copy_all_outlined),
      label: Text(
        draft.copyTo.isEmpty
            ? 'Also apply to…'
            : 'Also apply to ${draft.copyTo.length} '
                  '${draft.copyTo.length == 1 ? 'camera' : 'cameras'}',
      ),
    ),
  );
}

String daysText(int d) => switch (d) {
  1 => '1 day',
  7 => '1 week',
  14 => '2 weeks',
  365 => '1 year',
  _ => '$d days',
};
