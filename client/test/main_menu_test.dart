import 'dart:io' show SocketException;

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/sessions.dart';
import 'package:amax_vms/screens/focus.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/reports.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/screens/server_log.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/screens/signed_in.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/about_amax.dart';
import 'package:amax_vms/ui/brand.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/export_clip.dart';
import 'package:amax_vms/ui/keyboard.dart';
import 'package:amax_vms/ui/main_menu.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/verify_export.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource;
import 'alarm_queue_test.dart' show mixedQueue;
import 'audit_log_test.dart' show AuditAdmin;
import 'axis_features_test.dart' show FakeButtons;
import 'health_test.dart' show FakeHealth, loadedBoard;
import 'incidents_page_test.dart' as incidents;
import 'keyboard_test.dart' show paletteBox, press;
import 'reports_test.dart' show FakeReports;
import 'search_test.dart' show FakeBookmarks, FakeObjects;
import 'shell_test.dart' show setSize;
import 'signed_in_test.dart' show FakeSessions;
import 'verify_export_test.dart' show FakeExports;

/// Server settings with the audit log, the server's own log and who is
/// signed in.
class MenuAdmin extends AuditAdmin implements ServerLogSource, SessionSource {
  final sessions = FakeSessions();

  @override
  Future<List<String>> serverLog({int lines = 500, String filter = ''}) async =>
      const ['server started'];

  @override
  Future<List<SignedInSession>> signedInSessions() =>
      sessions.signedInSessions();

  @override
  Future<int> endSessions({
    List<String> ids = const [],
    bool allButMe = false,
    String password = '',
    String code = '',
  }) => sessions.endSessions(
    ids: ids,
    allButMe: allButMe,
    password: password,
    code: code,
  );
}

/// What the menu's callbacks were asked to do.
final opened = <String>[];

/// The app with every source the menu can offer, for someone in [role].
Future<Board> pumpApp(
  WidgetTester tester, {
  String role = 'admin',
  Size size = const Size(1400, 900),
  List<ServerVersion> versions = const [],
  bool newWindow = true,
  bool alarms = false,
  bool servers = true,
}) async {
  opened.clear();
  setSize(tester, size);
  final Board board;
  if (alarms) {
    board = Board(LifecycleSource()..alarmList = mixedQueue());
    await board.refresh();
  } else {
    board = await loadedBoard();
  }
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: HomeShell(
        board: board,
        views: Views.starter([1]),
        user: User(id: 2, username: 'sam', role: role),
        onLogout: () {},
        theme: ThemeChoice(),
        incidents: incidents.sampleIncidents(),
        reports: FakeReports(),
        health: FakeHealth(),
        admin: MenuAdmin(),
        bookmarks: FakeBookmarks(const []),
        objects: FakeObjects(const []),
        exports: FakeExports(),
        onServers: servers ? () => opened.add('servers') : null,
        onNewWindow: newWindow ? () => opened.add('new window') : null,
        serverVersions: versions,
        actions: VmsActions(
          buttons: FakeButtons(),
          exportClip: role == 'viewer'
              ? null
              : (context, camera, stream, from, to) async => opened.add(
                  'export ${camera.name} ${to.difference(from).inMinutes}m',
                ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return board;
}

Finder get drawer => find.byType(MainMenuDrawer);

/// An entry of the open menu, by its words.
Finder entry(String label) => find.descendant(
  of: find.byType(MainMenuList),
  matching: find.widgetWithText(ListTile, label),
);

Future<void> openMenu(WidgetTester tester) async {
  await tester.tap(find.widgetWithText(TextButton, 'Menu'));
  await tester.pumpAndSettle();
}

/// Opens the menu and picks [label].
Future<void> pick(WidgetTester tester, String label) async {
  await openMenu(tester);
  await tester.ensureVisible(entry(label));
  await tester.pumpAndSettle();
  await tester.tap(entry(label));
  await tester.pumpAndSettle();
}

/// The entry of the open menu marked "Open now", by its words.
String? openNow(WidgetTester tester) {
  final marked = find.descendant(
    of: find.byType(MainMenuList),
    matching: find.byWidgetPredicate((w) => w is ListTile && w.selected),
  );
  if (marked.evaluate().isEmpty) return null;
  expect(marked, findsOneWidget);
  final tile = tester.widget<ListTile>(marked);
  expect(
    find.descendant(of: marked, matching: find.text('Open now')),
    findsOneWidget,
  );
  return (tile.title! as Text).data;
}

/// Opens [label] from its tab in the top bar, where the pages live.
Future<void> goTo(WidgetTester tester, String label) async {
  await tester.tap(
    find.descendant(of: find.byType(AppBar), matching: find.text(label)),
  );
  await tester.pumpAndSettle();
}

const pageNames = ['Live', 'Focus', 'Alarms', 'Incidents', 'Maps', 'Doors'];

Future<void> back(WidgetTester tester) async {
  await tester.pageBack();
  await tester.pumpAndSettle();
}

/// Closes the tab called [name] with its X.
Future<void> closeTab(WidgetTester tester, String name) async {
  await tester.tap(find.byTooltip('Close $name'));
  await tester.pumpAndSettle();
}

Future<void> closeDialog(WidgetTester tester) async {
  await tester.tapAt(const Offset(4, 4));
  await tester.pumpAndSettle();
}

void main() {
  group('the drawer', () {
    testWidgets('opens from Menu, left of the logo, and closes with '
        'Escape, a click outside or its close button', (tester) async {
      final board = await pumpApp(tester);
      final menu = tester.getRect(find.widgetWithText(TextButton, 'Menu'));
      final logo = tester.getRect(find.byType(AppLogo).first);
      expect(menu.right, lessThanOrEqualTo(logo.left));

      await openMenu(tester);
      expect(drawer, findsOneWidget);
      for (final g in ['VIEW', 'SEARCH', 'EXPORT', 'MANAGE', 'HELP']) {
        expect(
          find.descendant(of: drawer, matching: find.text(g)),
          findsOneWidget,
          reason: g,
        );
      }
      // The pages are in the top bar, so the drawer does not list them
      // again.
      for (final p in pageNames) {
        expect(entry(p), findsNothing, reason: p);
      }
      expect(openNow(tester), isNull);

      await press(tester, LogicalKeyboardKey.escape);
      expect(drawer, findsNothing);

      await openMenu(tester);
      await tester.tapAt(const Offset(1300, 450));
      await tester.pumpAndSettle();
      expect(drawer, findsNothing);

      await openMenu(tester);
      await tester.tap(find.byTooltip('Close the menu').last);
      await tester.pumpAndSettle();
      expect(drawer, findsNothing);
      // The app's keys still work once it has closed.
      await press(tester, LogicalKeyboardKey.digit2, alt: true);
      expect(find.byType(FocusPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('each view, search and export entry opens its page', (
      tester,
    ) async {
      final board = await pumpApp(tester);
      await goTo(tester, 'Focus');
      expect(find.byType(FocusPage), findsOneWidget);
      // A page open from the top bar is not marked in the drawer: the
      // drawer has no pages.
      await openMenu(tester);
      expect(openNow(tester), isNull);
      await press(tester, LogicalKeyboardKey.escape);
      await goTo(tester, 'Live');

      await pick(tester, 'Open view in new window');
      expect(opened, ['new window']);

      SearchMode mode() => tester
          .widget<SegmentedButton<SearchMode>>(
            find.byType(SegmentedButton<SearchMode>),
          )
          .selected
          .single;
      bool alarmsChip() => tester
          .widget<FilterChip>(find.widgetWithText(FilterChip, 'Alarms'))
          .selected;

      await pick(tester, 'People and vehicles');
      expect(find.byType(SearchPage), findsOneWidget);
      expect(mode(), SearchMode.objects);
      await openMenu(tester);
      expect(openNow(tester), 'People and vehicles');
      await press(tester, LogicalKeyboardKey.escape);

      await pick(tester, 'Data');
      expect(mode(), SearchMode.data);
      await pick(tester, 'Bookmarks');
      expect(mode(), SearchMode.events);
      expect(alarmsChip(), isFalse, reason: 'bookmarks alone');
      await openMenu(tester);
      expect(openNow(tester), 'Bookmarks');
      await press(tester, LogicalKeyboardKey.escape);
      await pick(tester, 'Events');
      expect(mode(), SearchMode.events);
      expect(alarmsChip(), isTrue);

      // Switching mode on the page moves the mark with it.
      await tester.tap(find.text('People and vehicles').first);
      await tester.pumpAndSettle();
      await openMenu(tester);
      expect(openNow(tester), 'People and vehicles');
      await press(tester, LogicalKeyboardKey.escape);

      await pick(tester, 'Export a clip');
      expect(find.byType(ExportClipDialog), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Export'));
      await tester.pumpAndSettle();
      expect(opened.last, 'export Front 5m');

      await pick(tester, 'Check an exported clip');
      expect(find.byType(VerifyExportDialog), findsOneWidget);
      await closeDialog(tester);
      board.dispose();
    });

    testWidgets('Search opened another way comes back as it was left, '
        'and each ask from the menu starts it afresh', (tester) async {
      final board = await pumpApp(tester);
      SearchMode mode() => tester
          .widget<SegmentedButton<SearchMode>>(
            find.byType(SegmentedButton<SearchMode>),
          )
          .selected
          .single;
      bool alarmsChip() => tester
          .widget<FilterChip>(find.widgetWithText(FilterChip, 'Alarms'))
          .selected;
      final searchTab = find.descendant(
        of: find.byType(AppBar),
        matching: find.text('Search'),
      );

      // The top tab, before the menu has asked for anything: events with
      // alarms, as always.
      await tester.tap(searchTab);
      await tester.pumpAndSettle();
      expect(mode(), SearchMode.events);
      expect(alarmsChip(), isTrue);

      // From the top tab, after the menu asked for bookmarks.
      await pick(tester, 'Bookmarks');
      expect(alarmsChip(), isFalse);
      await goTo(tester, 'Live');
      await tester.tap(searchTab);
      await tester.pumpAndSettle();
      expect(alarmsChip(), isFalse, reason: 'top tab');
      await openMenu(tester);
      expect(openNow(tester), 'Bookmarks');
      await press(tester, LogicalKeyboardKey.escape);

      // From Alt and its number.
      await pick(tester, 'People and vehicles');
      expect(mode(), SearchMode.objects);
      await goTo(tester, 'Live');
      await press(tester, LogicalKeyboardKey.digit5, alt: true);
      await tester.pumpAndSettle();
      expect(mode(), SearchMode.objects, reason: 'Alt+5');

      // From the palette's Go to Search.
      await goTo(tester, 'Live');
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'Go to Search');
      await tester.pumpAndSettle();
      await press(tester, LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(mode(), SearchMode.objects, reason: 'palette');

      // Asking the menu for Events starts it afresh, alarms included.
      await pick(tester, 'Events');
      expect(mode(), SearchMode.events);
      expect(alarmsChip(), isTrue);
      board.dispose();
    });

    testWidgets('each manage and help entry opens its page', (tester) async {
      final board = await pumpApp(
        tester,
        versions: [(name: 'Depot', version: () async => '0.22.0')],
      );
      // System health, Reports and Server settings open as tabs, marked
      // open in the menu, and close with their X.
      await pick(tester, 'System health');
      expect(find.byType(HealthPage), findsOneWidget);
      await openMenu(tester);
      expect(openNow(tester), 'System health');
      await press(tester, LogicalKeyboardKey.escape);
      await closeTab(tester, 'System health');

      await pick(tester, 'Reports');
      expect(find.byType(ReportsPage), findsOneWidget);
      await closeTab(tester, 'Reports');

      await pick(tester, 'Server settings');
      expect(find.byType(SettingsPage), findsOneWidget);
      await closeTab(tester, 'Server settings');

      await pick(tester, 'Logs');
      expect(find.byType(SettingsPage), findsOneWidget);
      expect(find.textContaining('entry 20'), findsOneWidget);

      // Asked for another part, the open tab moves to it.
      await pick(tester, 'Signed in now');
      expect(find.byType(SettingsPage), findsOneWidget);
      expect(find.byType(SignedInView), findsOneWidget);
      await closeTab(tester, 'Server settings');

      await pick(tester, 'Server log');
      expect(find.byType(ServerLogPage), findsOneWidget);
      await back(tester);

      await pick(tester, 'Site servers');
      expect(opened, ['servers']);

      await pick(tester, 'Keyboard shortcuts');
      expect(find.byType(ShortcutsSheet), findsOneWidget);
      await closeDialog(tester);

      await pick(tester, 'About Watchglass');
      expect(find.byType(AboutAmaxDialog), findsOneWidget);
      expect(find.text('Version 0.22.0'), findsOneWidget);
      board.dispose();
    });
  });

  group('by role', () {
    const manage = [
      'System health',
      'Reports',
      'Server settings',
      'Logs',
      'Server log',
      'Signed in now',
    ];
    const shown = {
      'viewer': <String>{},
      'operator': {'System health', 'Reports'},
      'admin': {...manage},
    };
    for (final MapEntry(key: role, value: own) in shown.entries) {
      testWidgets('a $role is offered what the role may open', (tester) async {
        final board = await pumpApp(tester, role: role);
        await openMenu(tester);
        expect(
          find.text('MANAGE').evaluate().isNotEmpty,
          true,
          reason: 'Site servers is everyone\'s',
        );
        for (final m in manage) {
          expect(entry(m).evaluate().isNotEmpty, own.contains(m), reason: m);
        }
        // Exporting is for operators and admins.
        expect(entry('Export a clip').evaluate().isNotEmpty, role != 'viewer');
        expect(
          entry('Check an exported clip').evaluate().isNotEmpty,
          role != 'viewer',
        );
        // The site's servers and help are everyone's.
        expect(entry('Site servers'), findsOneWidget);
        expect(entry('About Watchglass'), findsOneWidget);
        board.dispose();
      });
    }
  });

  testWidgets('Alarms says how many are waiting', (tester) async {
    // On a phone, where the More sheet lists the pages.
    final board = await pumpApp(
      tester,
      alarms: true,
      size: const Size(400, 800),
      newWindow: false,
    );
    final waiting = board.shownWaiting.length;
    expect(waiting, greaterThan(0), reason: 'the sample has alarms waiting');
    await tester.tap(find.text('More'));
    await tester.pumpAndSettle();
    expect(
      find.descendant(
        of: entry('Alarms'),
        matching: find.text('$waiting waiting'),
      ),
      findsOneWidget,
    );
    board.dispose();
  });

  group('About', () {
    testWidgets('shows the app and server versions, and the licences', (
      tester,
    ) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Builder(
            builder: (context) => TextButton(
              onPressed: () => showAboutAmax(
                context,
                app: '0.23.0',
                servers: [
                  (name: 'Depot', version: () async => '0.22.0'),
                  (name: 'Yard', version: () async => throw Exception('down')),
                ],
              ),
              child: const Text('About'),
            ),
          ),
        ),
      );
      await tester.tap(find.text('About'));
      await tester.pumpAndSettle();
      expect(find.text('This app'), findsOneWidget);
      expect(find.text('Version 0.23.0'), findsOneWidget);
      expect(find.text('Server: Depot'), findsOneWidget);
      expect(find.text('Version 0.22.0'), findsOneWidget);
      expect(find.text('Server: Yard'), findsOneWidget);
      expect(
        find.text('Version not known: the server didn\'t answer'),
        findsOneWidget,
      );
      await tester.tap(find.text('Licences'));
      await tester.pumpAndSettle();
      expect(find.byType(LicensePage), findsOneWidget);
    });

    testWidgets('a build without a version says so', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: AboutAmaxDialog(
            app: '',
            servers: [(name: 'Depot', version: () async => '0.21.0')],
          ),
        ),
      );
      expect(find.text('Checking…'), findsOneWidget);
      await tester.pumpAndSettle();
      expect(find.text('Development build'), findsOneWidget);
      // One server isn't named.
      expect(find.text('Server'), findsOneWidget);
      expect(find.text('Version 0.21.0'), findsOneWidget);
    });

    testWidgets("a server that doesn't answer is told apart from one that "
        'gives no version', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: AboutAmaxDialog(
            app: '0.23.0',
            servers: [
              (name: 'Depot', version: () async => ''),
              (
                name: 'Yard',
                version: () async =>
                    throw const SocketException('Connection refused'),
              ),
            ],
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text('Version not known: the server didn\'t say'),
        findsOneWidget,
      );
      expect(
        find.text('Version not known: the server didn\'t answer'),
        findsOneWidget,
      );
    });
  });

  testWidgets('the palette offers the menu entries', (tester) async {
    final board = await pumpApp(tester);
    for (final label in [
      'Search people and vehicles',
      'Search bookmarks',
      'Export a clip',
      'Open server log',
      'Show who is signed in now',
      'Open site servers',
      'About Watchglass',
    ]) {
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), label);
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: find.byType(CommandPalette),
          matching: find.widgetWithText(ListTile, label),
        ),
        findsOneWidget,
        reason: label,
      );
      await press(tester, LogicalKeyboardKey.escape);
    }
    // And they run from it.
    await press(tester, LogicalKeyboardKey.keyK, control: true);
    await tester.enterText(paletteBox(), 'Search bookmarks');
    await tester.pumpAndSettle();
    await press(tester, LogicalKeyboardKey.enter);
    await tester.pumpAndSettle();
    expect(find.byType(SearchPage), findsOneWidget);
    board.dispose();
  });

  testWidgets('a window opened for one server on its own has no Site '
      'servers entry', (tester) async {
    final board = await pumpApp(tester, servers: false);
    await openMenu(tester);
    expect(entry('Site servers'), findsNothing);
    expect(entry('About Watchglass'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.escape);
    board.dispose();
  });

  testWidgets('a phone\'s More sheet has the same groups', (tester) async {
    final board = await pumpApp(
      tester,
      size: const Size(400, 800),
      newWindow: false,
    );
    expect(find.widgetWithText(TextButton, 'Menu'), findsNothing);
    await tester.tap(find.text('More'));
    await tester.pumpAndSettle();
    final sheet = find.byType(MainMenuList);
    expect(sheet, findsOneWidget);
    for (final g in ['VIEW', 'SEARCH', 'EXPORT', 'MANAGE', 'HELP']) {
      expect(
        find.descendant(of: sheet, matching: find.text(g)),
        findsOneWidget,
        reason: g,
      );
    }
    // The page open now is marked here too.
    expect(openNow(tester), 'Live');
    await tester.ensureVisible(entry('Reports'));
    await tester.pumpAndSettle();
    await tester.tap(entry('Reports'));
    await tester.pumpAndSettle();
    expect(find.byType(ReportsPage), findsOneWidget);
    board.dispose();
  });

  testWidgets('with reduced motion the drawer opens at once', (tester) async {
    final board = await pumpApp(tester);
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pump();
    await tester.tap(find.widgetWithText(TextButton, 'Menu'));
    await tester.pump();
    await tester.pump();
    expect(
      tester.getTopLeft(drawer).dx,
      0,
      reason: 'already in place, with no slide',
    );
    board.dispose();
  });

  testWidgets('with reduced motion the phone\'s More sheet shows at once', (
    tester,
  ) async {
    final board = await pumpApp(
      tester,
      size: const Size(400, 800),
      newWindow: false,
    );
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    await tester.pump();
    await tester.tap(find.text('More'));
    await tester.pump();
    await tester.pump();
    final early = tester.getTopLeft(find.byType(MainMenuList)).dy;
    expect(early, lessThan(800), reason: 'on screen, with no slide');
    await tester.pumpAndSettle();
    expect(
      tester.getTopLeft(find.byType(MainMenuList)).dy,
      early,
      reason: 'already in place',
    );
    board.dispose();
  });

  testWidgets('at twice the text size the drawer still fits', (tester) async {
    final board = await pumpApp(tester);
    tester.platformDispatcher.textScaleFactorTestValue = 2;
    addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
    await tester.pumpAndSettle();
    // A wide bar has room for Menu's word even with large text: the bar
    // caps its title's text size.
    expect(find.widgetWithText(TextButton, 'Menu'), findsOneWidget);
    expect(tester.takeException(), isNull);
    await openMenu(tester);
    expect(tester.takeException(), isNull);
    expect(drawer, findsOneWidget);
    await tester.ensureVisible(entry('About Watchglass'));
    await tester.pumpAndSettle();
    expect(tester.takeException(), isNull);
    board.dispose();
  });

  testWidgets('screen readers hear each entry with its state', (tester) async {
    final semantics = tester.ensureSemantics();
    final board = await pumpApp(tester);
    await pick(tester, 'Events');
    await openMenu(tester);
    expect(
      tester.getSemantics(find.bySemanticsLabel('Events, open now')),
      matchesSemantics(
        label: 'Events, open now',
        isButton: true,
        hasSelectedState: true,
        isSelected: true,
        hasTapAction: true,
      ),
    );
    // Others are heard without the mark.
    expect(find.bySemanticsLabel('Signed in now'), findsOneWidget);
    semantics.dispose();
    board.dispose();
  });
}
