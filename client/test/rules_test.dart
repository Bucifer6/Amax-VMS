import 'dart:async';
import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeRules implements AdminSource, PtzSource, DoorSource, ObjectSource {
  final rules_ = <Rule>[];

  @override
  Future<List<TaughtClass>> classes() async => const [
    TaughtClass(id: 1, name: 'hi-vis vest'),
    TaughtClass(id: 2, name: 'forklift'),
  ];
  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async => const ObjectResults();
  @override
  Future<Uint8List> objectPicture(int id) => throw UnimplementedError();
  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) => throw UnimplementedError();
  @override
  Future<void> deleteClass(int id) async {}
  var mail_ = const MailSettings();
  final saved = <Map<String, dynamic>>[];
  String? mailPassword;
  final tests = <String>[];

  /// Holds a test email until the test lets it go.
  Completer<void>? testGate;

  @override
  Future<List<Rule>> rules() async => List.of(rules_);

  @override
  Future<Rule> saveRule(Rule rule) async {
    saved.add(rule.toJson());
    if (rule.actions.any(
      (a) => a.type == 'http' && !a.url.startsWith('http'),
    )) {
      throw const ApiException(400, 'calling a URL needs an http(s) URL');
    }
    final r = Rule.fromJson({
      ...rule.toJson(),
      'id': rule.id == 0 ? rules_.length + 1 : rule.id,
    });
    rules_.removeWhere((x) => x.id == r.id);
    rules_.add(r);
    return r;
  }

  @override
  Future<void> deleteRule(int id) async =>
      rules_.removeWhere((r) => r.id == id);

  @override
  Future<MailSettings> mail() async => mail_;

  @override
  Future<MailSettings> setMail(MailSettings m, {String password = ''}) async {
    mailPassword = password;
    return mail_ = MailSettings(
      host: m.host,
      port: m.port,
      security: m.security,
      username: m.username,
      from: m.from,
      passwordSet: password.isNotEmpty,
    );
  }

  @override
  Future<RemoteAccess> remote() async => const RemoteAccess();

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async => const RemoteAccess();

  var integrations_ = <Integration>[];
  var points_ = <Point>[];

  @override
  Future<List<Integration>> integrations() async => integrations_;

  @override
  Future<List<LinePattern>> firePanelPatterns() async => const [
    LinePattern(
      match: r'(?i)fire.*?zone (?P<zone>\d+)',
      action: 'active',
      kind: 'fire',
    ),
  ];

  @override
  Future<String?> testLine(
    List<LinePattern> patterns,
    String kind,
    String line,
  ) async => line.contains('FIRE') ? 'Z3 active (fire)' : null;

  @override
  Future<Integration> saveIntegration(
    Integration i, {
    String password = '',
    bool clearPassword = false,
  }) async {
    final saved = Integration(
      id: i.id == 0 ? integrations_.length + 1 : i.id,
      type: i.type,
      name: i.name,
      enabled: i.enabled,
      address: i.address,
      topics: i.topics,
      patterns: i.patterns,
      kind: i.kind,
      token: i.id == 0 && i.type == 'http' ? 'int_secret' : '',
    );
    integrations_ = [
      for (final x in integrations_)
        if (x.id != saved.id) x,
      saved,
    ];
    return saved;
  }

  @override
  Future<void> deleteIntegration(int id) async => integrations_ = [
    for (final x in integrations_)
      if (x.id != id) x,
  ];

  @override
  Future<Integration> newIntegrationToken(int id) async =>
      Integration(id: id, type: 'http', name: 'x', token: 'int_new');

  @override
  Future<List<Point>> points() async => points_;

  @override
  Future<Point> updatePoint(Point p) async {
    points_ = [for (final x in points_) x.id == p.id ? p : x];
    return p;
  }

  @override
  Future<void> deletePoint(int id) async => points_ = [
    for (final x in points_)
      if (x.id != id) x,
  ];

  @override
  Future<String?> testMail(String to) async {
    tests.add(to);
    await testGate?.future;
    return to.startsWith('bad') ? '550 no such user' : null;
  }

  @override
  Future<PtzInfo> ptzInfo(int cameraId) async => const PtzInfo(
    supported: true,
    presets: [
      PtzPreset(token: '1', name: 'Gate'),
      PtzPreset(token: '2', name: 'Yard'),
    ],
  );

  @override
  Future<List<Relay>> relays(int cameraId) async =>
      cameraId == 2 ? const [Relay(token: 'Siren')] : const [];

  @override
  Future<List<Door>> doors() async => const [
    Door(id: 4, systemId: 1, externalId: 'D4', name: 'Back door'),
  ];

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

const cams = [
  Camera(
    id: 1,
    name: 'Car park',
    manufacturer: '',
    model: '',
    streams: [],
    group: 'Site A',
  ),
  Camera(
    id: 2,
    name: 'Gate PTZ',
    manufacturer: '',
    model: '',
    streams: [],
    group: 'Site A',
  ),
];

Future<FakeRules> pump(
  WidgetTester tester, {
  List<Point> points = const [],
  List<Camera> cameras = cams,
  List<Rule> rules = const [],
}) async {
  tester.view.physicalSize = const Size(1000, 2400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final f = FakeRules()
    ..points_ = [...points]
    ..rules_.addAll(rules);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: RulesTab(source: f, cameras: cameras, ptz: f),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return f;
}

void main() {
  testWidgets('admins add a rule with a PTZ preset and an email', (
    tester,
  ) async {
    final f = await pump(tester);
    expect(find.text('No rules yet'), findsOneWidget);
    expect(find.text('Set up email'), findsOneWidget);

    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(find.text('Give the rule a name.'), findsOneWidget);

    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Night person',
    );
    await tester.tap(find.widgetWithText(FilterChip, 'Person'));
    await tester.tap(find.widgetWithText(SwitchListTile, 'Any camera'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Site A'));
    await tester.tap(find.widgetWithText(SwitchListTile, 'Only at some times'));
    await tester.pumpAndSettle();
    expect(find.text('From 18:00'), findsOneWidget);
    for (final d in ['Mon', 'Tue', 'Wed', 'Thu', 'Fri']) {
      await tester.tap(find.widgetWithText(FilterChip, d));
      await tester.pump();
    }
    await tester.pumpAndSettle();

    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(
      find.text('Add at least one thing for the rule to do.'),
      findsOneWidget,
    );

    // Turn the PTZ camera to a preset picked by name.
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Turn a PTZ camera to a preset'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('The camera that raised it'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Gate PTZ').last);
    await tester.pumpAndSettle();
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Preset'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Gate').last);
    await tester.pumpAndSettle();

    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send an email'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Set up email (on the Rules tab)'),
      findsOneWidget,
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Send to'),
      'guard@example.com, boss@example.com',
    );

    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['name'], 'Night person');
    expect(j['when'], {
      'event': 'alarm.started',
      'kinds': ['person'],
      'cameras': <int>[],
      'groups': ['Site A'],
      'schedule': {
        'days': [1, 2, 3, 4, 5],
        'from': '18:00',
        'to': '06:00',
      },
      'doors': <int>[],
      'points': <int>[],
      'conditions': <Map<String, dynamic>>[],
      // Sent for alarm rules, so a newer server can tell none from left
      // out.
      'source_names': <String>[],
    });
    expect(j['actions'], [
      {'type': 'ptz_preset', 'camera_id': 2, 'preset': '1'},
      {
        'type': 'email',
        'to': ['guard@example.com', 'boss@example.com'],
      },
    ]);
    expect(find.text('Night person'), findsOneWidget);
    expect(
      find.textContaining(
        'Starts: Person · Site A · Mon Tue Wed Thu Fri 18:00–06:00',
      ),
      findsOneWidget,
    );
    expect(find.textContaining('Then: turn PTZ camera, email'), findsOneWidget);

    // Turning it off saves it off.
    await tester.tap(find.byType(Switch));
    await tester.pumpAndSettle();
    expect(f.saved.last['enabled'], false);
  });

  testWidgets('a rule switches a camera output', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Siren');
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Switch a camera output'));
    await tester.pumpAndSettle();
    // The camera that raised it: the output is typed.
    expect(find.text('The output’s token, as the camera names it'), findsOne);
    await tester.tap(find.text('The camera that raised it'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Gate PTZ').last);
    await tester.pumpAndSettle();
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Output'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Siren').last);
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Seconds on'), '30');
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(f.saved.last['actions'], [
      {'type': 'relay', 'camera_id': 2, 'relay': 'Siren', 'seconds': 30},
    ]);
    expect(find.textContaining('Then: switch output'), findsOneWidget);
  });

  testWidgets('a smoke detector raises an alarm and posts to Teams while '
      'the intruder alarm is set', (tester) async {
    final f = await pump(
      tester,
      points: const [
        Point(
          id: 7,
          integrationId: 1,
          key: 'L1D12',
          name: 'Kitchen smoke',
          kind: 'smoke',
        ),
        Point(
          id: 9,
          integrationId: 1,
          key: 'Z1',
          name: 'Intruder set',
          kind: 'intruder',
        ),
      ],
    );
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Fire');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('A detector or zone goes active').last);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Smoke detector'));
    await tester.tap(find.widgetWithText(FilterChip, 'Kitchen smoke'));
    await tester.tap(find.text('Add a condition'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<int>, 'Detector or zone'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Intruder set').last);
    await tester.pumpAndSettle();

    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Raise an alarm'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Show a camera to operators'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Post to Teams, Slack or other chat'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Webhook address'),
      'https://example.webhook.office.com/x',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'point.active');
    expect(j['when']['kinds'], ['smoke']);
    expect(j['when']['points'], [7]);
    expect(j['when']['conditions'], [
      {'type': 'point', 'point_id': 9, 'state': 'active'},
    ]);
    expect(j['actions'], [
      {'type': 'alarm', 'camera_id': 0, 'note': ''},
      {'type': 'popup', 'camera_id': 0, 'note': ''},
      {
        'type': 'chat',
        'chat': 'teams',
        'url': 'https://example.webhook.office.com/x',
        'note': '',
      },
    ]);
    expect(
      find.textContaining(
        'A detector or zone goes active: Smoke detector · Kitchen smoke · '
        'while Intruder set is active',
      ),
      findsOneWidget,
    );
    expect(
      find.textContaining('Then: raise alarm, show camera, post to chat'),
      findsOneWidget,
    );
  });

  testWidgets('a door rule picks doors; sign-in rules have no cameras', (
    tester,
  ) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Forced');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('A door event (access, forced, held)').last);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Back door'));
    await tester.pumpAndSettle();
    expect(find.text('Only these doors:'), findsOneWidget);
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Someone fails to sign in').last);
    await tester.pumpAndSettle();
    expect(find.widgetWithText(SwitchListTile, 'Any camera'), findsNothing);
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Post to Teams, Slack or other chat'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Microsoft Teams'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Slack').last);
    await tester.pumpAndSettle();
    expect(find.text('A Slack incoming webhook for the channel'), findsOne);
    await tester.enterText(
      find.widgetWithText(TextField, 'Webhook address'),
      'https://hooks.slack.com/services/x',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'security.login_failed');
    expect(j['when']['doors'], <int>[]);
    expect(j['actions'][0]['chat'], 'slack');
  });

  testWidgets('a rule starts when a taught class is seen', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Vests');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(
      find.text('Someone or something taught to the search is seen').last,
    );
    await tester.pumpAndSettle();
    expect(find.text('Anything taught. Pick some to narrow it.'), findsOne);
    await tester.tap(find.widgetWithText(FilterChip, 'hi-vis vest'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(SwitchListTile, 'Any camera'), findsOne);
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Post to Teams, Slack or other chat'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Webhook address'),
      'https://example.webhook.office.com/x',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'object.class');
    expect(j['when']['kinds'], ['hi-vis vest']);
    expect(find.textContaining('Seen: hi-vis vest · any camera'), findsOne);
  });

  testWidgets('a rule starts when system health finds a problem', (
    tester,
  ) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'On call');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Something stops working (system health)').last);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Any problem. Pick areas to narrow it.'),
      findsOne,
    );
    await tester.tap(find.widgetWithText(FilterChip, 'Recording stopped'));
    await tester.tap(find.widgetWithText(FilterChip, 'Storage'));
    await tester.pumpAndSettle();
    expect(find.text('Only problems with:'), findsOne);
    // Camera problems follow the cameras picked; the rest only rules for
    // every camera.
    expect(find.widgetWithText(SwitchListTile, 'Any camera'), findsOne);
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Post to Teams, Slack or other chat'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Webhook address'),
      'https://example.webhook.office.com/x',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'health.problem');
    expect(j['when']['kinds'], ['recording', 'storage']);
    expect(
      find.textContaining(
        'Something stops working (system health): Recording stopped, '
        'Storage',
      ),
      findsOne,
    );
  });

  testWidgets('a rule starts when a system health problem clears, with the '
      'areas it had', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'All clear');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Something stops working (system health)').last);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Storage'));
    await tester.pumpAndSettle();
    // The all-clear sits next to the problem and keeps the areas picked.
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Something works again (system health)').last);
    await tester.pumpAndSettle();
    expect(find.text('Only problems with:'), findsOne);
    await tester.tap(find.widgetWithText(FilterChip, 'Integrations'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Raise an alarm'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'health.resolved');
    expect(j['when']['kinds'], ['integrations', 'storage']);
    expect(
      find.textContaining(
        'Something works again (system health): Integrations, Storage',
      ),
      findsOne,
    );
    expect(ruleEventGroups['Server']!.take(2), [
      'health.problem',
      'health.resolved',
    ]);
  });

  testWidgets('a rule raises a critical alarm when an alarm escalates', (
    tester,
  ) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Unseen');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(
      find.text('An alarm waits too long to be acknowledged').last,
    );
    await tester.pumpAndSettle();
    // Motion and detections need no acknowledgement, so never escalate.
    expect(find.widgetWithText(FilterChip, 'Motion'), findsNothing);
    expect(find.widgetWithText(FilterChip, 'Person'), findsNothing);
    await tester.tap(find.widgetWithText(FilterChip, 'Tampering'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Raise an alarm'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<int>, 'Priority'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Critical').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['when']['event'], 'alarm.escalated');
    expect(j['when']['kinds'], ['tamper']);
    expect(j['actions'], [
      {'type': 'alarm', 'camera_id': 0, 'note': '', 'priority': 4},
    ]);
    expect(
      find.textContaining('Not acknowledged in time: Tampering'),
      findsOne,
    );
  });

  test('a rule alarm keeps its priority when the rule is saved again', () {
    final a = RuleAction.fromJson({
      'type': 'alarm',
      'camera_id': 2,
      'note': 'Gate',
      'priority': 3,
    });
    expect(a.priority, 3);
    expect(a.toJson(), {
      'type': 'alarm',
      'camera_id': 2,
      'note': 'Gate',
      'priority': 3,
    });
    // None, or one out of range, uses the alarm settings' priority.
    expect(RuleAction.fromJson({'type': 'alarm'}).toJson(), {
      'type': 'alarm',
      'camera_id': 0,
      'note': '',
    });
    expect(RuleAction.fromJson({'type': 'alarm', 'priority': 9}).priority, 0);
    // Other actions never carry one.
    expect(
      RuleAction.fromJson({'type': 'popup', 'priority': 4}).toJson(),
      isNot(contains('priority')),
    );
  });

  testWidgets('a rule the server cannot read shows as broken, to set up '
      'again or remove', (tester) async {
    // As the server sends a rule whose saved settings it can't read.
    Rule broken(int id, String name) => Rule.fromJson({
      'id': id,
      'name': name,
      'enabled': true,
      'when': {'event': '', 'kinds': null, 'cameras': null},
      'actions': [],
      'broken':
          "the rule's saved settings cannot be read; set it up again and "
          'save it',
    });
    expect(broken(3, 'Old gate rule').isBroken, isTrue);
    final f = await pump(
      tester,
      rules: [broken(3, 'Old gate rule'), broken(4, 'Old door rule')],
    );
    expect(
      find.text(
        "Broken, so it never runs: the rule's saved settings cannot be "
        'read; set it up again and save it.',
      ),
      findsNWidgets(2),
    );
    expect(
      find.byWidgetPredicate((w) => w is Icon && w.semanticLabel == 'Broken'),
      findsNWidgets(2),
    );
    // It never runs, so there is nothing to turn on or off.
    Switch switchOf(String name) => tester.widget<Switch>(
      find.descendant(
        of: find.widgetWithText(ListTile, name),
        matching: find.byType(Switch),
      ),
    );
    final sw = switchOf('Old gate rule');
    expect(sw.value, isFalse);
    expect(sw.onChanged, isNull);

    // Setting it up again says why, and starts from the usual event.
    await tester.tap(find.byTooltip('More for Old gate rule'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Set up again'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining("The server can't read this rule's saved settings"),
      findsOne,
    );
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Raise an alarm'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(f.rules_.singleWhere((r) => r.id == 3).isBroken, isFalse);
    expect(f.saved.last['when']['event'], 'alarm.started');
    expect(f.saved.last['cooldown'], 60);
    expect(find.textContaining('Broken, so it never runs'), findsOne);
    expect(switchOf('Old gate rule').onChanged, isNotNull);
    expect(switchOf('Old door rule').onChanged, isNull);

    // The other is removed.
    await tester.tap(find.byTooltip('More for Old door rule'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Remove rule'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Remove rule'));
    await tester.pumpAndSettle();
    expect(f.rules_.map((r) => r.id), [3]);
    expect(find.textContaining('Broken, so it never runs'), findsNothing);
  });

  testWidgets('a rule on an event from a newer server keeps it when saved', (
    tester,
  ) async {
    // As a newer server sends a rule on an event this app doesn't know,
    // with settings this app doesn't know either.
    final when = {
      'event': 'lift.stuck',
      'kinds': ['lift_a', 'lift_b'],
      'cameras': [1],
      'groups': <String>[],
      'schedule': {
        'days': [1, 2],
        'from': '08:00',
        'to': '18:00',
      },
      'doors': [4],
      'points': <int>[],
      'conditions': <Map<String, dynamic>>[],
      'floors': [3, 4],
    };
    final rule = Rule.fromJson({
      'id': 7,
      'name': 'Lift stuck',
      'enabled': true,
      'cooldown': 300,
      'when': when,
      'actions': [
        {'type': 'bookmark', 'camera_id': 0},
      ],
    });
    final f = await pump(tester, rules: [rule]);
    expect(
      find.textContaining("An event this app doesn't know (lift.stuck)"),
      findsOne,
    );
    // Turning it off from the list keeps the event too.
    await tester.tap(
      find.descendant(
        of: find.widgetWithText(ListTile, 'Lift stuck'),
        matching: find.byType(Switch),
      ),
    );
    await tester.pumpAndSettle();
    expect(f.saved.last['when'], when);
    expect(f.saved.last['enabled'], isFalse);

    await tester.tap(find.text('Lift stuck'));
    await tester.pumpAndSettle();
    expect(
      find.widgetWithText(
        DropdownButtonFormField<String>,
        "An event this app doesn't know (lift.stuck)",
      ),
      findsOne,
    );
    expect(find.textContaining('leaves the event and its settings'), findsOne);
    // Its settings can't be changed here, so they aren't shown.
    expect(find.widgetWithText(SwitchListTile, 'Any camera'), findsNothing);
    expect(find.text('Only at some times'), findsNothing);
    // Everything else can change.
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Lift stuck at night',
    );
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Raise an alarm'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final j = f.saved.last;
    expect(j['name'], 'Lift stuck at night');
    expect(j['cooldown'], 300);
    expect(j['when'], when);
    expect((j['actions'] as List).map((a) => a['type']), ['bookmark', 'alarm']);
    expect(
      f.rules_.singleWhere((r) => r.id == 7).event,
      'lift.stuck',
      reason: 'the saved rule still has the event',
    );

    // Picking a known event makes it an ordinary rule.
    await tester.tap(find.text('Lift stuck at night'));
    await tester.pumpAndSettle();
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('A camera goes offline').last);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('leaves the event and its settings'),
      findsNothing,
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(f.saved.last['when']['event'], 'camera.offline');
    expect(f.saved.last['when'], isNot(contains('floors')));
  });

  testWidgets('a rule acknowledges only the kinds of alarm picked', (
    tester,
  ) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Gate open');
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text("Acknowledge a camera's alarms"));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Alarms of the kind that started the rule'),
      findsOne,
    );
    expect(
      find.text('Critical alarms, such as fire, always wait for a person.'),
      findsOne,
    );
    // Fire and other critical kinds are never on offer.
    expect(find.widgetWithText(FilterChip, 'Fire'), findsNothing);
    await tester.tap(find.widgetWithText(FilterChip, 'Loitering').last);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Raised by a rule').last);
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Alarms of the kind that started the rule'),
      findsNothing,
    );
    expect(
      find.textContaining(
        'acknowledge the alarms on its camera (only Loitering, Raised by a '
        'rule)',
      ),
      findsOne,
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(f.saved.last['actions'], [
      {
        'type': 'ack_alarm',
        'camera_id': 0,
        'kinds': ['loitering', 'rule'],
      },
    ]);
    expect(find.textContaining('Then: acknowledge alarms'), findsOne);

    // They are still picked when the rule is changed.
    await tester.tap(find.text('Gate open'));
    await tester.pumpAndSettle();
    expect(
      tester
          .widget<FilterChip>(find.widgetWithText(FilterChip, 'Loitering').last)
          .selected,
      isTrue,
    );
    await tester.tap(find.widgetWithText(FilterChip, 'Loitering').last);
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilterChip, 'Raised by a rule').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    // None picked: the kind of the alarm that started the rule.
    expect(f.saved.last['actions'], [
      {'type': 'ack_alarm', 'camera_id': 0},
    ]);
  });

  test('ack_alarm kinds survive a round trip; other actions have none', () {
    final a = RuleAction.fromJson({
      'type': 'ack_alarm',
      'camera_id': 2,
      'kinds': ['tamper', 'rule'],
    });
    expect(a.kinds, ['tamper', 'rule']);
    expect(a.toJson(), {
      'type': 'ack_alarm',
      'camera_id': 2,
      'kinds': ['tamper', 'rule'],
    });
    expect(RuleAction.fromJson({'type': 'ack_alarm'}).toJson(), {
      'type': 'ack_alarm',
      'camera_id': 0,
    });
    expect(
      RuleAction.fromJson({
        'type': 'reboot',
        'camera_id': 1,
        'kinds': ['tamper'],
      }).toJson(),
      {'type': 'reboot', 'camera_id': 1},
    );
    expect(Rule.fromJson({'id': 1, 'name': 'x'}).isBroken, isFalse);
  });

  testWidgets('the server error shows in the rule dialog', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Siren');
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Call a URL'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'URL'),
      'siren.local',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(find.text('calling a URL needs an http(s) URL'), findsOneWidget);
    expect(f.rules_, isEmpty);
  });

  testWidgets('admins set up email and send a test', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Set up email'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Server'),
      'smtp.example.com',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'User name (optional)'),
      'vms',
    );
    await tester.enterText(find.widgetWithText(TextField, 'Password'), 'pw');
    await tester.enterText(
      find.widgetWithText(TextField, 'From address'),
      'vms@example.com',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Send a test to'),
      'bad@example.com',
    );
    await tester.tap(find.text('Save and send test'));
    await tester.pumpAndSettle();
    expect(find.text('It did not go: 550 no such user'), findsOneWidget);
    expect(f.mailPassword, 'pw');
    expect(find.text('Saved. Leave empty to keep it.'), findsOneWidget);

    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(find.text('Email server: smtp.example.com'), findsOneWidget);
    expect(f.mail_.port, 587);
  });

  testWidgets('a rule for some cameras needs one picked', (tester) async {
    final f = await pump(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Yard');
    await tester.tap(find.byTooltip('Add an action'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Call a URL'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'URL'),
      'https://siren.local/on',
    );
    await tester.tap(find.widgetWithText(SwitchListTile, 'Any camera'));
    await tester.pumpAndSettle();
    // Saved with no camera, it would run for every camera.
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect(
      find.text('Pick a camera or a group, or turn on Any camera.'),
      findsOneWidget,
    );
    expect(f.saved, isEmpty);

    await tester.tap(find.widgetWithText(FilterChip, 'Car park'));
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    expect((f.saved.single['when'] as Map)['cameras'], [1]);
  });

  testWidgets('rules offer only the home server\'s cameras', (tester) async {
    await pump(
      tester,
      cameras: [
        ...cams,
        const Camera(
          id: siteStride + 1,
          name: 'Depot gate',
          manufacturer: '',
          model: '',
          streams: [],
          group: 'Depot',
        ),
      ],
    );
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(SwitchListTile, 'Any camera'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(FilterChip, 'Car park'), findsOneWidget);
    expect(find.text('Depot gate'), findsNothing);
    expect(find.text('Depot'), findsNothing);
  });

  testWidgets('closing the email dialog during a test is safe', (tester) async {
    final f = await pump(tester);
    f.testGate = Completer<void>();
    await tester.tap(find.text('Set up email'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Server'),
      'smtp.example.com',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Send a test to'),
      'guard@example.com',
    );
    await tester.tap(find.text('Save and send test'));
    await tester.pump();
    await tester.tap(find.text('Close'));
    await tester.pumpAndSettle();
    expect(find.text('Send a test to'), findsNothing);
    // The test email goes out after the dialog has gone.
    f.testGate!.complete();
    await tester.pumpAndSettle();
    expect(f.tests, ['guard@example.com']);
    expect(tester.takeException(), isNull);
  });
}
