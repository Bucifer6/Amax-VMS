import 'package:flutter/gestures.dart' show PointerDeviceKind;
import 'package:amax_vms/api/client.dart' show ApiException, TwoFactorRequired;
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart' show openCamera;
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart';
import 'package:amax_vms/ui/main_menu.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;

const admin = User(id: 1, username: 'john', role: 'admin');
const viewer = User(id: 2, username: 'guard', role: 'viewer');

Future<(Board, Views, FakeSource)> setUpBoard({List<Alarm>? alarms}) async {
  final src = FakeSource()..alarmList = alarms ?? [];
  final board = Board(src);
  await board.refresh();
  return (board, Views.starter([1]), src);
}

Widget app(
  Board board,
  Views views,
  User user, {
  VmsActions actions = const VmsActions(),
}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: HomeShell(
    board: board,
    views: views,
    user: user,
    theme: ThemeChoice(),
    onLogout: () {},
    actions: actions,
  ),
);

VmsActions videoActions({void Function(String)? onRecordings}) => VmsActions(
  video: (context, stream, full) =>
      Text('${full ? 'full' : 'tile'}:${stream.path}'),
  recordings: (context, camera, stream, {at}) =>
      onRecordings?.call('${stream.path}@${at?.hour}'),
);

void setSize(WidgetTester tester, Size size) {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
}

/// Moves a mouse over [target], so a tile shows its buttons.
Future<void> hoverOver(WidgetTester tester, Finder target) async {
  var g = _mice[tester];
  if (g == null) {
    g = _mice[tester] = await tester.createGesture(
      kind: PointerDeviceKind.mouse,
    );
    await g.addPointer(location: Offset.zero);
    final added = g;
    addTearDown(() async {
      _mice.remove(tester);
      await added.removePointer();
    });
  }
  await g.moveTo(tester.getCenter(target));
  await tester.pump(const Duration(milliseconds: 200));
}

final _mice = <WidgetTester, TestGesture>{};

void main() {
  testWidgets('phone: cards for every camera; opening one plays the best', (
    tester,
  ) async {
    setSize(tester, const Size(400, 800));
    final (board, views, _) = await setUpBoard();
    String? opened;
    await tester.pumpWidget(
      app(
        board,
        views,
        viewer,
        actions: videoActions(onRecordings: (s) => opened = s),
      ),
    );
    expect(find.byType(NavigationBar), findsOneWidget);
    expect(find.text('tile:cam1_lo'), findsOneWidget);
    // Camera 2 is offline, so its card shows the offline icon, not video.
    expect(find.text('tile:cam2_hi'), findsNothing);
    expect(find.text('Offline'), findsOneWidget);
    expect(find.text('Add camera'), findsNothing);

    await tester.enterText(find.byType(TextField), 'Yard');
    await tester.pumpAndSettle();
    expect(find.text('Front'), findsNothing);
    expect(find.widgetWithText(Card, 'Yard'), findsOneWidget);
    await tester.enterText(find.byType(TextField), '');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pumpAndSettle();

    await tester.tap(find.text('Front'));
    await tester.pumpAndSettle();
    expect(find.text('full:cam1_hi'), findsOneWidget);
    expect(find.text('H264 2048x1536'), findsOneWidget);
    expect(
      find.byTooltip('More'),
      findsNothing,
      reason: 'viewers cannot remove',
    );
    await tester.tap(find.text('Recordings'));
    expect(opened, 'cam1_hi@null');
    board.dispose();
  });

  testWidgets('desktop: pick cameras into the view grid and change size', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: VmsActions(video: videoActions().video, addCamera: (_) {}),
      ),
    );
    // The pages are in the Menu; there is no side rail taking width, and
    // the top bar names only the page open now.
    expect(find.byType(NavigationRail), findsNothing);
    expect(find.text('Focus'), findsNothing);
    expect(find.widgetWithText(TextButton, 'Menu'), findsOneWidget);
    expect(find.text('Add camera'), findsOneWidget);
    // The starter view shows camera 1 in a single tile, at best quality,
    // the whole picture.
    expect(find.text('full:cam1_hi'), findsOneWidget);

    await pickLayout(tester, '2×2');
    expect(views.current.cells, [1, null, null, null]);
    // Selecting a camera in the list fills the selected tile.
    await tester.tap(find.widgetWithText(ListTile, 'Yard'));
    await tester.pumpAndSettle();
    expect(views.current.cells, [1, 2, null, null]);

    // Search narrows the list.
    await tester.enterText(find.byType(TextField), 'axis');
    await tester.pumpAndSettle();
    expect(find.widgetWithText(ListTile, 'Front'), findsNothing);
    expect(find.widgetWithText(ListTile, 'Yard'), findsOneWidget);

    await tester.tap(find.byTooltip('Hide camera list'));
    await tester.pumpAndSettle();
    expect(find.byType(TextField), findsNothing);
    await tester.tap(find.byTooltip('Show camera list'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(ListTile, 'Yard'), findsOneWidget);
    expect(find.widgetWithText(ListTile, 'Front'), findsNothing);

    await tester.tap(find.byTooltip('New view'));
    await tester.pumpAndSettle();
    expect(views.views, hasLength(2));
    expect(find.text('View 2'), findsOneWidget);
    board.dispose();
  });

  testWidgets('desktop: play recordings from the selected tile', (
    tester,
  ) async {
    setSize(tester, const Size(1200, 800));
    final (board, views, _) = await setUpBoard();
    String? replay;
    await tester.pumpWidget(
      app(
        board,
        views,
        viewer,
        actions: videoActions(onRecordings: (s) => replay = s),
      ),
    );
    // The bar under the grid has no Recordings button of its own (the
    // Live / Recordings switch at the top does it); the tile menu does.
    await hoverOver(tester, find.byType(VideoTile).first);
    await tester.tap(find.byTooltip(RegExp('^Tile options for')).first);
    await tester.pump(const Duration(milliseconds: 400));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Recordings').last);
    await tester.pumpAndSettle();
    expect(replay, 'cam1_hi@null');
    board.dispose();
  });

  testWidgets(
    'review an event, follow another camera at the playhead, and restore the wall',
    (tester) async {
      setSize(tester, const Size(1600, 1000));
      final time = DateTime(2026, 10, 5, 12);
      final (board, views, _) = await setUpBoard(
        alarms: [Alarm(id: 12, cameraId: 1, kind: 'tamper', started: time)],
      );
      final wall = views.encode();
      DateTime? requested;
      ValueChanged<DateTime>? report;
      await tester.pumpWidget(
        app(
          board,
          views,
          viewer,
          actions: VmsActions(
            reviewPlayer: (camera, stream, at, onPosition) {
              requested = at;
              report = onPosition;
              return Text('Review camera ${camera.id}');
            },
          ),
        ),
      );
      await tester.tap(find.text('Tampering'));
      await tester.pumpAndSettle();
      expect(find.text('Review camera 1'), findsOneWidget);
      expect(requested, time.subtract(const Duration(seconds: 10)));
      report!(time.add(const Duration(seconds: 15)));
      await tester.tap(find.widgetWithText(ListTile, 'Yard'));
      await tester.pumpAndSettle();
      expect(find.text('Review camera 2'), findsOneWidget);
      expect(requested, time.add(const Duration(seconds: 15)));
      await tester.tap(modeSwitch('Live'));
      await tester.pumpAndSettle();
      expect(views.encode(), wall);
      expect(find.text('Review camera 2'), findsNothing);
      board.dispose();
    },
  );

  testWidgets(
    'live history opens recorded footage and survives board rebuilds',
    (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      DateTime? requested;
      await tester.pumpWidget(
        app(
          board,
          views,
          viewer,
          actions: VmsActions(
            recordedSpans: (stream, from, to) async => [
              RecordingSpan(from, to.difference(from)),
            ],
            reviewPlayer: (camera, stream, at, report) {
              requested = at;
              return const Text('Archive playback');
            },
          ),
        ),
      );
      await tester.pumpAndSettle();
      // Live view has no timeline, and recordings bring only the
      // player's own: no second strip goes under it.
      final timeline = find.bySemanticsLabel(RegExp('Recordings timeline'));
      expect(timeline, findsNothing);
      final liveAt = tester.getTopLeft(modeSwitch('Live'));
      await tester.tap(modeSwitch('Recordings'));
      await tester.pumpAndSettle();
      expect(find.text('Archive playback'), findsOneWidget);
      expect(find.text('Recorded footage'), findsNothing);
      expect(timeline, findsNothing);
      expect(requested, isNotNull);
      // The switch stays where it was, rather than jumping to the right.
      expect(tester.getTopLeft(modeSwitch('Live')), liveAt);
      await board.refresh();
      await tester.pumpAndSettle();
      expect(find.text('Archive playback'), findsOneWidget);
      await tester.tap(modeSwitch('Live'));
      await tester.pumpAndSettle();
      expect(find.text('Archive playback'), findsNothing);
      expect(tester.getTopLeft(modeSwitch('Live')), liveAt);
      board.dispose();
    },
  );

  testWidgets('desktop: drag a camera onto a tile', (tester) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    views.setColumns(2);
    await tester.pumpWidget(app(board, views, admin));
    final target = tester.getCenter(find.text('Empty tile').last);
    final drag = await tester.startGesture(
      tester.getCenter(find.widgetWithText(ListTile, 'Yard')),
    );
    await tester.pump(const Duration(milliseconds: 100));
    await drag.moveTo(target);
    await tester.pump();
    await drag.up();
    await tester.pumpAndSettle();
    expect(views.current.cells.last, 2);
    board.dispose();
  });

  // Servers after 0.19.0 send viewers media.down and media.up too, so a
  // guard's wall says so as an operator's does.
  for (final user in [admin, viewer]) {
    testWidgets('tiles say when the video server has stopped, for '
        '${user.role}s', (tester) async {
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      addTearDown(board.dispose);
      await tester.pumpWidget(app(board, views, user, actions: videoActions()));
      await tester.pumpAndSettle();
      expect(find.textContaining('full:cam1_'), findsOneWidget);
      expect(find.text('The video server has stopped'), findsNothing);
      board.apply(
        VmsEvent(
          id: 'd',
          type: 'media.down',
          at: DateTime.now(),
          data: {'since': DateTime.now().toUtc().toIso8601String()},
        ),
      );
      await tester.pumpAndSettle();
      // In place of a black picture or the last state it had.
      expect(find.text('The video server has stopped'), findsOneWidget);
      expect(find.textContaining('full:cam1_'), findsNothing);
      // Nor a recording dot: nothing records.
      expect(find.text('Recording'), findsNothing);
      expect(find.byIcon(Icons.fiber_manual_record), findsNothing);

      // Full size, it says what happens next.
      openCamera(
        tester.element(find.byType(HomeShell)),
        board,
        user,
        videoActions(),
        1,
      );
      await tester.pumpAndSettle();
      expect(find.text('The video server has stopped'), findsOneWidget);
      expect(
        find.text('Live video and recording come back when it starts again.'),
        findsOneWidget,
      );
      await tester.pageBack();
      await tester.pumpAndSettle();

      board.apply(
        VmsEvent(id: 'u', type: 'media.up', at: DateTime.now(), data: const {}),
      );
      await tester.pumpAndSettle();
      expect(find.text('The video server has stopped'), findsNothing);
    });
  }

  testWidgets('focus shows each camera by state; selecting previews it', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard(
      alarms: [
        Alarm(id: 5, cameraId: 1, kind: 'tamper', started: DateTime.now()),
      ],
    );
    await tester.pumpWidget(app(board, views, admin, actions: videoActions()));
    await openPage(tester, 'Focus');
    expect(find.bySemanticsLabel(RegExp('Front, Alarm')), findsOneWidget);
    expect(find.bySemanticsLabel(RegExp('Yard, Offline')), findsOneWidget);
    expect(find.text('Needs attention'), findsOneWidget);
    // The waiting alarm is pinned in the event feed beside the cameras.
    expect(
      find.bySemanticsLabel(
        RegExp(r'^Tampering, High priority, Front, .*Waiting$'),
      ),
      findsOneWidget,
    );

    await tester.tap(find.bySemanticsLabel(RegExp('Front, Alarm')));
    await tester.pumpAndSettle();
    expect(find.text('Waiting for acknowledgement'), findsOneWidget);
    expect(find.text('tile:cam1_lo'), findsOneWidget);
    await tester.tap(find.text('Acknowledge'));
    await tester.pumpAndSettle();
    expect(find.bySemanticsLabel(RegExp('Front, Online')), findsOneWidget);
    board.dispose();
  });

  testWidgets('focus previews a card only once the pointer rests on it', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    await tester.pumpWidget(app(board, views, admin, actions: videoActions()));
    await openPage(tester, 'Focus');
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    // Sweeping across a card opens nothing.
    await mouse.moveTo(
      tester.getCenter(find.bySemanticsLabel(RegExp('Front, Online'))),
    );
    await tester.pump(const Duration(milliseconds: 100));
    expect(find.text('tile:cam1_lo'), findsNothing);
    await mouse.moveTo(Offset.zero);
    await tester.pump(const Duration(seconds: 1));
    expect(find.text('tile:cam1_lo'), findsNothing);
    // Resting on it does.
    await mouse.moveTo(
      tester.getCenter(find.bySemanticsLabel(RegExp('Front, Online'))),
    );
    await tester.pump(const Duration(milliseconds: 500));
    expect(find.text('tile:cam1_lo'), findsOneWidget);
    board.dispose();
  });

  testWidgets('the Live page keeps its camera search across pages', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    await tester.pumpWidget(app(board, views, admin, actions: videoActions()));
    await tester.enterText(find.byType(TextField), 'Yard');
    await tester.pumpAndSettle();
    expect(find.widgetWithText(ListTile, 'Front'), findsNothing);
    await openPage(tester, 'Focus');
    expect(find.text('Find a camera'), findsNothing, reason: 'hidden');
    await openPage(tester, 'Live');
    expect(find.widgetWithText(TextField, 'Yard'), findsOneWidget);
    expect(find.widgetWithText(ListTile, 'Front'), findsNothing);
    board.dispose();
  });

  testWidgets('on a touch screen the camera list scrolls on a swipe', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    Future<Axis?> affinityOn(TargetPlatform platform) async {
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light).copyWith(platform: platform),
          home: HomeShell(
            board: board,
            views: views,
            user: admin,
            theme: ThemeChoice(),
            onLogout: () {},
          ),
        ),
      );
      await tester.pumpAndSettle(); // the theme fades from the last one
      return tester
          .widget<Draggable<int>>(find.byType(Draggable<int>).first)
          .affinity;
    }

    expect(await affinityOn(TargetPlatform.android), Axis.horizontal);
    expect(await affinityOn(TargetPlatform.iOS), Axis.horizontal);
    expect(
      await affinityOn(TargetPlatform.windows),
      isNull,
      reason: 'with a mouse a camera drags any way',
    );
    board.dispose();
  });

  testWidgets('alarms: viewers see them, operators acknowledge and replay', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final started = DateTime.now().subtract(const Duration(minutes: 5));
    final alarms = [
      Alarm(
        id: 5,
        cameraId: 1,
        kind: 'input',
        source: 'DI_1',
        started: started,
      ),
    ];
    var (board, views, src) = await setUpBoard(alarms: alarms);
    await tester.pumpWidget(app(board, views, viewer));
    expect(find.text('1 alarm to acknowledge'), findsOneWidget);
    await tester.tap(find.text('1 alarm to acknowledge'));
    await tester.pumpAndSettle();
    expect(find.text('Input (DI_1) on Front'), findsWidgets);
    expect(find.text('Acknowledge'), findsNothing);
    expect(find.text("I'm on it"), findsNothing);
    board.dispose();

    (board, views, src) = await setUpBoard(alarms: alarms);
    String? replay;
    await tester.pumpWidget(
      app(
        board,
        views,
        const User(id: 3, username: 'op', role: 'operator'),
        actions: videoActions(onRecordings: (s) => replay = s),
      ),
    );
    await tester.pumpAndSettle();
    await openPage(tester, 'Alarms');
    await tester.tap(find.text('Play recording'));
    expect(replay, 'cam1_hi@${started.hour}');
    await tester.tap(find.text('Acknowledge'));
    await tester.pumpAndSettle();
    expect(find.text('Acknowledge this alarm?'), findsOneWidget);
    await tester.tap(find.text('Acknowledge').last);
    await tester.pumpAndSettle();
    expect(src.acked, [5]);
    expect(find.text('Nothing to acknowledge'), findsOneWidget);
    await tester.tap(find.text('History'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Acknowledged by john'), findsWidgets);
    board.dispose();
  });

  testWidgets('a rule popup opens the camera with its message', (tester) async {
    setSize(tester, const Size(1200, 800));
    final (board, views, _) = await setUpBoard();
    await tester.pumpWidget(app(board, views, viewer, actions: videoActions()));
    board.apply(
      VmsEvent(
        id: 'p1',
        type: 'rule.popup',
        cameraId: 1,
        at: DateTime.now(),
        data: const {'name': 'Fire', 'note': 'Check the kitchen'},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('full:cam1_hi'), findsOneWidget);
    expect(find.text('Fire: Check the kitchen'), findsOneWidget);
    // A camera the user cannot see opens nothing.
    board.apply(
      VmsEvent(
        id: 'p2',
        type: 'rule.popup',
        cameraId: 99,
        at: DateTime.now(),
        data: const {'name': 'Other'},
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('full:cam1_hi'), findsOneWidget);
  });

  testWidgets('App settings switch to the control room theme', (tester) async {
    SharedPreferences.setMockInitialValues({});
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    final choice = ThemeChoice();
    await tester.pumpWidget(
      ValueListenableBuilder(
        valueListenable: choice,
        builder: (context, look, _) => MaterialApp(
          theme: buildTheme(Brightness.light),
          darkTheme: look.darkTheme(),
          themeMode: look.mode,
          home: HomeShell(
            board: board,
            views: views,
            user: admin,
            theme: choice,
            onLogout: () {},
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    // The theme is in App settings > Display.
    Future<void> openDisplay() async {
      await tester.tap(find.byTooltip('Account and settings'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('App settings (this computer)'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'Display'));
      await tester.pumpAndSettle();
    }

    Finder option(String label) =>
        find.widgetWithText(RadioListTile<ThemeLook>, label);

    await openDisplay();
    for (final look in ThemeLook.values) {
      expect(option(look.label), findsOneWidget);
    }
    await tester.tap(option('Control room theme'));
    await tester.pumpAndSettle();
    expect(choice.value, ThemeLook.controlRoom);
    await tester.tap(pageClose());
    await tester.pumpAndSettle();
    final page = tester.element(find.byType(HomeShell));
    expect(Theme.of(page).brightness, Brightness.dark);
    expect(StateColors.read(page), StateColors.controlRoom);
    final prefs = await SharedPreferences.getInstance();
    expect(prefs.getString('ui.theme'), 'controlRoom');

    await openDisplay();
    expect(
      tester
          .widget<RadioGroup<ThemeLook>>(find.byType(RadioGroup<ThemeLook>))
          .groupValue,
      ThemeLook.controlRoom,
    );
    await tester.tap(option('Light theme'));
    await tester.pumpAndSettle();
    expect(choice.value, ThemeLook.light);
    expect(prefs.getString('ui.theme'), 'light');
    await tester.tap(pageClose());
    await tester.pumpAndSettle();

    // The command palette offers it too.
    await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
    await tester.sendKeyEvent(LogicalKeyboardKey.keyK);
    await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.descendant(
        of: find.byType(CommandPalette),
        matching: find.byType(TextField),
      ),
      'control room',
    );
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(choice.value, ThemeLook.controlRoom);
    board.dispose();
  });

  testWidgets('App settings sign out everywhere else', (tester) async {
    SharedPreferences.setMockInitialValues({});
    setSize(tester, const Size(1400, 900));
    final (board, views, _) = await setUpBoard();
    var calls = 0;
    final answers = <Object>[
      3,
      0,
      const ApiException(500, 'database is locked'),
    ];
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: HomeShell(
          board: board,
          views: views,
          user: admin,
          theme: ThemeChoice(),
          onLogout: () {},
          onEndOtherSessions: () async {
            final a = answers[calls++];
            if (a is Exception) throw a;
            return a as int;
          },
        ),
      ),
    );
    await tester.pumpAndSettle();

    Future<void> choose({bool confirm = true}) async {
      // In App settings > Security.
      await tester.tap(find.byTooltip('Account and settings'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('App settings (this computer)'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'Security'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Sign out everywhere else'));
      await tester.pumpAndSettle();
      expect(find.text('Sign out everywhere else?'), findsOneWidget);
      expect(find.textContaining('This one stays signed in'), findsOneWidget);
      await tester.tap(find.text(confirm ? 'Sign out others' : 'Cancel'));
      await tester.pumpAndSettle();
      await tester.tap(pageClose());
      await tester.pumpAndSettle();
    }

    await choose(confirm: false);
    expect(calls, 0);
    await choose();
    expect(calls, 1);
    expect(find.text('Signed out 3 other sessions.'), findsOneWidget);
    ScaffoldMessenger.of(tester.element(find.byType(HomeShell)))
        .removeCurrentSnackBar();
    await tester.pumpAndSettle();
    await choose();
    expect(find.text('No other device was signed in.'), findsOneWidget);
    ScaffoldMessenger.of(tester.element(find.byType(HomeShell)))
        .removeCurrentSnackBar();
    await tester.pumpAndSettle();
    await choose();
    expect(
      find.text('Other devices are still signed in: database is locked'),
      findsOneWidget,
    );
  });

  // Servers after 0.19.0 want the code from a two-factor user's
  // authenticator app to change their password.
  group('changing your password', () {
    late List<String> sent;

    Future<void> open(WidgetTester tester, User user) async {
      SharedPreferences.setMockInitialValues({});
      setSize(tester, const Size(1400, 900));
      final (board, views, _) = await setUpBoard();
      sent = [];
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: HomeShell(
            board: board,
            views: views,
            user: user,
            theme: ThemeChoice(),
            onLogout: () {},
            onChangePassword: (current, next, {code = ''}) async {
              sent.add('$current/$next/${code.isEmpty ? '-' : code}');
              if (code.isEmpty && (user.twoFactor || sent.length == 1)) {
                throw const TwoFactorRequired(
                  403,
                  'enter the code from your authenticator app too',
                );
              }
            },
          ),
        ),
      );
      await tester.pumpAndSettle();
    }

    Future<void> change(WidgetTester tester, {String? code}) async {
      // In App settings > Security.
      await tester.tap(find.byTooltip('Account and settings'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('App settings (this computer)'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'Security'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Change my password'));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.widgetWithText(TextField, 'Current password'),
        'old password',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'New password (at least 10 characters)'),
        'new password 1',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'New password again'),
        'new password 1',
      );
      final field = find.widgetWithText(
        TextField,
        'Code from your authenticator app',
      );
      expect(field, code == null ? findsNothing : findsOneWidget);
      if (code != null) await tester.enterText(field, code);
      await tester.tap(find.widgetWithText(FilledButton, 'Change password'));
      await tester.pumpAndSettle();
      await tester.tap(pageClose());
      await tester.pumpAndSettle();
    }

    testWidgets('with two-factor sign-in it takes the code too', (
      tester,
    ) async {
      await open(
        tester,
        const User(id: 1, username: 'john', role: 'admin', twoFactor: true),
      );
      await change(tester, code: '123 456');
      expect(sent, ['old password/new password 1/123456']);
      expect(find.text('Password changed.'), findsOneWidget);
    });

    testWidgets('without it there is no code to give', (tester) async {
      await open(tester, viewer);
      // The first answer says two-factor sign-in was turned on elsewhere.
      await change(tester);
      expect(
        find.text(
          'Password not changed: enter the code from your authenticator '
          'app too',
        ),
        findsOneWidget,
      );
      ScaffoldMessenger.of(tester.element(find.byType(HomeShell)))
          .removeCurrentSnackBar();
      await tester.pumpAndSettle();
      // So the next try asks for it.
      await change(tester, code: '654321');
      expect(sent, [
        'old password/new password 1/-',
        'old password/new password 1/654321',
      ]);
      expect(find.text('Password changed.'), findsOneWidget);
    });
  });
}

/// The page's own Close button, not a message's close button.
Finder pageClose() => find
    .byElementPredicate(
      (e) =>
          e.widget is Tooltip &&
          (e.widget as Tooltip).message == 'Close' &&
          e.findAncestorWidgetOfExactType<SnackBar>() == null,
    )
    .last;

/// Opens [page] as a person would: from a phone's bottom bar when it is
/// there, otherwise from the Menu, the one place the pages are listed.
Future<void> openPage(WidgetTester tester, String page) async {
  await tester.pumpAndSettle();
  final bar = find.byType(NavigationBar);
  final inBar = find.descendant(of: bar, matching: find.text(page));
  if (inBar.evaluate().isNotEmpty) {
    await tester.tap(inBar);
    await tester.pumpAndSettle();
    return;
  }
  if (bar.evaluate().isNotEmpty) {
    await tester.tap(
      find.descendant(of: bar, matching: find.byIcon(Icons.more_horiz)),
    );
  } else {
    await tester.tap(
      find.byTooltip('Menu').hitTestable().evaluate().isNotEmpty
          ? find.byTooltip('Menu')
          : find.widgetWithText(TextButton, 'Menu'),
    );
  }
  await tester.pumpAndSettle();
  final entry = find.descendant(
    of: find.byType(MainMenuList),
    matching: find.widgetWithText(ListTile, page),
  );
  await tester.ensureVisible(entry);
  await tester.pumpAndSettle();
  await tester.tap(entry);
  await tester.pumpAndSettle();
}

Finder modeSwitch(String label) => find.descendant(
  of: find.byType(SegmentedButton<bool>),
  matching: find.text(label),
);

/// Picks a layout by its name ("2×2", "6 tiles") from the layout button.
Future<void> pickLayout(WidgetTester tester, String name) async {
  await tester.tap(find.byTooltip('Layout'));
  await tester.pumpAndSettle();
  await tester.tap(find.text(name).last);
  await tester.pumpAndSettle();
}
