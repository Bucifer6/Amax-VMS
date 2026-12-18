import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/audit_log.dart';
import 'package:amax_vms/screens/doors.dart';
import 'package:amax_vms/screens/focus.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/incidents.dart';
import 'package:amax_vms/screens/maps.dart';
import 'package:amax_vms/screens/reports.dart';
import 'package:amax_vms/screens/search.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/keyboard.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/services.dart';
import 'package:amax_vms/ui/main_menu.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'audit_log_test.dart' show AuditAdmin;
import 'health_test.dart' show FakeHealth, loadedBoard;
import 'incidents_page_test.dart' as incidents;
import 'keyboard_test.dart' show paletteBox, press;
import 'reports_test.dart' show FakeReports;
import 'shell_test.dart' show setSize;

/// The app with incidents, reports, system health and an audit log, for
/// someone in [role].
Future<Board> pumpApp(WidgetTester tester, String role) async {
  setSize(tester, const Size(1400, 900));
  final board = await loadedBoard();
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
        admin: AuditAdmin(),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return board;
}

/// Whether the command palette offers [label] when it is typed in.
Future<bool> offers(WidgetTester tester, String label) async {
  await press(tester, LogicalKeyboardKey.keyK, control: true);
  await tester.enterText(paletteBox(), label);
  await tester.pumpAndSettle();
  final found = find
      .descendant(
        of: find.byType(CommandPalette),
        matching: find.widgetWithText(ListTile, label),
      )
      .evaluate()
      .isNotEmpty;
  await press(tester, LogicalKeyboardKey.escape);
  return found;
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

void main() {
  const commands = [
    'Go to Incidents',
    'New incident',
    'Open reports',
    'Open system health',
    'Open audit log',
  ];
  // Who is offered each, as the pages and menus offer them.
  const roles = {
    'viewer': {'Go to Incidents'},
    'operator': {
      'Go to Incidents',
      'New incident',
      'Open reports',
      'Open system health',
    },
    'admin': {...commands},
  };
  for (final MapEntry(key: role, value: shown) in roles.entries) {
    testWidgets('the palette offers what the $role role may open', (
      tester,
    ) async {
      final board = await pumpApp(tester, role);
      for (final c in commands) {
        expect(await offers(tester, c), shown.contains(c), reason: c);
      }
      board.dispose();
    });
  }

  testWidgets('each opens its page', (tester) async {
    final board = await pumpApp(tester, 'admin');
    await run(tester, 'Go to Incidents');
    expect(find.byType(IncidentsPage), findsOneWidget);

    // Reports, System health and Server settings open as tabs; Ctrl+W
    // closes each, back to Incidents.
    await run(tester, 'Open reports');
    expect(find.byType(ReportsPage), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyW, control: true);
    expect(find.byType(ReportsPage), findsNothing);
    expect(find.byType(IncidentsPage), findsOneWidget);

    await run(tester, 'Open system health');
    expect(find.byType(HealthPage), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyW, control: true);

    // The audit log is a tab of Server settings, opened on it.
    await run(tester, 'Open audit log');
    expect(find.byType(SettingsPage), findsOneWidget);
    expect(find.byType(AuditLogTab), findsOneWidget);
    expect(find.textContaining('entry 20'), findsOneWidget);
    await press(tester, LogicalKeyboardKey.keyW, control: true);
    expect(find.byType(SettingsPage), findsNothing);

    await run(tester, 'New incident');
    expect(find.byKey(const Key('incident-title')), findsOneWidget);
    board.dispose();
  });

  testWidgets('Alt and a digit follow the menu\'s pages, and the sheet lists '
      'each with its key', (tester) async {
    final (_, board, _) = await incidents.pumpApp(tester, doorsAndMaps: true);
    const order = [
      'Live',
      'Focus',
      'Alarms',
      'Incidents',
      'Search',
      'Doors',
      'Maps',
    ];
    expect(order, hasLength(pageKeyCount), reason: 'every page has a key');
    // The Menu lists the pages in the order of their keys, each with it.
    await tester.tap(find.widgetWithText(TextButton, 'Menu'));
    await tester.pumpAndSettle();
    final list = find.byType(MainMenuList);
    final y = [
      for (final t in order)
        tester
            .getTopLeft(
              find.descendant(
                of: list,
                matching: find.widgetWithText(ListTile, t),
              ),
            )
            .dy,
    ];
    expect(y, orderedEquals([...y]..sort()), reason: 'the menu\'s order');
    // Live, open now, is marked so instead.
    for (final (i, t) in order.indexed.skip(1)) {
      final hint = find.descendant(
        of: find.widgetWithText(ListTile, t),
        matching: find.byType(KeyHint),
      );
      expect(tester.widget<KeyHint>(hint).keys, [
        [pageKey, '${i + 1}'],
      ], reason: '$t shows Alt ${i + 1}');
    }
    await press(tester, LogicalKeyboardKey.escape);

    const pages = [
      null,
      FocusPage,
      AlarmsPage,
      IncidentsPage,
      SearchPage,
      DoorsPage,
      MapsPage,
    ];
    const others = [
      FocusPage,
      AlarmsPage,
      IncidentsPage,
      SearchPage,
      DoorsPage,
      MapsPage,
    ];
    final digits = [
      LogicalKeyboardKey.digit1,
      LogicalKeyboardKey.digit2,
      LogicalKeyboardKey.digit3,
      LogicalKeyboardKey.digit4,
      LogicalKeyboardKey.digit5,
      LogicalKeyboardKey.digit6,
      LogicalKeyboardKey.digit7,
    ];
    for (final (i, page) in pages.indexed) {
      await press(tester, digits[i], alt: true);
      for (final t in others) {
        expect(
          find.byType(t),
          t == page ? findsOneWidget : findsNothing,
          reason: 'Alt+${i + 1} opens ${order[i]}',
        );
      }
    }

    await press(tester, LogicalKeyboardKey.digit1, alt: true);
    await press(tester, LogicalKeyboardKey.slash, character: '?');
    expect(find.byType(ShortcutsSheet), findsOneWidget);
    for (final (i, t) in order.indexed) {
      expect(
        find.bySemanticsLabel('Alt ${i + 1}: Go to $t'),
        findsOneWidget,
        reason: t,
      );
    }
    board.dispose();
  });

  testWidgets('a server without an audit log offers none', (tester) async {
    setSize(tester, const Size(1400, 900));
    final board = await loadedBoard();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: HomeShell(
          board: board,
          views: Views.starter([1]),
          user: const User(id: 2, username: 'sam', role: 'admin'),
          onLogout: () {},
          theme: ThemeChoice(),
        ),
      ),
    );
    await tester.pumpAndSettle();
    for (final c in commands) {
      expect(await offers(tester, c), isFalse, reason: c);
    }
    board.dispose();
  });
}
