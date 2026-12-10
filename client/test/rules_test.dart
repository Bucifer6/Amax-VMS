import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeRules implements AdminSource, PtzSource {
  final rules_ = <Rule>[];
  var mail_ = const MailSettings();
  final saved = <Map<String, dynamic>>[];
  String? mailPassword;
  final tests = <String>[];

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

Future<FakeRules> pump(WidgetTester tester) async {
  tester.view.physicalSize = const Size(1000, 1600);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final f = FakeRules();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: RulesTab(source: f, cameras: cams, ptz: f),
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
}
