import 'dart:io' show SocketException;

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/health.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/servers.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/screens/site_health.dart';
import 'package:amax_vms/state/health.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/sessions.dart';
import 'package:amax_vms/state/site_health.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'health_test.dart' show FakeHealth, loadedBoard, problem;
import 'shell_test.dart' show setSize;

final warning1 = problem('backup.none', 'warning', 'backup', 'No backup');
final warning2 = problem('time.drift:2', 'warning', 'time', 'Gate clock');
final critical1 = problem(
  'camera.offline:1',
  'critical',
  'cameras',
  'Front is offline',
  camera: 1,
);

/// An overview with [problems], [online] of [total] cameras and a version.
Map<String, dynamic> overview(
  List<Map<String, dynamic>> problems, {
  int online = 4,
  int total = 4,
  String version = '0.22.0',
}) => {
  'status': problems.any((p) => p['severity'] == 'critical')
      ? 'critical'
      : problems.isEmpty
      ? 'ok'
      : 'warning',
  'problems': problems,
  'cameras': {'total': total, 'online': online, 'offline': total - online},
  'server': {'version': version},
};

/// Signs in with any password; each server's role and health come from
/// [roles] and [answers], by address, and each check is counted.
class SiteClient extends ApiClient {
  SiteClient(super.base, {super.pinnedFingerprint});

  static final roles = <String, String>{};

  /// An overview's JSON, or an error to throw.
  static final answers = <String, Object>{};
  static final loads = <String, int>{};

  @override
  Future<User> login(String username, String password, {String? code}) async =>
      User(id: 1, username: username, role: roles[base.host] ?? 'admin');

  @override
  Future<void> logout() async {}

  @override
  Future<HealthOverview> healthOverview() async {
    loads.update(base.host, (n) => n + 1, ifAbsent: () => 1);
    final a = answers[base.host];
    if (a is Map<String, dynamic>) return HealthOverview.fromJson(a);
    throw a ?? const ApiException(500, 'no answer set');
  }
}

/// Seven servers, one in each state; Annex is signed out.
Future<Sessions> site() async {
  SiteClient.loads.clear();
  SiteClient.roles
    ..clear()
    ..['10.0.0.6'] = 'viewer';
  SiteClient.answers
    ..clear()
    ..['10.0.0.1'] = overview(const [], online: 3, total: 4)
    ..['10.0.0.2'] = overview([warning1, warning2])
    ..['10.0.0.3'] = overview([critical1, warning1])
    ..['10.0.0.4'] = const SocketException('refused')
    ..['10.0.0.5'] = const NotOnServer(404, 'not found');
  final s = Sessions(
    ServerBook(const [
      ServerEntry(slot: 0, name: 'Head office', address: '10.0.0.1'),
      ServerEntry(slot: 1, name: 'Depot', address: '10.0.0.2'),
      ServerEntry(slot: 2, name: 'Retail park', address: '10.0.0.3'),
      ServerEntry(slot: 3, name: 'Warehouse', address: '10.0.0.4'),
      ServerEntry(slot: 4, name: 'Old site', address: '10.0.0.5'),
      ServerEntry(slot: 5, name: 'Gatehouse', address: '10.0.0.6'),
      ServerEntry(slot: 6, name: 'Annex', address: '10.0.0.7'),
    ]),
    clientFactory: (base, fp) => SiteClient(base, pinnedFingerprint: fp),
    persist: false,
  );
  await s.signInAll('john', 'right');
  await s.signOut(6);
  return s;
}

Finder inRow(int slot, Finder f) =>
    find.descendant(of: find.byKey(ValueKey('server-$slot')), matching: f);

Finder statusOf(int slot, String word) => find.descendant(
  of: find.byKey(ValueKey('server-status-$slot')),
  matching: find.text(word),
);

Future<void> pumpList(
  WidgetTester tester,
  Sessions s, {
  double textScale = 1,
  Size size = const Size(900, 2400),
}) async {
  setSize(tester, size);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: MediaQuery.withClampedTextScaling(
        minScaleFactor: textScale,
        maxScaleFactor: textScale,
        child: ServersScreen(sessions: s),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// A watch on its own that has checked [source] once.
Future<HealthWatch> checked(HealthSource source) async {
  final w = HealthWatch(source, null);
  await w.refresh();
  return w;
}

void main() {
  group('Site servers', () {
    testWidgets('each row: name, address, version, cameras and status', (
      tester,
    ) async {
      final s = await site();
      await pumpList(tester, s);
      expect(find.text('Site servers'), findsOneWidget);
      for (final (slot, word, icon) in [
        (0, 'Working', Icons.check_circle),
        (1, '2 warnings', Icons.warning_amber_rounded),
        (2, '1 critical', Icons.error),
        (3, 'Not answering', Icons.cloud_off),
        (4, 'Update needed', Icons.update),
        (5, 'Signed in', Icons.visibility_outlined),
        (6, 'Signed out', Icons.logout),
      ]) {
        expect(statusOf(slot, word), findsOneWidget, reason: word);
        expect(
          find.descendant(
            of: find.byKey(ValueKey('server-status-$slot')),
            matching: find.byIcon(icon),
          ),
          findsOneWidget,
          reason: word,
        );
        // Screen readers hear the state on the server's row.
        expect(
          find.bySemanticsLabel(RegExp('Status: ${RegExp.escape(word)}\\b')),
          findsWidgets,
        );
      }
      expect(inRow(0, find.text('Head office')), findsOneWidget);
      expect(inRow(0, find.text('10.0.0.1')), findsOneWidget);
      expect(
        inRow(0, find.text('Version 0.22.0 · 3 of 4 cameras online')),
        findsOneWidget,
      );
      expect(inRow(0, find.text('Signed in as john (admin)')), findsOneWidget);
      // Why a server can't say is on its row.
      expect(
        inRow(3, find.textContaining('Cannot reach the server')),
        findsOneWidget,
      );
      expect(inRow(4, find.textContaining('older than')), findsOneWidget);
      expect(
        inRow(5, find.text('System health is for operators and admins.')),
        findsOneWidget,
      );
      // Viewers are not asked about health; they'd be refused.
      expect(SiteClient.loads['10.0.0.6'], isNull);
      expect(SiteClient.loads['10.0.0.7'], isNull);
    });

    testWidgets('checks every 30 seconds while it shows, and stops after a '
        'sign-out', (tester) async {
      final s = await site();
      await pumpList(tester, s);
      expect(SiteClient.loads['10.0.0.1'], 1);
      expect(SiteClient.loads['10.0.0.2'], 1);
      // Depot's warnings clear.
      SiteClient.answers['10.0.0.2'] = overview(const []);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(SiteClient.loads['10.0.0.1'], 2);
      expect(statusOf(1, 'Working'), findsOneWidget);
      await s.signOut(0);
      await tester.pumpAndSettle();
      expect(statusOf(0, 'Signed out'), findsOneWidget);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(SiteClient.loads['10.0.0.1'], 2);
      expect(SiteClient.loads['10.0.0.2'], 3);
      await tester.pumpWidget(const SizedBox());
    });

    testWidgets('selecting a server opens its System health', (tester) async {
      final s = await site();
      await pumpList(tester, s);
      await tester.tap(find.text('Retail park'));
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsOneWidget);
      expect(find.text('System health: Retail park'), findsOneWidget);
      expect(find.text('Front is offline'), findsOneWidget);
      await tester.pageBack();
      await tester.pumpAndSettle();
      // A viewer's row opens nothing.
      await tester.tap(find.text('Gatehouse'));
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsNothing);
      // A signed-out one offers to sign in.
      await tester.tap(find.text('Annex'));
      await tester.pumpAndSettle();
      expect(find.text('Sign in to Annex'), findsOneWidget);
    });

    testWidgets('fits at twice the text size', (tester) async {
      final s = await site();
      await pumpList(tester, s, textScale: 2, size: const Size(420, 4000));
      expect(tester.takeException(), isNull);
      expect(statusOf(1, '2 warnings'), findsOneWidget);
    });

    // On a narrow phone at twice the text size, a signed-out server's
    // Sign in moves into its menu, so the row still has room; tapping the
    // row signs in too.
    for (final width in [320.0, 360.0]) {
      testWidgets('fits at twice the text size, ${width.toInt()} wide', (
        tester,
      ) async {
        final s = await site();
        await pumpList(tester, s, textScale: 2, size: Size(width, 4000));
        expect(tester.takeException(), isNull);
        expect(find.byKey(const ValueKey('server-6')), findsOneWidget);
        await tester.ensureVisible(find.byKey(const ValueKey('menu-6')));
        await tester.pumpAndSettle();
        await tester.tap(find.byKey(const ValueKey('menu-6')));
        await tester.pumpAndSettle();
        expect(
          find.descendant(
            of: find.byType(PopupMenuItem<String>),
            matching: find.text('Sign in'),
          ),
          findsOneWidget,
        );
      });
    }
  });

  group('all servers added up', () {
    test('counts problems over every server', () async {
      final ok = await checked(FakeHealth());
      final warn = await checked(FakeHealth([warning1]));
      final both = await checked(FakeHealth([critical1, warning1]));
      final twoWarnings = await checked(FakeHealth([warning1, warning2]));
      final down = await checked(
        FakeHealth()..failWith = const SocketException('refused'),
      );
      final older = await checked(
        FakeHealth()..failWith = const NotOnServer(404, 'not found'),
      );
      final waiting = HealthWatch(FakeHealth(), null);
      for (final (watches, text, level) in [
        ([ok, ok], '2 servers · All working', HealthLevel.ok),
        ([warn, ok], '2 servers · 1 warning', HealthLevel.warning),
        (
          [both, twoWarnings],
          '2 servers · 1 critical · 3 warnings',
          HealthLevel.critical,
        ),
        ([down, ok, ok], '3 servers · 1 not answering', HealthLevel.critical),
        (
          [older, warn],
          '2 servers · 1 warning · 1 not checked',
          HealthLevel.warning,
        ),
        ([older, ok], '2 servers · 1 not checked', null),
        ([waiting, ok], '2 servers · Checking', null),
      ]) {
        final total = siteTotal(watches);
        expect(total.text, text);
        expect(total.level, level, reason: text);
      }
      expect(siteTotal([both, warn]).count, 3);
    });

    test('servers not signed in are counted, not left out', () async {
      final ok = await checked(FakeHealth());
      final both = await checked(FakeHealth([critical1, warning1]));
      final total = siteTotal([ok, ok], signedOut: 1);
      expect(total.servers, 3);
      expect(total.text, '3 servers · 1 signed out');
      // Not "All working" in green: one server can't be checked.
      expect(total.level, isNull);
      expect(total.count, 1);
      final worse = siteTotal([both, ok], signedOut: 2);
      expect(worse.text, '4 servers · 1 critical · 1 warning · 2 signed out');
      expect(worse.level, HealthLevel.critical);
      // The pill shows only the most serious part.
      expect(worse.short, '4 servers · 1 critical');
      expect(worse.worst, '1 critical');
      expect(siteTotal([ok]).short, '1 server · All working');
    });

    test('a server that stops answering says what was last known', () async {
      final h = FakeHealth()..answer = overview([warning1]);
      final w = await checked(h);
      expect(siteFacts(w), 'Version 0.22.0 · 4 of 4 cameras online');
      expect(siteStatus(signedIn: true, watch: w).word, '1 warning');
      h.failWith = const SocketException('refused');
      await w.refresh();
      final status = siteStatus(signedIn: true, watch: w);
      expect(status.state, SiteState.notAnswering);
      expect(status.detail, contains('Last known: 1 warning.'));
      // The version stays; the camera count was for then.
      expect(siteFacts(w), 'Version 0.22.0');
    });

    testWidgets('the top bar pill adds up every server and opens the list', (
      tester,
    ) async {
      final board = await loadedBoard();
      final depot = FakeHealth([warning1]);
      final home = FakeHealth();
      var servers = 0;
      setSize(tester, const Size(1300, 900));
      Future<void> pump() => tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HomeShell(
            board: board,
            views: Views.starter([1]),
            user: const User(id: 2, username: 'sam', role: 'operator'),
            onLogout: () {},
            theme: ThemeChoice(),
            health: home,
            otherHealth: [(name: 'Depot', source: depot)],
            onServers: () => servers++,
          ),
        ),
      );
      await pump();
      await tester.pumpAndSettle();
      final pill = find.byKey(const ValueKey('site health indicator'));
      expect(
        find.descendant(of: pill, matching: find.text('2 servers · 1 warning')),
        findsOneWidget,
      );
      expect(find.byKey(const ValueKey('health indicator')), findsNothing);
      expect(
        find.bySemanticsLabel('System health: 2 servers, 1 warning'),
        findsOneWidget,
      );
      await tester.tap(pill);
      await tester.pumpAndSettle();
      expect(servers, 1);
      // Checked again every 30 seconds.
      final before = (home.loads, depot.loads);
      depot.answer = overview(const []);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(home.loads, before.$1 + 1);
      expect(depot.loads, before.$2 + 1);
      expect(
        find.descendant(
          of: pill,
          matching: find.text('2 servers · All working'),
        ),
        findsOneWidget,
      );
      await tester.pumpWidget(const SizedBox());
      board.dispose();
    });

    testWidgets('on a phone the pill shows the icon and the count', (
      tester,
    ) async {
      final board = await loadedBoard();
      setSize(tester, const Size(400, 800));
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HomeShell(
            board: board,
            views: Views.starter([1]),
            user: const User(id: 2, username: 'sam', role: 'admin'),
            onLogout: () {},
            theme: ThemeChoice(),
            health: FakeHealth([critical1]),
            otherHealth: [
              (name: 'Depot', source: FakeHealth([warning1, warning2])),
            ],
          ),
        ),
      );
      await tester.pumpAndSettle();
      final pill = find.byKey(const ValueKey('site health indicator'));
      expect(
        find.descendant(of: pill, matching: find.text('3')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: pill, matching: find.byIcon(Icons.error)),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(
          'System health: 2 servers, 1 critical, 2 warnings',
        ),
        findsOneWidget,
      );
      await tester.pumpWidget(const SizedBox());
      board.dispose();
    });

    testWidgets('with one server the pill is as before', (tester) async {
      final board = await loadedBoard();
      setSize(tester, const Size(1300, 900));
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HomeShell(
            board: board,
            views: Views.starter([1]),
            user: const User(id: 2, username: 'sam', role: 'operator'),
            onLogout: () {},
            theme: ThemeChoice(),
            health: FakeHealth([warning1]),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('site health indicator')), findsNothing);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('health indicator')),
          matching: find.text('1 warning'),
        ),
        findsOneWidget,
      );
      await tester.pumpWidget(const SizedBox());
      board.dispose();
    });

    testWidgets('the label pairs each state with an icon and a word', (
      tester,
    ) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Column(
              children: [
                for (final state in SiteState.values)
                  SiteStatusLabel(status: SiteStatus(state, state.name)),
              ],
            ),
          ),
        ),
      );
      final icons = {
        for (final state in SiteState.values) siteStatusIcon(state),
      };
      expect(icons, hasLength(SiteState.values.length));
      for (final state in SiteState.values) {
        expect(find.text(state.name), findsOneWidget);
      }
    });
  });

  group('the top bar pill', () {
    /// The shell with three checked servers, one not answering, and
    /// [signedOut] servers not signed in to.
    Future<void> pumpShell(
      WidgetTester tester,
      Size size, {
      double textScale = 1,
      List<String> signedOut = const [],
      List<({String name, HealthSource source})>? others,
      FakeHealth? home,
    }) async {
      final board = await loadedBoard();
      addTearDown(board.dispose);
      setSize(tester, size);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: MediaQuery.withClampedTextScaling(
            minScaleFactor: textScale,
            maxScaleFactor: textScale,
            child: HomeShell(
              board: board,
              views: Views.starter([1]),
              user: const User(id: 2, username: 'sam', role: 'operator'),
              onLogout: () {},
              theme: ThemeChoice(),
              health: home ?? FakeHealth([critical1, warning1]),
              otherHealth:
                  others ??
                  [
                    (name: 'Depot', source: FakeHealth([warning1, warning2])),
                    (
                      name: 'Warehouse',
                      source: FakeHealth()
                        ..failWith = const SocketException('refused'),
                    ),
                  ],
              signedOutServers: signedOut,
              onServers: () {},
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
    }

    final pill = find.byKey(const ValueKey('site health indicator'));

    testWidgets('fits the top bar with many problems, and at twice the text '
        'size', (tester) async {
      for (final (size, scale) in [
        (const Size(1000, 900), 1.0),
        (const Size(1300, 900), 1.0),
        (const Size(1300, 900), 2.0),
        (const Size(1600, 900), 2.0),
      ]) {
        await pumpShell(tester, size, textScale: scale, signedOut: ['Annex']);
        expect(tester.takeException(), isNull, reason: '$size at $scale');
        expect(pill, findsOneWidget, reason: '$size at $scale');
        // Screen readers hear everything.
        expect(
          find.bySemanticsLabel(
            'System health: 4 servers, 1 critical, 1 not answering, '
            '3 warnings, 1 signed out',
          ),
          findsOneWidget,
          reason: '$size at $scale',
        );
        await tester.pumpWidget(const SizedBox());
      }
      // A roomy bar shows the most serious part only; the tooltip has the
      // rest and names the server not signed in.
      await pumpShell(tester, const Size(1600, 900), signedOut: ['Annex']);
      expect(
        find.descendant(
          of: pill,
          matching: find.text('4 servers · 1 critical'),
        ),
        findsOneWidget,
      );
      final tip = tester.widget<Tooltip>(
        find.ancestor(of: pill, matching: find.byType(Tooltip)).first,
      );
      expect(tip.message, contains('1 not answering, 3 warnings'));
      expect(tip.message, contains('Not signed in to Annex.'));
      await tester.pumpWidget(const SizedBox());
    });

    testWidgets('counts a server not signed in, with one server shown', (
      tester,
    ) async {
      await pumpShell(
        tester,
        const Size(1300, 900),
        home: FakeHealth(),
        others: const [],
        signedOut: ['Depot'],
      );
      expect(find.byKey(const ValueKey('health indicator')), findsNothing);
      expect(
        find.descendant(
          of: pill,
          matching: find.text('2 servers · 1 signed out'),
        ),
        findsOneWidget,
      );
      // Not green: the help icon, in grey.
      expect(
        find.descendant(of: pill, matching: find.byIcon(Icons.help)),
        findsOneWidget,
      );
      await tester.pumpWidget(const SizedBox());
    });
  });

  group('checks only while it can be seen', () {
    /// Moves the app to [state] the way the platform does, and back to
    /// the front after the test.
    void appTo(WidgetTester tester, AppLifecycleState state) {
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      final order = [
        AppLifecycleState.resumed,
        AppLifecycleState.inactive,
        AppLifecycleState.hidden,
        AppLifecycleState.paused,
      ];
      final from = order.indexOf(
        tester.binding.lifecycleState ?? AppLifecycleState.resumed,
      );
      final to = order.indexOf(state);
      final steps = from <= to
          ? order.sublist(from + 1, to + 1)
          : order.sublist(to, from).reversed;
      for (final s in steps) {
        tester.binding.handleAppLifecycleStateChanged(s);
      }
    }

    testWidgets('the list stops in the background and checks once on '
        'coming back', (tester) async {
      final s = await site();
      await pumpList(tester, s);
      expect(SiteClient.loads['10.0.0.1'], 1);
      appTo(tester, AppLifecycleState.paused);
      await tester.pump(const Duration(seconds: 90));
      await tester.pumpAndSettle();
      expect(SiteClient.loads['10.0.0.1'], 1);
      appTo(tester, AppLifecycleState.resumed);
      await tester.pumpAndSettle();
      expect(SiteClient.loads['10.0.0.1'], 2);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(SiteClient.loads['10.0.0.1'], 3);
      await tester.pumpWidget(const SizedBox());
    });

    testWidgets('a server\'s System health checks it alone while it covers '
        'the list', (tester) async {
      final s = await site();
      await pumpList(tester, s);
      await tester.tap(find.text('Retail park'));
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsOneWidget);
      final head = SiteClient.loads['10.0.0.1'];
      final retail = SiteClient.loads['10.0.0.3']!;
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      // Only System health checks Retail park, once in 30 seconds; the
      // list under it checks nothing.
      expect(SiteClient.loads['10.0.0.1'], head);
      expect(SiteClient.loads['10.0.0.3'], retail + 1);
      await tester.pageBack();
      await tester.pumpAndSettle();
      // Back on the list, every server is checked at once.
      expect(SiteClient.loads['10.0.0.1'], head! + 1);
      await tester.pumpWidget(const SizedBox());
    });

    testWidgets('the shell stops in the background, not when it only loses '
        'the focus', (tester) async {
      final board = await loadedBoard();
      addTearDown(board.dispose);
      final depot = FakeHealth([warning1]);
      setSize(tester, const Size(1300, 900));
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HomeShell(
            board: board,
            views: Views.starter([1]),
            user: const User(id: 2, username: 'sam', role: 'operator'),
            onLogout: () {},
            theme: ThemeChoice(),
            health: FakeHealth(),
            otherHealth: [(name: 'Depot', source: depot)],
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(depot.loads, 1);
      // A window on a wall that has lost the focus stays up to date.
      appTo(tester, AppLifecycleState.inactive);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(depot.loads, 2);
      appTo(tester, AppLifecycleState.paused);
      await tester.pump(const Duration(seconds: 300));
      await tester.pumpAndSettle();
      expect(depot.loads, 2);
      appTo(tester, AppLifecycleState.resumed);
      await tester.pumpAndSettle();
      expect(depot.loads, 3);
      await tester.pumpWidget(const SizedBox());
    });
  });
}
