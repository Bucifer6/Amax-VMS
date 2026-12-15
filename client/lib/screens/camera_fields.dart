import 'dart:typed_data';

import 'package:material_ui/material_ui.dart';

import '../api/models.dart';
import '../ui/schedule_editor.dart';
import '../ui/theme.dart';
import '../ui/widgets.dart';
import '../ui/zones.dart';
import 'analytics_rules.dart';
import 'cameras.dart' show ApplyToCamerasDialog;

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
       zones = analytics?.zones ?? const [],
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
  String template;
  RuleSchedule schedule;
  List<Zone> zones, privacy;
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
      analytics: motion || objects
          ? Analytics(
              motion: motion,
              sensitivity: sensitivity,
              zones: zones,
              objects: objects,
              targets: targets,
              rules: rules,
            )
          : null,
      privacy: privacyChanged ? privacy : null,
      copyTo: copyTo.isEmpty ? const <int>[] : (copyTo.toList()..sort()),
    );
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

/// The server's own motion detection and people and vehicle detection.
class CameraAnalyticsFields extends StatelessWidget {
  const CameraAnalyticsFields({super.key, required this.draft});

  final CameraDraft draft;

  Future<void> _drawZones(BuildContext context) async {
    final got = await showDialog<List<Zone>>(
      context: context,
      builder: (_) => ZoneEditorDialog(
        zones: draft.zones,
        picture: draft.picture,
        turned: draft.turn != 0,
      ),
    );
    if (got != null) draft.update(() => draft.zones = got);
  }

  @override
  Widget build(BuildContext context) => _DraftBuilder(draft, (context) {
    final d = draft;
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        SwitchListTile(
          contentPadding: EdgeInsets.zero,
          title: const Text('Motion detection on the server'),
          subtitle: Text(
            d.motion
                ? 'Movement ${d.zones.isEmpty ? 'anywhere in the picture' : 'in ${d.zones.length == 1 ? '1 zone' : '${d.zones.length} zones'}'} is a motion event'
                : 'For cameras whose own motion detection is missing or '
                      'not good enough',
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
        if (d.objects) ...[
          Text('Look for', style: Theme.of(context).textTheme.titleSmall),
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
              style: Theme.of(context).textTheme.bodySmall,
            ),
          ),
        ],
        if (d.motion || d.objects) ...[
          Row(
            children: [
              const Text('Sensitivity'),
              Expanded(
                child: Slider(
                  value: d.sensitivity.toDouble(),
                  min: 1,
                  max: 10,
                  divisions: 9,
                  label: '${d.sensitivity}',
                  semanticFormatterCallback: (v) =>
                      'Sensitivity ${v.round()} of 10',
                  onChanged: (v) => d.update(() => d.sensitivity = v.round()),
                ),
              ),
              SizedBox(width: 24, child: Text('${d.sensitivity}')),
            ],
          ),
          Align(
            alignment: Alignment.centerLeft,
            child: OutlinedButton.icon(
              onPressed: () => _drawZones(context),
              icon: const Icon(Icons.pentagon_outlined),
              label: Text(d.zones.isEmpty ? 'Draw zones' : 'Change zones'),
            ),
          ),
        ],
        if (d.objects) ...[
          const Divider(height: 32),
          Text(
            'Enhanced analytics',
            style: Theme.of(context).textTheme.titleSmall,
          ),
          const SizedBox(height: 4),
          AnalyticsRulesList(
            rules: d.rules,
            cameraTargets: d.targets,
            picture: d.picture,
            turned: d.turn != 0,
            onChanged: (r) => d.update(() => d.rules = r),
          ),
        ],
      ],
    );
  });
}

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
