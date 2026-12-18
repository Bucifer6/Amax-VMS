import 'dart:io';

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart' hide openAlarm;
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/live.dart' show ViewGrid;
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/windows/monitor_app.dart';
import 'package:amax_vms/windows/monitors.dart';
import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource;
import 'alarm_queue_test.dart' show mixedQueue, op;
import 'board_test.dart' show FakeSource;
import 'keyboard_test.dart' show openAlarm, press;
import 'health_test.dart' show FakeHealth;
import 'search_test.dart' show FakeBookmarks;
import 'maps_test.dart' show FakeMaps;
import 'shell_test.dart' show admin, setSize;

void main() {
  late Directory dir;
  setUp(() {
    dir = Directory.systemTemp.createTempSync('monitors');
    MonitorPlace.folder = () async => dir;
  });
  tearDown(() => dir.deleteSync(recursive: true));

  test('a new window is told its view and the signed-in servers', () {
    const args = MonitorArgs(
      id: 'w1',
      view: 'Car parks',
      servers: [
        MonitorTicket(
          entry: ServerEntry(
            slot: 2,
            name: 'Depot',
            address: '10.0.0.2',
            fingerprint: 'ab',
          ),
          token: 't0k',
          user: User(id: 3, username: 'john', role: 'operator'),
        ),
      ],
    );
    final back = MonitorArgs.decode(args.encode())!;
    expect(back.id, 'w1');
    expect(back.view, 'Car parks');
    final t = back.servers.single;
    expect(t.entry.slot, 2);
    expect(t.entry.label, 'Depot');
    expect(t.entry.fingerprint, 'ab');
    expect(t.token, 't0k');
    expect(t.user.role, 'operator');
  });

  test('a window can be told a page in place of a view', () {
    const args = MonitorArgs(
      id: 'w2',
      view: 'Car parks',
      page: WindowPage.alarms,
      servers: [],
    );
    final back = MonitorArgs.decode(args.encode())!;
    expect(back.page, WindowPage.alarms);
    expect(back.view, 'Car parks');
    // A view's window says nothing of pages, as before.
    const view = MonitorArgs(id: 'w3', view: 'Yard', servers: []);
    expect(view.encode(), isNot(contains('page')));
    expect(MonitorArgs.decode(view.encode())!.page, WindowPage.view);
    // A page this version doesn't know shows the view.
    expect(
      MonitorArgs.decode(
        '{"kind":"amax-vms-monitor","id":"w4","view":"Yard","page":"maps"}',
      )!.page,
      WindowPage.view,
    );
  });

  test('the main window has no monitor arguments', () {
    expect(MonitorArgs.decode(''), isNull);
    expect(MonitorArgs.decode('{"kind":"other"}'), isNull);
    expect(MonitorArgs.decode('not json'), isNull);
  });

  test('a window remembers where it was and what it showed', () async {
    SharedPreferences.setMockInitialValues({});
    await const MonitorPlace(id: 'a', view: 'Lobby').save();
    await const MonitorPlace(
      id: 'b',
      view: 'Yard',
      bounds: Rect.fromLTWH(1920, 0, 1920, 1080),
      fullScreen: true,
    ).save();
    final all = await MonitorPlace.all();
    expect(all.map((p) => p.id), unorderedEquals(['a', 'b']));
    final b = all.firstWhere((p) => p.id == 'b');
    expect(b.bounds, const Rect.fromLTWH(1920, 0, 1920, 1080));
    expect(b.fullScreen, isTrue);
    await b.forget();
    expect((await MonitorPlace.all()).single.view, 'Lobby');
  });

  test('a page window opens on its page again, named after it', () async {
    SharedPreferences.setMockInitialValues({});
    await const MonitorPlace(
      id: 'p',
      view: 'Lobby',
      page: WindowPage.health,
    ).save();
    final p = (await MonitorPlace.load('p'))!;
    expect(p.page, WindowPage.health);
    expect(p.title, 'Watchglass · System health');
    // Moving it keeps the page.
    expect(
      p.copyWith(bounds: const Rect.fromLTWH(0, 0, 800, 600)).page,
      WindowPage.health,
    );
    expect((await MonitorPlace.all()).single.page, WindowPage.health);
    // A place saved before pages could open in a window is a view.
    File('${dir.path}/old.json').writeAsStringSync('{"view":"Gate"}');
    final old = (await MonitorPlace.load('old'))!;
    expect(old.page, WindowPage.view);
    expect(old.title, 'Watchglass · Gate');
  });

  test(
    'each window keeps its place in its own file, not the settings',
    () async {
      SharedPreferences.setMockInitialValues({'views.10.0.0.2:7443': 'mine'});
      await const MonitorPlace(id: 'a', view: 'Lobby').save();
      await const MonitorPlace(id: 'b', view: 'Yard').save();
      final p = await SharedPreferences.getInstance();
      expect(p.getKeys(), {'views.10.0.0.2:7443'});
      expect(File('${dir.path}/a.json').existsSync(), isTrue);
      expect((await MonitorPlace.load('b'))!.view, 'Yard');
      expect(await MonitorPlace.load('../x'), isNull);
    },
  );

  test('places an older version kept in the settings move to files', () async {
    SharedPreferences.setMockInitialValues({
      'monitor.old1': '{"view":"Gate","full_screen":true}',
      'views.x': 'kept',
    });
    final all = await MonitorPlace.all();
    expect(all.single.id, 'old1');
    expect(all.single.fullScreen, isTrue);
    final p = await SharedPreferences.getInstance();
    expect(p.getKeys(), {'views.x'});
    expect((await MonitorPlace.all()).single.view, 'Gate');
  });

  test('an extra window changes settings in memory only', () async {
    SharedPreferences.setMockInitialValues({'views.x': 'from main'});
    final shared = SharedPreferencesStorePlatform.instance;
    await keepSettingsInMemory();
    final p = await SharedPreferences.getInstance();
    expect(p.getString('views.x'), 'from main');
    await p.setString('views.x', 'from a window');
    await p.setBool('live.analytics_boxes', false);
    await p.reload();
    expect(p.getString('views.x'), 'from a window');
    // What the main window wrote stays as it was.
    final kept = await shared.getAll();
    expect(kept['flutter.views.x'], 'from main');
    expect(kept.containsKey('flutter.live.analytics_boxes'), isFalse);
  });

  testWidgets('an extra window shows map panels and replays', (tester) async {
    setSize(tester, const Size(1400, 900));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Wall', columns: 2, cells: [1, null, null, null]),
    ])..setPanel(1, const TilePanel(kind: PanelKind.map));
    String? replayed;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: MonitorWall(
            board: board,
            views: views,
            user: admin,
            maps: FakeMaps(),
            actions: VmsActions(
              video: (c, s, f) => Text('tile:${s.path}'),
              recordings: (context, camera, stream, {at}) =>
                  replayed = '${stream.path} ${at != null}',
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Maps are not available'), findsNothing);
    final grid = tester.widget<ViewGrid>(find.byType(ViewGrid));
    grid.onReplay!(1);
    expect(replayed, 'cam1_hi true');
    board.dispose();
  });

  group('a page in a window of its own', () {
    Future<Board> pumpPage(
      WidgetTester tester,
      WindowPage page, {
      User user = admin,
    }) async {
      setSize(tester, const Size(1400, 900));
      final board = Board(FakeSource());
      await board.refresh();
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.dark),
          home: Scaffold(
            body: MonitorPageView(
              page: page,
              board: board,
              user: user,
              actions: const VmsActions(),
              bookmarks: FakeBookmarks(const []),
              health: FakeHealth(),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      return board;
    }

    testWidgets('shows Alarms', (tester) async {
      final board = await pumpPage(tester, WindowPage.alarms);
      expect(find.byType(AlarmsPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('Alarms has the alarm queue keys, as in the main window', (
      tester,
    ) async {
      setSize(tester, const Size(1500, 1000));
      final src = LifecycleSource()..alarmList = mixedQueue();
      final board = Board(src);
      await board.refresh();
      // As MonitorApp holds it: under the window's own keys.
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.dark),
          home: Focus(
            autofocus: true,
            child: Scaffold(
              body: MonitorPageView(
                page: WindowPage.alarms,
                board: board,
                user: op,
                actions: const VmsActions(),
              ),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(openAlarm(tester), 2, reason: 'the most urgent is open');
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 1);
      await press(tester, LogicalKeyboardKey.keyK);
      expect(openAlarm(tester), 2);
      await press(tester, LogicalKeyboardKey.arrowDown);
      expect(openAlarm(tester), 1, reason: 'the arrows too');
      await press(tester, LogicalKeyboardKey.keyA);
      expect(find.text('Acknowledge this alarm?'), findsOneWidget);
      board.dispose();
    });

    testWidgets('shows Search', (tester) async {
      final board = await pumpPage(tester, WindowPage.search);
      expect(find.byType(SearchPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('shows System health to operators and admins', (tester) async {
      final board = await pumpPage(tester, WindowPage.health);
      expect(find.byType(HealthPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('says System health is not for viewers', (tester) async {
      final board = await pumpPage(
        tester,
        WindowPage.health,
        user: const User(id: 2, username: 'guard', role: 'viewer'),
      );
      expect(find.byType(HealthPage), findsNothing);
      expect(
        find.text('System health is for operators and admins'),
        findsOneWidget,
      );
      board.dispose();
    });
  });
}
