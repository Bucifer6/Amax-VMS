import 'package:material_ui/material_ui.dart';

import '../api/client.dart';
import '../api/fleet.dart' show isHomeId;
import '../api/models.dart';
import '../ui/confirm_identity.dart' show sentence;
import '../ui/priority.dart' show priorityLabel;
import '../ui/theme.dart';
import '../ui/schedule_editor.dart';
import '../ui/widgets.dart';

String _message(Object e) => errorText(e);

void _snack(BuildContext context, String text) =>
    ScaffoldMessenger.of(context).showSnackBar(SnackBar(content: Text(text)));

const _cooldowns = {
  0: 'Every time',
  60: 'At most once a minute',
  300: 'At most once in 5 minutes',
  900: 'At most once in 15 minutes',
  3600: 'At most once an hour',
};

/// Describes when a rule runs, in a line.
String describeRule(
  Rule r,
  List<Camera> cameras, {
  List<Point> points = const [],
  List<Door> doors = const [],
  List<Integration> integrations = const [],
}) {
  final parts = <String>[];
  var when = ruleEventLabel(r.event);
  if (r.isAlarm && r.kinds.isNotEmpty) {
    final verb = switch (r.event) {
      'alarm.started' => 'Starts',
      'alarm.escalated' => 'Not acknowledged in time',
      _ => 'Ends',
    };
    when = '$verb: ${r.kinds.map(alarmKindLabel).join(', ')}';
  } else if (r.kinds.isNotEmpty && r.isTaught) {
    when = 'Seen: ${r.kinds.join(', ')}';
  } else if (r.kinds.isNotEmpty && (r.isDoor || r.isPoint)) {
    when = '$when: ${r.kinds.map(_kindLabel).join(', ')}';
  } else if (r.kinds.isNotEmpty && r.isHealth) {
    when = '$when: ${r.kinds.map((k) => healthRuleAreas[k] ?? k).join(', ')}';
  }
  if (r.isTime && r.times.isNotEmpty) when = 'At ${r.times.join(', ')}';
  if (r.isData && r.match.isNotEmpty) when = 'Data containing “${r.match}”';
  if (r.isButton) when = 'Button “${r.name}”';
  parts.add(when);
  if (r.isTime) {
    final days = r.schedule?.days ?? const <int>[];
    parts.add(
      days.isEmpty
          ? 'every day'
          : [for (final d in days) _dayNames[d]].join(', '),
    );
  }
  if (r.isAlarm && r.sourceNames.isNotEmpty) {
    parts.add('only from ${r.sourceNames.map((n) => '“$n”').join(', ')}');
  }
  if (r.isData && r.sources.isNotEmpty) {
    parts.add(
      'from ${[for (final id in r.sources) integrations.where((i) => i.id == id).map((i) => i.name).firstOrNull ?? 'source $id'].join(', ')}',
    );
  }
  if (r.isDoor && r.doors.isNotEmpty) {
    parts.add(
      [
        for (final id in r.doors)
          doors.where((d) => d.id == id).map((d) => d.name).firstOrNull ??
              'Door $id',
      ].join(', '),
    );
  }
  if (r.isPoint && r.points.isNotEmpty) {
    parts.add([for (final id in r.points) _pointName(points, id)].join(', '));
  }
  if (!r.hasCameras) {
    // Sign-in and disk events have no camera.
  } else if (r.cameras.isEmpty && r.groups.isEmpty) {
    if (r.isAlarm || r.isTaught || r.event.startsWith('camera.')) {
      parts.add('any camera');
    } else if (r.isButton) {
      parts.add('site-wide');
    }
  } else {
    final names = [
      ...r.groups,
      for (final id in r.cameras)
        cameras.where((c) => c.id == id).map((c) => c.name).firstOrNull ??
            'Camera $id',
    ];
    parts.add(names.join(', '));
  }
  for (final c in r.conditions) {
    parts.add('while ${_pointName(points, c.pointId)} is ${c.state}');
  }
  final s = r.schedule;
  if (s != null && !r.isTime) parts.add(describeSchedule(s));
  return parts.join(' · ');
}

/// Says what a rule does, in a sentence: "When a person is seen on Gate,
/// at night: email Monitoring and turn Yard PTZ to preset 2."
String ruleSentence(
  Rule r,
  List<Camera> cameras, {
  List<Point> points = const [],
  List<Door> doors = const [],
}) {
  String cam(int id, String fallback) => id == 0
      ? fallback
      : cameras.where((c) => c.id == id).map((c) => c.name).firstOrNull ??
            'camera $id';
  String phrase(RuleAction a) => switch (a.type) {
    'ptz_preset' =>
      'turn ${cam(a.cameraId, 'its camera')} to preset ${a.preset.isEmpty ? '?' : a.preset}',
    'ptz_home' => 'turn ${cam(a.cameraId, 'its camera')} to its home position',
    'bookmark' => 'add a bookmark',
    'email' =>
      'email ${[...a.groups, ...a.to].isEmpty ? 'nobody yet' : [...a.groups, ...a.to].join(', ')}',
    'http' => 'call ${a.url.isEmpty ? 'a URL' : a.url}',
    'relay' =>
      'switch on ${a.relay.isEmpty ? 'an output' : a.relay} of ${cam(a.cameraId, 'its camera')} for ${a.seconds} s',
    'alarm' =>
      'raise an alarm${a.note.isEmpty ? '' : ' “${a.note}”'}${a.popup ? ' with a pop-up' : ''}',
    'popup' => 'show ${cam(a.cameraId, 'its camera')} to operators',
    'chat' => 'post to ${chatServices[a.chat] ?? a.chat}',
    'sound' => 'play an alert sound in the app',
    'view' => 'open the view “${a.view}” in the app',
    'reboot' => 'restart ${cam(a.cameraId, 'its camera')}',
    'ack_alarm' =>
      'acknowledge the alarms on ${cam(a.cameraId, 'its camera')}'
          '${a.kinds.isEmpty ? '' : ' (only ${a.kinds.map(alarmKindLabel).join(', ')})'}',
    'mqtt' => 'publish to ${a.topic.isEmpty ? 'MQTT' : a.topic}',
    'record' => 'record ${cam(a.cameraId, 'its camera')} for ${a.seconds} s',
    'set_point' => 'set a virtual input ${a.state == 'active' ? 'on' : 'off'}',
    _ => a.type,
  };
  final when = describeRule(
    r,
    cameras,
    points: points,
    doors: doors,
  ).split(' · ').join(', ');
  final then = r.actions.isEmpty
      ? 'do nothing yet'
      : r.actions.map(phrase).join(', then ');
  final first = when.isEmpty ? '' : when[0].toLowerCase() + when.substring(1);
  return 'When ${first.isEmpty ? 'it happens' : first}: $then.';
}

const _dayNames = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

String _pointName(List<Point> points, int id) =>
    points.where((p) => p.id == id).map((p) => p.name).firstOrNull ??
    'Point $id';

String _kindLabel(String k) =>
    doorEventLabels[k] ?? pointKinds[k]?.$1 ?? alarmKindLabel(k);

const _pointStates = {
  'active': 'Active',
  'normal': 'Normal',
  'fault': 'In fault',
};

/// Lists the server's rules; admins add, change, turn off and remove them,
/// and set up the email server rules send through.
class RulesTab extends StatefulWidget {
  const RulesTab({
    super.key,
    required this.source,
    this.cameras = const [],
    this.ptz,
    this.setup,
  });

  final AdminSource source;
  final List<Camera> cameras;

  /// Lists a camera's presets for PTZ actions; null means type the preset.
  final PtzSource? ptz;

  /// Email groups for email actions; null means addresses only.
  final SetupSource? setup;

  @override
  State<RulesTab> createState() => _RulesTabState();
}

class _RulesTabState extends State<RulesTab> {
  List<Rule>? _rules;
  MailSettings? _mail;
  List<Point> _points = const [];
  List<Door> _doors = const [];
  List<String> _classes = const [], _siteKinds = const [];
  List<String> _emailGroups = const [];
  List<Integration> _integrations = const [];
  String? _error;

  /// Rules belong to the home server, which knows only its own cameras;
  /// in a fleet the others are left out.
  List<Camera> get _cameras => [
    for (final c in widget.cameras)
      if (isHomeId(c.id)) c,
  ];

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    try {
      final rules = await widget.source.rules();
      final mail = await widget.source.mail();
      try {
        final groups = await widget.setup?.emailGroups();
        if (groups != null) _emailGroups = [for (final g in groups) g.name];
      } catch (_) {
        // Rules still work with addresses typed in.
      }
      // Points and doors name the rule's filters; without them the rules
      // still show, by number.
      var points = _points, doors = _doors;
      try {
        points = await widget.source.points();
      } catch (_) {}
      var integrations = _integrations;
      try {
        integrations = await widget.source.integrations();
      } catch (_) {}
      final src = widget.source;
      if (src is DoorSource) {
        try {
          doors = await (src as DoorSource).doors();
        } catch (_) {}
      }
      var siteKinds = _siteKinds;
      if (src is TrainingSource) {
        try {
          siteKinds = (await (src as TrainingSource).siteDetector()).classes;
        } catch (_) {}
      }
      var classes = _classes;
      if (src is ObjectSource) {
        try {
          classes = [
            for (final c in await (src as ObjectSource).classes()) c.name,
          ];
        } catch (_) {}
      }
      if (mounted) {
        setState(() {
          _rules = rules;
          _mail = mail;
          _points = points;
          _integrations = integrations;
          _doors = doors;
          _classes = classes;
          _siteKinds = siteKinds;
          _error = null;
        });
      }
    } catch (e) {
      if (mounted) setState(() => _error = _message(e));
    }
  }

  Future<void> _edit([Rule? rule]) async {
    final saved = await showDialog<Rule>(
      context: context,
      builder: (_) => RuleDialog(
        source: widget.source,
        cameras: _cameras,
        points: _points,
        integrations: _integrations,
        doors: _doors,
        classes: _classes,
        siteKinds: _siteKinds,
        ptz: widget.ptz,
        rule: rule,
        mailReady: _mail?.configured ?? false,
        emailGroups: _emailGroups,
      ),
    );
    if (saved == null) return;
    await _load();
    if (mounted) _snack(context, 'Saved “${saved.name}”.');
  }

  Future<void> _toggle(Rule r, bool on) async {
    try {
      await widget.source.saveRule(r.copyWith(enabled: on));
      await _load();
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  Future<void> _remove(Rule r) async {
    final ok = await showDialog<bool>(
      context: context,
      builder: (context) => AlertDialog(
        title: Text('Remove “${r.name}”?'),
        content: const Text('It stops at once. This cannot be undone.'),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context, false),
            child: const Text('Keep rule'),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: Theme.of(context).colorScheme.error,
              foregroundColor: Theme.of(context).colorScheme.onError,
            ),
            onPressed: () => Navigator.pop(context, true),
            child: const Text('Remove rule'),
          ),
        ],
      ),
    );
    if (ok != true) return;
    try {
      await widget.source.deleteRule(r.id);
      await _load();
    } catch (e) {
      if (mounted) _snack(context, _message(e));
    }
  }

  Future<void> _emailServer() async {
    final saved = await showDialog<MailSettings>(
      context: context,
      builder: (_) => MailDialog(
        source: widget.source,
        mail: _mail ?? const MailSettings(),
      ),
    );
    if (saved != null && mounted) setState(() => _mail = saved);
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    if (_error != null && _rules == null) {
      return EmptyState(
        icon: Icons.cloud_off,
        title: 'Cannot load rules',
        message: _error,
        action: OutlinedButton(
          onPressed: _load,
          child: const Text('Try again'),
        ),
      );
    }
    final rules = _rules;
    if (rules == null) return const Center(child: CircularProgressIndicator());
    final mail = _mail ?? const MailSettings();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(16, 16, 16, 8),
          child: Wrap(
            spacing: 12,
            runSpacing: 8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              FilledButton.icon(
                onPressed: () => _edit(),
                icon: const Icon(Icons.add),
                label: const Text('Add rule'),
              ),
              OutlinedButton.icon(
                onPressed: _emailServer,
                icon: const Icon(Icons.mail_outline),
                label: Text(
                  mail.configured
                      ? 'Email server: ${mail.host}'
                      : 'Set up email',
                ),
              ),
            ],
          ),
        ),
        Expanded(
          child: rules.isEmpty
              ? const EmptyState(
                  icon: Icons.rule,
                  title: 'No rules yet',
                  message:
                      'A rule does something when an event happens: for '
                      'example, when a person is seen at night, turn the PTZ '
                      'camera to the gate and email the guard.',
                )
              : RefreshIndicator(
                  onRefresh: _load,
                  child: ListView(
                    children: [
                      for (final r in rules)
                        ListTile(
                          minTileHeight: 64,
                          leading: r.isBroken
                              ? Icon(
                                  Icons.error_outline,
                                  color: StateColors.read(context).fault,
                                  semanticLabel: 'Broken',
                                )
                              : Icon(
                                  r.enabled ? Icons.bolt : Icons.bolt_outlined,
                                ),
                          title: Text(r.name),
                          subtitle: r.isBroken
                              ? Text(
                                  brokenRuleText(r),
                                  style: TextStyle(
                                    color: StateColors.read(context).fault,
                                  ),
                                )
                              : Text(
                                  [
                                    describeRule(
                                      r,
                                      _cameras,
                                      points: _points,
                                      doors: _doors,
                                      integrations: _integrations,
                                    ),
                                    'Then: ${r.actions.map((a) => _actionShort(a.type)).join(', ')}',
                                    if (!r.enabled) 'Off',
                                  ].join('\n'),
                                  style: r.enabled
                                      ? null
                                      : TextStyle(
                                          color: theme
                                              .colorScheme
                                              .onSurfaceVariant,
                                        ),
                                ),
                          isThreeLine: true,
                          onTap: () => _edit(r),
                          trailing: Row(
                            mainAxisSize: MainAxisSize.min,
                            children: [
                              // A broken rule can't run, so there is
                              // nothing to turn on until it is set up.
                              Switch(
                                value: r.enabled && !r.isBroken,
                                onChanged: r.isBroken
                                    ? null
                                    : (v) => _toggle(r, v),
                              ),
                              PopupMenuButton<String>(
                                tooltip: 'More for ${r.name}',
                                onSelected: (v) =>
                                    v == 'edit' ? _edit(r) : _remove(r),
                                itemBuilder: (_) => [
                                  PopupMenuItem(
                                    value: 'edit',
                                    child: Text(
                                      r.isBroken
                                          ? 'Set up again'
                                          : 'Change rule',
                                    ),
                                  ),
                                  const PopupMenuItem(
                                    value: 'remove',
                                    child: Text('Remove rule'),
                                  ),
                                ],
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

String _actionShort(String type) => switch (type) {
  'ptz_preset' => 'turn PTZ camera',
  'bookmark' => 'bookmark',
  'email' => 'email',
  'http' => 'call URL',
  'relay' => 'switch output',
  'alarm' => 'raise alarm',
  'popup' => 'show camera',
  'chat' => 'post to chat',
  'mqtt' => 'publish MQTT',
  'record' => 'record',
  'set_point' => 'set input',
  'ack_alarm' => 'acknowledge alarms',
  _ => type,
};

/// Why a broken rule never runs, as the rules list says it.
String brokenRuleText(Rule r) {
  final why = sentence(r.broken);
  return 'Broken, so it never runs: '
      '${why.isEmpty ? 'its settings can\'t be read.' : why[0].toLowerCase() + why.substring(1)}';
}

/// The kinds of alarm a rule can acknowledge by itself: those cameras
/// and detections raise, and alarms rules raise. Critical kinds, such as
/// fire, are left out, as the server never lets a rule acknowledge them.
const ackAlarmKinds = [...alarmKinds, 'rule'];

/// The most kinds one ack_alarm action takes.
const maxAckKinds = 20;

/// Adds or changes a rule. It pops the saved rule.
class RuleDialog extends StatefulWidget {
  const RuleDialog({
    super.key,
    required this.source,
    required this.cameras,
    this.points = const [],
    this.doors = const [],
    this.classes = const [],
    this.siteKinds = const [],
    this.integrations = const [],
    this.ptz,
    this.rule,
    this.mailReady = true,
    this.emailGroups = const [],
  });

  /// Email groups' names, for email actions.
  final List<String> emailGroups;

  /// MQTT integrations publish actions use, HTTP ones that send data and
  /// own the virtual inputs rules can set.
  final List<Integration> integrations;

  /// The names of the classes taught in Search, for taught-class rules.
  final List<String> classes;

  /// What the site detector finds, such as forklift: alarm kinds too.
  final List<String> siteKinds;

  final AdminSource source;
  final List<Camera> cameras;

  /// Points from integrations and access control doors, for door and
  /// point events and conditions.
  final List<Point> points;
  final List<Door> doors;
  final PtzSource? ptz;
  final Rule? rule;

  /// False shows a note that emails need the email server set up.
  final bool mailReady;

  @override
  State<RuleDialog> createState() => _RuleDialogState();
}

/// An action being edited, with its text fields.
class _ActionDraft {
  _ActionDraft(RuleAction a)
    : type = a.type,
      cameraId = a.cameraId,
      preset = TextEditingController(text: a.preset),
      note = TextEditingController(text: a.note),
      to = TextEditingController(text: a.to.join(', ')),
      method = a.method,
      url = TextEditingController(text: a.url),
      relay = TextEditingController(text: a.relay),
      seconds = TextEditingController(
        text: '${a.type == 'record' && a.seconds == 5 ? 60 : a.seconds}',
      ),
      chat = a.chat,
      body = TextEditingController(text: a.body),
      headers = TextEditingController(
        text: [for (final e in a.headers.entries) '${e.key}: ${e.value}']
            .join('\n'),
      ),
      topic = TextEditingController(text: a.topic),
      integrationId = a.integrationId,
      pointId = a.pointId,
      state = a.state,
      groups = {...a.groups},
      popup = a.popup,
      priority = a.priority,
      message = TextEditingController(text: a.message),
      view = TextEditingController(text: a.view),
      kinds = {...a.kinds};

  final String type;
  int cameraId, integrationId, pointId, priority;
  String method, chat, state;
  bool popup;
  final TextEditingController preset, note, to, url, relay, seconds;
  final TextEditingController body, headers, topic, view, message;
  final Set<String> groups;

  /// For ack_alarm: the kinds it acknowledges; empty for the alarm's own.
  final Set<String> kinds;

  RuleAction get action => RuleAction(
    type: type,
    cameraId: cameraId,
    preset: preset.text.trim(),
    note: note.text.trim(),
    to: [
      for (final t in to.text.split(RegExp(r'[,;\s]+')))
        if (t.trim().isNotEmpty) t.trim(),
    ],
    method: method,
    url: url.text.trim(),
    relay: relay.text.trim(),
    seconds: int.tryParse(seconds.text.trim()) ?? 0,
    chat: chat,
    groups: groups.toList()..sort(),
    view: view.text.trim(),
    body: body.text,
    headers: {
      for (final l in headers.text.split('\n'))
        if (l.contains(':') && l.split(':').first.trim().isNotEmpty)
          l.split(':').first.trim(): l.substring(l.indexOf(':') + 1).trim(),
    },
    integrationId: integrationId,
    topic: topic.text.trim(),
    pointId: pointId,
    state: state,
    popup: type == 'alarm' && popup,
    message: message.text.trim(),
    priority: type == 'alarm' ? priority : 0,
    kinds: type == 'ack_alarm' ? (kinds.toList()..sort()) : const [],
  );

  void dispose() {
    message.dispose();
    view.dispose();
    body.dispose();
    headers.dispose();
    topic.dispose();
    preset.dispose();
    note.dispose();
    to.dispose();
    url.dispose();
    relay.dispose();
    seconds.dispose();
  }
}

/// Each server's alarm names, kept for ten minutes so that opening one
/// rule after another asks once: counting them can take seconds on a busy
/// site. Not for the session, so a rule just set up on a camera shows up.
final _keptAlarmNames =
    Expando<({DateTime at, Future<List<AlarmName>> names})>();

/// The alarm names [src] has seen in the last 30 days, asked once in ten
/// minutes; a failure is not kept.
Future<List<AlarmName>> keptAlarmNames(AlarmNameSource src) {
  final now = DateTime.now();
  final had = _keptAlarmNames[src];
  if (had != null && now.difference(had.at) < const Duration(minutes: 10)) {
    return had.names;
  }
  final names = src.alarmNames();
  _keptAlarmNames[src] = (at: now, names: names);
  names.then(
    (_) {},
    onError: (_) {
      if (_keptAlarmNames[src]?.names == names) _keptAlarmNames[src] = null;
    },
  );
  return names;
}

class _RuleDialogState extends State<RuleDialog> {
  late final _name = TextEditingController(text: widget.rule?.name ?? '');
  late final _description = TextEditingController(
    text: widget.rule?.description ?? '',
  );
  // A broken rule comes back with no event, as its settings can't be
  // read, so it starts again from the usual one. An event from a newer
  // server that this app doesn't know stays as it is.
  late String _event = switch (widget.rule) {
    final r? when ruleEvents.containsKey(r.event) || r.isUnknownEvent =>
      r.event,
    _ => 'alarm.started',
  };

  /// The rule's own event when this app doesn't know it, offered in the
  /// event list so it can be kept; null otherwise.
  late final String? _unknownEvent = (widget.rule?.isUnknownEvent ?? false)
      ? widget.rule!.event
      : null;

  /// Whether the rule is on the event this app doesn't know, so its
  /// settings are left as the server sent them.
  bool get _keepsUnknown => _unknownEvent != null && _event == _unknownEvent;
  late final Set<String> _kinds = {...?widget.rule?.kinds};
  late final Set<int> _cams = {...?widget.rule?.cameras};
  late final Set<String> _groups = {...?widget.rule?.groups};
  late bool _anyCamera =
      widget.rule == null ||
      (widget.rule!.cameras.isEmpty && widget.rule!.groups.isEmpty);
  late bool _scheduled = widget.rule?.schedule != null;
  late RuleSchedule _schedule = widget.rule?.schedule ?? const RuleSchedule();
  late int _cooldown = (widget.rule?.isBroken ?? true)
      ? 60
      : widget.rule!.cooldown;
  late final _plan = TextEditingController(
    text: (widget.rule?.plan ?? const []).join('\n'),
  );
  late final Set<int> _doors = {...?widget.rule?.doors};
  late final Set<int> _points = {...?widget.rule?.points};
  late final List<RuleCondition> _conditions = [...?widget.rule?.conditions];
  late final _times = TextEditingController(
    text: (widget.rule?.times ?? const ['18:00']).join(', '),
  );
  late final Set<int> _days = {...?widget.rule?.schedule?.days};
  late final Set<int> _sources = {...?widget.rule?.sources};

  /// For alarm rules: the alarm sources that count; empty for any.
  late final List<String> _sourceNames = [...?widget.rule?.sourceNames];
  final _sourceName = TextEditingController();

  /// The alarm sources seen in the last 30 days, offered for "Only from";
  /// null while loading or when the app can't ask.
  List<AlarmName>? _seenSources;

  /// True once the server says it is too old for source names: it would
  /// ignore them, so they are not offered.
  bool _noSourceNames = false;

  /// True once the alarm names are asked for.
  bool _askedSources = false;

  @override
  void initState() {
    super.initState();
    _maybeLoadSources();
  }

  /// Asks for the alarm names the first time an alarm event is picked:
  /// only "Only from" uses them.
  void _maybeLoadSources() {
    final src = widget.source;
    if (_askedSources ||
        !_event.startsWith('alarm.') ||
        src is! AlarmNameSource) {
      return;
    }
    _askedSources = true;
    _loadSources(src as AlarmNameSource);
  }

  Future<void> _loadSources(AlarmNameSource src) async {
    try {
      final got = await keptAlarmNames(src);
      if (mounted) setState(() => _seenSources = got);
    } catch (e) {
      if (mounted && olderServer(e)) setState(() => _noSourceNames = true);
    }
  }

  void _addSourceName(String name) {
    final n = name.trim().split(RegExp(r'\s+')).join(' ');
    _sourceName.clear();
    if (n.isEmpty ||
        _sourceNames.any((o) => o.toLowerCase() == n.toLowerCase())) {
      setState(() {});
      return;
    }
    setState(() => _sourceNames.add(n));
  }

  /// "Only from": the alarm sources the rule acts on, picked from those
  /// seen in the last 30 days or typed, such as a camera's own analytics
  /// rule "Day activity".
  List<Widget> _onlyFrom(ThemeData theme) {
    final seen = <String, AlarmName>{};
    for (final n in _seenSources ?? const <AlarmName>[]) {
      if (n.source.isEmpty || n.source == 'server') continue;
      // An operator's alarm names who raised it and their note: no
      // source another alarm would have.
      if (n.origin == 'manual' || n.kind == 'manual') continue;
      if (_kinds.isNotEmpty && !_kinds.contains(n.kind)) continue;
      seen.putIfAbsent(n.source.toLowerCase(), () => n);
    }
    bool picked(String n) =>
        _sourceNames.any((o) => o.toLowerCase() == n.toLowerCase());
    final offered = seen.values.take(30).toList();
    return [
      _section('Only from'),
      Text(
        _sourceNames.isEmpty
            ? 'Any source. Pick sources, such as a rule set up on the '
                  'camera, to narrow it.'
            : 'Only alarms from these sources:',
        style: theme.textTheme.bodySmall,
      ),
      const SizedBox(height: 4),
      Wrap(
        spacing: 8,
        runSpacing: 4,
        children: [
          for (final n in offered)
            FilterChip(
              key: ValueKey('source-${n.source}'),
              avatar: Icon(alarmKindIcon(n.kind), size: 18),
              label: Text(n.source),
              tooltip:
                  '${alarmKindLabel(n.kind)}: ${n.count == 1 ? '1 event' : '${n.count} events'} in 30 days',
              selected: picked(n.source),
              onSelected: (v) => setState(
                () => v
                    ? _sourceNames.add(n.source)
                    : _sourceNames.removeWhere(
                        (o) => o.toLowerCase() == n.source.toLowerCase(),
                      ),
              ),
            ),
          for (final n in _sourceNames)
            if (!offered.any((o) => o.source.toLowerCase() == n.toLowerCase()))
              InputChip(
                key: ValueKey('picked-source-$n'),
                label: Text(n),
                selected: true,
                showCheckmark: true,
                onDeleted: () => setState(() => _sourceNames.remove(n)),
                deleteButtonTooltipMessage: 'Remove “$n”',
              ),
        ],
      ),
      const SizedBox(height: 4),
      TextField(
        key: const ValueKey('rule-source-name'),
        controller: _sourceName,
        maxLength: 100,
        decoration: InputDecoration(
          labelText: 'Add a source name',
          helperText: _seenSources == null
              ? 'As the camera or system names it, such as Day activity'
              : offered.isEmpty
              ? 'None seen in the last 30 days. Type the name as the camera '
                    'or system sends it, such as Day activity.'
              : 'Shown above: sources seen in the last 30 days. Type another '
                    'if it is not there.',
          helperMaxLines: 3,
          counterText: '',
          suffixIcon: IconButton(
            tooltip: 'Add the source name',
            icon: const Icon(Icons.add),
            onPressed: () => _addSourceName(_sourceName.text),
          ),
        ),
        onSubmitted: _addSourceName,
      ),
    ];
  }

  late final _match = TextEditingController(text: widget.rule?.match ?? '');
  String? _timesError;
  late final List<_ActionDraft> _actions = [
    for (final a in widget.rule?.actions ?? const <RuleAction>[])
      _ActionDraft(a),
  ];
  String? _nameError, _error;
  bool _saving = false;

  @override
  void dispose() {
    _name.dispose();
    _description.dispose();
    _plan.dispose();
    _times.dispose();
    _match.dispose();
    _sourceName.dispose();
    for (final a in _actions) {
      a.dispose();
    }
    super.dispose();
  }

  List<String> get _allGroups {
    final out = <String>{};
    for (final c in widget.cameras) {
      final parts = c.group.split('/');
      for (var i = 1; i <= parts.length; i++) {
        final g = parts.take(i).join('/');
        if (g.isNotEmpty) out.add(g);
      }
    }
    return out.toList()..sort();
  }

  Future<void> _save() async {
    if (_name.text.trim().isEmpty) {
      setState(() => _nameError = 'Give the rule a name.');
      return;
    }
    if (_actions.isEmpty) {
      setState(() => _error = 'Add at least one thing for the rule to do.');
      return;
    }
    // No cameras and no groups is saved as any camera, which is not what
    // turning "Any camera" off asked for.
    if (!_keepsUnknown &&
        Rule(name: '', event: _event).hasCameras &&
        !_anyCamera &&
        _cams.isEmpty &&
        _groups.isEmpty) {
      setState(
        () => _error = 'Pick a camera or a group, or turn on Any camera.',
      );
      return;
    }
    final isTime = _event == 'time.of_day';
    final times = [
      for (final t in _times.text.split(RegExp(r'[,;\s]+')))
        if (t.trim().isNotEmpty) _hhmm(t.trim()),
    ];
    if (isTime && (times.isEmpty || times.contains(null))) {
      setState(() => _timesError = 'Times as 18:00, separated by commas.');
      return;
    }
    final rule = _draft;
    setState(() {
      _saving = true;
      _timesError = null;
      _nameError = null;
      _error = null;
    });
    try {
      final saved = await widget.source.saveRule(rule);
      if (mounted) Navigator.pop(context, saved);
    } catch (e) {
      if (mounted) {
        setState(() {
          _saving = false;
          _error = _message(e);
        });
      }
    }
  }

  /// The rule as the form stands.
  Rule get _draft => Rule(
    id: widget.rule?.id ?? 0,
    name: _name.text.trim(),
    description: _description.text.trim(),
    enabled: widget.rule?.enabled ?? true,
    event: _event,
    kinds: _kinds.toList()..sort(),
    cameras: _anyCamera ? const [] : (_cams.toList()..sort()),
    groups: _anyCamera ? const [] : (_groups.toList()..sort()),
    schedule: _event == 'time.of_day'
        ? (_days.isEmpty
              ? null
              : RuleSchedule(
                  days: _days.toList()..sort(),
                  from: '00:00',
                  to: '00:00',
                ))
        : _scheduled
        ? _schedule
        : null,
    times: _event == 'time.of_day'
        ? [
            for (final t in _times.text.split(RegExp(r'[,;\s]+')))
              ?_hhmm(t.trim()),
          ]
        : const [],
    sources: _sources.toList()..sort(),
    match: _match.text.trim(),
    sourceNames: _event.startsWith('alarm.') && !_noSourceNames
        ? ([..._sourceNames]
            ..sort((a, b) => a.toLowerCase().compareTo(b.toLowerCase())))
        : const [],
    whenJson: _keepsUnknown ? widget.rule!.whenJson : null,
    actions: [for (final a in _actions) a.action],
    cooldown: _cooldown,
    doors: _doors.toList()..sort(),
    points: _points.toList()..sort(),
    conditions: [
      for (final c in _conditions)
        if (c.pointId != 0) c,
    ],
    plan: [
      for (final l in _plan.text.split('\n'))
        if (l.trim().isNotEmpty) l.trim(),
    ],
  );

  /// Reads "7:30" or "18:00" as "HH:MM", or null.
  static String? _hhmm(String t) {
    final m = RegExp(r'^(\d{1,2}):(\d{2})$').firstMatch(t);
    if (m == null) return null;
    final h = int.parse(m[1]!), min = int.parse(m[2]!);
    if (h > 23 || min > 59) return null;
    return '${h.toString().padLeft(2, '0')}:${m[2]}';
  }

  Widget _section(String title) => Padding(
    padding: const EdgeInsets.only(top: 16, bottom: 4),
    child: Text(title, style: Theme.of(context).textTheme.titleSmall),
  );

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final probe = Rule(name: '', event: _event);
    final isAlarm = probe.isAlarm;
    final keep = _keepsUnknown;
    final kindChoices = <String, String>{
      if (isAlarm) ...{
        for (final k in alarmKinds)
          // Motion and detections need no acknowledgement: they never
          // escalate.
          if (_event != 'alarm.escalated' || !isActivityKind(k))
            k: alarmKindLabel(k),
        for (final k in widget.siteKinds) k: alarmKindLabel(k),
      },
      if (probe.isDoor) ...doorEventLabels,
      if (probe.isPoint)
        for (final e in pointKinds.entries) e.key: e.value.$1,
      if (probe.isTaught)
        for (final c in {...widget.classes, ..._kinds}) c: c,
      if (probe.isUserAction) ...userActionKinds,
      if (probe.isHealth) ...healthRuleAreas,
    };
    final cams = [...widget.cameras]..sort((a, b) => a.name.compareTo(b.name));
    final points = [...widget.points]..sort((a, b) => a.name.compareTo(b.name));
    final doors = [...widget.doors]..sort((a, b) => a.name.compareTo(b.name));
    final httpSources = [
      for (final i in widget.integrations)
        if (i.type == 'http') i,
    ];
    return AlertDialog(
      title: Text(widget.rule == null ? 'Add rule' : 'Change rule'),
      scrollable: true,
      content: SizedBox(
        width: 520,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            if (widget.rule?.isBroken ?? false) ...[
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Icon(
                    Icons.error_outline,
                    color: StateColors.read(context).fault,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      'The server can\'t read this rule\'s saved settings, '
                      'so it never runs. Set it up again below and save it, '
                      'or cancel and remove it.',
                      style: TextStyle(color: StateColors.read(context).fault),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 8),
            ],
            TextField(
              controller: _name,
              decoration: InputDecoration(
                labelText: 'Name',
                hintText: 'Person in the car park at night',
                errorText: _nameError,
              ),
            ),
            const SizedBox(height: 8),
            TextField(
              key: const ValueKey('rule-description'),
              controller: _description,
              maxLines: 2,
              decoration: const InputDecoration(
                labelText: 'Description (optional)',
                hintText: 'What the rule is for, for other admins',
              ),
              onChanged: (_) => setState(() {}),
            ),
            _section('When'),
            DropdownButtonFormField<String>(
              isExpanded: true,
              initialValue: _event,
              decoration: const InputDecoration(labelText: 'Event'),
              items: [
                if (_unknownEvent case final e?)
                  DropdownMenuItem(value: e, child: Text(ruleEventLabel(e))),
                for (final g in ruleEventGroups.entries) ...[
                  DropdownMenuItem(
                    value: '#${g.key}',
                    enabled: false,
                    child: Text(
                      g.key.toUpperCase(),
                      style: theme.textTheme.labelSmall?.copyWith(
                        color: theme.colorScheme.primary,
                        letterSpacing: 0.8,
                      ),
                    ),
                  ),
                  for (final k in g.value)
                    DropdownMenuItem(
                      value: k,
                      child: Padding(
                        padding: const EdgeInsets.only(left: 12),
                        child: Text(ruleEvents[k] ?? k),
                      ),
                    ),
                ],
              ],
              selectedItemBuilder: (_) => [
                if (_unknownEvent case final e?) Text(ruleEventLabel(e)),
                for (final g in ruleEventGroups.entries) ...[
                  Text(g.key),
                  for (final k in g.value) Text(ruleEvents[k] ?? k),
                ],
              ],
              onChanged: (v) => setState(() {
                // Kinds of one event mean nothing for another.
                if (Rule(name: '', event: v!).isAlarm != isAlarm ||
                    !v.startsWith(_event.split('.').first)) {
                  _kinds.clear();
                }
                _event = v;
                _maybeLoadSources();
              }),
            ),
            if (keep) ...[
              const SizedBox(height: 8),
              Text(
                'This app doesn\'t know this event, so it leaves the event '
                'and its settings as they are. You can change the name, '
                'how often it runs, what it does and the response plan, or '
                'pick another event.',
                style: theme.textTheme.bodySmall,
              ),
            ],
            if (probe.isTaught && kindChoices.isEmpty) ...[
              const SizedBox(height: 8),
              Text(
                'Nothing has been taught yet. In Search > People and '
                'vehicles, an admin can teach it something new, such as '
                '"hi-vis vest", from example pictures. Rules start a few '
                'seconds after it leaves the camera\'s view.',
                style: theme.textTheme.bodySmall,
              ),
            ],
            if (kindChoices.isNotEmpty) ...[
              const SizedBox(height: 8),
              Text(
                _kinds.isEmpty
                    ? (isAlarm
                          ? 'Any kind of alarm or detection. Pick kinds to narrow it.'
                          : probe.isTaught
                          ? 'Anything taught. Pick some to narrow it.'
                          : probe.isHealth
                          ? '${_event == 'health.resolved' ? 'Any problem that clears' : 'Any problem'}. '
                                'Pick areas to narrow it. Problems '
                                'with no camera, such as storage, start only '
                                'rules for every camera.'
                          : 'Any kind. Pick kinds to narrow it.')
                    : probe.isTaught
                    ? 'Only these:'
                    : probe.isHealth
                    ? 'Only problems with:'
                    : 'Only these kinds:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final e in kindChoices.entries)
                    FilterChip(
                      label: Text(e.value),
                      selected: _kinds.contains(e.key),
                      onSelected: (v) => setState(
                        () => v ? _kinds.add(e.key) : _kinds.remove(e.key),
                      ),
                    ),
                ],
              ),
            ],
            if (isAlarm && !keep && !_noSourceNames) ..._onlyFrom(theme),
            if (probe.isButton) ...[
              const SizedBox(height: 8),
              Text(
                'Operators see a button named after the rule in live view: '
                'on the tiles of the cameras you pick below, or, for any '
                'camera, in the toolbar for the whole site. Use it to open '
                'a barrier, switch lights or start a lockdown.',
                style: theme.textTheme.bodySmall,
              ),
            ],
            if (probe.isTime) ...[
              const SizedBox(height: 8),
              TextField(
                key: const ValueKey('rule-times'),
                controller: _times,
                decoration: InputDecoration(
                  labelText: 'At',
                  hintText: '18:00, 06:30',
                  helperText: 'Times of day, in the server’s time zone',
                  errorText: _timesError,
                ),
              ),
              const SizedBox(height: 8),
              Text(
                _days.isEmpty ? 'Every day. Pick days to narrow it.' : 'On:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final (i, d) in _dayNames.indexed)
                    FilterChip(
                      label: Text(d),
                      selected: _days.contains(i),
                      onSelected: (v) =>
                          setState(() => v ? _days.add(i) : _days.remove(i)),
                    ),
                ],
              ),
            ],
            if (probe.isData) ...[
              const SizedBox(height: 8),
              TextField(
                key: const ValueKey('rule-match'),
                controller: _match,
                decoration: const InputDecoration(
                  labelText: 'Containing (optional)',
                  hintText: 'AB12CDE',
                  helperText: 'Only data whose text or fields contain this, in any case',
                ),
              ),
              _section('From'),
              Text(
                httpSources.isEmpty
                    ? 'Any system. Systems send data with an HTTP '
                          'integration’s token: add one in Integrations.'
                    : _sources.isEmpty
                    ? 'Any system. Pick some to narrow it.'
                    : 'Only from:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final i in httpSources)
                    FilterChip(
                      label: Text(i.name),
                      selected: _sources.contains(i.id),
                      onSelected: (v) => setState(
                        () => v ? _sources.add(i.id) : _sources.remove(i.id),
                      ),
                    ),
                ],
              ),
            ],
            if (probe.isDoor) ...[
              _section('Doors'),
              Text(
                doors.isEmpty
                    ? 'Any door. Doors appear here once an access control '
                          'system sends events.'
                    : _doors.isEmpty
                    ? 'Any door. Pick doors to narrow it.'
                    : 'Only these doors:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final d in doors)
                    FilterChip(
                      label: Text(d.name),
                      selected: _doors.contains(d.id),
                      onSelected: (v) => setState(
                        () => v ? _doors.add(d.id) : _doors.remove(d.id),
                      ),
                    ),
                ],
              ),
            ],
            if (probe.isPoint) ...[
              _section('Detectors and zones'),
              Text(
                points.isEmpty
                    ? 'Any detector or zone. They appear here once an '
                          'integration reports them.'
                    : _points.isEmpty
                    ? 'Any detector or zone. Pick some to narrow it.'
                    : 'Only these:',
                style: theme.textTheme.bodySmall,
              ),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final p in points)
                    FilterChip(
                      label: Text(p.name),
                      selected: _points.contains(p.id),
                      onSelected: (v) => setState(
                        () => v ? _points.add(p.id) : _points.remove(p.id),
                      ),
                    ),
                ],
              ),
            ],
            if (probe.hasCameras && !keep) ...[
              _section('Cameras'),
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: Text(
                  probe.isButton
                      ? 'Site-wide button'
                      : probe.isTime
                      ? 'No camera'
                      : 'Any camera',
                ),
                subtitle: probe.isTime
                    ? const Text(
                        'Or pick the camera that actions such as record use',
                      )
                    : probe.isDoor || probe.isPoint || probe.isData
                    ? const Text(
                        'Or only doors and points linked to cameras you pick',
                      )
                    : null,
                value: _anyCamera,
                onChanged: (v) => setState(() => _anyCamera = v),
              ),
            ],
            if (probe.hasCameras && !keep && !_anyCamera) ...[
              if (_allGroups.isNotEmpty) ...[
                Text('Groups', style: theme.textTheme.bodySmall),
                const SizedBox(height: 4),
                Wrap(
                  spacing: 8,
                  runSpacing: 4,
                  children: [
                    for (final g in _allGroups)
                      FilterChip(
                        label: Text(g),
                        selected: _groups.contains(g),
                        onSelected: (v) => setState(
                          () => v ? _groups.add(g) : _groups.remove(g),
                        ),
                      ),
                  ],
                ),
                const SizedBox(height: 8),
              ],
              Text('Cameras', style: theme.textTheme.bodySmall),
              const SizedBox(height: 4),
              Wrap(
                spacing: 8,
                runSpacing: 4,
                children: [
                  for (final c in cams)
                    FilterChip(
                      label: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                      selected: _cams.contains(c.id),
                      onSelected: (v) => setState(
                        () => v ? _cams.add(c.id) : _cams.remove(c.id),
                      ),
                    ),
                ],
              ),
            ],
            if (!keep) ...[
              _section('Only while'),
              for (final (i, c) in _conditions.indexed)
                Padding(
                  padding: const EdgeInsets.only(bottom: 8),
                  child: Row(
                    children: [
                      Expanded(
                        flex: 3,
                        child: DropdownButtonFormField<int>(
                          isExpanded: true,
                          initialValue: points.any((p) => p.id == c.pointId)
                              ? c.pointId
                              : null,
                          decoration: const InputDecoration(
                            labelText: 'Detector or zone',
                          ),
                          items: [
                            for (final p in points)
                              DropdownMenuItem(
                                value: p.id,
                                child: Text(p.name),
                              ),
                          ],
                          onChanged: (v) => setState(
                            () => _conditions[i] = RuleCondition(
                              pointId: v!,
                              state: c.state,
                            ),
                          ),
                        ),
                      ),
                      const SizedBox(width: 8),
                      Expanded(
                        flex: 2,
                        child: DropdownButtonFormField<String>(
                          isExpanded: true,
                          initialValue: c.state,
                          decoration: const InputDecoration(labelText: 'Is'),
                          items: [
                            for (final e in _pointStates.entries)
                              DropdownMenuItem(
                                value: e.key,
                                child: Text(e.value),
                              ),
                          ],
                          onChanged: (v) => setState(
                            () => _conditions[i] = RuleCondition(
                              pointId: c.pointId,
                              state: v!,
                            ),
                          ),
                        ),
                      ),
                      IconButton(
                        tooltip: 'Remove this condition',
                        icon: const Icon(Icons.delete_outline),
                        onPressed: () =>
                            setState(() => _conditions.removeAt(i)),
                      ),
                    ],
                  ),
                ),
              if (points.isEmpty && _conditions.isEmpty)
                Text(
                  'Conditions use detectors and zones from integrations, such '
                  'as “only while the intruder alarm is set”. Add an '
                  'integration first.',
                  style: theme.textTheme.bodySmall,
                )
              else if (_conditions.length < 10)
                Align(
                  alignment: Alignment.centerLeft,
                  child: TextButton.icon(
                    onPressed: () => setState(
                      () => _conditions.add(
                        RuleCondition(pointId: points.first.id),
                      ),
                    ),
                    icon: const Icon(Icons.add),
                    label: const Text('Add a condition'),
                  ),
                ),
            ],
            if (!probe.isTime && !keep) _section('Times'),
            if (!probe.isTime && !keep)
              SwitchListTile(
                contentPadding: EdgeInsets.zero,
                title: const Text('Only at some times'),
                value: _scheduled,
                onChanged: (v) => setState(() => _scheduled = v),
              ),
            if (_scheduled && !probe.isTime && !keep)
              ScheduleEditor(
                schedule: _schedule,
                onChanged: (v) => setState(() => _schedule = v),
              ),
            const SizedBox(height: 20),
            DropdownButtonFormField<int>(
              isExpanded: true,
              initialValue: _cooldowns.containsKey(_cooldown) ? _cooldown : 60,
              decoration: InputDecoration(
                labelText: probe.isDoor
                    ? 'How often, for each door'
                    : probe.isPoint
                    ? 'How often, for each detector or zone'
                    : probe.hasCameras && !keep
                    ? 'How often, for each camera'
                    : 'How often',
              ),
              items: [
                for (final e in _cooldowns.entries)
                  DropdownMenuItem(value: e.key, child: Text(e.value)),
              ],
              onChanged: (v) => setState(() => _cooldown = v!),
            ),
            _section('Then'),
            for (final (i, a) in _actions.indexed)
              _ActionCard(
                key: ObjectKey(a),
                draft: a,
                cameras: cams,
                points: points,
                integrations: widget.integrations,
                ptz: widget.ptz,
                mailReady: widget.mailReady,
                emailGroups: widget.emailGroups,
                siteKinds: widget.siteKinds,
                onChanged: () => setState(() {}),
                onRemove: () => setState(() => _actions.removeAt(i).dispose()),
              ),
            Align(
              alignment: Alignment.centerLeft,
              child: PopupMenuButton<String>(
                tooltip: 'Add an action',
                onSelected: (t) => setState(
                  () => _actions.add(_ActionDraft(RuleAction(type: t))),
                ),
                itemBuilder: (_) => [
                  for (final g in ruleActionGroups.entries) ...[
                    PopupMenuItem(
                      enabled: false,
                      height: 32,
                      child: Text(
                        g.key.toUpperCase(),
                        style: theme.textTheme.labelSmall?.copyWith(
                          color: theme.colorScheme.primary,
                          letterSpacing: 0.8,
                        ),
                      ),
                    ),
                    for (final k in g.value)
                      PopupMenuItem(value: k, child: Text(ruleActions[k] ?? k)),
                  ],
                ],
                child: const Padding(
                  padding: EdgeInsets.symmetric(vertical: 12),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(Icons.add),
                      SizedBox(width: 8),
                      Text('Add an action'),
                    ],
                  ),
                ),
              ),
            ),
            _section('Response plan'),
            Text(
              'Steps for the operator, one per line. They show beside the '
              'alarm so whoever answers it can tick them off.',
              style: theme.textTheme.bodySmall,
            ),
            const SizedBox(height: 8),
            TextField(
              key: const ValueKey('rule-plan'),
              controller: _plan,
              minLines: 3,
              maxLines: 8,
              decoration: const InputDecoration(
                hintText:
                    'Check the camera for people\n'
                    'Call the keyholder\n'
                    'If confirmed, call the police',
              ),
            ),
            _section('In plain words'),
            Container(
              key: const ValueKey('rule-summary'),
              padding: const EdgeInsets.all(12),
              decoration: BoxDecoration(
                color: theme.colorScheme.surfaceContainerHighest,
                borderRadius: BorderRadius.circular(8),
              ),
              child: Text(
                ruleSentence(
                  _draft,
                  widget.cameras,
                  points: widget.points,
                  doors: widget.doors,
                ),
              ),
            ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  _error!,
                  style: TextStyle(color: theme.colorScheme.error),
                ),
              ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: const Text('Cancel'),
        ),
        FilledButton(
          onPressed: _saving ? null : _save,
          child: const Text('Save rule'),
        ),
      ],
    );
  }
}

class _ActionCard extends StatefulWidget {
  const _ActionCard({
    super.key,
    required this.draft,
    required this.cameras,
    required this.onChanged,
    required this.onRemove,
    this.points = const [],
    this.integrations = const [],
    this.ptz,
    this.mailReady = true,
    this.emailGroups = const [],
    this.siteKinds = const [],
  });

  final List<String> emailGroups;

  /// Kinds the site's own detector finds, for ack_alarm to pick from.
  final List<String> siteKinds;
  final _ActionDraft draft;
  final List<Camera> cameras;
  final List<Point> points;
  final List<Integration> integrations;
  final PtzSource? ptz;
  final bool mailReady;
  final VoidCallback onChanged, onRemove;

  @override
  State<_ActionCard> createState() => _ActionCardState();
}

class _ActionCardState extends State<_ActionCard> {
  Future<PtzInfo>? _presets;
  Future<List<Relay>>? _relays;

  @override
  void initState() {
    super.initState();
    _loadPresets();
  }

  void _loadPresets() {
    final d = widget.draft;
    _presets = d.type == 'ptz_preset' && d.cameraId != 0 && widget.ptz != null
        ? widget.ptz!.ptzInfo(d.cameraId)
        : null;
    _relays = d.type == 'relay' && d.cameraId != 0 && widget.ptz != null
        ? widget.ptz!.relays(d.cameraId)
        : null;
  }

  /// The kinds of alarm an ack_alarm action acknowledges, as chips.
  List<Widget> _ackKinds(BuildContext context, _ActionDraft d) {
    final choices = <String>{
      ...ackAlarmKinds,
      ...widget.siteKinds,
      // Kinds saved before, such as from the API, stay on offer.
      ...d.kinds,
    };
    return [
      const SizedBox(height: 8),
      Text(
        d.kinds.isEmpty
            ? 'Alarms of the kind that started the rule, or of any kind when '
                  'something else did. Pick kinds to choose.'
            : 'Only these kinds:',
        style: Theme.of(context).textTheme.bodySmall,
      ),
      const SizedBox(height: 4),
      Wrap(
        spacing: 8,
        runSpacing: 4,
        children: [
          for (final k in choices)
            FilterChip(
              label: Text(alarmKindLabel(k)),
              selected: d.kinds.contains(k),
              onSelected: d.kinds.length >= maxAckKinds && !d.kinds.contains(k)
                  ? null
                  : (v) => setState(() {
                      v ? d.kinds.add(k) : d.kinds.remove(k);
                      widget.onChanged();
                    }),
            ),
        ],
      ),
      const SizedBox(height: 4),
      Text(
        'Critical alarms, such as fire, always wait for a person.',
        style: Theme.of(context).textTheme.bodySmall,
      ),
    ];
  }

  @override
  Widget build(BuildContext context) {
    final d = widget.draft;
    final theme = Theme.of(context);
    final fields = <Widget>[];
    switch (d.type) {
      case 'ptz_preset':
        fields.addAll([
          DropdownButtonFormField<int>(
            isExpanded: true,
            initialValue: d.cameraId,
            decoration: const InputDecoration(labelText: 'Camera to turn'),
            items: [
              const DropdownMenuItem(
                value: 0,
                child: Text('The camera that raised it'),
              ),
              for (final c in widget.cameras)
                DropdownMenuItem(
                  value: c.id,
                  child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                ),
            ],
            onChanged: (v) => setState(() {
              d.cameraId = v!;
              _loadPresets();
              widget.onChanged();
            }),
          ),
          const SizedBox(height: 8),
          FutureBuilder<PtzInfo>(
            future: _presets,
            builder: (context, snap) {
              final presets = snap.data?.presets ?? const <PtzPreset>[];
              if (presets.isNotEmpty) {
                final known = presets.any((p) => p.token == d.preset.text);
                return DropdownButtonFormField<String>(
                  isExpanded: true,
                  initialValue: known ? d.preset.text : null,
                  decoration: const InputDecoration(labelText: 'Preset'),
                  items: [
                    for (final p in presets)
                      DropdownMenuItem(
                        value: p.token,
                        child: Text(p.name.isEmpty ? p.token : p.name),
                      ),
                  ],
                  onChanged: (v) => setState(() => d.preset.text = v ?? ''),
                );
              }
              return TextField(
                controller: d.preset,
                decoration: InputDecoration(
                  labelText: 'Preset',
                  helperText: snap.connectionState == ConnectionState.waiting
                      ? 'Loading the camera’s presets…'
                      : 'The preset’s number or token, as the camera names it',
                ),
              );
            },
          ),
        ]);
      case 'bookmark':
        fields.add(
          TextField(
            controller: d.note,
            decoration: const InputDecoration(
              labelText: 'Note (optional)',
              helperText: 'Empty uses what happened, such as “Person on Gate”',
            ),
          ),
        );
      case 'email':
        fields.addAll([
          TextField(
            controller: d.to,
            keyboardType: TextInputType.emailAddress,
            decoration: InputDecoration(
              labelText: 'Send to',
              helperText: widget.emailGroups.isEmpty
                  ? 'Email addresses, separated by commas'
                  : 'Email addresses, separated by commas, and/or groups below',
            ),
          ),
          if (widget.emailGroups.isNotEmpty || d.groups.isNotEmpty) ...[
            const SizedBox(height: 8),
            Wrap(
              spacing: 8,
              runSpacing: 4,
              children: [
                for (final g in {...widget.emailGroups, ...d.groups})
                  FilterChip(
                    avatar: const Icon(Icons.groups_outlined, size: 18),
                    label: Text(g),
                    selected: d.groups.contains(g),
                    onSelected: (v) => setState(() {
                      v ? d.groups.add(g) : d.groups.remove(g);
                      widget.onChanged();
                    }),
                  ),
              ],
            ),
          ],
          if (!widget.mailReady)
            Padding(
              padding: const EdgeInsets.only(top: 8),
              child: Text(
                'Set up email (on the Rules tab) before this can send.',
                style: TextStyle(color: theme.colorScheme.error),
              ),
            ),
        ]);
      case 'relay':
        fields.addAll([
          DropdownButtonFormField<int>(
            isExpanded: true,
            initialValue: d.cameraId,
            decoration: const InputDecoration(labelText: 'Camera'),
            items: [
              const DropdownMenuItem(
                value: 0,
                child: Text('The camera that raised it'),
              ),
              for (final c in widget.cameras)
                DropdownMenuItem(
                  value: c.id,
                  child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                ),
            ],
            onChanged: (v) => setState(() {
              d.cameraId = v!;
              _loadPresets();
              widget.onChanged();
            }),
          ),
          const SizedBox(height: 8),
          FutureBuilder<List<Relay>>(
            future: _relays,
            builder: (context, snap) {
              final relays = snap.data ?? const <Relay>[];
              if (relays.isNotEmpty) {
                final known = relays.any((r) => r.token == d.relay.text);
                return DropdownButtonFormField<String>(
                  isExpanded: true,
                  initialValue: known ? d.relay.text : null,
                  decoration: const InputDecoration(labelText: 'Output'),
                  items: [
                    for (final r in relays)
                      DropdownMenuItem(value: r.token, child: Text(r.token)),
                  ],
                  onChanged: (v) => setState(() => d.relay.text = v ?? ''),
                );
              }
              return TextField(
                controller: d.relay,
                decoration: InputDecoration(
                  labelText: 'Output',
                  helperText: snap.connectionState == ConnectionState.waiting
                      ? 'Loading the camera’s outputs…'
                      : 'The output’s token, as the camera names it',
                ),
              );
            },
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.seconds,
            keyboardType: TextInputType.number,
            decoration: const InputDecoration(
              labelText: 'Seconds on',
              helperText: 'Then it switches off again: 1 to 600',
            ),
          ),
        ]);
      case 'sound':
        fields.add(
          TextField(
            controller: d.note,
            decoration: const InputDecoration(
              labelText: 'Message (optional)',
              helperText: 'Every open app plays a tone and shows it, such as “Gate left open”',
            ),
            onChanged: (_) => widget.onChanged(),
          ),
        );
      case 'view':
        fields.add(
          TextField(
            controller: d.view,
            decoration: const InputDecoration(
              labelText: 'Saved view',
              helperText: 'Its name as saved in Live. Apps with a view by this name open it.',
            ),
            onChanged: (_) => widget.onChanged(),
          ),
        );
      case 'reboot' || 'ptz_home' || 'ack_alarm':
        fields.add(
          DropdownButtonFormField<int>(
            isExpanded: true,
            initialValue: d.cameraId,
            decoration: InputDecoration(
              labelText: switch (d.type) {
                'reboot' => 'Camera to restart',
                'ptz_home' => 'Camera to turn',
                _ => 'Camera whose alarms to acknowledge',
              },
            ),
            items: [
              const DropdownMenuItem(
                value: 0,
                child: Text('The event’s camera'),
              ),
              for (final c in widget.cameras)
                DropdownMenuItem(
                  value: c.id,
                  child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                ),
            ],
            onChanged: (v) => setState(() {
              d.cameraId = v!;
              widget.onChanged();
            }),
          ),
        );
        if (d.type == 'ack_alarm') fields.addAll(_ackKinds(context, d));
      case 'alarm' || 'popup':
        fields.addAll([
          DropdownButtonFormField<int>(
            isExpanded: true,
            initialValue: d.cameraId,
            decoration: InputDecoration(
              labelText: d.type == 'alarm'
                  ? 'Alarm on camera'
                  : 'Camera to show',
            ),
            items: [
              DropdownMenuItem(
                value: 0,
                child: Text(
                  d.type == 'alarm'
                      ? 'The event’s camera, or none'
                      : 'The event’s camera',
                ),
              ),
              for (final c in widget.cameras)
                DropdownMenuItem(
                  value: c.id,
                  child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                ),
            ],
            onChanged: (v) => setState(() {
              d.cameraId = v!;
              widget.onChanged();
            }),
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.note,
            decoration: InputDecoration(
              labelText: 'Message (optional)',
              helperText: d.type == 'alarm'
                  ? 'Operators see it in Alarms until they acknowledge it'
                  : 'Shown with the camera, such as “Fire alarm: check the kitchen”',
            ),
          ),
          if (d.type == 'alarm') ...[
            const SizedBox(height: 8),
            DropdownButtonFormField<int>(
              isExpanded: true,
              initialValue: d.priority,
              decoration: const InputDecoration(labelText: 'Priority'),
              items: [
                const DropdownMenuItem(
                  value: 0,
                  child: Text('As set in Alarm handling (usually high)'),
                ),
                for (final p in const [4, 3, 2, 1])
                  DropdownMenuItem(value: p, child: Text(priorityLabel(p))),
              ],
              onChanged: (v) => setState(() {
                d.priority = v!;
                widget.onChanged();
              }),
            ),
            const SizedBox(height: 8),
            SwitchListTile(
              contentPadding: EdgeInsets.zero,
              value: d.popup,
              title: const Text('Also pop up a window'),
              subtitle: const Text(
                'Operators who see this alarm get a window with the message '
                'and the camera, until they acknowledge or close it',
              ),
              onChanged: (v) => setState(() {
                d.popup = v;
                widget.onChanged();
              }),
            ),
            if (d.popup)
              TextField(
                controller: d.message,
                maxLength: 500,
                minLines: 2,
                maxLines: 5,
                decoration: const InputDecoration(
                  labelText: 'Pop-up message',
                  helperText:
                      'Such as “Smoke in the kitchen: call the fire brigade '
                      'on 999 and check the camera”. Empty shows the alarm.',
                ),
              ),
          ],
        ]);
      case 'chat':
        fields.addAll([
          DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: chatServices.containsKey(d.chat) ? d.chat : 'teams',
            decoration: const InputDecoration(labelText: 'Chat'),
            items: [
              for (final e in chatServices.entries)
                DropdownMenuItem(value: e.key, child: Text(e.value)),
            ],
            onChanged: (v) => setState(() => d.chat = v!),
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.url,
            keyboardType: TextInputType.url,
            decoration: InputDecoration(
              labelText: 'Webhook address',
              hintText: 'https://…',
              helperText: switch (d.chat) {
                'teams' =>
                  'In Teams, add the “Post to a channel when a webhook '
                      'request is received” workflow and paste its address',
                'slack' => 'A Slack incoming webhook for the channel',
                'google_chat' => 'A Google Chat space’s webhook',
                _ => 'A Discord channel’s webhook',
              },
              helperMaxLines: 3,
            ),
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.note,
            decoration: const InputDecoration(
              labelText: 'Message (optional)',
              helperText:
                  'Put before what happened, such as “Call the keyholder”',
            ),
          ),
        ]);
      case 'http':
        fields.addAll([
          DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: d.method,
            decoration: const InputDecoration(labelText: 'Method'),
            items: [
              for (final m in const ['POST', 'GET', 'PUT', 'DELETE'])
                DropdownMenuItem(value: m, child: Text(m)),
            ],
            onChanged: (v) => setState(() => d.method = v!),
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.url,
            keyboardType: TextInputType.url,
            decoration: const InputDecoration(
              labelText: 'URL',
              hintText: 'http://10.0.0.20/siren/on',
              helperText: 'For an I/O box, siren, barrier or another system',
            ),
          ),
          if (d.method != 'GET') ...[
            const SizedBox(height: 8),
            TextField(
              key: const ValueKey('action-body'),
              controller: d.body,
              minLines: 2,
              maxLines: 6,
              decoration: const InputDecoration(
                labelText: 'Body (optional)',
                hintText: '{"camera": "{camera}", "what": "{event}"}',
                helperText: 'Sent as JSON when it starts with { or [',
              ),
            ),
          ],
          const SizedBox(height: 8),
          TextField(
            key: const ValueKey('action-headers'),
            controller: d.headers,
            minLines: 1,
            maxLines: 4,
            decoration: const InputDecoration(
              labelText: 'Headers (optional)',
              hintText: 'Authorization: Bearer …',
              helperText: 'One per line, as Name: value',
            ),
          ),
          const SizedBox(height: 8),
          _placeholderHelp(theme),
        ]);
      case 'mqtt':
        final brokers = [
          for (final i in widget.integrations)
            if (i.type == 'mqtt') i,
        ];
        fields.addAll([
          if (brokers.isEmpty)
            Text(
              'Add an MQTT integration first (Settings > Integrations).',
              style: TextStyle(color: theme.colorScheme.error),
            )
          else
            DropdownButtonFormField<int>(
              isExpanded: true,
              initialValue: brokers.any((b) => b.id == d.integrationId)
                  ? d.integrationId
                  : null,
              decoration: const InputDecoration(labelText: 'Broker'),
              items: [
                for (final b in brokers)
                  DropdownMenuItem(value: b.id, child: Text(b.name)),
              ],
              onChanged: (v) => setState(() => d.integrationId = v!),
            ),
          const SizedBox(height: 8),
          TextField(
            key: const ValueKey('action-topic'),
            controller: d.topic,
            decoration: const InputDecoration(
              labelText: 'Topic',
              hintText: 'site/yard/lights/set',
            ),
          ),
          const SizedBox(height: 8),
          TextField(
            key: const ValueKey('action-message'),
            controller: d.body,
            minLines: 1,
            maxLines: 4,
            decoration: const InputDecoration(
              labelText: 'Message (optional)',
              hintText: 'ON',
              helperText:
                  'Empty sends the rule, event, camera and time as JSON',
            ),
          ),
          const SizedBox(height: 8),
          _placeholderHelp(theme),
        ]);
      case 'record':
        fields.addAll([
          DropdownButtonFormField<int>(
            isExpanded: true,
            initialValue: d.cameraId,
            decoration: const InputDecoration(labelText: 'Camera'),
            items: [
              const DropdownMenuItem(
                value: 0,
                child: Text('The event’s camera'),
              ),
              for (final c in widget.cameras)
                DropdownMenuItem(
                  value: c.id,
                  child: Text(c.name.isEmpty ? 'Camera ${c.id}' : c.name),
                ),
            ],
            onChanged: (v) => setState(() {
              d.cameraId = v!;
              widget.onChanged();
            }),
          ),
          const SizedBox(height: 8),
          TextField(
            controller: d.seconds,
            keyboardType: TextInputType.number,
            decoration: const InputDecoration(
              labelText: 'Seconds',
              helperText:
                  'Records even when its schedule or switch says not to: '
                  '10 to 3600. It starts when the rule runs, with no '
                  'recording from before.',
              helperMaxLines: 3,
            ),
          ),
        ]);
      case 'set_point':
        final httpIds = {
          for (final i in widget.integrations)
            if (i.type == 'http') i.id,
        };
        final virtual = [
          for (final p in widget.points)
            if (httpIds.contains(p.integrationId)) p,
        ];
        fields.addAll([
          if (virtual.isEmpty)
            Text(
              'Virtual inputs are points of HTTP integrations. Send one '
              'point to an HTTP integration first, such as “Lockdown”.',
              style: theme.textTheme.bodySmall,
            )
          else
            DropdownButtonFormField<int>(
              isExpanded: true,
              initialValue: virtual.any((p) => p.id == d.pointId)
                  ? d.pointId
                  : null,
              decoration: const InputDecoration(labelText: 'Input'),
              items: [
                for (final p in virtual)
                  DropdownMenuItem(value: p.id, child: Text(p.name)),
              ],
              onChanged: (v) => setState(() => d.pointId = v!),
            ),
          const SizedBox(height: 8),
          DropdownButtonFormField<String>(
            isExpanded: true,
            initialValue: d.state == 'normal' ? 'normal' : 'active',
            decoration: const InputDecoration(labelText: 'Set it'),
            items: const [
              DropdownMenuItem(value: 'active', child: Text('On (active)')),
              DropdownMenuItem(value: 'normal', child: Text('Off (normal)')),
            ],
            onChanged: (v) => setState(() => d.state = v!),
          ),
          const SizedBox(height: 4),
          Text(
            'Other rules can run “only while” it is on, and maps show it.',
            style: theme.textTheme.bodySmall,
          ),
        ]);
    }
    return Card(
      margin: const EdgeInsets.only(bottom: 8),
      child: Padding(
        padding: const EdgeInsets.fromLTRB(12, 4, 4, 12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Row(
              children: [
                Expanded(
                  child: Text(
                    ruleActions[d.type] ?? d.type,
                    style: theme.textTheme.titleSmall,
                  ),
                ),
                IconButton(
                  tooltip: 'Remove this action',
                  icon: const Icon(Icons.delete_outline),
                  onPressed: widget.onRemove,
                ),
              ],
            ),
            Padding(
              padding: const EdgeInsets.only(right: 8),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: fields,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

Widget _placeholderHelp(ThemeData theme) => Text(
  'Can hold ${rulePlaceholders.keys.join(' ')}: '
  '${rulePlaceholders.values.join(', ')}.',
  style: theme.textTheme.bodySmall,
);

/// Sets up the email server rules send through, and sends a test. It pops
/// the saved settings.
class MailDialog extends StatefulWidget {
  const MailDialog({super.key, required this.source, required this.mail});

  final AdminSource source;
  final MailSettings mail;

  @override
  State<MailDialog> createState() => _MailDialogState();
}

class _MailDialogState extends State<MailDialog> {
  late final _host = TextEditingController(text: widget.mail.host);
  late final _port = TextEditingController(text: '${widget.mail.port}');
  late String _security = widget.mail.security;
  late final _user = TextEditingController(text: widget.mail.username);
  final _pw = TextEditingController();
  final _pwFocus = FocusNode();
  late final _from = TextEditingController(text: widget.mail.from);
  final _testTo = TextEditingController();
  MailSettings? _saved;
  String? _error, _testResult;
  bool _busy = false, _testOk = false, _pwMissing = false;

  @override
  void dispose() {
    for (final c in [_host, _port, _user, _pw, _from, _testTo]) {
      c.dispose();
    }
    _pwFocus.dispose();
    super.dispose();
  }

  MailSettings get _typed => MailSettings(
    host: _host.text.trim(),
    port: int.tryParse(_port.text.trim()) ?? 0,
    security: _security,
    username: _user.text.trim(),
    from: _from.text.trim(),
  );

  /// Whether the saved password would go to another server, port or
  /// security than it was typed for: servers after 0.19.0 refuse that
  /// unless it is typed again. With email off the app can't tell which
  /// server it was typed for, so the server says. With no user name there
  /// is no sign-in, and the saved password is dropped, not sent.
  bool get _passwordAgain {
    final was = _saved ?? widget.mail;
    final now = _typed;
    return was.passwordSet &&
        was.host.isNotEmpty &&
        now.host.isNotEmpty &&
        now.username.isNotEmpty &&
        now.serverKey != was.serverKey;
  }

  Future<bool> _save() async {
    if (_passwordAgain && _pw.text.isEmpty) {
      setState(() => _pwMissing = true);
      _pwFocus.requestFocus();
      return false;
    }
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      final saved = await widget.source.setMail(_typed, password: _pw.text);
      // The dialog may have been closed while the server answered.
      if (!mounted) return false;
      setState(() {
        _saved = saved;
        _busy = false;
      });
      return true;
    } catch (e) {
      if (mounted) {
        setState(() {
          _busy = false;
          _error = _message(e);
        });
      }
      return false;
    }
  }

  Future<void> _test() async {
    if (!await _save() || !mounted) return;
    setState(() {
      _busy = true;
      _testResult = null;
    });
    try {
      final err = await widget.source.testMail(_testTo.text.trim());
      // A test can take a while; Close may have been pressed meanwhile.
      if (!mounted) return;
      setState(() {
        _testOk = err == null;
        _testResult = err == null
            ? 'Sent. Check the inbox (and the spam folder).'
            : 'It did not go: $err';
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _testOk = false;
        _testResult = _message(e);
      });
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  @override
  Widget build(BuildContext context) {
    final theme = Theme.of(context);
    final colors = StateColors.read(context);
    final hasPw = (_saved ?? widget.mail).passwordSet;
    final again = _passwordAgain;
    const why =
        'The server, port or security has changed, so enter its password '
        'again.';
    return AlertDialog(
      title: const Text('Email server'),
      scrollable: true,
      content: SizedBox(
        width: 460,
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Rules send email through this server, such as your Microsoft '
              '365 or Google Workspace account, or a relay on your network.',
              style: theme.textTheme.bodySmall,
            ),
            const SizedBox(height: 8),
            TextField(
              controller: _host,
              // The password says when another server needs it.
              onChanged: (_) => setState(() {}),
              decoration: const InputDecoration(
                labelText: 'Server',
                hintText: 'smtp.office365.com',
              ),
            ),
            const SizedBox(height: 8),
            Row(
              children: [
                Expanded(
                  flex: 2,
                  child: DropdownButtonFormField<String>(
                    isExpanded: true,
                    initialValue: _security,
                    decoration: const InputDecoration(labelText: 'Security'),
                    items: const [
                      DropdownMenuItem(
                        value: 'starttls',
                        child: Text('STARTTLS (port 587)'),
                      ),
                      DropdownMenuItem(
                        value: 'tls',
                        child: Text('TLS (port 465)'),
                      ),
                      DropdownMenuItem(
                        value: 'none',
                        child: Text('None (trusted relay)'),
                      ),
                    ],
                    onChanged: (v) => setState(() {
                      _security = v!;
                      _port.text = switch (v) {
                        'tls' => '465',
                        'none' => '25',
                        _ => '587',
                      };
                    }),
                  ),
                ),
                const SizedBox(width: 12),
                Expanded(
                  child: TextField(
                    controller: _port,
                    keyboardType: TextInputType.number,
                    onChanged: (_) => setState(() {}),
                    decoration: const InputDecoration(labelText: 'Port'),
                  ),
                ),
              ],
            ),
            const SizedBox(height: 8),
            TextField(
              controller: _user,
              // The password says whether another server needs it.
              onChanged: (_) => setState(() {}),
              decoration: const InputDecoration(
                labelText: 'User name (optional)',
              ),
            ),
            const SizedBox(height: 8),
            TextField(
              key: const ValueKey('mail-password'),
              controller: _pw,
              focusNode: _pwFocus,
              obscureText: true,
              onChanged: (_) {
                if (_pwMissing) setState(() => _pwMissing = false);
              },
              decoration: InputDecoration(
                labelText: again ? 'Password (required)' : 'Password',
                helperText: again
                    ? why
                    : hasPw
                    ? 'Saved. Leave empty to keep it.'
                    : null,
                helperMaxLines: 2,
                errorText: again && _pwMissing ? why : null,
                errorMaxLines: 2,
              ),
            ),
            const SizedBox(height: 8),
            TextField(
              controller: _from,
              keyboardType: TextInputType.emailAddress,
              decoration: const InputDecoration(
                labelText: 'From address',
                hintText: '${AppBrand.name} <vms@example.com>',
              ),
            ),
            if (_error != null)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Text(
                  _error!,
                  style: TextStyle(color: theme.colorScheme.error),
                ),
              ),
            const Divider(height: 32),
            Row(
              children: [
                Expanded(
                  child: TextField(
                    controller: _testTo,
                    keyboardType: TextInputType.emailAddress,
                    decoration: const InputDecoration(
                      labelText: 'Send a test to',
                    ),
                  ),
                ),
                const SizedBox(width: 12),
                OutlinedButton(
                  onPressed: _busy ? null : _test,
                  child: const Text('Save and send test'),
                ),
              ],
            ),
            if (_testResult != null)
              Padding(
                padding: const EdgeInsets.only(top: 8),
                child: Row(
                  children: [
                    Icon(
                      _testOk ? Icons.check_circle : Icons.error,
                      size: 20,
                      color: _testOk ? colors.normal : theme.colorScheme.error,
                    ),
                    const SizedBox(width: 8),
                    Expanded(child: Text(_testResult!)),
                  ],
                ),
              ),
          ],
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context, _saved),
          child: Text(_saved == null ? 'Cancel' : 'Close'),
        ),
        FilledButton(
          onPressed: _busy
              ? null
              : () async {
                  if (await _save() && context.mounted) {
                    Navigator.pop(context, _saved);
                  }
                },
          child: const Text('Save'),
        ),
      ],
    );
  }
}
