import 'package:amax_vms/api/models.dart' show User;
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/audit_log.dart';
import 'package:amax_vms/screens/event_dock.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/incidents.dart';
import 'package:amax_vms/screens/live.dart';
import 'package:amax_vms/screens/reports.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/state/health.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter/rendering.dart' show SemanticsAction;
import 'package:flutter/semantics.dart' show CustomSemanticsAction;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show waitingAlarm;
import 'audit_log_test.dart' show AuditAdmin;
import 'health_test.dart'
    show
        FakeHealth,
        cameraOffline,
        gateDown,
        loadedBoard,
        noBackup,
        panelSilent;
import 'incidents_page_test.dart' show openPage, pumpApp;
import 'reports_test.dart' show FakeReports, cams, now;
import 'shell_test.dart' show setSize;

/// WCAG 2.2's smallest target for a mouse.
const pointerTarget = MinimumTapTargetGuideline(
  size: Size(24, 24),
  link: 'https://www.w3.org/WAI/WCAG22/Understanding/target-size-minimum',
);

/// Lays the app out with words at [scale] and opens [page].
Future<void> pumpPage(
  WidgetTester tester,
  String page, {
  required Size size,
  double scale = 1,
}) async {
  tester.platformDispatcher.textScaleFactorTestValue = scale;
  addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
  final (_, board, _) = await pumpApp(
    tester,
    size: size,
    alarms: [
      waitingAlarm(41, kind: 'tamper', priority: 4),
      waitingAlarm(42, kind: 'door_held', priority: 2, minutesAgo: 3),
    ],
  );
  addTearDown(board.dispose);
  if (page == 'Live') return;
  // On a phone a page that doesn't fit in the bottom bar is under More,
  // the main menu.
  if (find.text(page).evaluate().isEmpty) {
    await tester.tap(find.text('More'));
    await tester.pumpAndSettle();
    final entry = find.widgetWithText(ListTile, page);
    await tester.ensureVisible(entry);
    await tester.pumpAndSettle();
    await tester.tap(entry);
    await tester.pumpAndSettle();
    return;
  }
  await openPage(tester, page);
}

/// Lays out with words at [scale] one of the pages opened from the
/// account menu: System health, Reports, or the Audit log tab of Server
/// settings, each with something in it.
Future<void> pumpMenuPage(
  WidgetTester tester,
  String page, {
  required Size size,
  double scale = 1,
}) async {
  tester.platformDispatcher.textScaleFactorTestValue = scale;
  addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
  setSize(tester, size);
  final board = await loadedBoard();
  addTearDown(board.dispose);
  final health = HealthWatch(
    FakeHealth([noBackup, panelSilent, cameraOffline, gateDown]),
    board,
  );
  addTearDown(health.dispose);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: switch (page) {
        'System health' => HealthPage(
          watch: health,
          openCamera: (_, _) {},
          openIntegrations: (_) {},
          openAccessSystems: (_) {},
          openBackup: (_) {},
        ),
        'Reports' => ReportsPage(
          source: FakeReports(),
          cameras: cams,
          board: board,
          now: () => now,
          saveCsv: (_) async => null,
        ),
        _ => SettingsPage(
          source: AuditAdmin(),
          me: const User(id: 1, username: 'ann', role: 'admin'),
          board: board,
          initialTab: SettingsTab.audit,
        ),
      },
    ),
  );
  await tester.pumpAndSettle();
  if (page == 'Audit log') expect(find.byType(AuditLogTab), findsOneWidget);
}

/// Whether the keyboard is somewhere inside [area].
bool focusIn(Finder area) {
  final focused = FocusManager.instance.primaryFocus?.context;
  if (focused == null) return false;
  final targets = area.evaluate().toSet();
  if (targets.contains(focused)) return true;
  var found = false;
  focused.visitAncestorElements((e) => !(found = targets.contains(e)));
  return found;
}

/// Presses Tab round one full cycle (at most [n] times), noting for each
/// stop whether it was inside [first] (true) or [second] (false); stops
/// elsewhere are left out.
Future<List<bool>> tabThrough(
  WidgetTester tester,
  Finder first,
  Finder second,
  int n,
) async {
  final stops = <bool>[];
  final seen = <FocusNode>{};
  for (var i = 0; i < n; i++) {
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.pump();
    final node = FocusManager.instance.primaryFocus;
    if (node == null || !seen.add(node)) break;
    if (focusIn(first)) {
      stops.add(true);
    } else if (focusIn(second)) {
      stops.add(false);
    }
  }
  return stops;
}

/// How many times the stops switch between the two panes.
int switches(List<bool> stops) => [
  for (var i = 1; i < stops.length; i++)
    if (stops[i] != stops[i - 1]) i,
].length;

void main() {
  group('200% text', () {
    for (final (size, what) in [
      (const Size(1500, 1000), 'desktop'),
      (const Size(1280, 800), 'laptop'),
      (const Size(420, 900), 'phone'),
    ]) {
      for (final page in ['Live', 'Focus', 'Alarms', 'Incidents', 'Search']) {
        testWidgets('$page fits on a $what, every target labelled', (
          tester,
        ) async {
          // An overflow fails the test on its own.
          await pumpPage(tester, page, size: size, scale: 2);
          await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
          await expectLater(tester, meetsGuideline(pointerTarget));
        });
      }
      for (final page in ['System health', 'Reports', 'Audit log']) {
        testWidgets('$page fits on a $what, every target labelled', (
          tester,
        ) async {
          await pumpMenuPage(tester, page, size: size, scale: 2);
          await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
          await expectLater(tester, meetsGuideline(pointerTarget));
        });
      }
    }
  });

  group('touch', () {
    for (final page in ['Live', 'Alarms', 'Incidents']) {
      testWidgets('$page on a phone has 48 px targets', (tester) async {
        // Tests run as Android, so the app lays out for a finger.
        expect(defaultTargetPlatform, TargetPlatform.android);
        await pumpPage(tester, page, size: const Size(420, 900));
        await expectLater(tester, meetsGuideline(androidTapTargetGuideline));
        await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
      });
    }

    testWidgets('a mouse gets compact 24 px targets on a desktop', (
      tester,
    ) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.windows;
      await pumpPage(tester, 'Alarms', size: const Size(1500, 1000));
      await expectLater(tester, meetsGuideline(pointerTarget));
      final filter = find.ancestor(
        of: find.text('Any priority'),
        matching: find.byType(OutlinedButton),
      );
      expect(tester.getSize(filter).height, lessThan(48));
      debugDefaultTargetPlatformOverride = null;
    });
  });

  group('focus order', () {
    testWidgets('Tab finishes the camera list before the events', (
      tester,
    ) async {
      // Wide enough for the list, the view and the events side by side.
      await pumpPage(tester, 'Live', size: const Size(1600, 1000));
      final stops = await tabThrough(
        tester,
        find.byType(CameraList),
        find.byType(EventDock),
        200,
      );
      expect(stops, contains(true));
      expect(stops, contains(false));
      expect(switches(stops), lessThanOrEqualTo(2), reason: '$stops');
    });

    testWidgets('Tab finishes the alarm queue before the alarm worked', (
      tester,
    ) async {
      await pumpPage(tester, 'Alarms', size: const Size(1500, 1000));
      final queue = find.ancestor(
        of: find.byType(AlarmCard).first,
        matching: find.byType(FocusTraversalGroup),
      );
      final panel = find.byType(AlarmResponsePanel);
      expect(panel, findsOneWidget);
      final stops = await tabThrough(tester, queue.first, panel, 200);
      expect(stops, contains(true));
      expect(stops, contains(false));
      // Once round: into the panel, and back to the queue if it started
      // part way, never to and fro between them by height.
      expect(switches(stops), lessThanOrEqualTo(2), reason: '$stops');
    });

    testWidgets('Tab finishes the incident list before the incident', (
      tester,
    ) async {
      await pumpPage(tester, 'Incidents', size: const Size(1500, 1000));
      await tester.tap(find.text('#12 Break-in at the yard').first);
      await tester.pumpAndSettle();
      final panel = find.byType(IncidentPanel);
      expect(panel, findsOneWidget);
      final list = find.ancestor(
        of: find.text('#12 Break-in at the yard').first,
        matching: find.byType(FocusTraversalGroup),
      );
      final stops = await tabThrough(tester, list.first, panel, 200);
      expect(stops, contains(true));
      expect(stops, contains(false));
      expect(switches(stops), lessThanOrEqualTo(2), reason: '$stops');
    });
  });

  group('hidden and hover controls', () {
    testWidgets('a camera\'s menu opens from the keyboard and screen readers', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      await pumpPage(tester, 'Live', size: const Size(1500, 1000));
      final row = find.ancestor(
        of: find.text('Yard').first,
        matching: find.byType(ListTile),
      );
      final data = tester.getSemantics(row).getSemanticsData();
      final actions = [
        for (final id in data.customSemanticsActionIds ?? const <int>[])
          CustomSemanticsAction.getAction(id)!.label,
      ];
      expect(actions, contains('Open full size'));
      expect(data.hasAction(SemanticsAction.customAction), isTrue);

      // The menu key and Shift+F10 open the same menu as a right click.
      Focus.of(tester.element(find.text('Yard').first)).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.contextMenu);
      await tester.pumpAndSettle();
      expect(find.text('Open full size'), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.shift);
      await tester.sendKeyEvent(LogicalKeyboardKey.f10);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.shift);
      await tester.pumpAndSettle();
      expect(find.text('Show in the view'), findsOneWidget);
      handle.dispose();
    });

    testWidgets('the wall\'s exit button shows when the keyboard is on it', (
      tester,
    ) async {
      await pumpPage(tester, 'Live', size: const Size(1500, 1000));
      await tester.tap(find.byTooltip('Full screen (F11)'));
      await tester.pumpAndSettle();
      final exit = find.text('Exit full screen (Esc)');
      expect(exit, findsOneWidget);
      double opacity() => tester
          .widget<AnimatedOpacity>(
            find.ancestor(of: exit, matching: find.byType(AnimatedOpacity)),
          )
          .opacity;
      expect(opacity(), lessThan(1), reason: 'faint over the video');
      Focus.of(tester.element(exit)).requestFocus();
      await tester.pumpAndSettle();
      expect(opacity(), 1);
    });
  });
}
