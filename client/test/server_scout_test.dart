import 'dart:async';

import 'package:amax_vms/api/finder.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/servers.dart';
import 'package:amax_vms/state/app_prefs.dart';
import 'package:amax_vms/state/server_scout.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/sessions.dart';
import 'package:amax_vms/ui/app_messenger.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'servers_test.dart' show FakeClient, sessions;

/// [FakeClient] for a server that is already set up.
class SetUpClient extends FakeClient {
  SetUpClient(super.base, {super.pinnedFingerprint});

  @override
  Future<SetupInfo> setupInfo() async => const SetupInfo(needed: false);
}

const depot = FoundServer(
  host: '192.168.1.20',
  port: 7443,
  name: 'Depot',
  fingerprint: 'AB:CD:01',
);
const office = FoundServer(
  host: '192.168.1.10',
  port: 7443,
  name: 'Head office',
  fingerprint: 'ff:00',
);
const fresh = FoundServer(
  host: '192.168.1.30',
  port: 7443,
  name: 'New box',
  setupNeeded: true,
);

/// A network that answers with [answer], counting each look.
class FakeNetwork {
  List<FoundServer> answer = const [];
  int looks = 0;

  Future<List<FoundServer>> find() async {
    looks++;
    return answer;
  }
}

const notice = 'Found a new server on this network: Depot (192.168.1.20)';

/// The servers kept as told about.
Future<List<String>?> toldKept() async =>
    (await SharedPreferences.getInstance()).getStringList(ServerScout.toldKey);

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));

  group('which servers are in the list', () {
    test('by certificate, in any form', () {
      const list = [
        ServerEntry(slot: 0, address: 'vms.example', fingerprint: 'abcd01'),
      ];
      expect(ServerScout.isKnown(depot, list), isTrue);
      expect(ServerScout.isKnown(office, list), isFalse);
    });

    test('by address and port', () {
      const list = [
        ServerEntry(slot: 0, address: '192.168.1.20'),
        ServerEntry(slot: 1, address: 'https://192.168.1.10:8443'),
      ];
      expect(ServerScout.isKnown(depot, list), isTrue);
      expect(
        ServerScout.isKnown(office, list),
        isFalse,
        reason: 'another port is another server',
      );
    });

    test('this computer by any of its own names', () {
      const here = FoundServer(
        host: 'localhost',
        port: 7443,
        thisComputer: true,
      );
      expect(
        ServerScout.isKnown(here, const [
          ServerEntry(slot: 0, address: '127.0.0.1'),
        ]),
        isTrue,
      );
      expect(
        ServerScout.isKnown(here, const [
          ServerEntry(slot: 0, address: 'relay.example/abc'),
        ]),
        isFalse,
      );
    });

    test('one added through a relay, by its site ID', () {
      // A relay address's site ID is the start of the server's
      // certificate fingerprint; entries added that way keep no
      // fingerprint of their own.
      const atDepot = FoundServer(
        host: '192.168.1.20',
        port: 7443,
        name: 'Depot',
        fingerprint:
            '01:23:45:67:89:AB:CD:EF:01:23:aa:bb:cc:dd:ee:ff:00:11:22:33'
            ':44:55:66:77:88:99:aa:bb:cc:dd:ee:ff',
      );
      expect(
        ServerScout.isKnown(atDepot, const [
          ServerEntry(
            slot: 0,
            address: 'relay.example.com/0123456789abcdef0123',
          ),
        ]),
        isTrue,
      );
      expect(
        ServerScout.isKnown(atDepot, const [
          ServerEntry(
            slot: 0,
            address: 'relay://relay.example.com:8443/0123456789ABCDEF0123',
          ),
        ]),
        isTrue,
        reason: 'in any form',
      );
      expect(
        ServerScout.isKnown(atDepot, const [
          ServerEntry(
            slot: 0,
            address: 'relay.example.com/ffff456789abcdef0123',
          ),
        ]),
        isFalse,
        reason: 'another site',
      );
      expect(
        ServerScout.isKnown(
          const FoundServer(host: 'relay.example.com', port: 7443),
          const [
            ServerEntry(
              slot: 0,
              address: 'relay.example.com/0123456789abcdef0123',
            ),
          ],
        ),
        isFalse,
        reason: 'not by the relay host',
      );
    });

    test('the message names the server and its address', () {
      expect(newServerMessage(depot), notice);
      expect(
        newServerMessage(const FoundServer(host: '10.0.0.4', port: 9000)),
        'Found a new server on this network: 10.0.0.4:9000',
      );
      expect(
        newServerMessage(
          const FoundServer(
            host: 'localhost',
            port: 7443,
            name: 'Depot',
            thisComputer: true,
          ),
        ),
        'Found a new server on this computer: Depot',
      );
    });
  });

  group('looking for servers', () {
    late FakeNetwork net;
    late List<FoundServer> told;
    Future<NoticeEnd> tell(List<FoundServer> f) {
      told.addAll(f);
      return Future.value(NoticeEnd.answered);
    }

    ServerScout scout({List<ServerEntry> known = const []}) =>
        ServerScout(finder: net.find, known: () => known, onFound: tell);

    setUp(() {
      net = FakeNetwork();
      told = [];
    });

    testWidgets('a new server is told about once, even after a restart', (
      tester,
    ) async {
      net.answer = const [depot, office, fresh];
      final s = scout(
        known: const [ServerEntry(slot: 0, address: '192.168.1.10')],
      )..start();
      addTearDown(s.stop);
      await tester.pump(const Duration(seconds: 19));
      expect(net.looks, 0, reason: 'not while signing in');
      await tester.pump(const Duration(seconds: 1));
      expect(net.looks, 1);
      expect(told.map((f) => f.name), [
        'Depot',
      ], reason: 'not one in the list, nor one waiting for setup');

      await tester.pump(const Duration(minutes: 59));
      expect(net.looks, 1, reason: 'once an hour');
      await tester.pump(const Duration(minutes: 1));
      expect(net.looks, 2);
      expect(told, hasLength(1), reason: 'told once');

      // The app starts again: still told once.
      s.stop();
      final again = scout()..start();
      addTearDown(again.stop);
      await tester.pump(const Duration(seconds: 20));
      expect(net.looks, 3);
      expect(told, hasLength(1));

      // Once set up, the new box is told about.
      net.answer = [
        const FoundServer(host: '192.168.1.30', port: 7443, name: 'New box'),
      ];
      await tester.pump(const Duration(hours: 1));
      expect(told.map((f) => f.name), ['Depot', 'New box']);
    });

    testWidgets('one in the list then removed is not told about as new', (
      tester,
    ) async {
      net.answer = const [depot];
      var known = const [ServerEntry(slot: 0, address: '192.168.1.20')];
      final s = ServerScout(finder: net.find, known: () => known, onFound: tell)
        ..start();
      addTearDown(s.stop);
      await tester.pump(const Duration(seconds: 20));
      known = const [];
      await tester.pump(const Duration(hours: 1));
      expect(net.looks, 2);
      expect(told, isEmpty);
    });

    testWidgets('every 5 minutes while Site servers shows', (tester) async {
      final s = scout()..start();
      addTearDown(s.stop);
      s.watching(true);
      await tester.pump();
      expect(net.looks, 1, reason: 'at once');
      await tester.pump(const Duration(minutes: 5));
      expect(net.looks, 2);
      await tester.pump(const Duration(minutes: 5));
      expect(net.looks, 3);
      s.watching(false);
      await tester.pump(const Duration(minutes: 59));
      expect(net.looks, 3, reason: 'hourly again');
      await tester.pump(const Duration(minutes: 1));
      expect(net.looks, 4);
    });

    testWidgets('nothing while signed out', (tester) async {
      final s = scout();
      s.watching(true);
      await tester.pump(const Duration(hours: 2));
      expect(net.looks, 0);
      s.start();
      s.stop();
      await tester.pump(const Duration(hours: 2));
      expect(net.looks, 0);
    });

    /// Takes the app to the background (minimised, or another app in
    /// front on a phone) or back, through the states between.
    void background(WidgetTester tester, bool away) {
      final b = tester.binding;
      final steps = away
          ? const [
              AppLifecycleState.inactive,
              AppLifecycleState.hidden,
              AppLifecycleState.paused,
            ]
          : const [
              AppLifecycleState.hidden,
              AppLifecycleState.inactive,
              AppLifecycleState.resumed,
            ];
      for (final st in steps) {
        b.handleAppLifecycleStateChanged(st);
      }
    }

    testWidgets('nothing in the background; one look on coming back', (
      tester,
    ) async {
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      net.answer = const [depot];
      final s = scout()..start();
      addTearDown(s.stop);

      background(tester, true);
      s.watching(true); // Site servers left open.
      await tester.pump(const Duration(seconds: 20));
      await tester.pump(const Duration(hours: 3));
      expect(net.looks, 0, reason: 'not minimised or in the background');
      expect(told, isEmpty);
      expect(await toldKept(), isNull);

      background(tester, false);
      await tester.pump();
      expect(net.looks, 1, reason: 'the look that came due, once');
      expect(told.map((f) => f.name), ['Depot']);
      expect(await toldKept(), ['cert:abcd01']);
      await tester.pump(const Duration(minutes: 4));
      expect(net.looks, 1, reason: 'then on time again');
      await tester.pump(const Duration(minutes: 1));
      expect(net.looks, 2);
      expect(told, hasLength(1));
      s.watching(false);
    });

    testWidgets('back soon, before a look is due: no extra look', (
      tester,
    ) async {
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      final s = scout()..start();
      addTearDown(s.stop);
      await tester.pump(const Duration(seconds: 20));
      expect(net.looks, 1);
      background(tester, true);
      await tester.pump(const Duration(minutes: 10));
      background(tester, false);
      await tester.pump();
      expect(net.looks, 1);
      await tester.pump(const Duration(minutes: 50));
      expect(net.looks, 2, reason: 'on the hour, as before');
    });

    testWidgets('one found just before the background is told on return', (
      tester,
    ) async {
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      final answer = Completer<List<FoundServer>>();
      final s = ServerScout(
        finder: () => answer.future,
        known: () => const [],
        onFound: tell,
      )..start();
      addTearDown(s.stop);
      await tester.pump(const Duration(seconds: 20));
      background(tester, true);
      answer.complete(const [depot]);
      await tester.pump(const Duration(seconds: 1));
      expect(told, isEmpty, reason: 'nobody would see it');
      expect(await toldKept(), isNull, reason: 'so not used up');

      background(tester, false);
      await tester.pump();
      expect(told.map((f) => f.name), ['Depot']);
      expect(await toldKept(), ['cert:abcd01']);
    });

    group('runs only while signed in, with notices on', () {
      late Sessions signIns;
      late AppPrefs prefs;
      setUp(() {
        signIns = sessions(const [ServerEntry(slot: 0, address: '10.0.0.1')]);
        prefs = AppPrefs();
      });

      testWidgets('signing out and turning notices off stop it', (
        tester,
      ) async {
        final s = scout();
        final unfollow = s.follow(sessions: signIns, prefs: prefs, web: false);
        addTearDown(unfollow);
        expect(s.running, isFalse, reason: 'signed out');
        await tester.pump(const Duration(hours: 2));
        expect(net.looks, 0);

        await signIns.signInAll('john', 'right');
        expect(s.running, isTrue);
        await tester.pump(const Duration(seconds: 20));
        expect(net.looks, 1);

        // Off in App settings: no more looks.
        await prefs.setNewServerNotices(false);
        expect(s.running, isFalse);
        await tester.pump(const Duration(hours: 3));
        expect(net.looks, 1);

        // On again: the first look 20 seconds later, then hourly.
        await prefs.setNewServerNotices(true);
        expect(s.running, isTrue);
        await tester.pump(const Duration(seconds: 19));
        expect(net.looks, 1);
        await tester.pump(const Duration(seconds: 1));
        expect(net.looks, 2);

        // Signed out: no more looks, even with Site servers open.
        await signIns.signOutAll();
        expect(s.running, isFalse);
        s.watching(true);
        await tester.pump(const Duration(hours: 3));
        expect(net.looks, 2);
        s.watching(false);

        await signIns.signInAll('john', 'right');
        await tester.pump(const Duration(seconds: 20));
        expect(net.looks, 3, reason: 'signed in again');

        unfollow();
        expect(s.running, isFalse);
        await tester.pump(const Duration(hours: 3));
        expect(net.looks, 3);
      });

      testWidgets('never in a browser', (tester) async {
        final s = scout();
        final unfollow = s.follow(sessions: signIns, prefs: prefs, web: true);
        addTearDown(unfollow);
        await signIns.signInAll('john', 'right');
        expect(s.running, isFalse);
        await tester.pump(const Duration(hours: 2));
        expect(net.looks, 0);
      });
    });
  });

  group('it never holds up other messages', () {
    final others = [
      depot,
      for (var i = 2; i <= 5; i++)
        FoundServer(host: '192.168.1.$i', port: 7443, name: 'Site $i'),
    ];

    /// The app with its own messenger, as main.dart has it, and a scout
    /// that tells through it.
    Future<(GlobalKey<AppMessengerState>, ServerScout)> pumpScouted(
      WidgetTester tester,
      FakeNetwork net,
    ) async {
      final messenger = GlobalKey<AppMessengerState>();
      final scout = ServerScout(
        finder: net.find,
        known: () => const [],
        onFound: (f) =>
            showNewServers(messenger.currentState!, f, onAdd: () {}),
      )..start();
      addTearDown(scout.stop);
      await tester.pumpWidget(
        MaterialApp(
          builder: (context, child) => AppMessenger(
            key: messenger,
            onIdle: scout.tellWaiting,
            child: child!,
          ),
          home: const Scaffold(body: SizedBox()),
        ),
      );
      return (messenger, scout);
    }

    /// An alarm message, as the shell shows one.
    void alarm(GlobalKey<AppMessengerState> messenger) =>
        messenger.currentState!
          ..hideCurrentSnackBar()
          ..showSnackBar(
            const SnackBar(
              content: Text('Motion · Back door'),
              duration: Duration(seconds: 10),
            ),
          );

    testWidgets('several new servers make one notice, and an alarm message '
        'shows at once', (tester) async {
      final net = FakeNetwork()..answer = others;
      final (messenger, _) = await pumpScouted(tester, net);
      await tester.pump(const Duration(seconds: 20));
      await tester.pumpAndSettle();
      const several = 'Found 5 new servers on this network.';
      expect(find.text(several), findsOneWidget);
      expect(find.byType(SnackBar), findsOneWidget);

      alarm(messenger);
      await tester.pumpAndSettle();
      expect(find.text('Motion · Back door'), findsOneWidget);
      expect(find.text(several), findsNothing);

      // Back once the alarm message has gone.
      await tester.pump(const Duration(seconds: 10));
      await tester.pumpAndSettle();
      expect(find.text('Motion · Back door'), findsNothing);
      expect(find.text(several), findsOneWidget);
      await tester.tap(find.byTooltip('Close'));
      await tester.pumpAndSettle();
      expect(await toldKept(), hasLength(5));
    });

    testWidgets('it waits for a message already showing', (tester) async {
      final net = FakeNetwork()..answer = const [depot];
      final (messenger, _) = await pumpScouted(tester, net);
      await tester.pump(const Duration(seconds: 19));
      messenger.currentState!.showSnackBar(
        const SnackBar(content: Text('Saved.'), duration: Duration(seconds: 5)),
      );
      await tester.pump(const Duration(seconds: 1));
      await tester.pumpAndSettle();
      expect(net.looks, 1);
      expect(find.text('Saved.'), findsOneWidget);
      expect(find.text(notice), findsNothing);

      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      expect(find.text('Saved.'), findsNothing);
      expect(find.text(notice), findsOneWidget, reason: 'its turn now');

      // Any message that comes takes its place at once, not only one
      // that hides the message showing.
      messenger.currentState!.showSnackBar(
        const SnackBar(content: Text('Copied.')),
      );
      await tester.pumpAndSettle();
      expect(find.text('Copied.'), findsOneWidget);
      expect(find.text(notice), findsNothing);
    });

    testWidgets('with a screen reader on, an alarm message still shows at '
        'once', (tester) async {
      tester.platformDispatcher.accessibilityFeaturesTestValue =
          const FakeAccessibilityFeatures(accessibleNavigation: true);
      addTearDown(
        tester.platformDispatcher.clearAccessibilityFeaturesTestValue,
      );
      final net = FakeNetwork()..answer = const [depot];
      final (messenger, _) = await pumpScouted(tester, net);
      await tester.pump(const Duration(seconds: 20));
      await tester.pumpAndSettle();
      await tester.pump(const Duration(minutes: 2));
      expect(find.text(notice), findsOneWidget, reason: 'stays until closed');

      messenger.currentState!.showSnackBar(
        const SnackBar(
          content: Text('Motion · Back door'),
          showCloseIcon: true,
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Motion · Back door'), findsOneWidget);
      expect(find.text(notice), findsNothing);
      expect(await toldKept(), isNull, reason: 'not read yet');
    });

    testWidgets('one look takes at most ${ServerScout.mostPerLook} new '
        'servers', (tester) async {
      final net = FakeNetwork()
        ..answer = [
          for (var i = 0; i < 50; i++)
            FoundServer(
              host: '10.0.0.$i',
              port: 7443,
              name: 'Fake $i',
              fingerprint: 'aa:$i',
            ),
        ];
      await pumpScouted(tester, net);
      await tester.pump(const Duration(seconds: 20));
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Found ${ServerScout.mostPerLook} new servers on this network.',
        ),
        findsOneWidget,
      );
      expect(find.byType(SnackBar), findsOneWidget);
      await tester.tap(find.byTooltip('Close'));
      await tester.pumpAndSettle();
      expect(await toldKept(), hasLength(ServerScout.mostPerLook));
    });
  });

  group('the notice', () {
    testWidgets('says what was found, once, and Add opens the Add form', (
      tester,
    ) async {
      final net = FakeNetwork()..answer = const [depot];
      final messenger = GlobalKey<ScaffoldMessengerState>();
      final s = sessions(const [
        ServerEntry(slot: 0, name: 'Head office', address: '192.168.1.10'),
      ]);
      late final ServerScout scout;
      scout = ServerScout(
        finder: net.find,
        known: () => s.book.servers,
        onFound: (f) => showNewServers(
          messenger.currentState!,
          f,
          onAdd: () => scout.addHere?.call(f.single),
        ),
      )..start();
      addTearDown(scout.stop);
      await tester.pumpWidget(
        MaterialApp(
          scaffoldMessengerKey: messenger,
          home: ServersScreen(sessions: s, scout: scout, finder: net.find),
        ),
      );
      await tester.pump();
      expect(net.looks, 1, reason: 'Site servers looks at once');
      await tester.pumpAndSettle();
      expect(find.text(notice), findsOneWidget);
      expect(find.byIcon(Icons.dns_outlined), findsWidgets);
      expect(
        tester.getSemantics(find.text(notice)),
        isSemantics(label: notice, isLiveRegion: true),
      );

      await tester.tap(find.byTooltip('Close'));
      await tester.pumpAndSettle();
      await tester.pump(const Duration(minutes: 5));
      expect(net.looks, greaterThanOrEqualTo(2));
      await tester.pumpAndSettle();
      expect(find.text(notice), findsNothing, reason: 'told once');

      // Shown again for the test, with Add.
      showNewServers(messenger.currentState!, [
        depot,
      ], onAdd: () => scout.addHere?.call(depot));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add'));
      await tester.pumpAndSettle();
      expect(find.text('Add a server'), findsWidgets);
      expect(
        find.widgetWithText(TextField, '192.168.1.20'),
        findsOneWidget,
        reason: 'its address filled in',
      );

      await tester.pumpWidget(const SizedBox());
      expect(scout.addHere, isNull);
      expect(scout.closely, isFalse);
    });

    testWidgets('pushed off by another message, it comes back after it', (
      tester,
    ) async {
      final net = FakeNetwork()..answer = const [depot];
      final messenger = GlobalKey<ScaffoldMessengerState>();
      final scout = ServerScout(
        finder: net.find,
        known: () => const [],
        onFound: (f) =>
            showNewServers(messenger.currentState!, f, onAdd: () {}),
      )..start();
      addTearDown(scout.stop);
      await tester.pumpWidget(
        MaterialApp(
          scaffoldMessengerKey: messenger,
          home: const Scaffold(body: SizedBox()),
        ),
      );
      await tester.pump(const Duration(seconds: 20));
      await tester.pumpAndSettle();
      expect(find.text(notice), findsOneWidget);

      // A pop-up event takes its place, as the shell shows one.
      messenger.currentState!
        ..hideCurrentSnackBar()
        ..showSnackBar(
          const SnackBar(
            content: Text('Door forced: Gate 2'),
            duration: Duration(seconds: 5),
          ),
        );
      await tester.pumpAndSettle();
      expect(find.text(notice), findsNothing);
      expect(find.text('Door forced: Gate 2'), findsOneWidget);
      expect(await toldKept(), isNull, reason: 'not read yet');

      await tester.pump(const Duration(seconds: 5));
      await tester.pumpAndSettle();
      expect(find.text('Door forced: Gate 2'), findsNothing);
      expect(
        find.text(notice),
        findsOneWidget,
        reason: 'back after the other message',
      );

      await tester.tap(find.byTooltip('Close'));
      await tester.pumpAndSettle();
      expect(await toldKept(), ['cert:abcd01']);
      await tester.pump(const Duration(hours: 1));
      await tester.pumpAndSettle();
      expect(net.looks, 2);
      expect(find.text(notice), findsNothing, reason: 'told once');
    });

    testWidgets('its time running out in the background does not count', (
      tester,
    ) async {
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      final net = FakeNetwork()..answer = const [depot];
      final messenger = GlobalKey<ScaffoldMessengerState>();
      final scout = ServerScout(
        finder: net.find,
        known: () => const [],
        onFound: (f) =>
            showNewServers(messenger.currentState!, f, onAdd: () {}),
      )..start();
      addTearDown(scout.stop);
      await tester.pumpWidget(
        MaterialApp(
          scaffoldMessengerKey: messenger,
          home: const Scaffold(body: SizedBox()),
        ),
      );
      await tester.pump(const Duration(seconds: 20));
      await tester.pumpAndSettle();
      expect(find.text(notice), findsOneWidget);

      for (final st in const [
        AppLifecycleState.inactive,
        AppLifecycleState.hidden,
        AppLifecycleState.paused,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(st);
      }
      // Its time runs out; it closes once the window shows again.
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(await toldKept(), isNull);

      for (final st in const [
        AppLifecycleState.hidden,
        AppLifecycleState.inactive,
        AppLifecycleState.resumed,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(st);
      }
      await tester.pumpAndSettle();
      expect(find.text(notice), findsOneWidget, reason: 'shown again');
      expect(await toldKept(), isNull);
      await tester.pump(const Duration(seconds: 30));
      await tester.pumpAndSettle();
      expect(find.text(notice), findsNothing);
      expect(await toldKept(), ['cert:abcd01'], reason: 'its time ran out');
    });

    testWidgets('with a screen reader on, it stays until closed', (
      tester,
    ) async {
      tester.platformDispatcher.accessibilityFeaturesTestValue =
          const FakeAccessibilityFeatures(accessibleNavigation: true);
      addTearDown(
        tester.platformDispatcher.clearAccessibilityFeaturesTestValue,
      );
      final messenger = GlobalKey<ScaffoldMessengerState>();
      await tester.pumpWidget(
        MaterialApp(
          scaffoldMessengerKey: messenger,
          home: const Scaffold(body: SizedBox()),
        ),
      );
      var end = <NoticeEnd>[];
      unawaited(
        showNewServers(messenger.currentState!, [
          depot,
        ], onAdd: () {})!.then((e) => end = [e]),
      );
      await tester.pumpAndSettle();
      await tester.pump(const Duration(minutes: 2));
      await tester.pumpAndSettle();
      expect(find.text(notice), findsOneWidget);
      await tester.tap(find.byTooltip('Close'));
      await tester.pumpAndSettle();
      expect(end, [NoticeEnd.answered]);
    });

    testWidgets('Site servers opened for a found server opens Add for it', (
      tester,
    ) async {
      final s = Sessions(
        ServerBook(),
        clientFactory: (base, fp) => SetUpClient(base, pinnedFingerprint: fp),
        persist: false,
      );
      await tester.pumpWidget(
        MaterialApp(
          home: ServersScreen(sessions: s, adding: depot),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.widgetWithText(TextField, '192.168.1.20'), findsOneWidget);

      // Signed in, it is named as it calls itself, unless changed.
      await tester.enterText(find.byKey(const Key('username')), 'john');
      await tester.enterText(find.byKey(const Key('password')), 'right');
      await tester.tap(find.text('Log in'));
      await tester.pumpAndSettle();
      expect(find.text('Name this server'), findsOneWidget);
      expect(find.widgetWithText(TextField, 'Depot'), findsOneWidget);
      await tester.tap(find.byKey(const Key('save-name')));
      await tester.pumpAndSettle();
      expect(s.book.servers.single.name, 'Depot');
      expect(s.book.servers.single.address, '192.168.1.20');
      expect(
        s.book.servers.single.fingerprint,
        isNull,
        reason: "a server on another computer isn't trusted as it says",
      );
      expect(find.text('Depot'), findsOneWidget, reason: 'listed');
    });
  });

  group('Search servers', () {
    List<ServerEntry> many(int n) => [
      for (var i = 0; i < n; i++)
        ServerEntry(
          slot: i,
          name: i == 3 ? 'Depot north' : 'Site $i',
          address: '10.0.1.${i + 1}',
        ),
    ];

    testWidgets('no box with 8 servers or fewer', (tester) async {
      await tester.pumpWidget(
        MaterialApp(home: ServersScreen(sessions: sessions(many(8)))),
      );
      expect(find.byKey(const Key('search-servers')), findsNothing);
    });

    testWidgets('with more than 8, the box keeps those that match', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1000, 3000);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(home: ServersScreen(sessions: sessions(many(9)))),
      );
      final box = find.byKey(const Key('search-servers'));
      expect(box, findsOneWidget);
      expect(find.text('Search servers'), findsOneWidget);
      expect(find.text('Site 8'), findsOneWidget);

      await tester.enterText(box, 'depot');
      await tester.pump();
      expect(find.text('Depot north'), findsOneWidget);
      expect(find.text('Site 8'), findsNothing);

      // By address too, every word.
      await tester.enterText(box, '10.0.1.9');
      await tester.pump();
      expect(find.text('Site 8'), findsOneWidget);
      expect(find.text('Depot north'), findsNothing);

      await tester.enterText(box, 'nowhere');
      await tester.pump();
      expect(find.text('No servers match "nowhere".'), findsOneWidget);
      expect(find.text('Add a server'), findsOneWidget, reason: 'still');

      await tester.tap(find.byTooltip('Clear search'));
      await tester.pump();
      expect(find.text('Site 8'), findsOneWidget);
      expect(find.text('Depot north'), findsOneWidget);
    });

    testWidgets('works at 200% text', (tester) async {
      tester.view.physicalSize = const Size(400, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          home: MediaQuery(
            data: const MediaQueryData(
              size: Size(400, 900),
              textScaler: TextScaler.linear(2),
            ),
            child: ServersScreen(sessions: sessions(many(9))),
          ),
        ),
      );
      final box = find.byKey(const Key('search-servers'));
      await tester.scrollUntilVisible(
        box,
        200,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.enterText(box, 'x');
      await tester.pump();
      expect(tester.takeException(), isNull);
      expect(find.byTooltip('Clear search'), findsOneWidget);
    });
  });
}
