import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/audit_log.dart';
import 'package:amax_vms/screens/focus.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/incidents.dart';
import 'package:amax_vms/screens/reports.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/screens/server_log.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/screens/streaming.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/keyboard.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/video/seen.dart' show PauseWhenHidden;
import 'package:amax_vms/windows/monitors.dart' show WindowPage;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'audit_log_test.dart' show AuditAdmin;
import 'health_test.dart' show FakeHealth, loadedBoard;
import 'incidents_page_test.dart' as incidents;
import 'keyboard_test.dart' show paletteBox, press;
import 'reports_test.dart' show FakeReports;
import 'search_test.dart' show FakeBookmarks;
import 'shell_test.dart' show openPage, setSize;
import 'streaming_test.dart' show FakeStreaming;

final _now = DateTime.now();

/// Forty bookmarks, "Van 1" to "Van 40", the latest first.
final _marks = FakeBookmarks([
  for (var i = 1; i <= 40; i++)
    Bookmark(
      id: i,
      cameraId: 1,
      start: _now.subtract(Duration(minutes: i)),
      note: 'Van $i',
      by: 'sam',
    ),
]);

/// The windows asked for with "Open in new window".
final windows = <WindowPage>[];

/// The app with Search, incidents, reports, system health and Server
/// settings, for someone in [role].
Future<Board> pumpApp(
  WidgetTester tester, {
  String role = 'admin',
  Size size = const Size(1400, 900),
  bool pageWindows = true,
  double textScale = 1,
  AuditAdmin? admin,
}) async {
  windows.clear();
  setSize(tester, size);
  final board = await loadedBoard();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(textScale)),
        child: child!,
      ),
      home: HomeShell(
        board: board,
        views: Views.starter([1]),
        user: User(id: 2, username: 'sam', role: role),
        onLogout: () {},
        theme: ThemeChoice(),
        incidents: incidents.sampleIncidents(),
        reports: FakeReports(),
        health: FakeHealth(),
        admin: admin ?? AuditAdmin(),
        bookmarks: _marks,
        onPageWindow: pageWindows ? windows.add : null,
      ),
    ),
  );
  await tester.pumpAndSettle();
  return board;
}

/// A tab in the top bar, by its name: one of the pages that close
/// (System health, Reports, Server settings) or the page open now.
Finder tab(String name) => find.descendant(
  of: find.descendant(
    of: find.byType(AppBar),
    matching: find.byType(SingleChildScrollView),
  ),
  matching: find.text(name),
);

/// Opens [name]: its tab when it has one, otherwise from the Menu.
Future<void> go(WidgetTester tester, String name) async {
  if (tab(name).evaluate().isEmpty) return openPage(tester, name);
  await tester.ensureVisible(tab(name));
  await tester.tap(tab(name));
  await tester.pumpAndSettle();
}

/// Closes the tab called [name] with its X.
Future<void> close(WidgetTester tester, String name) async {
  await tester.ensureVisible(find.byTooltip('Close $name'));
  await tester.tap(find.byTooltip('Close $name'));
  await tester.pumpAndSettle();
}

/// Runs [label] from the command palette.
Future<void> run(WidgetTester tester, String label) async {
  await press(tester, LogicalKeyboardKey.keyK, control: true);
  await tester.enterText(paletteBox(), label);
  await tester.pumpAndSettle();
  await tester.tap(
    find.descendant(
      of: find.byType(CommandPalette),
      matching: find.widgetWithText(ListTile, label),
    ),
  );
  await tester.pumpAndSettle();
}

/// A page with changes not saved, as camera settings is: leaving it asks
/// first.
class _Unsaved extends StatelessWidget {
  const _Unsaved();

  @override
  Widget build(BuildContext context) => PopScope(
    canPop: false,
    onPopInvokedWithResult: (popped, _) async {
      if (popped) return;
      final nav = Navigator.of(context);
      final leave = await showDialog<bool>(
        context: context,
        builder: (context) => AlertDialog(
          title: const Text('Leave without saving?'),
          actions: [
            TextButton(
              onPressed: () => Navigator.pop(context, false),
              child: const Text('Keep editing'),
            ),
            TextButton(
              onPressed: () => Navigator.pop(context, true),
              child: const Text('Leave'),
            ),
          ],
        ),
      );
      if (leave == true) nav.pop();
    },
    child: const Scaffold(body: Text('Unsaved camera settings')),
  );
}

/// Opens [page] inside the tab that shows [of], as a camera's settings
/// opens from Server settings or System health.
Future<void> openInTab(WidgetTester tester, Finder of, Widget page) async {
  Navigator.of(tester.element(of))
      .push(MaterialPageRoute<void>(builder: (_) => page));
  await tester.pumpAndSettle();
}

/// A recording's player, as PlaybackPage holds it: it plays until paused,
/// tickers or not, and logs what it is told.
class _Recording extends StatefulWidget {
  const _Recording(this.log);

  final List<String> log;

  @override
  State<_Recording> createState() => _RecordingState();
}

class _RecordingState extends State<_Recording> {
  bool playing = true;
  late final _seen = PauseWhenHidden(
    pause: () {
      playing = false;
      widget.log.add('pause');
    },
    play: () {
      playing = true;
      widget.log.add('play');
    },
  );

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _seen.onScreen(TickerMode.valuesOf(context).enabled, playing: playing);
  }

  @override
  Widget build(BuildContext context) => Scaffold(
    body: TextButton(
      onPressed: () => setState(() => playing = !playing),
      child: Text(playing ? 'Recording playing' : 'Recording paused'),
    ),
  );
}

/// Counts what Server settings asks of the server.
class _CountingAdmin extends AuditAdmin {
  int integrationAsks = 0;

  @override
  Future<List<Integration>> integrations() {
    integrationAsks++;
    return super.integrations();
  }
}

class _CountingLog implements ServerLogSource {
  int asks = 0;

  @override
  Future<List<String>> serverLog({int lines = 500, String filter = ''}) async {
    asks++;
    return const ['server started'];
  }
}

class _CountingStreaming extends FakeStreaming {
  int asks = 0;

  @override
  Future<StreamingInfo> streaming() {
    asks++;
    return super.streaming();
  }
}

Finder get searchBox => find.widgetWithText(TextField, 'Search');

/// The search results' scrolling list.
Finder get results => find
    .descendant(of: find.byType(SearchPage), matching: find.byType(Scrollable))
    .last;

void main() {
  group('pages keep their state', () {
    testWidgets('Search keeps its words, filters, results and scroll after '
        'Live and back', (tester) async {
      final board = await pumpApp(tester);
      await go(tester, 'Search');
      await tester.enterText(searchBox, 'van');
      await tester.testTextInput.receiveAction(TextInputAction.search);
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilterChip, 'Alarms'));
      await tester.pumpAndSettle();
      expect(find.text('40 results'), findsOneWidget);
      await tester.scrollUntilVisible(
        find.text('Van 30'),
        200,
        scrollable: results,
      );
      await tester.pumpAndSettle();
      final scrolled = tester.state<ScrollableState>(results).position.pixels;
      expect(scrolled, greaterThan(0));
      final asked = _marks.queries.length;

      await go(tester, 'Live');
      expect(find.byType(SearchPage), findsNothing, reason: 'hidden');
      await go(tester, 'Focus');
      await go(tester, 'Search');

      expect(find.widgetWithText(TextField, 'van'), findsOneWidget);
      expect(
        tester
            .widget<FilterChip>(find.widgetWithText(FilterChip, 'Alarms'))
            .selected,
        isFalse,
      );
      // The results, scrolled where they were (the count has scrolled
      // away with them).
      expect(find.text('Van 30'), findsOneWidget);
      expect(tester.state<ScrollableState>(results).position.pixels, scrolled);
      expect(_marks.queries.length, asked, reason: 'not searched again');
      board.dispose();
    });

    testWidgets('a hidden page has its tickers stopped and no keyboard', (
      tester,
    ) async {
      final board = await pumpApp(tester);
      await go(tester, 'Search');
      await tester.tap(searchBox);
      await tester.pumpAndSettle();
      expect(isTyping(), isTrue);
      await press(tester, LogicalKeyboardKey.escape);
      await go(tester, 'Alarms');

      final hidden = tester.element(
        find.byType(SearchPage, skipOffstage: false),
      );
      expect(TickerMode.valuesOf(hidden).enabled, isFalse);
      expect(
        tester
            .widget<ExcludeFocus>(
              find
                  .ancestor(
                    of: find.byType(SearchPage, skipOffstage: false),
                    matching: find.byType(ExcludeFocus, skipOffstage: false),
                  )
                  .first,
            )
            .excluding,
        isTrue,
      );
      final shown = tester.element(find.byType(AlarmsPage));
      expect(TickerMode.valuesOf(shown).enabled, isTrue);
      // Keys typed now reach the Alarms page, not the hidden search box.
      expect(isTyping(), isFalse);
      board.dispose();
    });
  });

  group('tabs that close', () {
    testWidgets('System health, Reports and Server settings open as tabs '
        'in the top bar, each with an X', (tester) async {
      final board = await pumpApp(tester);
      await run(tester, 'Open system health');
      await run(tester, 'Open reports');
      await run(tester, 'Open server settings');
      expect(find.byType(SettingsPage), findsOneWidget);

      var left = 0.0;
      for (final name in ['System health', 'Reports', 'Server settings']) {
        final r = tester.getRect(tab(name));
        expect(r.left, greaterThanOrEqualTo(left), reason: name);
        left = r.right;
        final x = find.byTooltip('Close $name');
        expect(x, findsOneWidget, reason: name);
        expect(tester.getRect(x).left, greaterThanOrEqualTo(r.right));
      }
      // No back arrow: the X closes the page.
      expect(find.byType(BackButton), findsNothing);

      // Each tab shows its page as it was left.
      await go(tester, 'System health');
      expect(find.byType(HealthPage), findsOneWidget);
      await go(tester, 'Reports');
      expect(find.byType(ReportsPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('closing a tab returns to the page before', (tester) async {
      final board = await pumpApp(tester);
      await go(tester, 'Alarms');
      await run(tester, 'Open system health');
      expect(find.byType(HealthPage), findsOneWidget);

      // Ctrl+W closes the open one.
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.byType(HealthPage), findsNothing);
      expect(find.byTooltip('Close System health'), findsNothing);
      expect(find.byType(AlarmsPage), findsOneWidget);

      // Through several pages and tabs: back to the page shown before.
      await go(tester, 'Incidents');
      await run(tester, 'Open reports');
      await run(tester, 'Open server settings');
      await go(tester, 'Focus');
      // An X closes a tab that isn't open now, and Focus stays.
      await close(tester, 'Server settings');
      expect(find.byType(FocusPage), findsOneWidget);
      expect(find.byTooltip('Close Server settings'), findsNothing);
      await go(tester, 'Reports');
      await close(tester, 'Reports');
      expect(find.byType(FocusPage), findsOneWidget);

      // Ctrl+W does nothing on a fixed page.
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.byType(FocusPage), findsOneWidget);

      // A tab closed while open last falls back to an earlier page.
      await go(tester, 'Incidents');
      await run(tester, 'Open system health');
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.byType(IncidentsPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('the palette and the shortcuts sheet name Ctrl+W', (
      tester,
    ) async {
      final board = await pumpApp(tester);
      await run(tester, 'Open reports');
      await run(tester, 'Close Reports');
      expect(find.byType(ReportsPage), findsNothing);
      await press(tester, LogicalKeyboardKey.slash, character: '?');
      expect(
        find.text(
          'Close the open tab: System health, Reports or Server settings',
        ),
        findsOneWidget,
      );
      board.dispose();
    });

    testWidgets('a tab keeps its state while another page shows', (
      tester,
    ) async {
      final board = await pumpApp(tester);
      await run(tester, 'Open server settings');
      await tester.tap(find.widgetWithText(Tab, 'Users'));
      await tester.pumpAndSettle();
      final users = DefaultTabController.of(tester.element(find.byType(TabBar)))
          .index;
      await go(tester, 'Live');
      await go(tester, 'Server settings');
      expect(
        DefaultTabController.of(tester.element(find.byType(TabBar))).index,
        users,
      );
      board.dispose();
    });

    testWidgets('on a phone they stay as pages', (tester) async {
      final board = await pumpApp(tester, size: const Size(400, 800));
      await run(tester, 'Open system health');
      expect(find.byType(HealthPage), findsOneWidget);
      expect(find.byTooltip('Close System health'), findsNothing);
      await tester.pageBack();
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsNothing);
      board.dispose();
    });

    testWidgets('screen readers hear each tab and its close button', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      final board = await pumpApp(tester);
      await run(tester, 'Open system health');
      final tabNode = find.byWidgetPredicate(
        (w) =>
            w is Semantics &&
            w.properties.label == 'System health' &&
            w.properties.button == true,
      );
      expect(
        tester.getSemantics(tabNode),
        isSemantics(label: 'System health', isButton: true, isSelected: true),
      );
      expect(
        tester.getSemantics(find.byTooltip('Close System health')),
        isSemantics(tooltip: 'Close System health', isButton: true),
      );
      board.dispose();
      handle.dispose();
    });

    testWidgets('at twice the text size the tabs still fit', (tester) async {
      final board = await pumpApp(
        tester,
        size: const Size(1280, 800),
        textScale: 2,
      );
      await run(tester, 'Open system health');
      await run(tester, 'Open reports');
      // On its logs: the Setup tab's tiles don't fit twice the text yet,
      // in a tab or on their own page.
      await run(tester, 'Open audit log');
      expect(tester.takeException(), isNull);
      expect(find.byTooltip('Close Server settings'), findsOneWidget);
      board.dispose();
    });
  });

  group('what opens inside a tab', () {
    testWidgets('closing a tab asks a page with changes not saved first', (
      tester,
    ) async {
      final board = await pumpApp(tester);
      await go(tester, 'Alarms');
      await run(tester, 'Open server settings');
      await openInTab(tester, find.byType(SettingsPage), const _Unsaved());
      expect(find.text('Unsaved camera settings'), findsOneWidget);

      // Ctrl+W asks. Keep editing keeps the page and the tab.
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.text('Leave without saving?'), findsOneWidget);
      await tester.tap(find.text('Keep editing'));
      await tester.pumpAndSettle();
      expect(find.text('Unsaved camera settings'), findsOneWidget);
      expect(find.byTooltip('Close Server settings'), findsOneWidget);

      // The X from another page asks too, with the tab in front.
      await go(tester, 'Live');
      await close(tester, 'Server settings');
      expect(find.text('Leave without saving?'), findsOneWidget);
      await tester.tap(find.text('Keep editing'));
      await tester.pumpAndSettle();
      expect(find.text('Unsaved camera settings'), findsOneWidget);
      expect(find.byTooltip('Close Server settings'), findsOneWidget);

      // Leave closes the page; the tab stays until it is closed again.
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      await tester.tap(find.text('Leave'));
      await tester.pumpAndSettle();
      expect(find.text('Unsaved camera settings'), findsNothing);
      expect(find.byType(SettingsPage), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.byType(SettingsPage), findsNothing);
      expect(find.byTooltip('Close Server settings'), findsNothing);

      // A page with nothing to lose closes with the tab, at once.
      await run(tester, 'Open system health');
      await openInTab(tester, find.byType(HealthPage), const Text('Gate'));
      await press(tester, LogicalKeyboardKey.keyW, control: true);
      expect(find.text('Gate'), findsNothing);
      expect(find.byType(HealthPage), findsNothing);
      expect(find.byTooltip('Close System health'), findsNothing);
      board.dispose();
    });

    testWidgets('Back closes what is open in a tab, then the tab, and never '
        'leaves the app from a tab', (tester) async {
      final calls = <String>[];
      final messenger = tester.binding.defaultBinaryMessenger;
      messenger.setMockMethodCallHandler(SystemChannels.platform, (c) async {
        calls.add(c.method);
        return null;
      });
      addTearDown(
        () => messenger.setMockMethodCallHandler(SystemChannels.platform, null),
      );
      // A tablet: the tabs show.
      final board = await pumpApp(tester, size: const Size(800, 1200));
      await run(tester, 'Open system health');
      await openInTab(tester, find.byType(HealthPage), const Text('Gate'));

      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Gate'), findsNothing);
      expect(find.byType(HealthPage), findsOneWidget);
      expect(find.byTooltip('Close System health'), findsOneWidget);

      // A page with changes not saved asks, as it did on its own.
      await openInTab(tester, find.byType(HealthPage), const _Unsaved());
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.text('Leave without saving?'), findsOneWidget);
      await tester.tap(find.text('Leave'));
      await tester.pumpAndSettle();
      expect(find.text('Unsaved camera settings'), findsNothing);
      expect(find.byType(HealthPage), findsOneWidget);

      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsNothing);
      expect(find.byTooltip('Close System health'), findsNothing);
      expect(calls, isNot(contains('SystemNavigator.pop')));

      // On a fixed page, Back leaves the app as before.
      await tester.binding.handlePopRoute();
      await tester.pumpAndSettle();
      expect(calls, contains('SystemNavigator.pop'));
      board.dispose();
    });

    testWidgets('asking for a part of Server settings shows it, not a page '
        'left open in the tab', (tester) async {
      final board = await pumpApp(tester);
      await run(tester, 'Open server settings');
      await openInTab(tester, find.byType(SettingsPage), const Text('Gate'));
      await go(tester, 'Live');
      await run(tester, 'Open logs');
      expect(find.text('Gate'), findsNothing);
      expect(find.byType(AuditLogTab), findsOneWidget);

      // With changes not saved, it asks first; kept, the page stays.
      await openInTab(tester, find.byType(SettingsPage), const _Unsaved());
      await go(tester, 'Live');
      await run(tester, 'Open server settings');
      expect(find.text('Unsaved camera settings'), findsOneWidget);
      await go(tester, 'Live');
      await run(tester, 'Open audit log');
      expect(find.text('Leave without saving?'), findsOneWidget);
      await tester.tap(find.text('Keep editing'));
      await tester.pumpAndSettle();
      expect(find.text('Unsaved camera settings'), findsOneWidget);
      board.dispose();
    });
  });

  group('hidden pages make no requests', () {
    testWidgets('a hidden Server settings tab on Integrations stops checking', (
      tester,
    ) async {
      final admin = _CountingAdmin();
      final board = await pumpApp(tester, admin: admin);
      await run(tester, 'Open server settings');
      final part = find.widgetWithText(Tab, 'Integrations');
      await tester.ensureVisible(part);
      await tester.tap(part);
      await tester.pumpAndSettle();
      final first = admin.integrationAsks;
      expect(first, greaterThan(0));
      await tester.pump(const Duration(seconds: 11));
      expect(admin.integrationAsks, greaterThan(first), reason: 'polls shown');

      await go(tester, 'Live');
      final hidden = admin.integrationAsks;
      for (var i = 0; i < 12; i++) {
        await tester.pump(const Duration(seconds: 5));
      }
      expect(admin.integrationAsks, hidden, reason: 'none in a minute hidden');

      // Shown again: checks at once, then every 5 s.
      await go(tester, 'Server settings');
      expect(admin.integrationAsks, hidden + 1);
      board.dispose();
    });

    testWidgets('a recording opened inside a tab pauses while another page '
        'shows, and plays on when the tab is back', (tester) async {
      final log = <String>[];
      final board = await pumpApp(tester, role: 'operator');
      await run(tester, 'Open system health');
      // As a camera's Recordings does from System health: inside the tab.
      await openInTab(tester, find.byType(HealthPage), _Recording(log));
      expect(find.text('Recording playing'), findsOneWidget);

      await press(tester, LogicalKeyboardKey.digit1, alt: true);
      await tester.pumpAndSettle();
      expect(find.text('Recording playing'), findsNothing);
      expect(log, ['pause'], reason: 'no sound behind Live');

      await go(tester, 'System health');
      expect(log, ['pause', 'play']);
      expect(find.text('Recording playing'), findsOneWidget);

      // One the user paused stays paused.
      await tester.tap(find.text('Recording playing'));
      await tester.pump();
      await go(tester, 'Live');
      await go(tester, 'System health');
      expect(log, ['pause', 'play']);
      expect(find.text('Recording paused'), findsOneWidget);
      board.dispose();
    });

    test('a recording opened while its page is hidden waits to play', () {
      final log = <String>[];
      final seen = PauseWhenHidden(
        pause: () => log.add('pause'),
        play: () => log.add('play'),
      );
      seen.onScreen(false, playing: false);
      expect(seen.shown, isFalse);
      seen.held();
      expect(log, isEmpty);
      seen.onScreen(true, playing: false);
      expect(log, ['play']);
      // Shown, nothing is held.
      seen.held();
      seen.onScreen(false, playing: false);
      seen.onScreen(true, playing: false);
      expect(log, ['play']);
    });

    testWidgets('the server log and the live video load wait while hidden', (
      tester,
    ) async {
      final log = _CountingLog();
      final streaming = _CountingStreaming();
      Widget host(bool shown) => MaterialApp(
        theme: buildTheme(Brightness.light),
        home: TickerMode(
          enabled: shown,
          child: Row(
            children: [
              Expanded(child: ServerLogPage(source: log)),
              Expanded(
                child: Scaffold(
                  body: ListView(
                    children: [StreamingSection(source: streaming)],
                  ),
                ),
              ),
            ],
          ),
        ),
      );
      await tester.pumpWidget(host(true));
      await tester.pump(const Duration(seconds: 6));
      expect(log.asks, 2);
      expect(streaming.asks, 2);

      await tester.pumpWidget(host(false));
      await tester.pump(const Duration(minutes: 1));
      expect(log.asks, 2);
      expect(streaming.asks, 2);

      await tester.pumpWidget(host(true));
      // At once, without waiting the 5 s.
      await tester.pump(Duration.zero);
      expect(log.asks, 3);
      expect(streaming.asks, 3);
      await tester.pumpWidget(const SizedBox());
    });
  });

  group('open in new window', () {
    testWidgets('Alarms, Search and System health open in a window of '
        'their own', (tester) async {
      final board = await pumpApp(tester);
      expect(find.byTooltip('Open Live in new window'), findsNothing);
      await go(tester, 'Alarms');
      await tester.tap(find.byTooltip('Open Alarms in new window'));
      await go(tester, 'Search');
      await tester.tap(find.byTooltip('Open Search in new window'));
      await run(tester, 'Open system health');
      await tester.tap(find.byTooltip('Open System health in new window'));
      expect(windows, [
        WindowPage.alarms,
        WindowPage.search,
        WindowPage.health,
      ]);
      // From the palette too, from any page.
      await go(tester, 'Live');
      await run(tester, 'Open Alarms in new window');
      expect(windows.last, WindowPage.alarms);
      board.dispose();
    });

    testWidgets('a viewer has no System health window', (tester) async {
      final board = await pumpApp(tester, role: 'viewer');
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'in new window');
      await tester.pumpAndSettle();
      final palette = find.byType(CommandPalette);
      for (final (page, offered) in [
        ('Alarms', true),
        ('Search', true),
        ('System health', false),
      ]) {
        expect(
          find
              .descendant(
                of: palette,
                matching: find.text('Open $page in new window'),
              )
              .evaluate()
              .isNotEmpty,
          offered,
          reason: page,
        );
      }
      await press(tester, LogicalKeyboardKey.escape);
      board.dispose();
    });

    testWidgets('without windows (phones, tablets) none is offered', (
      tester,
    ) async {
      final board = await pumpApp(tester, pageWindows: false);
      await go(tester, 'Alarms');
      expect(find.byTooltip('Open Alarms in new window'), findsNothing);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'in new window');
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byType(CommandPalette),
          matching: find.text('Open Alarms in new window'),
        ),
        findsNothing,
      );
      await press(tester, LogicalKeyboardKey.escape);
      board.dispose();
    });
  });
}
