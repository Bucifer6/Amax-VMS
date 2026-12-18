import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/keyboard.dart';
import 'package:flutter/foundation.dart'
    show debugDefaultTargetPlatformOverride;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource;
import 'alarm_queue_test.dart' show card, mixedQueue, op;
import 'shell_test.dart'
    show admin, app, openPage, setSize, setUpBoard, videoActions;

const guard = User(id: 2, username: 'guard', role: 'viewer');

/// Presses [key], with Ctrl or Alt held when asked, and lets the app
/// settle.
Future<void> press(
  WidgetTester tester,
  LogicalKeyboardKey key, {
  bool control = false,
  bool alt = false,
  String? character,
}) async {
  if (control) await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
  if (alt) await tester.sendKeyDownEvent(LogicalKeyboardKey.altLeft);
  await tester.sendKeyEvent(key, character: character);
  if (alt) await tester.sendKeyUpEvent(LogicalKeyboardKey.altLeft);
  if (control) await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
  await tester.pumpAndSettle();
}

/// The Live page in a wide window, for an admin.
Future<(Board, Views)> pumpLive(
  WidgetTester tester, {
  void Function(String)? onRecordings,
  List<Alarm>? alarms,
}) async {
  setSize(tester, const Size(1400, 900));
  final (board, views, _) = await setUpBoard(alarms: alarms);
  await tester.pumpWidget(
    app(board, views, admin, actions: videoActions(onRecordings: onRecordings)),
  );
  await tester.pumpAndSettle();
  return (board, views);
}

/// The Alarms page with the mixed queue: Fire (2), Tampering (1), Input
/// (3) and Door held open (4) wait, in that order.
Future<(LifecycleSource, Board)> pumpAlarms(
  WidgetTester tester, {
  User user = op,
  Size size = const Size(1500, 1000),
  void Function(String)? onRecordings,
}) async {
  setSize(tester, size);
  final src = LifecycleSource()..alarmList = mixedQueue();
  final board = Board(src);
  await board.refresh();
  await tester.pumpWidget(
    app(
      board,
      Views.starter([1]),
      user,
      actions: videoActions(onRecordings: onRecordings),
    ),
  );
  await tester.pumpAndSettle();
  await press(tester, LogicalKeyboardKey.digit3, alt: true);
  return (src, board);
}

/// The alarm open beside the queue.
int? openAlarm(WidgetTester tester) {
  final panel = find.byType(AlarmResponsePanel);
  if (panel.evaluate().isEmpty) return null;
  return tester.widget<AlarmResponsePanel>(panel).alarmId;
}

Finder paletteBox() => find.descendant(
  of: find.byType(CommandPalette),
  matching: find.byType(TextField),
);

/// The row the palette has highlighted.
String highlighted(WidgetTester tester) {
  final tile = tester
      .widgetList<ListTile>(
        find.descendant(
          of: find.byType(CommandPalette),
          matching: find.byType(ListTile),
        ),
      )
      .firstWhere((t) => t.selected);
  return (tile.title! as Text).data!;
}

/// The focus nodes of the view's tiles, in tile order.
List<FocusNode> tileNodes(WidgetTester tester) => [
  for (final f in tester.widgetList<Focus>(
    find.byWidgetPredicate(
      (w) => w is Focus && w.focusNode?.debugLabel == 'Video tile',
    ),
  ))
    f.focusNode!,
];

bool typing() => isTyping();

void main() {
  group('command palette', () {
    testWidgets('Ctrl+K opens it, and a page command runs from the keys', (
      tester,
    ) async {
      final (board, _) = await pumpLive(tester);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      expect(find.byType(CommandPalette), findsOneWidget);
      // Results are grouped, with their shortcut hints.
      expect(find.text('PAGES'), findsOneWidget);
      expect(find.text('ACTIONS'), findsOneWidget);
      expect(
        find.descendant(
          of: find.widgetWithText(ListTile, 'Go to Alarms'),
          matching: find.text('3'),
        ),
        findsOneWidget,
        reason: 'Alt+3 shows beside it',
      );
      expect(highlighted(tester), 'Go to Live');

      // A rough spelling finds the page; Enter runs it.
      await tester.enterText(paletteBox(), 'alrms');
      await tester.pump();
      expect(find.text('Go to Live'), findsNothing);
      expect(highlighted(tester), 'Go to Alarms');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.byType(CommandPalette), findsNothing);
      expect(find.byType(AlarmsPage), findsOneWidget);
      board.dispose();
    });

    testWidgets('the arrow keys move through the results, Esc closes', (
      tester,
    ) async {
      final (board, views) = await pumpLive(tester);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'yard');
      await tester.pump();
      expect(find.text('CAMERAS'), findsOneWidget);
      expect(find.text('PAGES'), findsNothing);
      expect(highlighted(tester), 'Open camera Yard');
      await press(tester, LogicalKeyboardKey.arrowDown);
      expect(highlighted(tester), 'Show Yard in selected tile');
      await press(tester, LogicalKeyboardKey.arrowDown);
      expect(
        highlighted(tester),
        'Show Yard in selected tile',
        reason: 'stays on the last',
      );
      await press(tester, LogicalKeyboardKey.arrowUp);
      expect(highlighted(tester), 'Open camera Yard');
      await press(tester, LogicalKeyboardKey.arrowDown);
      await press(tester, LogicalKeyboardKey.enter);
      expect(views.current.cells, [2]);

      // Nothing matching says so; Esc closes without running anything.
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'zzzz');
      await tester.pump();
      expect(find.text('Nothing matches “zzzz”.'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.byType(CommandPalette), findsNothing);
      expect(views.current.cells, [2]);
      board.dispose();
    });

    testWidgets('views, full screen and the theme', (tester) async {
      final (board, views) = await pumpLive(tester);
      views.views.add(CameraView(name: 'Night shift', columns: 2));
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'night');
      await tester.pump();
      expect(highlighted(tester), 'Switch to view Night shift');
      await press(tester, LogicalKeyboardKey.enter);
      expect(views.current.name, 'Night shift');

      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'full scr');
      await tester.pump();
      expect(highlighted(tester), 'Toggle full screen');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.text('Exit full screen (Esc)'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(find.text('Exit full screen (Esc)'), findsNothing);
      board.dispose();
    });

    testWidgets('a recent alarm opens beside the queue', (tester) async {
      final (_, board) = await pumpAlarms(tester);
      await press(tester, LogicalKeyboardKey.digit1, alt: true);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      expect(find.text('RECENT ALARMS'), findsOneWidget);
      await tester.enterText(paletteBox(), 'input');
      await tester.pump();
      expect(highlighted(tester), 'Input on Front');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.byType(AlarmsPage), findsOneWidget);
      expect(openAlarm(tester), 3);
      board.dispose();
    });

    testWidgets('acknowledges the selected alarm, as the A key does', (
      tester,
    ) async {
      final (src, board) = await pumpAlarms(tester);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      await tester.enterText(paletteBox(), 'ack sel');
      await tester.pump();
      expect(highlighted(tester), 'Acknowledge selected alarm');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.text('Acknowledge this alarm?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
      await tester.pumpAndSettle();
      expect(src.acked, [2]);
      board.dispose();
    });

    testWidgets('viewers are offered no alarm handling', (tester) async {
      final (_, board) = await pumpAlarms(tester, user: guard);
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      expect(find.text('Acknowledge selected alarm'), findsNothing);
      expect(find.text('Resolve selected alarm'), findsNothing);
      expect(find.text('Open server settings'), findsNothing);
      expect(find.text('Go to Alarms'), findsOneWidget);
      board.dispose();
    });

    test('matching takes word starts, letters in order, any case', () {
      expect(matchScore('ack', 'Acknowledge selected alarm'), isNotNull);
      expect(matchScore('ack sel', 'Acknowledge selected alarm'), isNotNull);
      expect(matchScore('frdr', 'Open camera Front door'), isNotNull);
      expect(matchScore('door', 'Open camera Front door'), isNotNull);
      expect(matchScore('xyz', 'Open camera Front door'), isNull);
      expect(matchScore('ack zz', 'Acknowledge selected alarm'), isNull);
      // A word start beats the middle of a word, which beats a spelling.
      expect(
        matchScore('door', 'Door held open')!,
        greaterThan(matchScore('door', 'Outdoor camera')!),
      );
      expect(
        matchScore('fro', 'Front')!,
        greaterThan(matchScore('frt', 'Front')!),
      );
    });

    test('results put the best group first and say how many more', () {
      void nothing() {}
      final commands = [
        PaletteCommand(
          group: 'Pages',
          label: 'Go to Live',
          icon: Icons.abc,
          run: nothing,
        ),
        for (var i = 0; i < 12; i++)
          PaletteCommand(
            group: 'Cameras',
            label: 'Open camera Gate $i',
            icon: Icons.abc,
            run: nothing,
          ),
      ];
      final all = paletteResults(commands, '');
      expect([for (final g in all) g.name], ['Pages', 'Cameras']);
      expect(all[1].commands, hasLength(paletteGroupLimit));
      expect(all[1].more, 2);
      final gate = paletteResults(commands, 'gate 1');
      expect([for (final g in gate) g.name], ['Cameras']);
      expect(gate.single.commands.first.label, 'Open camera Gate 1');
    });
  });

  group('shortcuts sheet', () {
    testWidgets('? opens it, and so does the account menu', (tester) async {
      final (board, _) = await pumpLive(tester);
      await press(tester, LogicalKeyboardKey.slash, character: '?');
      expect(find.byType(ShortcutsSheet), findsOneWidget);
      for (final area in ['Anywhere', 'Live', 'Alarms']) {
        expect(
          find.descendant(
            of: find.byType(ShortcutsSheet),
            matching: find.text(area),
          ),
          findsOneWidget,
        );
      }
      expect(find.text('Go to Alarms'), findsOneWidget);
      expect(find.text('Next alarm'), findsOneWidget);
      expect(
        find.text('Full-screen video wall (Esc to leave)'),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(
          'Ctrl K: ${shortcutAreas()[0].shortcuts[0].text}',
        ),
        findsOneWidget,
      );
      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.byType(ShortcutsSheet), findsNothing);

      await tester.tap(find.byTooltip('Account and settings'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Keyboard shortcuts'));
      await tester.pumpAndSettle();
      expect(find.byType(ShortcutsSheet), findsOneWidget);
      board.dispose();
    });

    testWidgets('names Cmd and Option on a Mac', (tester) async {
      debugDefaultTargetPlatformOverride = TargetPlatform.macOS;
      addTearDown(() => debugDefaultTargetPlatformOverride = null);
      final areas = shortcutAreas(pages: ['Live', 'Focus', 'Alarms']);
      expect(areas[0].shortcuts[0].keys, [
        ['Cmd', 'K'],
      ]);
      expect(areas[0].shortcuts[3].keys, [
        ['Option', '3'],
      ]);
      expect(areas[0].shortcuts[3].text, 'Go to Alarms');
      debugDefaultTargetPlatformOverride = null;
    });
  });

  group('Live keys', () {
    testWidgets('pick a layout and move the selected tile', (tester) async {
      String? played;
      final (board, views) = await pumpLive(
        tester,
        onRecordings: (s) => played = s,
      );
      await press(tester, LogicalKeyboardKey.digit2, control: true);
      expect(views.current.columns, 2);
      expect(views.current.cells, hasLength(4));

      await press(tester, LogicalKeyboardKey.digit1);
      expect(views.selectedCell, 0);
      await press(tester, LogicalKeyboardKey.arrowRight);
      expect(views.selectedCell, 1);
      await press(tester, LogicalKeyboardKey.arrowDown);
      expect(views.selectedCell, 3);
      await press(tester, LogicalKeyboardKey.arrowLeft);
      expect(views.selectedCell, 2);
      await press(tester, LogicalKeyboardKey.arrowLeft);
      expect(views.selectedCell, 2, reason: 'stays at the edge');
      await press(tester, LogicalKeyboardKey.arrowUp);
      expect(views.selectedCell, 0);
      await press(tester, LogicalKeyboardKey.digit9);
      expect(views.selectedCell, 0, reason: 'there is no tile 9');
      expect(find.text('Tile 1  ·  Front'), findsOneWidget);

      // R plays the tile's recordings; Enter opens its camera page.
      await press(tester, LogicalKeyboardKey.keyR);
      expect(played, 'cam1_hi@null');
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.byType(CameraPage), findsOneWidget);
      await tester.pageBack();
      await tester.pumpAndSettle();

      // An empty tile says so.
      await press(tester, LogicalKeyboardKey.digit4);
      await press(tester, LogicalKeyboardKey.enter);
      expect(find.byType(CameraPage), findsNothing);
      expect(
        find.text('Tile 4 has no camera. Pick one from the camera list.'),
        findsOneWidget,
      );

      // F11 shows the wall full screen; Ctrl+1 goes back to one tile.
      await press(tester, LogicalKeyboardKey.f11);
      expect(find.text('Exit full screen (Esc)'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.digit1, control: true);
      expect(views.current.cells, hasLength(1));
      board.dispose();
    });

    testWidgets('/ finds a camera, and typing there is not taken as keys', (
      tester,
    ) async {
      final (board, views) = await pumpLive(tester);
      await press(tester, LogicalKeyboardKey.digit2, control: true);
      await press(tester, LogicalKeyboardKey.digit1);
      await press(tester, LogicalKeyboardKey.slash, character: '/');
      expect(typing(), isTrue);
      final search = tester.widget<TextField>(
        find.widgetWithText(TextField, 'Find a camera'),
      );
      expect(search.focusNode!.hasFocus, isTrue);

      // Digits, letters and arrows stay with the box.
      await press(tester, LogicalKeyboardKey.digit3);
      await press(tester, LogicalKeyboardKey.keyR);
      await press(tester, LogicalKeyboardKey.arrowRight);
      await press(tester, LogicalKeyboardKey.slash, character: '?');
      expect(views.selectedCell, 0);
      expect(find.byType(ShortcutsSheet), findsNothing);

      // Ctrl+K still works; Esc leaves the box, and the keys work again.
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      expect(find.byType(CommandPalette), findsOneWidget);
      await press(tester, LogicalKeyboardKey.escape);
      expect(typing(), isTrue, reason: 'back in the box');
      await press(tester, LogicalKeyboardKey.escape);
      expect(typing(), isFalse);
      await press(tester, LogicalKeyboardKey.digit3);
      expect(views.selectedCell, 2);
      board.dispose();
    });

    testWidgets('tiles take the keyboard in turn, with a ring', (tester) async {
      FocusManager.instance.highlightStrategy =
          FocusHighlightStrategy.alwaysTraditional;
      addTearDown(
        () => FocusManager.instance.highlightStrategy =
            FocusHighlightStrategy.automatic,
      );
      final (board, views) = await pumpLive(tester);
      await press(tester, LogicalKeyboardKey.digit2, control: true);
      final nodes = tileNodes(tester);
      expect(nodes, hasLength(4));
      Finder ring() => find.byWidgetPredicate(
        (w) =>
            w is DecoratedBox &&
            w.decoration is BoxDecoration &&
            (w.decoration as BoxDecoration).border ==
                Border.all(color: Colors.white, width: 3),
      );
      expect(ring(), findsNothing);

      // The tile with the keyboard is the selected one, with a ring.
      nodes[2].requestFocus();
      await tester.pumpAndSettle();
      expect(views.selectedCell, 2);
      expect(ring(), findsOneWidget);

      // The keyboard follows the selection.
      await press(tester, LogicalKeyboardKey.arrowRight);
      expect(views.selectedCell, 3);
      expect(nodes[3].hasPrimaryFocus, isTrue);
      await press(tester, LogicalKeyboardKey.digit1);
      expect(nodes[0].hasPrimaryFocus, isTrue);

      // Tab goes on in reading order, through each tile's own buttons.
      final order = <int>[];
      for (var i = 0; i < 40 && order.length < 3; i++) {
        await press(tester, LogicalKeyboardKey.tab);
        final at = nodes.indexWhere((n) => n.hasPrimaryFocus);
        if (at >= 0 && !order.contains(at)) order.add(at);
      }
      expect(order, [1, 2, 3]);
      board.dispose();
    });

    testWidgets('a hidden Live page keeps neither the keyboard nor its keys', (
      tester,
    ) async {
      final (board, views) = await pumpLive(tester, alarms: mixedQueue());
      await press(tester, LogicalKeyboardKey.digit2, control: true);
      await press(tester, LogicalKeyboardKey.digit1);
      await press(tester, LogicalKeyboardKey.slash, character: '/');
      expect(typing(), isTrue);
      // Page keys wait while typing, as every key but Esc and Ctrl+K does.
      await press(tester, LogicalKeyboardKey.digit3, alt: true);
      expect(find.byType(AlarmsPage), findsNothing);
      await openPage(tester, 'Alarms');
      await tester.pumpAndSettle();
      expect(find.byType(AlarmsPage), findsOneWidget);
      expect(typing(), isFalse, reason: 'the hidden search let go');
      await press(tester, LogicalKeyboardKey.digit2);
      expect(views.selectedCell, 0, reason: 'Live keys only work on Live');
      await press(tester, LogicalKeyboardKey.f11);
      expect(find.text('Exit full screen (Esc)'), findsNothing);
      await press(tester, LogicalKeyboardKey.digit1, alt: true);
      await press(tester, LogicalKeyboardKey.digit2);
      expect(views.selectedCell, 1);
      board.dispose();
    });

    test('the arrows follow the tiles of a merged layout', () {
      final tiles = TileLayout.spotlight.tiles;
      expect(nextTile(tiles, 0, TraversalDirection.right), 1);
      expect(nextTile(tiles, 3, TraversalDirection.left), 0);
      expect(nextTile(tiles, 2, TraversalDirection.up), 1);
      expect(nextTile(tiles, 2, TraversalDirection.down), 3);
      expect(nextTile(tiles, 0, TraversalDirection.left), 0);
      expect(nextTile(tiles, 1, TraversalDirection.up), 1);
      final grid = TileLayout.grid(3).tiles;
      expect(nextTile(grid, 4, TraversalDirection.down), 7);
      expect(nextTile(grid, 4, TraversalDirection.left), 3);
    });
  });

  group('Alarms keys', () {
    testWidgets('A acknowledges the selected alarm; J and K move', (
      tester,
    ) async {
      final (src, board) = await pumpAlarms(tester);
      expect(openAlarm(tester), 2, reason: 'the most urgent is open');
      await press(tester, LogicalKeyboardKey.keyA);
      expect(find.text('Acknowledge this alarm?'), findsOneWidget);
      await tester.enterText(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.byType(TextField),
        ),
        'Drill',
      );
      // Ctrl+Enter confirms from the note box.
      await press(tester, LogicalKeyboardKey.enter, control: true);
      expect(find.text('Acknowledge this alarm?'), findsNothing);
      expect(src.calls, contains('ack 2: Drill'));
      expect(find.text('To acknowledge (3)'), findsOneWidget);

      // The queue is now Tampering (1), Input (3), Door held open (4).
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 1);
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 3);
      await press(tester, LogicalKeyboardKey.arrowDown);
      expect(openAlarm(tester), 4);
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 4, reason: 'stays on the last');
      await press(tester, LogicalKeyboardKey.keyK);
      expect(openAlarm(tester), 3);
      await press(tester, LogicalKeyboardKey.arrowUp);
      expect(openAlarm(tester), 1);
      board.dispose();
    });

    testWidgets('Space ticks alarms, then A acknowledges them together', (
      tester,
    ) async {
      final (src, board) = await pumpAlarms(tester);
      await press(tester, LogicalKeyboardKey.space);
      await press(tester, LogicalKeyboardKey.keyJ);
      await press(tester, LogicalKeyboardKey.keyJ);
      await press(tester, LogicalKeyboardKey.space);
      expect(find.text('2 selected'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.keyJ);
      await press(tester, LogicalKeyboardKey.space);
      await press(tester, LogicalKeyboardKey.space);
      expect(find.text('2 selected'), findsOneWidget, reason: 'untick');
      await press(tester, LogicalKeyboardKey.keyA);
      expect(find.text('Acknowledge 2 alarms?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
      await tester.pumpAndSettle();
      expect(src.calls, contains('ack 2,3: '));
      board.dispose();
    });

    testWidgets('R resolves, S snoozes, C takes it and P plays it', (
      tester,
    ) async {
      String? played;
      final (src, board) = await pumpAlarms(
        tester,
        onRecordings: (s) => played = s,
      );
      await press(tester, LogicalKeyboardKey.keyJ); // Tampering (1)

      await press(tester, LogicalKeyboardKey.keyC);
      expect(board.alarm(1)!.claimedBy, 'op');
      await press(tester, LogicalKeyboardKey.keyC);
      expect(board.alarm(1)!.claimedBy, '', reason: 'C lets it go again');

      await press(tester, LogicalKeyboardKey.keyP);
      expect(played, startsWith('cam1_hi@'));

      await press(tester, LogicalKeyboardKey.keyS);
      expect(find.text('15 minutes'), findsOneWidget);
      await tester.tap(find.text('15 minutes'));
      await tester.pumpAndSettle();
      expect(src.calls, contains('snooze 1: 15: '));

      // Snoozed, it left the list: J starts again from the top, Fire (2).
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 2);
      await press(tester, LogicalKeyboardKey.keyR);
      expect(find.text('Resolve this alarm'), findsOneWidget);
      await tester.tap(find.text('Test or maintenance'));
      await tester.tap(find.widgetWithText(TextField, 'Note (optional)'));
      await tester.pump();
      await press(tester, LogicalKeyboardKey.enter, control: true);
      expect(src.calls, contains('resolve 2: test: '));

      // A step the alarm no longer has says why.
      await press(tester, LogicalKeyboardKey.keyR);
      expect(find.text('This alarm is already resolved.'), findsOneWidget);
      board.dispose();
    });

    testWidgets('typing a note is not taken as keys', (tester) async {
      final (src, board) = await pumpAlarms(tester);
      await tester.tap(
        find.widgetWithText(TextField, 'What did you see or do?'),
      );
      await tester.pump();
      expect(typing(), isTrue);
      for (final key in [
        LogicalKeyboardKey.keyA,
        LogicalKeyboardKey.keyJ,
        LogicalKeyboardKey.keyS,
        LogicalKeyboardKey.space,
      ]) {
        await press(tester, key);
      }
      expect(find.byType(AlertDialog), findsNothing);
      expect(find.text('15 minutes'), findsNothing);
      expect(openAlarm(tester), 2);
      expect(src.acked, isEmpty);
      expect(src.calls.where((c) => !c.startsWith('settings')), isEmpty);
      await press(tester, LogicalKeyboardKey.escape);
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 1);
      board.dispose();
    });

    testWidgets('viewers are told why the keys do nothing', (tester) async {
      String? played;
      final (src, board) = await pumpAlarms(
        tester,
        user: guard,
        onRecordings: (s) => played = s,
      );
      await press(tester, LogicalKeyboardKey.keyA);
      expect(find.byType(AlertDialog), findsNothing);
      expect(
        find.text('Your account can see alarms but not handle them.'),
        findsOneWidget,
      );
      await press(tester, LogicalKeyboardKey.keyP);
      expect(played, isNotNull, reason: 'viewers can still play it');
      expect(src.acked, isEmpty);
      board.dispose();
    });

    testWidgets('alarm cards take the keyboard, and it follows J and K', (
      tester,
    ) async {
      FocusManager.instance.highlightStrategy =
          FocusHighlightStrategy.alwaysTraditional;
      addTearDown(
        () => FocusManager.instance.highlightStrategy =
            FocusHighlightStrategy.automatic,
      );
      final (_, board) = await pumpAlarms(tester);
      FocusNode cardNode(String title) => tester
          .widget<InkWell>(
            find.descendant(
              of: find.widgetWithText(AlarmCard, title),
              matching: find.byType(InkWell),
            ),
          )
          .focusNode!;
      cardNode('Input on Front').requestFocus();
      await tester.pumpAndSettle();
      expect(openAlarm(tester), 3, reason: 'the card with the keyboard opens');
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 4);
      expect(cardNode('Door held open on Front').hasPrimaryFocus, isTrue);
      await press(tester, LogicalKeyboardKey.arrowUp);
      expect(cardNode('Input on Front').hasPrimaryFocus, isTrue);
      // Space on a card ticks it rather than opening it.
      await press(tester, LogicalKeyboardKey.space);
      expect(find.text('1 selected'), findsOneWidget);
      await press(tester, LogicalKeyboardKey.space);

      // When the card with the keyboard leaves the queue, the app takes
      // the keyboard back, so the keys go on working.
      await press(tester, LogicalKeyboardKey.keyA);
      await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
      await tester.pumpAndSettle();
      expect(card('Input on Front'), findsNothing);
      expect(FocusManager.instance.primaryFocus, isA<KeyFocusNode>());
      await press(tester, LogicalKeyboardKey.keyJ);
      expect(openAlarm(tester), 2);
      board.dispose();
    });

    testWidgets('in a narrow window Enter opens the alarm, and its keys work', (
      tester,
    ) async {
      final (src, board) = await pumpAlarms(tester, size: const Size(700, 900));
      expect(find.byType(AlarmResponsePanel), findsNothing);
      await press(tester, LogicalKeyboardKey.keyA);
      expect(
        find.text('Pick an alarm first. J and K move through the queue.'),
        findsOneWidget,
      );
      await press(tester, LogicalKeyboardKey.keyJ);
      await press(tester, LogicalKeyboardKey.keyJ);
      await press(tester, LogicalKeyboardKey.enter);
      expect(openAlarm(tester), 1);
      await press(tester, LogicalKeyboardKey.keyA);
      expect(find.text('Acknowledge this alarm?'), findsOneWidget);
      await tester.tap(find.widgetWithText(FilledButton, 'Acknowledge').last);
      await tester.pumpAndSettle();
      expect(src.acked, [1]);
      board.dispose();
    });
  });

  testWidgets('Alt and a digit go to the pages in order', (tester) async {
    final (board, _) = await pumpLive(tester);
    await press(tester, LogicalKeyboardKey.digit3, alt: true);
    expect(find.byType(AlarmsPage), findsOneWidget);
    await press(tester, LogicalKeyboardKey.digit2, alt: true);
    expect(find.byType(AlarmsPage), findsNothing);
    expect(find.text('Focus'), findsWidgets);
    await press(tester, LogicalKeyboardKey.digit7, alt: true);
    expect(find.byType(AlarmsPage), findsNothing, reason: 'no seventh page');
    await press(tester, LogicalKeyboardKey.digit3, alt: true);
    expect(find.byType(AlarmsPage), findsOneWidget);
    board.dispose();
  });
}
