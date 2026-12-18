import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart' show AlarmsPage;
import 'package:amax_vms/screens/app_settings.dart';
import 'package:amax_vms/screens/event_prefs.dart' show MyEventPrefsPage;
import 'package:amax_vms/screens/live.dart' show SmallStreamMark;
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/app_prefs.dart';
import 'package:amax_vms/state/data_saver.dart';
import 'package:amax_vms/state/desktop_notices.dart';
import 'package:amax_vms/state/live_budget.dart';
import 'package:amax_vms/state/overlays.dart';
import 'package:amax_vms/state/tile_fit.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/main_menu.dart' show MainMenuList;
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/video/live_engine.dart';
import 'package:amax_vms/windows/main_window.dart';
import 'package:amax_vms/windows/monitors.dart' show mainWindowCall;
import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:flutter/services.dart';
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show alarmEv;
import 'shell_test.dart'
    show admin, hoverOver, setSize, setUpBoard, videoActions, viewer;
import 'shell_test.dart' show openPage;

/// Desktop notifications kept for the test to read.
class FakeNotices implements DesktopNotices {
  final sent = <DesktopNotice>[];

  /// How many times every notice was taken away.
  int cleared = 0;

  @override
  void Function(String payload)? onOpen;

  @override
  Future<void> show(DesktopNotice notice) async => sent.add(notice);

  @override
  Future<void> clear() async {
    cleared++;
    sent.clear();
  }
}

/// The shell with [user], on a desktop-sized window.
Widget shell(
  Views views,
  dynamic board, {
  User user = admin,
  ThemeChoice? theme,
  bool remembersPage = false,
  Future<int> Function()? onEndOtherSessions,
}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: HomeShell(
    board: board,
    views: views,
    user: user,
    theme: theme ?? ThemeChoice(),
    onLogout: () {},
    actions: videoActions(),
    remembersPage: remembersPage,
    onEndOtherSessions: onEndOtherSessions,
    onChangePassword: (a, b, {code = ''}) async {},
  ),
);

Future<void> openAppSettings(WidgetTester tester, {String? tab}) async {
  await tester.tap(find.byTooltip('Account and settings'));
  await tester.pumpAndSettle();
  await tester.tap(find.text('App settings (this computer)'));
  await tester.pumpAndSettle();
  if (tab != null) {
    await tester.tap(find.widgetWithText(Tab, tab));
    await tester.pumpAndSettle();
  }
}

/// Scrolls App settings' open tab until [target] shows.
Future<void> reveal(WidgetTester tester, Finder target) async {
  await tester.scrollUntilVisible(
    target,
    150,
    scrollable: find
        .descendant(
          of: find.descendant(
            of: find.byType(AppSettingsPage),
            matching: find.byType(ListView),
          ),
          matching: find.byType(Scrollable),
        )
        .first,
  );
  await tester.ensureVisible(target);
  await tester.pumpAndSettle();
}

Future<void> closeAppSettings(WidgetTester tester) async {
  await tester.tap(
    find
        .byElementPredicate(
          (e) =>
              e.widget is Tooltip &&
              (e.widget as Tooltip).message == 'Close' &&
              e.findAncestorWidgetOfExactType<SnackBar>() == null,
        )
        .last,
  );
  await tester.pumpAndSettle();
}

void main() {
  setUp(() async {
    SharedPreferences.setMockInitialValues({});
    await appPrefs.load();
    await dataSaver.load();
    await tileFit.load();
    await OverlayPrefs.instance.load();
    await LiveEngineChoice.load();
  });

  group('each setting is kept on the device', () {
    testWidgets('General', (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      await openAppSettings(tester);

      // Language: English only for now, and it says so.
      expect(find.text('English (UK)'), findsOneWidget);
      expect(find.text('More languages later'), findsOneWidget);

      await tester.tap(find.text('The page I was on'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remember window size and position'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Start in full screen'));
      await tester.pumpAndSettle();

      final seconds = find.byKey(const Key('tour-seconds'));
      expect(find.text('10'), findsOneWidget, reason: 'the standard time');
      await tester.enterText(seconds, '2');
      await tester.pumpAndSettle();
      expect(find.text('Use 3 to 600 seconds.'), findsOneWidget);
      expect(appPrefs.tourSeconds, 10, reason: 'too short is not kept');
      await tester.enterText(seconds, '601');
      await tester.pumpAndSettle();
      expect(find.text('Use 3 to 600 seconds.'), findsOneWidget);
      await tester.enterText(seconds, '45');
      await tester.pumpAndSettle();
      expect(find.text('Use 3 to 600 seconds.'), findsNothing);

      // Telling about new servers: on to start with, and it can be
      // turned off.
      final servers = find.widgetWithText(
        SwitchListTile,
        'Tell me about new servers on this network',
      );
      await reveal(tester, servers);
      expect(tester.widget<SwitchListTile>(servers).value, isTrue);
      await tester.tap(servers);
      await tester.pumpAndSettle();
      expect(tester.widget<SwitchListTile>(servers).value, isFalse);

      final p = await SharedPreferences.getInstance();
      expect(p.getString('app.start_page'), 'last');
      expect(p.getBool('app.remember_window'), isTrue);
      expect(p.getBool('app.start_full_screen'), isTrue);
      expect(p.getInt('app.tour_seconds'), 45);
      expect(p.getBool('app.new_server_notices'), isFalse);

      // Read again, as at the next start.
      final again = AppPrefs();
      await again.load();
      expect(again.startPage, StartPage.last);
      expect(again.rememberWindow, isTrue);
      expect(again.startFullScreen, isTrue);
      expect(again.tourSeconds, 45);
      expect(again.newServerNotices, isFalse);
    });

    testWidgets('Video', (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      await openAppSettings(tester, tab: 'Video');

      await tester.tap(find.text('WebRTC'));
      await tester.pumpAndSettle();
      expect(LiveEngineChoice.instance.value, LiveEngine.webrtc);
      await tester.tap(find.widgetWithText(SwitchListTile, 'Save data'));
      await tester.pumpAndSettle();
      expect(dataSaver.value, isTrue);
      await reveal(tester, find.text('Up to 8 Mbit/s'));
      await tester.tap(find.text('Up to 8 Mbit/s'));
      await tester.pumpAndSettle();
      expect(appPrefs.liveCap, LiveCap.mbit8);
      // Each window has its own limit: the note says so.
      expect(
        find.textContaining('Each window has a limit of its own'),
        findsOneWidget,
      );

      final p = await SharedPreferences.getInstance();
      expect(p.getString('live.engine'), 'webrtc');
      expect(p.getBool('live.data_saver'), isTrue);
      expect(p.getString('app.live_cap'), 'mbit8');
      final again = AppPrefs();
      await again.load();
      expect(again.liveCap, LiveCap.mbit8);
    });

    testWidgets('Display', (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      final theme = ThemeChoice();
      await tester.pumpWidget(shell(views, board, theme: theme));
      await tester.pumpAndSettle();
      await openAppSettings(tester, tab: 'Display');

      await tester.tap(find.text('Dark theme'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Fill the tile (crop the edges)'));
      await tester.pumpAndSettle();
      await reveal(tester, find.text('Show analytics outlines'));
      final outlines = OverlayPrefs.instance.boxes;
      await tester.tap(find.text('Show analytics outlines'));
      await tester.pumpAndSettle();
      expect(OverlayPrefs.instance.boxes, !outlines);

      final p = await SharedPreferences.getInstance();
      expect(theme.value, ThemeLook.dark);
      expect(p.getString('ui.theme'), 'dark');
      expect(p.getBool('live.tiles_fill'), isTrue);
    });

    testWidgets('Notifications', (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      await openAppSettings(tester, tab: 'Notifications');

      final notices = find.textContaining('Show desktop notifications');
      expect(notices, findsOneWidget);
      expect(appPrefs.desktopNotices, isTrue, reason: 'on to start with');
      expect(appPrefs.alertSound, isTrue, reason: 'on to start with');
      await tester.tap(notices);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Play the alert sound'));
      await tester.pumpAndSettle();

      final p = await SharedPreferences.getInstance();
      expect(p.getBool('app.desktop_notices'), isFalse);
      expect(p.getBool('app.alert_sound'), isFalse);
      final again = AppPrefs();
      await again.load();
      expect(again.desktopNotices, isFalse);
      expect(again.alertSound, isFalse);

      // Events I see opens from here too.
      await tester.tap(find.text('Events I see'));
      await tester.pumpAndSettle();
      expect(find.byType(MyEventPrefsPage), findsOneWidget);
    });
  });

  testWidgets('Security has the account items the account menu had', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    addTearDown(board.dispose);
    await tester.pumpWidget(
      shell(views, board, onEndOtherSessions: () async => 2),
    );
    await tester.pumpAndSettle();

    // The account menu has moved them to App settings.
    await tester.tap(find.byTooltip('Account and settings'));
    await tester.pumpAndSettle();
    for (final gone in [
      'Change my password',
      'Sign out everywhere else',
      'Save data',
      'Show analytics outlines',
      'Dark theme',
    ]) {
      expect(find.text(gone), findsNothing, reason: gone);
    }
    await tester.tap(find.text('App settings (this computer)'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(Tab, 'Security'));
    await tester.pumpAndSettle();
    expect(find.text('Change my password'), findsOneWidget);
    expect(find.text('Sign out everywhere else'), findsOneWidget);
    expect(find.textContaining('never stores your password'), findsOneWidget);
    await tester.tap(find.text('Sign out everywhere else'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Sign out others'));
    await tester.pumpAndSettle();
    expect(find.text('Signed out 2 other sessions.'), findsWidgets);
  });

  testWidgets('the main menu and the palette open App settings', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    addTearDown(board.dispose);
    await tester.pumpWidget(shell(views, board, user: viewer));
    await tester.pumpAndSettle();

    await tester.tap(find.widgetWithText(TextButton, 'Menu'));
    await tester.pumpAndSettle();
    final item = find.descendant(
      of: find.byType(MainMenuList),
      matching: find.widgetWithText(ListTile, 'App settings (this computer)'),
    );
    await tester.ensureVisible(item);
    await tester.pumpAndSettle();
    await tester.tap(item);
    await tester.pumpAndSettle();
    expect(find.byType(AppSettingsPage), findsOneWidget);
    await closeAppSettings(tester);
    expect(find.byType(AppSettingsPage), findsNothing);

    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(
        of: find.byType(CommandPalette),
        matching: find.byType(TextField),
      ),
      'bandwidth',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Open app settings'));
    await tester.pumpAndSettle();
    expect(find.byType(AppSettingsPage), findsOneWidget);
  });

  testWidgets('on a phone App settings is a page of its own', (tester) async {
    setSize(tester, const Size(400, 800));
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showAppSettings(context, theme: ThemeChoice()),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.byType(Dialog), findsNothing);
    expect(find.byType(AppSettingsPage), findsOneWidget);
    for (final t in AppSettingsTab.values) {
      expect(find.widgetWithText(Tab, t.title), findsOneWidget);
    }
  });

  testWidgets('with reduced motion App settings open at once', (tester) async {
    setSize(tester, const Size(1280, 800));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context).copyWith(disableAnimations: true),
          child: child!,
        ),
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showAppSettings(context, theme: ThemeChoice()),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    // One frame: the window is there in full, with no fade.
    await tester.pump();
    await tester.pump();
    final fades = tester.widgetList<FadeTransition>(
      find.ancestor(
        of: find.byType(AppSettingsPage),
        matching: find.byType(FadeTransition),
      ),
    );
    expect(fades, isNotEmpty);
    expect(fades.every((f) => f.opacity.value == 1), isTrue);
    // A tab shows at once, with no slide.
    await tester.tap(find.widgetWithText(Tab, 'Security'));
    await tester.pump();
    await tester.pump();
    expect(find.textContaining('never stores your password'), findsOneWidget);
    expect(find.text('Open at start'), findsNothing);
    await tester.pumpAndSettle();
  });

  testWidgets('App settings fit at 200% text', (tester) async {
    setSize(tester, const Size(1280, 800));
    await tester.pumpWidget(
      MaterialApp(
        builder: (context, child) => MediaQuery(
          data: MediaQuery.of(context)
              .copyWith(textScaler: const TextScaler.linear(2)),
          child: child!,
        ),
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () => showAppSettings(context, theme: ThemeChoice()),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    for (final t in AppSettingsTab.values) {
      await tester.tap(find.widgetWithText(Tab, t.title));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull, reason: t.title);
    }
  });

  group('open at start', () {
    testWidgets('the page I was on', (tester) async {
      setSize(tester, const Size(1400, 900));
      await appPrefs.setStartPage(StartPage.last);
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board, remembersPage: true));
      await tester.pumpAndSettle();
      await openPage(tester, 'Alarms');
      await tester.pumpAndSettle();
      final p = await SharedPreferences.getInstance();
      expect(p.getString('app.last_page'), 'alarms');

      // The next start opens on Alarms.
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(shell(views, board, remembersPage: true));
      await tester.pumpAndSettle();
      expect(find.byType(AlarmsPage), findsOneWidget);

      // With Live chosen, it opens on Live whatever was shown last.
      await appPrefs.setStartPage(StartPage.live);
      await tester.pumpWidget(const SizedBox());
      await tester.pumpWidget(shell(views, board, remembersPage: true));
      await tester.pumpAndSettle();
      expect(find.byType(AlarmsPage), findsNothing);
    });
  });

  testWidgets('a new tour starts with the seconds chosen', (tester) async {
    setSize(tester, const Size(1400, 900));
    await appPrefs.setTourSeconds(45);
    final (board, _, _) = await setUpBoard();
    addTearDown(board.dispose);
    final views = Views([
      CameraView(name: 'View', columns: 1, cells: [1]),
    ]);
    await tester.pumpWidget(shell(views, board));
    await tester.pumpAndSettle();
    await hoverOver(tester, find.byTooltip('Tile options for Front'));
    await tester.tap(find.byTooltip('Tile options for Front'));
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Camera tour'));
    await tester.pumpAndSettle();
    expect(find.text('45 seconds'), findsOneWidget);
    await tester.tap(find.text('Add a camera'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yard').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Start tour'));
    await tester.pumpAndSettle();
    expect(views.current.tours[0]!.seconds, 45);
  });

  group('the bandwidth limit', () {
    test('streams are counted by picture size', () {
      StreamPath s(int w, int h, {String e = 'H264', String role = 'hi'}) =>
          StreamPath(
            cameraId: 1,
            role: role,
            path: 'p',
            width: w,
            height: h,
            encoding: e,
          );
      expect(streamMbit(s(1920, 1080)), closeTo(4.1, 0.1));
      expect(streamMbit(s(1920, 1080, e: 'H.265')), closeTo(2.1, 0.1));
      expect(streamMbit(s(0, 0)), 4);
      expect(streamMbit(s(0, 0, role: 'lo')), 0.5);
      expect(streamMbit(s(160, 120)), 0.25, reason: 'never less');
    });

    testWidgets('tiles get their best stream in turn, under the limit', (
      tester,
    ) async {
      final prefs = AppPrefs();
      final saver = ValueNotifier(false);
      final budget = LiveBudget(prefs: prefs, saver: saver);
      addTearDown(budget.dispose);
      final a = Object(), b = Object(), c = Object(), big = Object();
      budget.claim(a, best: 4, small: 0.5);
      budget.claim(b, best: 4, small: 0.5);
      budget.claim(c, best: 0.5, small: 0.5);
      // No limit: everyone.
      expect([a, b, c].every(budget.allows), isTrue);

      await prefs.setLiveCap(LiveCap.mbit8);
      // 1.5 for the small streams, then 3.5 more for a: 5. b would be 8.5.
      expect(budget.allows(a), isTrue);
      expect(budget.allows(b), isFalse);
      // A later tile never takes it from one already playing it.
      budget.claim(Object(), best: 4, small: 0.5);
      expect(budget.allows(a), isTrue);
      // An enlarged tile goes first.
      budget.claim(big, best: 4, small: 0.5, first: true);
      expect(budget.allows(big), isTrue);
      expect(budget.allows(a), isFalse);
      budget.drop(big);
      expect(budget.allows(a), isTrue);

      await prefs.setLiveCap(LiveCap.small);
      expect([a, b, c].any(budget.allows), isFalse);
      // Save data plays small streams anyway, so nothing is marked.
      saver.value = true;
      expect([a, b, c].every(budget.allows), isTrue);
    });

    testWidgets('over the limit a tile plays its small stream and says so', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final (board, _, _) = await setUpBoard();
      addTearDown(board.dispose);
      // Front alone: it plays its best stream (2048x1536, about 6.3
      // Mbit/s) unless the limit is lower.
      final views = Views([
        CameraView(name: 'View', columns: 1, cells: [1]),
      ]);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      expect(find.text('full:cam1_hi'), findsOneWidget);
      expect(find.byType(SmallStreamMark), findsNothing);
      final semantics = tester.ensureSemantics();

      await appPrefs.setLiveCap(LiveCap.mbit4);
      await tester.pumpAndSettle();
      expect(find.text('full:cam1_lo'), findsOneWidget);
      expect(find.byType(SmallStreamMark), findsOneWidget);
      expect(find.byIcon(Icons.speed), findsOneWidget);
      expect(find.text('Small stream'), findsOneWidget);
      // Screen readers hear it with the tile.
      expect(
        find.bySemanticsLabel(RegExp('Small stream: bandwidth limit')),
        findsOneWidget,
      );
      semantics.dispose();

      await appPrefs.setLiveCap(LiveCap.mbit8);
      await tester.pumpAndSettle();
      expect(find.text('full:cam1_hi'), findsOneWidget);
      expect(find.byType(SmallStreamMark), findsNothing);

      await appPrefs.setLiveCap(LiveCap.small);
      await tester.pumpAndSettle();
      expect(find.text('full:cam1_lo'), findsOneWidget);
      expect(find.byType(SmallStreamMark), findsOneWidget);

      // Save data plays the small stream anyway: nothing to mark.
      await dataSaver.set(true);
      await tester.pumpAndSettle();
      expect(find.byType(SmallStreamMark), findsNothing);
    });
  });

  group('desktop notifications', () {
    late FakeNotices notices;
    late List<String> sounds;

    setUp(() {
      notices = FakeNotices();
      desktopNotices = notices;
    });

    Future<dynamic> pumpShell(WidgetTester tester) async {
      setSize(tester, const Size(1400, 900));
      sounds = [];
      tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
        SystemChannels.platform,
        (call) async {
          if (call.method == 'SystemSound.play') {
            sounds.add(call.arguments as String);
          }
          return null;
        },
      );
      addTearDown(
        () => tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
          SystemChannels.platform,
          null,
        ),
      );
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      return board;
    }

    testWidgets('a notice is sent when the window is in the background', (
      tester,
    ) async {
      final board = await pumpShell(tester);
      // In front: the app shows it, with no desktop notice.
      board.apply(alarmEv('alarm.started', 1, 3, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, isEmpty);
      expect(sounds, hasLength(1));

      // Behind other windows.
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      board.apply(alarmEv('alarm.started', 1, 4, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, hasLength(1));
      final n = notices.sent.single;
      expect(n.title, 'Tampering');
      expect(n.body, startsWith('Front · '));
      expect(n.body, matches(RegExp(r'\d\d:\d\d')));
      expect(n.payload, 'camera:1');

      // Open brings up the camera.
      notices.onOpen!(n.payload);
      await tester.pumpAndSettle();
      expect(find.text('full:cam1_hi'), findsWidgets);
    });

    testWidgets('minimised counts as in the background; logged events '
        'send nothing', (tester) async {
      final board = await pumpShell(tester);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      // Raw motion is logged only, as standard.
      board.apply(alarmEv('alarm.started', 1, 5, 'motion'));
      await tester.pumpAndSettle();
      expect(notices.sent, isEmpty);
      board.apply(alarmEv('alarm.started', 2, 6, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent.single.payload, 'camera:2');
    });

    testWidgets('none while the user works in another of the app\'s '
        'windows', (tester) async {
      final board = await pumpShell(tester);
      addTearDown(() => extraWindowFocused = false);
      // The main window lost the focus to a view opened in a new window.
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      await mainWindowCall(const MethodCall('app_window_focus', true));
      board.apply(alarmEv('alarm.started', 1, 8, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, isEmpty);
      expect(sounds, hasLength(1), reason: 'the sound still plays');

      // That window lost it too: another program is in front.
      await mainWindowCall(const MethodCall('app_window_focus', false));
      board.apply(alarmEv('alarm.started', 2, 9, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent.single.payload, 'camera:2');
    });

    test('what counts as in the background', () {
      addTearDown(() => extraWindowFocused = false);
      expect(appInBackground(AppLifecycleState.resumed), isFalse);
      expect(appInBackground(AppLifecycleState.hidden), isTrue);
      expect(appInBackground(AppLifecycleState.paused), isTrue);
      expect(appInBackground(AppLifecycleState.inactive), isTrue);
      // Working in an extra window, such as Alarms on another monitor,
      // with the main window behind it or minimised.
      extraWindowFocused = true;
      expect(appInBackground(AppLifecycleState.inactive), isFalse);
      expect(appInBackground(AppLifecycleState.hidden), isFalse);
    });

    testWidgets('none while the main window is minimised and the user works '
        'in an extra window', (tester) async {
      final board = await pumpShell(tester);
      addTearDown(() => extraWindowFocused = false);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      await mainWindowCall(const MethodCall('app_window_focus', true));
      board.apply(alarmEv('alarm.started', 1, 8, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, isEmpty);
    });

    testWidgets('they are taken away when the user signs out', (tester) async {
      final board = await pumpShell(tester);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.hidden);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      board.apply(alarmEv('alarm.started', 1, 4, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, hasLength(1));
      expect(notices.cleared, 0);

      // Back at the computer, Log out, or the sign-in ends: the shell goes.
      for (final st in const [
        AppLifecycleState.inactive,
        AppLifecycleState.resumed,
      ]) {
        tester.binding.handleAppLifecycleStateChanged(st);
      }
      await tester.pumpWidget(const SizedBox());
      expect(notices.cleared, 1);
      expect(notices.sent, isEmpty, reason: 'nothing left for the next person');
    });

    test('Open on Windows opens the event, not Alarms', () async {
      const notice = DesktopNotice(
        title: 'Tampering',
        body: 'Front · 10:04',
        payload: 'camera:3',
      );
      // A Windows button sends back its own arguments as the payload.
      final open = LocalDesktopNotices.details(notice).windows!.actions.single;
      expect(open.content, 'Open');
      expect(open.arguments, 'camera:3');

      final local = LocalDesktopNotices();
      final opened = <String>[];
      local.onOpen = opened.add;
      // As the Windows plugin answers a click on Open.
      await local.opened(
        NotificationResponse(
          notificationResponseType:
              NotificationResponseType.selectedNotificationAction,
          payload: open.arguments,
          actionId: open.arguments,
        ),
      );
      // And on the notice itself, on every desktop.
      await local.opened(
        const NotificationResponse(
          notificationResponseType:
              NotificationResponseType.selectedNotification,
          payload: 'camera:3',
        ),
      );
      expect(opened, ['camera:3', 'camera:3']);
    });

    testWidgets('turned off, nothing is sent or sounded', (tester) async {
      await appPrefs.setDesktopNotices(false);
      await appPrefs.setAlertSound(false);
      final board = await pumpShell(tester);
      tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.inactive);
      addTearDown(
        () => tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.resumed,
        ),
      );
      board.apply(alarmEv('alarm.started', 1, 7, 'tamper'));
      await tester.pumpAndSettle();
      expect(notices.sent, isEmpty);
      expect(sounds, isEmpty);
      // The app still shows it.
      expect(find.textContaining('Tampering · Front'), findsOneWidget);
    });
  });

  group('the main window\'s full screen', () {
    late List<bool> set;

    setUp(() {
      set = [];
      mainFullScreen = WindowFullScreen(set: (on) async => set.add(on));
    });
    tearDown(() => mainFullScreen = WindowFullScreen());

    Future<void> key(WidgetTester tester, LogicalKeyboardKey k) async {
      await tester.sendKeyEvent(k);
      await tester.pumpAndSettle();
    }

    Future<dynamic> pumpShell(WidgetTester tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(shell(views, board));
      await tester.pumpAndSettle();
      return board;
    }

    testWidgets('F11 leaves it, then opens the video wall', (tester) async {
      await mainFullScreen.enter();
      await pumpShell(tester);
      await key(tester, LogicalKeyboardKey.f11);
      expect(set, [true, false]);
      expect(mainFullScreen.value, isFalse);
      expect(find.text('Exit full screen (Esc)'), findsNothing);

      // A window again: F11 is the video wall, as before.
      await key(tester, LogicalKeyboardKey.f11);
      expect(find.text('Exit full screen (Esc)'), findsOneWidget);
      expect(set, [true, false]);
    });

    testWidgets('F11 leaves it on any page', (tester) async {
      await mainFullScreen.enter();
      await pumpShell(tester);
      await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit3);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
      await tester.pumpAndSettle();
      await key(tester, LogicalKeyboardKey.f11);
      expect(set, [true, false]);
    });

    testWidgets('Esc leaves it', (tester) async {
      await mainFullScreen.enter();
      await pumpShell(tester);
      await key(tester, LogicalKeyboardKey.escape);
      expect(set, [true, false]);
      // In a window, Esc does nothing more.
      await key(tester, LogicalKeyboardKey.escape);
      expect(set, [true, false]);
    });

    testWidgets('the menu and the palette offer Leave full screen', (
      tester,
    ) async {
      await pumpShell(tester);
      await tester.tap(find.widgetWithText(TextButton, 'Menu'));
      await tester.pumpAndSettle();
      expect(find.text('Leave full screen'), findsNothing);
      await tester.tapAt(const Offset(1300, 450));
      await tester.pumpAndSettle();

      await mainFullScreen.enter();
      await tester.tap(find.widgetWithText(TextButton, 'Menu'));
      await tester.pumpAndSettle();
      final item = find.descendant(
        of: find.byType(MainMenuList),
        matching: find.widgetWithText(ListTile, 'Leave full screen'),
      );
      expect(item, findsOneWidget);
      await tester.tap(item);
      await tester.pumpAndSettle();
      expect(set, [true, false]);

      await mainFullScreen.enter();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.descendant(
          of: find.byType(CommandPalette),
          matching: find.byType(TextField),
        ),
        'leave full',
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Leave full screen'));
      await tester.pumpAndSettle();
      expect(set, [true, false, true, false]);
    });
  });

  group('the main window', () {
    const screen = Rect.fromLTWH(0, 0, 1920, 1040);
    const second = Rect.fromLTWH(1920, 0, 1280, 1000);

    test('opens where it was while that is on a screen', () {
      const was = Rect.fromLTWH(100, 80, 1200, 800);
      expect(placeOnScreen(was, [screen]), was);
      const there = Rect.fromLTWH(2000, 50, 1000, 700);
      expect(placeOnScreen(there, [screen, second]), there);
    });

    test('comes back on screen when its screen has gone', () {
      const there = Rect.fromLTWH(2000, 50, 1000, 700);
      final now = placeOnScreen(there, [screen]);
      expect(now.size, there.size);
      expect(screen.contains(now.topLeft), isTrue);
      expect(screen.contains(now.bottomRight - const Offset(1, 1)), isTrue);
      // Too big for the screen left: no bigger than it.
      final big = placeOnScreen(const Rect.fromLTWH(0, 0, 2500, 1400), [
        screen,
      ]);
      expect(big, screen);
      // Unknown screens: as it was.
      expect(placeOnScreen(there, const []), there);
    });

    test('its place is kept and read back', () async {
      const place = MainWindowPlace(
        bounds: Rect.fromLTWH(10, 20, 1300, 820),
        maximised: true,
      );
      await place.save();
      expect(await MainWindowPlace.load(), place);
      expect(
        MainWindowPlace.fromJson({'x': 0, 'y': 0, 'w': 50, 'h': 50}),
        isNull,
        reason: 'too small to be real',
      );
      expect(MainWindowPlace.fromJson('nonsense'), isNull);
    });
  });
}
