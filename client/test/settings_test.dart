import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

class FakeAdmin implements AdminSource {
  SystemInfo system = SystemInfo(
    version: '0.7.0',
    startedAt: DateTime(2026, 12, 10, 8),
    mediaAvailable: true,
    retentionDays: 30,
    diskTotal: 2000000000000,
    diskFree: 600000000000,
    minFree: 50000000000,
    recordingsBytes: 1200000000000,
    removedCamerasBytes: 3000000000,
    cameras: [
      CameraStorage(
        cameraId: 1,
        name: 'Gate',
        bytes: 400000000000,
        oldest: DateTime(2026, 11, 10),
        perDay: 13000000000,
      ),
      CameraStorage(
        cameraId: 2,
        name: 'Yard',
        bytes: 800000000000,
        oldest: DateTime(2026, 11, 10),
        perDay: 27000000000,
      ),
      const CameraStorage(cameraId: 3, name: 'New', bytes: 0),
    ],
  );

  @override
  Future<SearchModelStatus> searchModel() async =>
      const SearchModelStatus(state: 'ready', indexed: 18240, waiting: 12);
  @override
  Future<SearchModelStatus> downloadSearchModel() async => searchModel();
  @override
  Future<SystemInfo> systemInfo() async => system;

  final users_ = <UserAccount>[
    const UserAccount(id: 1, username: 'john', role: 'admin'),
    const UserAccount(
      id: 2,
      username: 'guard',
      role: 'viewer',
      twoFactor: true,
    ),
  ];
  final hooks = <Webhook>[];
  final calls = <String>[];

  @override
  Future<List<UserAccount>> users() async => List.of(users_);

  /// Whether user changes need the password again, as after a sign-in
  /// more than ten minutes old.
  bool stepUp = false;

  /// What a user change was confirmed with: the password, or '-'.
  final confirmed = <String>[];

  void _confirm(String password, String what) {
    confirmed.add(password.isEmpty ? '-' : password);
    if (stepUp && password != 'right') {
      throw PasswordRequired(
        403,
        password.isEmpty
            ? 'enter your password to $what'
            : 'your password or code is wrong',
      );
    }
  }

  @override
  Future<UserAccount> addUser(
    String u,
    String p,
    String r, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    _confirm(confirmPassword, 'add a user');
    calls.add('add $u $r');
    final a = UserAccount(id: users_.length + 1, username: u, role: r);
    users_.add(a);
    return a;
  }

  @override
  Future<UserAccount> updateUser(
    int id, {
    String? role,
    String? password,
    bool? disabled,
    bool twoFactorOff = false,
    bool setAccess = false,
    CameraAccess? access,
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    _confirm(confirmPassword, 'change a user');
    calls.add(
      'update $id ${role ?? ''}${password != null ? 'pw' : ''}'
      '${disabled ?? ''}${twoFactorOff ? '2fa-off' : ''}'
      '${setAccess ? 'cams ${access?.cameras} ${access?.groups}' : ''}',
    );
    final i = users_.indexWhere((u) => u.id == id);
    final u = users_[i];
    users_[i] = UserAccount(
      id: id,
      username: u.username,
      role: role ?? u.role,
      disabled: disabled ?? u.disabled,
      twoFactor: !twoFactorOff && u.twoFactor,
      access: setAccess ? access : u.access,
    );
    return users_[i];
  }

  @override
  Future<List<Rule>> rules() async => const [];
  @override
  Future<Rule> saveRule(Rule rule) async => rule;
  @override
  Future<void> deleteRule(int id) async {}
  @override
  Future<MailSettings> mail() async => const MailSettings();
  @override
  Future<MailSettings> setMail(MailSettings m, {String password = ''}) async =>
      m;
  var remote_ = const RemoteAccess();
  String? remoteKey;
  String? remoteCode;

  @override
  Future<RemoteAccess> remote() async => remote_;

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async {
    remoteKey = joinKey;
    remoteCode = enrolCode;
    return remote_ = address.isEmpty
        ? const RemoteAccess(siteId: '0123456789abcdef0123')
        : RemoteAccess(
            address: address,
            siteId: '0123456789abcdef0123',
            appAddress: '$address/0123456789abcdef0123',
            joinKeySet: joinKey.isNotEmpty,
            waiting: 3,
          );
  }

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
      silentMinutes: i.silentMinutes,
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
  Future<String?> testMail(String to) async => null;
  @override
  Future<void> deleteUser(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    _confirm(confirmPassword, 'remove a user');
    users_.removeWhere((u) => u.id == id);
  }

  /// Sessions ended for each user, by id.
  final ended = <int>[];

  @override
  Future<int> endUserSessions(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async {
    _confirm(confirmPassword, 'sign a user out everywhere');
    ended.add(id);
    return 2;
  }

  @override
  Future<List<Webhook>> webhooks() async => List.of(hooks);

  @override
  Future<Webhook> addWebhook(String url, List<String> events) async {
    calls.add('hook $url ${events.join(',')}');
    hooks.add(Webhook(id: 1, url: url, events: events, enabled: true));
    return Webhook(
      id: 1,
      url: url,
      events: events,
      enabled: true,
      secret: 's3cret',
    );
  }

  @override
  Future<Webhook> setWebhookEnabled(int id, bool enabled) async => hooks.first;

  @override
  Future<void> deleteWebhook(int id) async => hooks.clear();

  @override
  Future<String?> testWebhook(int id) async => 'connection refused';
}

const me = User(id: 1, username: 'john', role: 'admin');

Widget app(FakeAdmin a) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: SettingsPage(source: a, me: me),
);

void main() {
  testWidgets('the system tab shows disk space and recordings by camera', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'System'));
    await tester.pumpAndSettle();
    expect(find.textContaining('600 GB free of 2.0 TB'), findsOneWidget);
    expect(find.textContaining('kept for 30 days'), findsOneWidget);
    // (1200 + 600 - 50) GB at 40 GB a day.
    expect(find.textContaining('holds about 44 days'), findsOneWidget);
    expect(find.textContaining('nearly full'), findsNothing);
    // Biggest first.
    expect(
      tester.getTopLeft(find.text('Yard')).dy,
      lessThan(tester.getTopLeft(find.text('Gate')).dy),
    );
    expect(find.text('Nothing recorded yet'), findsOneWidget);
    expect(find.text('Removed cameras'), findsOneWidget);

    a.system = const SystemInfo(
      version: '0.7.0',
      mediaAvailable: true,
      diskTotal: 1000,
      diskFree: 60,
      minFree: 50,
    );
    await tester.tap(find.byTooltip('Check again'));
    await tester.pumpAndSettle();
    expect(find.textContaining('nearly full'), findsOneWidget);
  });

  test('formats sizes', () {
    expect(formatBytes(512), '512 bytes');
    expect(formatBytes(1400000000), '1.4 GB');
    expect(formatBytes(820000000), '820 MB');
  });

  testWidgets('admins add users and change roles', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Users'));
    await tester.pumpAndSettle();
    expect(find.text('john (you)'), findsOneWidget);
    expect(find.byTooltip('Change john'), findsNothing);

    await tester.tap(find.text('Add user').first);
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Username'), 'ops1');
    await tester.enterText(find.widgetWithText(TextField, 'Password'), 'short');
    await tester.tap(find.widgetWithText(FilledButton, 'Add user').last);
    await tester.pumpAndSettle();
    expect(find.text('At least 10 characters.'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Password'),
      'long enough pw',
    );
    await tester.tap(find.textContaining('Operator:'));
    await tester.tap(find.widgetWithText(FilledButton, 'Add user').last);
    await tester.pumpAndSettle();
    expect(a.calls, ['add ops1 operator']);
    expect(find.text('ops1'), findsOneWidget);

    await tester.tap(find.byTooltip('Change guard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Make Operator'));
    await tester.pumpAndSettle();
    expect(a.calls.last, 'update 2 operator');

    // Someone who lost their phone.
    expect(find.textContaining('Two-factor sign-in'), findsOneWidget);
    await tester.tap(find.byTooltip('Change guard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Turn off two-factor sign-in'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Turn it off'));
    await tester.pumpAndSettle();
    expect(a.calls.last, 'update 2 2fa-off');
    expect(find.textContaining('Two-factor sign-in'), findsNothing);
  });

  testWidgets('admins sign a user out everywhere', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Users'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('Change guard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('End sessions'));
    await tester.pumpAndSettle();
    expect(find.text('Sign guard out everywhere?'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(a.ended, isEmpty);

    await tester.tap(find.byTooltip('Change guard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('End sessions'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'End sessions'));
    await tester.pumpAndSettle();
    expect(a.ended, [2]);
    expect(find.text('Signed guard out of 2 sessions.'), findsOneWidget);
  });

  // Servers after 0.19.0 want the admin's password again for these unless
  // they signed in within the last 10 minutes.
  group('user changes after a while ask for the password', () {
    Future<FakeAdmin> users(WidgetTester tester) async {
      tester.view.physicalSize = const Size(1000, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final a = FakeAdmin()..stepUp = true;
      await tester.pumpWidget(app(a));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'Users'));
      await tester.pumpAndSettle();
      return a;
    }

    Future<void> menu(WidgetTester tester, String item) async {
      await tester.tap(find.byTooltip('Change guard'));
      await tester.pumpAndSettle();
      await tester.tap(find.text(item));
      await tester.pumpAndSettle();
    }

    Future<void> confirm(WidgetTester tester, String asked) async {
      expect(find.text('Confirm it’s you'), findsOneWidget);
      expect(find.text(asked), findsOneWidget);
      await tester.enterText(
        find.byKey(const ValueKey('identity-password')),
        'right',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(find.text('Confirm it’s you'), findsNothing);
    }

    testWidgets('adding and changing users', (tester) async {
      final a = await users(tester);
      await tester.tap(find.text('Add user').first);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.widgetWithText(TextField, 'Username'),
        'ops1',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Password'),
        'long enough pw',
      );
      await tester.tap(find.widgetWithText(FilledButton, 'Add user').last);
      await tester.pumpAndSettle();
      await confirm(tester, 'Enter your password to add a user.');
      expect(a.calls, ['add ops1 viewer']);
      expect(a.confirmed, ['-', 'right']);
      expect(find.text('ops1'), findsOneWidget);
      expect(find.text('Added ops1.'), findsOneWidget);

      await menu(tester, 'Make Operator');
      await confirm(tester, 'Enter your password to change a user.');
      expect(a.calls.last, 'update 2 operator');

      await menu(tester, 'Set a new password');
      await tester.enterText(
        find.widgetWithText(TextField, 'New password'),
        'another long one',
      );
      await tester.tap(find.text('Set password'));
      await tester.pumpAndSettle();
      await confirm(tester, 'Enter your password to change a user.');
      expect(a.calls.last, 'update 2 pw');

      await menu(tester, 'Turn off two-factor sign-in');
      await tester.tap(find.text('Turn it off'));
      await tester.pumpAndSettle();
      await confirm(tester, 'Enter your password to change a user.');
      expect(a.calls.last, 'update 2 2fa-off');

      await menu(tester, 'Choose cameras');
      await tester.tap(find.text('Save cameras'));
      await tester.pumpAndSettle();
      await confirm(tester, 'Enter your password to change a user.');
      expect(a.calls.last, startsWith('update 2 cams'));

      await menu(tester, 'Stop sign-in');
      await confirm(tester, 'Enter your password to change a user.');
      expect(a.calls.last, 'update 2 true');
      expect(find.textContaining('Cannot sign in'), findsOneWidget);
    });

    testWidgets('signing a user out everywhere and removing one', (
      tester,
    ) async {
      final a = await users(tester);
      await menu(tester, 'End sessions');
      await tester.tap(find.widgetWithText(FilledButton, 'End sessions'));
      await tester.pumpAndSettle();
      await confirm(
        tester,
        'Enter your password to sign a user out everywhere.',
      );
      expect(a.ended, [2]);
      expect(find.text('Signed guard out of 2 sessions.'), findsOneWidget);

      await menu(tester, 'Remove user');
      await tester.tap(find.widgetWithText(FilledButton, 'Remove user'));
      await tester.pumpAndSettle();
      await confirm(tester, 'Enter your password to remove a user.');
      expect(find.text('guard'), findsNothing);
    });

    testWidgets('cancelling changes nothing and shows no error', (
      tester,
    ) async {
      final a = await users(tester);
      await menu(tester, 'Make Admin');
      expect(find.text('Confirm it’s you'), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(a.calls, isEmpty);
      expect(a.users_[1].role, 'viewer');
      expect(find.byType(SnackBar), findsNothing);

      await menu(tester, 'End sessions');
      await tester.tap(find.widgetWithText(FilledButton, 'End sessions'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(a.ended, isEmpty);
      expect(find.byType(SnackBar), findsNothing);
    });
  });

  testWidgets('webhooks show their secret once and report tests', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.widgetWithText(Tab, 'Webhooks'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Webhooks'));
    await tester.pumpAndSettle();
    expect(find.text('No webhooks'), findsOneWidget);

    await tester.tap(find.text('Add webhook').first);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Address'),
      'ftp://x',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Add webhook').last);
    await tester.pumpAndSettle();
    expect(find.textContaining('starting with https://'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Address'),
      'https://hooks.example/vms',
    );
    await tester.tap(find.textContaining('Cameras:'));
    // Incidents (from server 0.19) are a family of their own.
    await tester.ensureVisible(
      find.text('Incidents opened, changed or closed'),
    );
    await tester.tap(find.text('Incidents opened, changed or closed'));
    await tester.tap(find.widgetWithText(FilledButton, 'Add webhook').last);
    await tester.pumpAndSettle();
    expect(
      a.calls.single,
      'hook https://hooks.example/vms alarm.*,camera.*,incident.*',
    );
    expect(find.text('s3cret'), findsOneWidget);
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();

    await tester.tap(find.byTooltip('More for this webhook'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Send a test event'));
    await tester.pumpAndSettle();
    expect(find.text('Not delivered: connection refused'), findsOneWidget);
  });

  test('webhooks read how their deliveries go', () {
    final h = Webhook.fromJson({
      'id': 3,
      'url': 'https://hooks.example/vms',
      'events': ['alarm.*'],
      'enabled': true,
      'created_at': '2026-12-14T09:00:00Z',
      'last_success_at': '2026-12-14T10:00:00Z',
      'last_failure_at': '2026-12-14T10:05:00Z',
      'last_error': 'the receiver answered 503',
      'pending': 12,
      'failed': 1,
    });
    expect(h.reportsDelivery, isTrue);
    expect(h.failing, isTrue);
    expect(h.pending, 12);
    expect(h.failed, 1);
    final now = DateTime.utc(2026, 12, 14, 10, 7);
    expect(
      webhookDelivery(h, now),
      'Delivered 7 min ago · 12 events waiting · 1 event given up',
    );
    expect(
      webhookFailure(h, now),
      'Last failed 2 min ago: the receiver answered 503',
    );
    // Fresh, from 0.19: nothing sent yet, nothing waiting.
    final fresh = Webhook.fromJson({
      'id': 4,
      'url': 'https://x',
      'events': ['*'],
      'enabled': true,
      'pending': 0,
      'failed': 0,
    });
    expect(fresh.failing, isFalse);
    expect(webhookDelivery(fresh, now), 'Nothing delivered yet');
    expect(webhookFailure(fresh, now), '');
    // Older servers don't say.
    final old = Webhook.fromJson({
      'id': 5,
      'url': 'https://x',
      'events': ['*'],
      'enabled': true,
    });
    expect(old.reportsDelivery, isFalse);
    expect(webhookDelivery(old, now), '');
  });

  testWidgets('each webhook says how its deliveries go', (tester) async {
    tester.view.physicalSize = const Size(1000, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final now = DateTime.now();
    final a = FakeAdmin()
      ..hooks.addAll([
        Webhook(
          id: 1,
          url: 'https://chat.example/hook',
          events: const ['alarm.*'],
          enabled: true,
          lastSuccess: now.subtract(const Duration(minutes: 30)),
          lastFailure: now.subtract(const Duration(minutes: 3)),
          lastError: 'the receiver answered 503',
          pending: 4,
          failed: 2,
        ),
        Webhook(
          id: 2,
          url: 'https://psim.example/in',
          events: const ['*'],
          enabled: true,
          lastSuccess: now.subtract(const Duration(minutes: 1)),
          lastFailure: now.subtract(const Duration(hours: 5)),
          lastError: 'connection refused',
          pending: 0,
          failed: 0,
        ),
      ]);
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.widgetWithText(Tab, 'Webhooks'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Webhooks'));
    await tester.pumpAndSettle();
    expect(
      find.text('Delivered 30 min ago · 4 events waiting · 2 events given up'),
      findsOneWidget,
    );
    expect(
      find.text('Last failed 3 min ago: the receiver answered 503'),
      findsOneWidget,
    );
    expect(find.text('Delivered 1 min ago'), findsOneWidget);
    expect(
      find.text('Last failed 5 h ago: connection refused'),
      findsOneWidget,
    );
    // Only the one failing now has the warning.
    expect(find.byIcon(Icons.warning_amber), findsOneWidget);
  });

  testWidgets('change password checks the new one twice', (tester) async {
    (String, String, String)? got;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async =>
                got = await showDialog<(String, String, String)>(
                  context: context,
                  builder: (_) => const ChangePasswordDialog(),
                ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    final fields = find.byType(TextField);
    await tester.enterText(fields.at(0), 'old password');
    await tester.enterText(fields.at(1), 'new password 1');
    await tester.enterText(fields.at(2), 'new password 2');
    await tester.tap(find.widgetWithText(FilledButton, 'Change password'));
    await tester.pumpAndSettle();
    expect(find.text('The new passwords are not the same.'), findsOneWidget);
    await tester.enterText(fields.at(2), 'new password 1');
    await tester.tap(find.widgetWithText(FilledButton, 'Change password'));
    await tester.pumpAndSettle();
    // No code without two-factor sign-in.
    expect(got, ('old password', 'new password 1', ''));
  });

  testWidgets('change password asks for the code with two-factor sign-in', (
    tester,
  ) async {
    (String, String, String)? got;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async =>
                got = await showDialog<(String, String, String)>(
                  context: context,
                  builder: (_) => const ChangePasswordDialog(twoFactor: true),
                ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    final fields = find.byType(TextField);
    await tester.enterText(fields.at(0), 'old password');
    await tester.enterText(fields.at(1), 'new password 1');
    await tester.enterText(fields.at(2), 'new password 1');
    await tester.tap(find.widgetWithText(FilledButton, 'Change password'));
    await tester.pumpAndSettle();
    expect(
      find.text('Enter the code from your authenticator app.'),
      findsOneWidget,
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Code from your authenticator app'),
      ' 123 456 ',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Change password'));
    await tester.pumpAndSettle();
    expect(got, ('old password', 'new password 1', '123456'));
  });

  testWidgets('admins choose the cameras a user sees', (tester) async {
    tester.view.physicalSize = const Size(1000, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    Camera cam(int id, String name, String group) => Camera(
      id: id,
      name: name,
      manufacturer: '',
      model: '',
      streams: const [],
      group: group,
    );
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(
          source: a,
          me: me,
          cameras: [
            cam(1, 'Gate', 'Site A'),
            cam(2, 'Car park', 'Site A/Car park'),
            cam(3, 'Yard', 'Site B'),
          ],
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Users'));
    await tester.pumpAndSettle();
    expect(find.textContaining('All cameras'), findsWidgets);

    await tester.tap(find.byTooltip('Change guard'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Choose cameras'));
    await tester.pumpAndSettle();
    expect(find.text('Cameras guard sees'), findsOneWidget);
    await tester.tap(find.widgetWithText(SwitchListTile, 'All cameras'));
    await tester.pumpAndSettle();
    expect(find.textContaining('They see 0 of 3'), findsOneWidget);
    // Choosing Site A brings in its subgroup too.
    await tester.tap(find.widgetWithText(CheckboxListTile, 'Site A').first);
    await tester.pumpAndSettle();
    expect(find.textContaining('They see 2 of 3'), findsOneWidget);
    await tester.tap(find.widgetWithText(CheckboxListTile, 'Yard'));
    await tester.pumpAndSettle();
    expect(find.textContaining('They see 3 of 3'), findsOneWidget);
    await tester.tap(find.text('Save cameras'));
    await tester.pumpAndSettle();
    expect(a.calls.last, 'update 2 cams [3] [Site A]');
    expect(find.textContaining('3 cameras'), findsOneWidget);
  });

  testWidgets('admins turn on remote access and copy the app address', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1000, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(app(a));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'System'));
    await tester.pumpAndSettle();
    expect(find.text('Off'), findsOneWidget);

    await tester.tap(find.text('Set up remote access'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(find.text('Enter the relay address'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Relay address'),
      'relay.example.com',
    );
    await tester.enterText(find.widgetWithText(TextField, 'Join key'), 'k1');
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(a.remoteKey, 'k1');
    expect(find.text('Reachable from anywhere'), findsOneWidget);
    expect(find.text('relay.example.com/0123456789abcdef0123'), findsOneWidget);

    await tester.tap(find.text('Change remote access'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Turn off'));
    await tester.pumpAndSettle();
    expect(find.text('Off'), findsOneWidget);
    await tester.pump(const Duration(seconds: 4));
  });

  testWidgets(
    'remote access turns on with the built-in relay and shows a QR code',
    (tester) async {
      tester.view.physicalSize = const Size(1000, 1600);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final a = _EnrolAdmin();
      await tester.pumpWidget(app(a));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'System'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('Uses the Amax relay, relay.amax.example'),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const Key('remote-turn-on')));
      await tester.pumpAndSettle();
      expect(a.sent, ['relay.amax.example code=']);
      // Waiting for the relay's owner: the page shows the code to match.
      expect(find.text('Waiting for approval on the relay'), findsOneWidget);
      expect(find.text('3F0A-9C2E'), findsOneWidget);

      await tester.tap(find.text('Enter enrolment code'));
      await tester.pumpAndSettle();
      await tester.enterText(find.byKey(const Key('enrol-code')), 'K7QD-M2XP');
      await tester.tap(find.text('Join the relay'));
      await tester.pumpAndSettle();
      expect(a.sent.last, 'relay.amax.example code=K7QD-M2XP');
      expect(find.text('Reachable from anywhere'), findsOneWidget);
      expect(find.byKey(const Key('remote-qr')), findsOneWidget);
      expect(find.text('Copy link for a computer'), findsOneWidget);
      await tester.pump(const Duration(seconds: 6));
    },
  );

  testWidgets('admins add a fire panel, try a line and link a detector', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(
          source: a,
          me: me,
          cameras: const [
            Camera(
              id: 4,
              name: 'Kitchen',
              manufacturer: '',
              model: '',
              streams: [],
            ),
          ],
        ),
      ),
    );
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.widgetWithText(Tab, 'Integrations'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Integrations'));
    await tester.pumpAndSettle();
    expect(find.text('No integrations yet.'), findsOneWidget);

    await tester.tap(find.text('Add integration'));
    await tester.pumpAndSettle();
    // The fire panel preset is loaded for a new panel.
    expect(find.text('Pattern 1'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Fire panel',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Serial converter address'),
      '10.0.0.50:4001',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Try a line from the panel'),
      'FIRE Zone 3',
    );
    await tester.tap(find.text('Try'));
    await tester.pumpAndSettle();
    expect(find.text('Gives: Z3 active (fire)'), findsOneWidget);
    await tester.tap(
      find.descendant(
        of: find.byType(AlertDialog),
        matching: find.widgetWithText(FilledButton, 'Add integration'),
      ),
    );
    await tester.pumpAndSettle();
    expect(a.integrations_.single.address, '10.0.0.50:4001');
    expect(a.integrations_.single.patterns, hasLength(1));
    expect(find.textContaining('Fire or intruder panel'), findsOneWidget);

    // The panel reports a detector; the admin names it and links a camera.
    a.points_ = [
      const Point(
        id: 9,
        integrationId: 1,
        key: 'Z3',
        name: 'Z3',
        kind: 'fire',
        state: 'active',
        text: 'FIRE Zone 3',
      ),
    ];
    await tester.pump(const Duration(seconds: 6));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('Active · FIRE Zone 3 · no camera'),
      findsOneWidget,
    );
    await tester.tap(find.text('Z3'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Kitchen smoke',
    );
    await tester.tap(find.widgetWithText(CheckboxListTile, 'Kitchen'));
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(a.points_.single.name, 'Kitchen smoke');
    expect(a.points_.single.cameras, [4]);
    expect(find.text('Kitchen smoke (Z3)'), findsOneWidget);
  });

  test('integrations read and send how often a message is expected', () {
    final i = Integration.fromJson({
      'id': 1,
      'type': 'serial',
      'name': 'Fire panel',
      'enabled': true,
      'config': {'address': '10.0.0.50:4001', 'silent_minutes': 60},
      'last_message_at': '2026-12-13T09:00:00Z',
      'status': {'connected': true, 'last_message_at': '2026-12-13T09:00:40Z'},
    });
    expect(i.silentMinutes, 60);
    // The live time is the later one.
    expect(i.lastMessageAt, DateTime.utc(2026, 12, 13, 9, 0, 40).toLocal());
    expect(i.toJson()['config']['silent_minutes'], 60);
    // An older server sends neither.
    final old = Integration.fromJson({'id': 2, 'type': 'mqtt', 'name': 'x'});
    expect(old.silentMinutes, 0);
    expect(old.lastMessageAt, isNull);
    expect(old.toJson()['config']['silent_minutes'], 0);
    // Only the saved time, after a restart.
    expect(
      Integration.fromJson({'last_message_at': '2026-12-13T09:00:00Z'})
          .lastMessageAt,
      DateTime.utc(2026, 12, 13, 9).toLocal(),
    );
  });

  testWidgets('admins set how often a panel must send, within a week', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final a = FakeAdmin()
      ..integrations_ = [
        Integration(
          id: 1,
          type: 'serial',
          name: 'Fire panel',
          address: '10.0.0.50:4001',
          connected: true,
          silentMinutes: 60,
          lastMessageAt: DateTime.now().subtract(const Duration(minutes: 5)),
        ),
      ];
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(
          source: a,
          me: const User(id: 1, username: 'john', role: 'admin'),
          initialTab: SettingsTab.integrations,
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(
      find.textContaining(
        'Connected to 10.0.0.50:4001 · last message 5 min ago',
      ),
      findsOneWidget,
    );
    await tester.tap(find.byTooltip('Change Fire panel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit'));
    await tester.pumpAndSettle();
    final field = find.byKey(const ValueKey('silent minutes'));
    expect(
      find.descendant(of: field, matching: find.text('60')),
      findsOneWidget,
    );
    await tester.enterText(field, '20000');
    await tester.pump();
    expect(
      find.text(
        'Expect a message every 1 to 10080 minutes (a week), or leave it '
        'empty for no check.',
      ),
      findsOneWidget,
    );
    expect(
      tester
          .widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'))
          .onPressed,
      isNull,
    );
    await tester.enterText(field, '1440');
    await tester.pump();
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(a.integrations_.single.silentMinutes, 1440);

    // Renaming keeps it: the server replaces the whole config.
    await tester.tap(find.byTooltip('Change Fire panel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Main fire panel',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(a.integrations_.single.name, 'Main fire panel');
    expect(a.integrations_.single.silentMinutes, 1440);

    // Empty is no check.
    await tester.tap(find.byTooltip('Change Main fire panel'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Edit'));
    await tester.pumpAndSettle();
    await tester.enterText(field, '');
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(a.integrations_.single.silentMinutes, 0);
    await tester.pumpWidget(const SizedBox());
  });

  test('disk time is said in words, never "about 0 days"', () {
    expect(diskDaysText(0.4), 'less than a day');
    expect(diskDaysText(1.2), 'about 1 day');
    expect(diskDaysText(12.4), 'about 12 days');
  });
}

/// A server whose relay asks its owner to approve it, until it gets an
/// enrolment code.
class _EnrolAdmin extends FakeAdmin {
  _EnrolAdmin() {
    remote_ = const RemoteAccess(
      siteId: '3f0a9c2e7d4b51a8e6c0',
      defaultRelay: 'relay.amax.example',
    );
  }

  final sent = <String>[];

  @override
  Future<RemoteAccess> remote() async => remote_;

  @override
  Future<RemoteAccess> setRemote(
    String address, {
    String joinKey = '',
    bool clearJoinKey = false,
    String enrolCode = '',
  }) async {
    sent.add('$address code=$enrolCode');
    return remote_ = enrolCode.isEmpty
        ? RemoteAccess(
            address: address,
            siteId: '3f0a9c2e7d4b51a8e6c0',
            defaultRelay: 'relay.amax.example',
            pending: true,
            match: '3F0A-9C2E',
            relayAdmin: 'https://relay.amax.example/admin',
          )
        : RemoteAccess(
            address: address,
            siteId: '3f0a9c2e7d4b51a8e6c0',
            appAddress: '$address/3f0a9c2e7d4b51a8e6c0',
            defaultRelay: 'relay.amax.example',
            waiting: 3,
            pairLink: 'amaxvms://add?relay=$address&site=3f0a9c2e7d4b51a8e6c0',
          );
  }
}
