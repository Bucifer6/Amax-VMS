import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/sessions.dart';
import 'package:amax_vms/screens/signed_in.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

final now = DateTime(2026, 12, 16, 12);

/// A server from 0.22 with three people signed in, one of them this app.
class FakeSessions implements SessionSource {
  FakeSessions({this.older = false});

  final bool older;
  int reads = 0;
  final ended = <(List<String>, bool, String)>[];

  List<SignedInSession> rows = [
    SignedInSession(
      id: 'aaaaaaaaaaaaaaaaaaaaaaaa',
      username: 'amy',
      role: 'viewer',
      client: 'Amax app 0.22; Windows',
      device: 'FRONT-DESK',
      ip: '10.0.0.5',
      signedInAt: now.subtract(const Duration(days: 2, hours: 4)),
      lastUsedAt: now.subtract(const Duration(minutes: 3)),
      liveStreams: 3,
      cameras: const [1, 2],
    ),
    SignedInSession(
      id: 'bbbbbbbbbbbbbbbbbbbbbbbb',
      username: 'bob',
      client: 'API',
      ip: '10.0.0.9',
      signedInAt: now.subtract(const Duration(minutes: 40)),
      lastUsedAt: now.subtract(const Duration(seconds: 20)),
    ),
    SignedInSession(
      id: 'cccccccccccccccccccccccc',
      username: 'john',
      role: 'admin',
      client: 'Amax app 0.22; macOS',
      device: 'JOHN-MAC',
      ip: '10.0.0.7',
      signedInAt: now.subtract(const Duration(hours: 1)),
      lastUsedAt: now,
      isThis: true,
    ),
    SignedInSession(
      id: 'dddddddddddddddddddddddd',
      username: 'old',
      signedInAt: now.subtract(const Duration(days: 1)),
      lastUsedAt: now.subtract(const Duration(hours: 2)),
    ),
  ];

  @override
  Future<List<SignedInSession>> signedInSessions() async {
    reads++;
    if (older) throw const NotOnServer(404, '404 page not found');
    return rows;
  }

  @override
  Future<int> endSessions({
    List<String> ids = const [],
    bool allButMe = false,
    String password = '',
    String code = '',
  }) async {
    if (password != 'my password') {
      throw const PasswordRequired(403, 'your password or code is wrong');
    }
    ended.add((ids, allButMe, password));
    final before = rows.length;
    rows = [
      for (final r in rows)
        if (r.isThis || (!allButMe && !ids.contains(r.id))) r,
    ];
    return before - rows.length;
  }
}

const cameras = [
  Camera(id: 1, name: 'Front door', manufacturer: '', model: '', streams: []),
  Camera(id: 2, name: 'Car park', manufacturer: '', model: '', streams: []),
];

Future<void> pumpView(
  WidgetTester tester,
  Widget view, {
  Size size = const Size(1400, 900),
  double text = 1,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(text)),
        child: child!,
      ),
      home: Scaffold(body: view),
    ),
  );
  await tester.pumpAndSettle();
}

Widget view(FakeSessions s) =>
    SignedInView(source: s, cameras: cameras, now: () => now);

Future<void> enterPassword(WidgetTester tester, String password) async {
  await tester.enterText(
    find.byKey(const ValueKey('identity-password')),
    password,
  );
  await tester.tap(
    find.descendant(
      of: find.byType(Dialog),
      matching: find.widgetWithText(FilledButton, 'Sign out'),
    ),
  );
  await tester.pumpAndSettle();
}

void main() {
  test('clients, spans and the app’s own name read plainly', () {
    expect(describeClient('Amax app 0.22; Windows').label, 'App on Windows');
    expect(describeClient('Amax app 0.22; Windows').kind, ClientKind.app);
    expect(describeClient('API').label, 'API');
    expect(describeClient('').label, 'Not known');
    expect(describeClient('curl/8.0').kind, ClientKind.other);
    expect(describeClient('Amax app').label, 'App');
    // An app before 0.22 signs in without naming itself.
    expect(describeClient('Amax app (older)').label, 'App (older version)');
    expect(describeClient('Amax app (older)').kind, ClientKind.app);
    expect(spanText(const Duration(days: 2, hours: 4)), '2 days 4 h');
    expect(spanText(const Duration(days: 1)), '1 day');
    expect(spanText(const Duration(hours: 3, minutes: 10)), '3 h 10 min');
    expect(spanText(const Duration(minutes: 5)), '5 min');
    expect(spanText(const Duration(seconds: 5)), 'Under a minute');
    expect(agoText(const Duration(minutes: 3)), '3 min ago');
    expect(agoText(const Duration(seconds: 3)), 'Just now');
    expect(agoText(const Duration(hours: 5)), '5 h ago');
    expect(agoText(const Duration(days: 4)), '4 days ago');
    expect(appClientName('v0.22.1', 'Windows'), 'Amax app 0.22; Windows');
    expect(appClientName('', 'Linux'), 'Amax app; Linux');
    expect(
      SignedInSession.fromJson({
        'id': 'x',
        'username': 'amy',
        'client': 'API',
        'signed_in_at': '2026-12-16T10:00:00Z',
        'last_used_at': '2026-12-16T11:00:00Z',
        'live_streams': 2,
        'cameras': [4],
        'this': true,
      }).cameras,
      [4],
    );
  });

  testWidgets('the table shows who, on what, from where, how long, what', (
    tester,
  ) async {
    await pumpView(tester, view(FakeSessions()));
    for (final h in [
      'User',
      'Client',
      'Computer',
      'Address',
      'Signed in for',
      'Last used',
      'Watching',
    ]) {
      expect(find.text(h), findsOneWidget, reason: h);
    }
    expect(find.text('john (this app)'), findsOneWidget);
    expect(find.text('App on Windows'), findsOneWidget);
    expect(find.text('API'), findsOneWidget);
    expect(find.text('Not known'), findsOneWidget);
    expect(find.text('FRONT-DESK'), findsOneWidget);
    expect(find.text('2 days 4 h'), findsOneWidget);
    expect(find.text('3 min ago'), findsOneWidget);
    expect(find.text('2 cameras'), findsOneWidget);
    expect(find.text('4 connections signed in'), findsOneWidget);
    // Every client has an icon with its word.
    expect(find.byIcon(Icons.desktop_windows_outlined), findsOneWidget);
    expect(find.byIcon(Icons.code), findsOneWidget);
    expect(find.byIcon(Icons.help_outline), findsOneWidget);
    // What amy watches is named for the pointer and screen readers.
    expect(find.byTooltip('Front door, Car park'), findsOneWidget);
    // This app's own row can't be ticked.
    final boxes = tester.widgetList<Checkbox>(find.byType(Checkbox)).toList();
    expect(boxes.where((c) => c.onChanged == null).length, 1);
    final sign = find.widgetWithText(FilledButton, 'Sign out');
    expect(tester.widget<FilledButton>(sign).onPressed, isNull);
  });

  testWidgets('each tick box names whose session it is', (tester) async {
    final semantics = tester.ensureSemantics();
    await pumpView(tester, view(FakeSessions()));
    expect(find.byType(DataTable), findsOneWidget);
    await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
    expect(
      find.bySemanticsLabel('Select amy, App on Windows, FRONT-DESK'),
      findsOneWidget,
    );
    // It reads as a tick box, and a screen reader's tap ticks the row.
    final amy = find.bySemanticsLabel('Select amy, App on Windows, FRONT-DESK');
    expect(
      tester.getSemantics(amy),
      isSemantics(
        hasCheckedState: true,
        isChecked: false,
        hasEnabledState: true,
        isEnabled: true,
        hasTapAction: true,
      ),
    );
    tester.semantics.tap(
      find.semantics.byLabel('Select amy, App on Windows, FRONT-DESK'),
    );
    await tester.pumpAndSettle();
    expect(find.text('Sign out 1 connection'), findsOneWidget);
    expect(
      tester.getSemantics(amy),
      isSemantics(
        hasCheckedState: true,
        isChecked: true,
        hasEnabledState: true,
        isEnabled: true,
        hasTapAction: true,
      ),
    );
    expect(find.bySemanticsLabel('Select bob, API'), findsOneWidget);
    expect(find.bySemanticsLabel('Select old, Not known'), findsOneWidget);
    // This app's own row says why it can't be ticked.
    final own = find.bySemanticsLabel('john, this app: sign out instead');
    expect(
      tester.getSemantics(own),
      isSemantics(
        hasCheckedState: true,
        isChecked: false,
        hasEnabledState: true,
        isEnabled: false,
      ),
    );
    expect(find.bySemanticsLabel('Select everyone else'), findsOneWidget);
    semantics.dispose();
  });

  testWidgets('the tick box over the table ticks everyone else', (
    tester,
  ) async {
    await pumpView(tester, view(FakeSessions()));
    final all = find.byWidgetPredicate(
      (w) => w is Checkbox && w.semanticLabel == 'Select everyone else',
    );
    await tester.tap(all);
    await tester.pumpAndSettle();
    expect(find.text('Sign out 3 connections'), findsOneWidget);
    expect(tester.widget<Checkbox>(all).value, isTrue);
    // A row's own box takes it off again; the box over them shows some.
    await tester.tap(
      find.byWidgetPredicate(
        (w) => w is Checkbox && w.semanticLabel == 'Select bob, API',
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Sign out 2 connections'), findsOneWidget);
    expect(tester.widget<Checkbox>(all).value, isNull);
    await tester.tap(all);
    await tester.pumpAndSettle();
    expect(find.text('Sign out 3 connections'), findsOneWidget);
    await tester.tap(all);
    await tester.pumpAndSettle();
    expect(find.text('Sign out'), findsOneWidget);
  });

  testWidgets('tick rows, then sign them out with the password', (
    tester,
  ) async {
    final s = FakeSessions();
    await pumpView(tester, view(s));
    await tester.tap(find.text('amy'));
    await tester.tap(find.text('bob'));
    await tester.pumpAndSettle();
    expect(find.text('Sign out 2 connections'), findsOneWidget);
    await tester.tap(find.text('Sign out 2 connections'));
    await tester.pumpAndSettle();
    expect(find.text('Sign out 2 connections?'), findsOneWidget);
    expect(
      find.text('They must sign in again. Their live video stops.'),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Sign out').last);
    await tester.pumpAndSettle();
    // The password is always asked for.
    expect(
      find.text('Enter your password to sign people out.'),
      findsOneWidget,
    );
    await enterPassword(tester, 'wrong');
    expect(s.ended, isEmpty);
    expect(find.text('Your password or code is wrong.'), findsOneWidget);
    await enterPassword(tester, 'my password');
    expect(s.ended.single.$1.toSet(), {
      'aaaaaaaaaaaaaaaaaaaaaaaa',
      'bbbbbbbbbbbbbbbbbbbbbbbb',
    });
    expect(s.ended.single.$2, isFalse);
    expect(find.text('Signed out 2 connections.'), findsOneWidget);
    expect(find.text('amy'), findsNothing);
    expect(find.text('2 connections signed in'), findsOneWidget);
  });

  testWidgets('sign everyone else out keeps this app', (tester) async {
    final s = FakeSessions();
    await pumpView(tester, view(s));
    await tester.tap(find.text('Sign everyone else out'));
    await tester.pumpAndSettle();
    expect(find.text('Sign everyone else out?'), findsOneWidget);
    await tester.tap(
      find.widgetWithText(FilledButton, 'Sign everyone else out'),
    );
    await tester.pumpAndSettle();
    await enterPassword(tester, 'my password');
    expect(s.ended.single.$2, isTrue);
    expect(find.text('Signed out 3 connections.'), findsOneWidget);
    expect(find.text('john (this app)'), findsOneWidget);
    // Nobody else is left to sign out.
    final others = find.widgetWithText(
      OutlinedButton,
      'Sign everyone else out',
    );
    expect(tester.widget<OutlinedButton>(others).onPressed, isNull);
  });

  testWidgets('cancelling signs nobody out', (tester) async {
    final s = FakeSessions();
    await pumpView(tester, view(s));
    await tester.tap(find.text('bob'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Sign out 1 connection'));
    await tester.pumpAndSettle();
    expect(find.text('Sign out 1 connection?'), findsOneWidget);
    await tester.tap(find.text('Cancel'));
    await tester.pumpAndSettle();
    expect(s.ended, isEmpty);
    expect(find.text('bob'), findsOneWidget);
  });

  testWidgets('an older server says what to do instead', (tester) async {
    await pumpView(tester, view(FakeSessions(older: true)));
    expect(
      find.text('This server can’t list who is signed in'),
      findsOneWidget,
    );
    expect(find.textContaining('older than 0.22'), findsOneWidget);
  });

  testWidgets('narrow screens and large text list the sessions as rows', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await pumpView(
      tester,
      view(FakeSessions()),
      size: const Size(400, 900),
      text: 2,
    );
    expect(tester.takeException(), isNull);
    await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
    expect(find.byType(DataTable), findsNothing);
    expect(find.byType(CheckboxListTile), findsWidgets);
    // Ticking a row is announced as a checkbox.
    expect(
      tester.getSemantics(find.widgetWithText(CheckboxListTile, 'amy')),
      isSemantics(hasCheckedState: true, isChecked: false),
    );
    expect(
      find.textContaining('App on Windows · FRONT-DESK · 10.0.0.5'),
      findsOneWidget,
    );
    expect(
      find.textContaining(
        'Signed in for 2 days 4 h · Last used 3 min ago · Watching 2 cameras',
      ),
      findsOneWidget,
    );
    await tester.scrollUntilVisible(
      find.text('john (this app)'),
      200,
      scrollable: find.byType(Scrollable).last,
    );
    expect(tester.takeException(), isNull);
    final own = tester.widget<CheckboxListTile>(
      find.widgetWithText(CheckboxListTile, 'john (this app)'),
    );
    expect(own.onChanged, isNull);
    semantics.dispose();
  });

  testWidgets('a session signed in moments ago reads in sentence case', (
    tester,
  ) async {
    final s = FakeSessions()
      ..rows = [
        SignedInSession(
          id: 'eeeeeeeeeeeeeeeeeeeeeeee',
          username: 'eve',
          client: 'Amax app (older)',
          signedInAt: now.subtract(const Duration(seconds: 10)),
          lastUsedAt: now,
        ),
      ];
    await pumpView(tester, view(s), size: const Size(400, 900));
    expect(
      find.textContaining(
        'Signed in for under a minute · Last used just now · '
        'Watching nothing',
      ),
      findsOneWidget,
    );
    expect(find.textContaining('App (older version)'), findsOneWidget);
  });

  testWidgets('Users and Signed in now sit side by side', (tester) async {
    final s = FakeSessions();
    await pumpView(
      tester,
      UsersAndSessions(
        users: const Text('the user list'),
        sessions: s,
        cameras: cameras,
      ),
    );
    expect(find.text('the user list'), findsOneWidget);
    expect(s.reads, 0); // not asked until shown
    await tester.tap(find.text('Signed in now'));
    await tester.pumpAndSettle();
    expect(s.reads, 1);
    expect(find.text('john (this app)'), findsOneWidget);
    // Without the calls, the user list alone.
    await pumpView(
      tester,
      const UsersAndSessions(users: Text('the user list')),
    );
    expect(find.text('Signed in now'), findsNothing);
  });

  testWidgets('the list is read again while it shows', (tester) async {
    final s = FakeSessions();
    await pumpView(
      tester,
      SignedInView(
        source: s,
        now: () => now,
        refreshEvery: const Duration(seconds: 30),
      ),
    );
    expect(s.reads, 1);
    await tester.pump(const Duration(seconds: 31));
    expect(s.reads, 2);
  });

  testWidgets('it stops reading in the background, and catches up', (
    tester,
  ) async {
    final s = FakeSessions();
    await pumpView(
      tester,
      SignedInView(
        source: s,
        now: () => now,
        refreshEvery: const Duration(seconds: 30),
      ),
    );
    expect(s.reads, 1);
    // The platform passes through each state on the way.
    addTearDown(
      () => tester.binding.handleAppLifecycleStateChanged(
        AppLifecycleState.resumed,
      ),
    );
    for (final st in [
      AppLifecycleState.inactive,
      AppLifecycleState.hidden,
      AppLifecycleState.paused,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(st);
    }
    await tester.pump(const Duration(minutes: 10));
    expect(s.reads, 1);
    for (final st in [
      AppLifecycleState.hidden,
      AppLifecycleState.inactive,
      AppLifecycleState.resumed,
    ]) {
      tester.binding.handleAppLifecycleStateChanged(st);
    }
    await tester.pumpAndSettle();
    expect(s.reads, 2); // at once on coming back
    await tester.pump(const Duration(seconds: 31));
    expect(s.reads, 3);
  });

  testWidgets('it stops reading while another page covers it', (tester) async {
    final s = FakeSessions();
    await pumpView(
      tester,
      SignedInView(
        source: s,
        now: () => now,
        refreshEvery: const Duration(seconds: 30),
      ),
    );
    expect(s.reads, 1);
    final nav = tester.state<NavigatorState>(find.byType(Navigator));
    nav.push(
      MaterialPageRoute<void>(
        builder: (_) => const Scaffold(body: Text('On top')),
      ),
    );
    await tester.pumpAndSettle();
    await tester.pump(const Duration(minutes: 10));
    expect(s.reads, 1);
    nav.pop();
    await tester.pumpAndSettle();
    expect(s.reads, 2);
  });
}
